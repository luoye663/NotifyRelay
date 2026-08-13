// Package webui serves the production web application embedded in notifyd.
package webui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
)

//go:embed dist
var files embed.FS

// Handler returns the embedded production web application.
func Handler() http.Handler {
	root, err := fs.Sub(files, "dist")
	if err != nil {
		panic(err)
	}
	return NewHandler(root)
}

// NewHandler constructs a handler from an asset filesystem for tests.
func NewHandler(root fs.FS) http.Handler {
	server := http.FileServer(http.FS(root))
	index, _ := fs.ReadFile(root, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			response.Error(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path != "" {
			if info, err := fs.Stat(root, path); err == nil && !info.IsDir() {
				server.ServeHTTP(w, r)
				return
			}
		}
		if len(index) == 0 {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	})
}
