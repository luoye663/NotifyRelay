package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandlerServesAssetsAndFallsBackToIndex(t *testing.T) {
	handler := NewHandler(fstest.MapFS{
		"index.html":    {Data: []byte("<html>notifyrelay</html>")},
		"assets/app.js": {Data: []byte("console.log('app')")},
	})
	for _, test := range []struct {
		path string
		want string
	}{
		{path: "/assets/app.js", want: "console.log('app')"},
		{path: "/channels", want: "<html>notifyrelay</html>"},
		{path: "/channels/new", want: "<html>notifyrelay</html>"},
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.path, nil))
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), test.want) {
			t.Fatalf("GET %s = %d %q", test.path, recorder.Code, recorder.Body.String())
		}
	}
}

func TestHandlerDoesNotCacheMissingAssetsAsHTML(t *testing.T) {
	handler := NewHandler(fstest.MapFS{"index.html": {Data: []byte("<html>notifyrelay</html>")}})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/index-old.js", nil))
	if rec.Code != http.StatusNotFound || rec.Header().Get("Cache-Control") != "no-store" || strings.Contains(rec.Body.String(), "<html>") {
		t.Fatalf("missing asset = %d %v %q", rec.Code, rec.Header(), rec.Body.String())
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

	indexRec := httptest.NewRecorder()
	handler.ServeHTTP(indexRec, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if got := indexRec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("index Cache-Control = %q, want no-cache", got)
	}
}
