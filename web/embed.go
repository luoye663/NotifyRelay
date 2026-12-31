// Package webui serves the production web application embedded in notifyd.
package webui

import (
	"bytes"
	"compress/gzip"
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path/filepath"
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

func isCompressibleAsset(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".js", ".mjs", ".css", ".html", ".svg", ".json", ".txt", ".xml":
		return true
	default:
		return false
	}
}

func acceptsGzip(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
}

func serveBytes(w http.ResponseWriter, r *http.Request, name string, data []byte) {
	if contentType := mime.TypeByExtension(filepath.Ext(name)); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	if r.Method == http.MethodGet && isCompressibleAsset(name) && acceptsGzip(r) && len(data) >= 512 {
		var compressed bytes.Buffer
		gz := gzip.NewWriter(&compressed)
		if _, err := gz.Write(data); err == nil && gz.Close() == nil {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Add("Vary", "Accept-Encoding")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(compressed.Bytes())
			return
		}
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

// NewHandler constructs a handler from an asset filesystem for tests.
func NewHandler(root fs.FS) http.Handler {
	server := http.FileServer(http.FS(root))
	index, _ := fs.ReadFile(root, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			response.Error(w, r, http.StatusNotFound, "NOT_FOUND", "Endpoint not found", nil)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/")
		// 直接访问入口和刷新前端路由都使用下面同一份 HTML 和缓存策略。
		if path != "" && path != "index.html" {
			if info, err := fs.Stat(root, path); err == nil && !info.IsDir() {
				if strings.HasPrefix(path, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else if path == "startup.js" {
					w.Header().Set("Cache-Control", "no-store")
				}
				if data, readErr := fs.ReadFile(root, path); readErr == nil && isCompressibleAsset(path) {
					serveBytes(w, r, path, data)
					return
				}
				server.ServeHTTP(w, r)
				return
			}
		}
		// 发布后旧页面可能仍引用已移除的资源，避免代理将入口 HTML 缓存为脚本或样式。
		if path == "startup.js" || strings.HasPrefix(path, "assets/") {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
		if len(index) == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		serveBytes(w, r, "index.html", index)
	})
}
