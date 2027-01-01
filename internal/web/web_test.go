package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/web"
)

// noon is the clock of every test: Friday 2027-01-01, 10:00 UTC.
var noon = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

// ticking is the test clock; the server reads it from its own goroutines.
var ticking struct {
	sync.Mutex
	shift time.Duration
}

func TestMain(m *testing.M) {
	// Set once: servers of several tests read the clock from their own goroutines.
	clock.Now = func() time.Time {
		ticking.Lock()
		defer ticking.Unlock()
		return noon.Add(ticking.shift)
	}
	os.Exit(m.Run())
}

type harness struct {
	t     *testing.T
	cfg   config.Config
	path  string
	srv   *web.Server
	base  string
	token string
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// start runs a server on a new journal.
func start(t *testing.T, change ...func(*web.Options)) *harness {
	t.Helper()
	cfg := config.Default(t.TempDir())
	path := filepath.Join(cfg.DataDir, "dayledger.db")
	s, err := store.Connect(path)
	ok(t, err)
	ok(t, s.Init())
	ok(t, s.Close())

	ticking.Lock()
	ticking.shift = 0
	ticking.Unlock()
	opts := web.Options{Path: path, Cfg: cfg, Token: "secret", Poll: 10 * time.Millisecond, Wait: 2 * time.Second}
	for _, fn := range change {
		fn(&opts)
	}
	srv, err := web.New(opts)
	ok(t, err)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return &harness{t, cfg, path, srv, "http://" + srv.Addr(), "secret"}
}

type response struct {
	status int
	header http.Header
	body   []byte
}

// data decodes a JSON answer.
func (r response) data(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(r.body, &out); err != nil {
		t.Fatalf("answer %q is not JSON: %v", r.body, err)
	}
	return out
}

// failure is the code of an error answer.
func (r response) failure(t *testing.T) string {
	t.Helper()
	answer, _ := r.data(t)["error"].(map[string]any)
	code, _ := answer["code"].(string)
	return code
}

func (h *harness) send(method, path string, body any, header map[string]string) response {
	h.t.Helper()
	var reader io.Reader
	if raw, isRaw := body.([]byte); isRaw {
		reader = bytes.NewReader(raw)
	} else if body != nil {
		encoded, err := json.Marshal(body)
		ok(h.t, err)
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, h.base+path, reader)
	ok(h.t, err)
	req.Header.Set("Authorization", "Bearer "+h.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range header {
		if value == "" {
			req.Header.Del(name)
		} else {
			req.Header.Set(name, value)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	ok(h.t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	ok(h.t, err)
	return response{resp.StatusCode, resp.Header, raw}
}

// advance moves the clock on.
func (h *harness) advance(by time.Duration) {
	ticking.Lock()
	defer ticking.Unlock()
	ticking.shift += by
}

func (h *harness) get(path string) response { return h.send("GET", path, nil, nil) }

func (h *harness) post(path string, body any) response { return h.send("POST", path, body, nil) }

// outside changes the journal the way another command would.
func (h *harness) outside(fn func(*store.Store)) {
	h.t.Helper()
	s, err := store.Connect(h.path)
	ok(h.t, err)
	defer func() { _ = s.Close() }()
	fn(s)
}

func (h *harness) add(text string) {
	h.t.Helper()
	h.outside(func(s *store.Store) {
		today, _ := civil.Parse("2027-01-01")
		_, err := s.AddEntry(h.cfg, parse.Text(text), noon, today, nil)
		ok(h.t, err)
	})
}

// dayText is the stored text of today.
func (h *harness) dayText() string {
	h.t.Helper()
	text, _ := h.get("/api/v1/days/today").data(h.t)["text"].(string)
	return text
}

func TestGuards(t *testing.T) {
	h := start(t)
	tests := []struct {
		name   string
		method string
		path   string
		body   any
		header map[string]string
		status int
		code   string
	}{
		{"no token", "GET", "/api/v1/meta", nil, map[string]string{"Authorization": ""}, 401, "unauthorized"},
		{"wrong token", "GET", "/api/v1/meta", nil, map[string]string{"Authorization": "Bearer nope"}, 401, "unauthorized"},
		{"token of another kind", "GET", "/api/v1/meta", nil, map[string]string{"Authorization": "secret"}, 401, "unauthorized"},
		{"other host name", "GET", "/api/v1/meta", nil, nil, 403, "forbidden"},
		{"cross-site write", "POST", "/api/v1/days/today/sync", map[string]string{}, map[string]string{"Sec-Fetch-Site": "cross-site"}, 403, "forbidden"},
		{"foreign origin", "POST", "/api/v1/days/today/sync", map[string]string{}, map[string]string{"Origin": "https://example.org"}, 403, "forbidden"},
		{"not JSON", "POST", "/api/v1/days/today/sync", []byte("a=b"), map[string]string{"Content-Type": "text/plain"}, 400, "input"},
		{"unknown field", "POST", "/api/v1/days/today/sync", map[string]any{"extra": 1}, nil, 400, "input"},
		{"two values", "POST", "/api/v1/days/today/sync", []byte(`{} {}`), nil, 400, "input"},
		{"too large", "POST", "/api/v1/days/today/sync", bytes.Repeat([]byte(" "), 2<<20), nil, 413, "too_large"},
		{"bad date", "GET", "/api/v1/days/tomorrow", nil, nil, 400, "input"},
		{"no route", "GET", "/api/v1/nothing", nil, nil, 404, "not_found"},
		{"wrong method", "DELETE", "/api/v1/meta", nil, nil, 404, "not_found"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			header := test.header
			if test.name == "other host name" {
				header = map[string]string{}
			}
			var got response
			if test.name == "other host name" {
				req, err := http.NewRequest("GET", h.base+"/api/v1/meta", nil)
				ok(t, err)
				req.Host = "localhost:" + strings.Split(h.srv.Addr(), ":")[1]
				req.Header.Set("Authorization", "Bearer secret")
				resp, err := http.DefaultClient.Do(req)
				ok(t, err)
				raw, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				got = response{resp.StatusCode, resp.Header, raw}
			} else {
				got = h.send(test.method, test.path, test.body, header)
			}
			if got.status != test.status {
				t.Fatalf("status = %d, want %d (%s)", got.status, test.status, got.body)
			}
			if test.code != "" && got.failure(t) != test.code {
				t.Errorf("code = %q, want %q", got.failure(t), test.code)
			}
		})
	}
}

func TestStaticFiles(t *testing.T) {
	h := start(t)
	// The page is served without the token; it takes it from the address.
	for path, kind := range map[string]string{
		"/": "text/html", "/app.js": "text/javascript", "/editor.js": "text/javascript",
		"/app.css": "text/css", "/favicon.svg": "image/svg+xml",
	} {
		got := h.send("GET", path, nil, map[string]string{"Authorization": ""})
		if got.status != 200 || !strings.HasPrefix(got.header.Get("Content-Type"), kind) {
			t.Errorf("%s: status %d, type %q", path, got.status, got.header.Get("Content-Type"))
		}
		for _, name := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy"} {
			if got.header.Get(name) == "" {
				t.Errorf("%s: no %s", path, name)
			}
		}
		if got.header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control = %q", path, got.header.Get("Cache-Control"))
		}
	}
	if got := h.send("GET", "/app.js/more", nil, nil); got.status != 404 {
		t.Errorf("a path below a file: status %d", got.status)
	}
	if got := h.send("GET", "/etc/passwd", nil, nil); got.status != 404 {
		t.Errorf("unknown path: status %d", got.status)
	}
	if got := h.send("POST", "/", []byte("x"), map[string]string{"Authorization": ""}); got.status != 405 || got.header.Get("Allow") == "" {
		t.Errorf("POST /: status %d, Allow %q", got.status, got.header.Get("Allow"))
	}
}

func TestMeta(t *testing.T) {
	h := start(t)
	got := h.get("/api/v1/meta")
	meta := got.data(t)
	if got.status != 200 || meta["today"] != "2027-01-01" || meta["zone"] != "UTC" || meta["max_per_workday"] != float64(5) {
		t.Errorf("meta = %d %v", got.status, meta)
	}
}

func TestPortAndToken(t *testing.T) {
	if _, err := web.New(web.Options{Port: 70000}); err == nil {
		t.Error("port 70000 was accepted")
	}
	h := start(t)
	if _, err := web.New(web.Options{Port: portOf(h.srv.Addr())}); err == nil || !strings.Contains(err.Error(), "Cannot listen") {
		t.Errorf("a port in use: error = %v", err)
	}
	generated, err := web.New(web.Options{Path: h.path, Cfg: h.cfg})
	ok(t, err)
	defer func() { _ = generated.Serve(canceled()) }()
	if !strings.HasPrefix(generated.URL(), "http://127.0.0.1:") || !strings.Contains(generated.URL(), "/#token=") ||
		len(generated.URL()) < 60 || strings.Contains(generated.URL(), "secret") {
		t.Errorf("URL = %q", generated.URL())
	}
	if !strings.Contains(generated.String(), "127.0.0.1") {
		t.Errorf("String = %q", generated.String())
	}
}

func portOf(addr string) int {
	var port int
	for _, digit := range addr[strings.LastIndex(addr, ":")+1:] {
		port = port*10 + int(digit-'0')
	}
	return port
}

func canceled() context.Context {
	ctx, stop := context.WithCancel(context.Background())
	stop()
	return ctx
}

func TestChangesWait(t *testing.T) {
	h := start(t)
	stamp := func(got response) string {
		s, _ := got.data(t)["stamp"].(string)
		return s
	}
	first := stamp(h.get("/api/v1/changes"))
	if first == "" || !strings.HasSuffix(first, ".2027-01-01") {
		t.Fatalf("stamp = %q", first)
	}

	// A change wakes the request that waits for it.
	next := make(chan string, 1)
	go func() { next <- stamp(h.get("/api/v1/changes?since=" + first)) }()
	time.Sleep(50 * time.Millisecond)
	h.add("woken")
	select {
	case got := <-next:
		if got == first || got == "" {
			t.Errorf("stamp after a change = %q, was %q", got, first)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a change did not wake the request")
	}

	// Without one, the request ends when the time is up, with the same stamp.
	short := start(t, func(o *web.Options) { o.Wait = 100 * time.Millisecond })
	now := stamp(short.get("/api/v1/changes"))
	began := time.Now()
	if again := stamp(short.get("/api/v1/changes?since=" + now)); again != now || time.Since(began) < 80*time.Millisecond {
		t.Errorf("stamp = %q after %v, want %q after the wait", again, time.Since(began), now)
	}

	if got := h.get("/api/v1/changes?since=x&other=y"); got.status != 400 {
		t.Errorf("unknown parameter: status %d", got.status)
	}
}

func TestChangesFollowTheDate(t *testing.T) {
	h := start(t)
	first, _ := h.get("/api/v1/changes").data(t)["stamp"].(string)
	h.advance(24 * time.Hour)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := h.get("/api/v1/changes").data(t)["stamp"].(string); got != first && strings.HasSuffix(got, ".2027-01-02") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the stamp did not move with the date")
}

func TestMissingDatabase(t *testing.T) {
	h := start(t)
	ok(t, removeDatabase(h.path))
	if got := h.get("/api/v1/days/today"); got.status != 503 || got.failure(t) != "database" {
		t.Errorf("status %d, code %q", got.status, got.failure(t))
	}
}
