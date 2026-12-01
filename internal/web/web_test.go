package web

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"strings"
	"testing"
)

func get(t *testing.T, h http.Handler, url string, htmx bool) (int, string) {
	t.Helper()
	req := httptest.NewRequest("GET", url, nil)
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body, _ := io.ReadAll(rec.Result().Body)
	return rec.Code, string(body)
}

// TestPages checks that every page template is served at its route, as a
// whole document normally and as title plus body to htmx, and that every
// link on every page leads somewhere.
func TestPages(t *testing.T) {
	h, err := New()
	if err != nil {
		t.Fatal(err)
	}
	tmpls, err := fs.Glob(files, "templates/pages/*.gohtml")
	if err != nil {
		t.Fatal(err)
	}
	links := map[string]string{}
	href := regexp.MustCompile(`href="(/[^"]*)"`)
	for _, f := range tmpls {
		name := strings.TrimSuffix(path.Base(f), ".gohtml")
		route := "/" + name
		if name == "index" {
			route = "/"
		}

		code, doc := get(t, h, route, false)
		if code != http.StatusOK {
			t.Errorf("GET %s: status %d", route, code)
			continue
		}
		if !strings.HasPrefix(doc, "<!doctype html>") || !strings.Contains(doc, `<script src="/static/htmx.min.js"`) {
			t.Errorf("GET %s: not a whole document loading htmx", route)
		}
		_, part := get(t, h, route, true)
		if strings.Contains(part, "<html") || !strings.HasPrefix(part, "<title>") || !strings.Contains(part, "<main>") {
			t.Errorf("GET %s from htmx: want title and body only, got %.80q", route, part)
		}
		for _, m := range href.FindAllStringSubmatch(doc, -1) {
			links[m[1]] = route
		}
	}
	for link, from := range links {
		if code, _ := get(t, h, link, false); code != http.StatusOK {
			t.Errorf("link %s on %s: status %d", link, from, code)
		}
	}
	for _, url := range []string{"/index", "/player.html", "/no-such-page"} {
		if code, _ := get(t, h, url, false); code != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", url, code)
		}
	}
}
