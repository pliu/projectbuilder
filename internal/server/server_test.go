package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(h http.Handler, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func TestRoutes(t *testing.T) {
	h := New(fstest.MapFS{
		"index.html":       {Data: []byte("<title>app</title>")},
		"assets/app-1a.js": {Data: []byte("console.log(1)")},
	})
	for _, tc := range []struct {
		path   string
		status int
		body   string
	}{
		{"/", 200, "<title>app</title>"},
		{"/index.html", 200, "<title>app</title>"},
		{"/projects/x", 200, "<title>app</title>"},
		{"/projects/v1.2", 200, "<title>app</title>"},
		{"/assets/app-1a.js", 200, "console.log(1)"},
		{"/assets/missing.js", 404, ""},
		{"/api/anything", 404, ""},
	} {
		w := get(h, tc.path)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.body) {
			t.Errorf("%s: got %d %q", tc.path, w.Code, w.Body)
		}
		if tc.status == 404 && strings.Contains(w.Body.String(), "<title>") {
			t.Errorf("%s: got the UI", tc.path)
		}
	}
}

func TestUINotBuilt(t *testing.T) {
	w := get(New(fstest.MapFS{".gitkeep": {}}), "/")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "make build") {
		t.Errorf("got %d %q", w.Code, w.Body)
	}
}
