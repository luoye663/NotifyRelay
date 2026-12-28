package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandlerServesAssetsAndFallsBackToIndex(t *testing.T) {
	const index = "<html>notifyrelay</html>"
	handler := NewHandler(fstest.MapFS{
		"index.html":           {Data: []byte(index)},
		"startup.js":           {Data: []byte("console.log('startup')")},
		"assets/app-abc12.css": {Data: []byte("body {}")},
	})
	for _, test := range []struct {
		path  string
		want  string
		cache string
	}{
		{"/", index, "no-store"},
		{"/index.html", index, "no-store"},
		{"/channels", index, "no-store"},
		{"/channels/new?__nr_retry=1", index, "no-store"},
		{"/startup.js", "console.log('startup')", "no-store"},
		{"/assets/app-abc12.css", "body {}", "public, max-age=31536000, immutable"},
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(method, test.path, nil))
			if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != test.cache {
				t.Fatalf("%s %s = %d %v", method, test.path, rec.Code, rec.Header())
			}
			if method == http.MethodGet && rec.Body.String() != test.want {
				t.Fatalf("GET %s = %q, want %q", test.path, rec.Body.String(), test.want)
			}
		}
	}
}

func TestHandlerDoesNotCacheMissingAssetsAsHTML(t *testing.T) {
	handler := NewHandler(fstest.MapFS{"index.html": {Data: []byte("<html>notifyrelay</html>")}})
	for _, path := range []string{"/assets/index-old.js", "/assets/index-old.css", "/startup.js"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound || rec.Header().Get("Cache-Control") != "no-store" || strings.Contains(rec.Body.String(), "<html>") {
			t.Fatalf("GET %s = %d %v %q", path, rec.Code, rec.Header(), rec.Body.String())
		}
	}
}

func TestHandlerKeepsAPINotFoundJSON(t *testing.T) {
	handler := NewHandler(fstest.MapFS{"index.html": {Data: []byte("index")}})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/unknown", nil))
	if recorder.Code != http.StatusNotFound || !strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") || strings.Contains(recorder.Body.String(), "index") {
		t.Fatalf("API response = %d %q (%s)", recorder.Code, recorder.Body.String(), recorder.Header().Get("Content-Type"))
	}
}

func TestHandlerDoesNotFallbackUnsafeMethods(t *testing.T) {
	handler := NewHandler(fstest.MapFS{"index.html": {Data: []byte("index")}})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/channels", nil))
	if recorder.Code != http.StatusNotFound || strings.Contains(recorder.Body.String(), "index") {
		t.Fatalf("POST response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestHandlerSetsCacheHeadersAndGzipForAssets(t *testing.T) {
	largeJS := strings.Repeat("console.log('notifyrelay');\n", 40)
	handler := NewHandler(fstest.MapFS{
		"index.html":          {Data: []byte("<html>notifyrelay</html>")},
		"assets/app-abc12.js": {Data: []byte(largeJS)},
	})

	req := httptest.NewRequest(http.MethodGet, "/assets/app-abc12.js", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET asset = %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("asset Cache-Control = %q", got)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("asset Content-Encoding = %q, want gzip", got)
	}
}
