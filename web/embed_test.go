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
		{path: "/channels/new", want: "<html>notifyrelay</html>"},
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.path, nil))
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), test.want) {
			t.Fatalf("GET %s = %d %q", test.path, recorder.Code, recorder.Body.String())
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
