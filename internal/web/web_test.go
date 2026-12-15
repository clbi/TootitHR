package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	files := fstest.MapFS{
		"index.html":    {Data: []byte("<html>app</html>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
		"favicon.svg":   {Data: []byte("<svg/>")},
	}
	h := handler(files)

	cases := []struct {
		path      string
		status    int
		body      string
		immutable bool
	}{
		{"/", 200, "<html>app</html>", false},
		{"/files/abc", 200, "<html>app</html>", false},
		{"/assets/app.js", 200, "console.log(1)", true},
		{"/favicon.svg", 200, "<svg/>", false},
		{"/assets/missing.js", 404, "", false},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))
		if rec.Code != c.status {
			t.Errorf("%s: status %d, want %d", c.path, rec.Code, c.status)
		}
		if c.body != "" && rec.Body.String() != c.body {
			t.Errorf("%s: body %q", c.path, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control") == "public, max-age=31536000, immutable"; got != c.immutable {
			t.Errorf("%s: immutable cache = %v", c.path, got)
		}
	}
}

func TestHandlerMethod(t *testing.T) {
	rec := httptest.NewRecorder()
	handler(fstest.MapFS{}).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status %d", rec.Code)
	}
}

func TestHandlerWithoutBuild(t *testing.T) {
	rec := httptest.NewRecorder()
	handler(fstest.MapFS{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d", rec.Code)
	}
}

func TestEmbeddedHandler(t *testing.T) {
	// The embedded dist holds at least .gitkeep; the handler must build.
	_ = Handler()
}
