package web

import (
	"embed"
	"io/fs"
	"net/http"

	"github.com/Hout/dayledger/internal/errs"
)

//go:embed static
var assets embed.FS

// files are the only paths that serve a file; the request path never names one.
var files = map[string]struct{ name, kind string }{
	"/":            {"index.html", "text/html; charset=utf-8"},
	"/app.js":      {"app.js", "text/javascript; charset=utf-8"},
	"/editor.js":   {"editor.js", "text/javascript; charset=utf-8"},
	"/app.css":     {"app.css", "text/css; charset=utf-8"},
	"/favicon.svg": {"favicon.svg", "image/svg+xml"},
}

func (s *Server) static() http.Handler {
	content, _ := fs.Sub(assets, "static")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, ok := files[r.URL.Path]
		if !ok {
			fail(w, errs.NotFoundf("%s", "No such page"), http.StatusNotFound, "not_found")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			fail(w, errs.Inputf("Use GET or HEAD"), http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		body, err := fs.ReadFile(content, file.name)
		if err != nil {
			fail(w, errs.NotFoundf("%s", "No such page"), http.StatusNotFound, "not_found")
			return
		}
		w.Header().Set("Content-Type", file.kind)
		_, _ = w.Write(body)
	})
}
