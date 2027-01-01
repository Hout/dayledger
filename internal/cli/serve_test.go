package cli

import (
	"bytes"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestServeRejectsBadPorts(t *testing.T) {
	setup(t)
	for _, port := range []string{"x", "-1", "70000"} {
		want(t, 1, []string{"port must be 0-65535"}, "serve", "--port", port)
	}
}

func TestServeRunsUntilInterrupted(t *testing.T) {
	setup(t)
	// Keeps the signal from ending the test before the command listens for it.
	guard := make(chan os.Signal, 1)
	signal.Notify(guard, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(guard)
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- Main([]string{"serve", "--port", "0"}, strings.NewReader(""), &out, &errOut) }()
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	limit := time.After(10 * time.Second)
	for {
		select {
		case code := <-done:
			text := out.String()
			if code != 0 || !strings.Contains(text, "serving on http://127.0.0.1:") || !strings.Contains(text, "/#token=") {
				t.Errorf("exit %d: %s%s", code, text, errOut.String())
			}
			return
		case <-time.After(100 * time.Millisecond):
			if err := self.Signal(os.Interrupt); err != nil {
				t.Skip(err)
			}
		case <-limit:
			t.Fatal("serve ignores an interrupt")
		}
	}
}

func TestOpenPageWritesAPrivateRedirect(t *testing.T) {
	var seen, content string
	var mode os.FileMode
	old := launch
	launch = func(path string) error {
		seen = path
		raw, err := os.ReadFile(path)
		content = string(raw)
		if info, statErr := os.Stat(path); statErr == nil {
			mode = info.Mode().Perm()
		}
		return err
	}
	defer func() { launch = old }()
	cleanup, err := openPage("http://127.0.0.1:1/#token=a&b")
	if err != nil {
		t.Fatal(err)
	}
	if mode != 0o600 || !strings.Contains(content, "url=http://127.0.0.1:1/#token=a&amp;b") {
		t.Errorf("mode %v, content %q", mode, content)
	}
	cleanup()
	if _, err := os.Stat(seen); err == nil {
		t.Error("redirect file left behind")
	}
}

func TestOpenPageReportsALauncherFailure(t *testing.T) {
	old := launch
	launch = func(string) error { return os.ErrNotExist }
	defer func() { launch = old }()
	cleanup, err := openPage("http://127.0.0.1:1/")
	defer cleanup()
	if err == nil {
		t.Error("launch failure not reported")
	}
}
