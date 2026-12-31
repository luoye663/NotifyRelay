package webui

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSiteHeadUsesCurrentSettingsAndEscapesHTML(t *testing.T) {
	index, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	var site Site
	handler := newHandler(fstest.MapFS{"index.html": {Data: index}}, func(context.Context) Site { return site })
	page := func(path string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("%s: %d %v", path, rec.Code, rec.Header())
		}
		reader, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		body, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	site = Site{Title: "星云 & </title><script>", Description: `"><img src=x>`}
	got := page("/")
	if !strings.Contains(got, `<title data-custom>星云 &amp; &lt;/title&gt;&lt;script&gt;</title>`) ||
		!strings.Contains(got, `data-custom content="&#34;&gt;&lt;img src=x&gt;"`) ||
		strings.Contains(got, "NotifyRelay") || !strings.Contains(got, "/startup.js") {
		t.Fatal(got)
	}
	site = Site{Title: "星云"}
	if got := page("/settings"); !strings.Contains(got, `content="星云 self-hosted`) {
		t.Fatal(got)
	}
	site = Site{}
	if got := page("/index.html"); got != string(index) {
		t.Fatal("clearing the site settings should restore the original entry page")
	}
}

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
