package web

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/playbymail/fh/internal/data/store"
)

const testPassword = "correct horse battery staple"

// newTestServer returns the handler web.New makes on a new database, and the
// database.
func newTestServer(t *testing.T) (http.Handler, *store.SQLiteStore) {
	t.Helper()
	st, err := store.OpenServerStore(t.TempDir() + "/fh.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h, err := New(st)
	if err != nil {
		t.Fatal(err)
	}
	return h, st
}

// addAccount creates an account with testPassword.
func addAccount(t *testing.T, st *store.SQLiteStore, a store.Account) int64 {
	t.Helper()
	id, err := st.CreateAccount(context.Background(), a, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// request sends a request to h and returns the response and its body. A nil
// cookie sends none.
func request(t *testing.T, h http.Handler, req *http.Request, c *http.Cookie, htmx bool) (*http.Response, string) {
	t.Helper()
	if c != nil {
		req.AddCookie(c)
	}
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body, _ := io.ReadAll(rec.Result().Body)
	return rec.Result(), string(body)
}

func get(t *testing.T, h http.Handler, target string, c *http.Cookie, htmx bool) (*http.Response, string) {
	t.Helper()
	return request(t, h, httptest.NewRequest("GET", target, nil), c, htmx)
}

// postForm posts form values to target.
func postForm(t *testing.T, h http.Handler, target string, form url.Values, c *http.Cookie) (*http.Response, string) {
	t.Helper()
	req := httptest.NewRequest("POST", target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request(t, h, req, c, false)
}

// sessionCookieOf returns the session cookie a response sets, or nil.
func sessionCookieOf(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	return nil
}

// signIn signs username in with testPassword and returns its session cookie.
func signIn(t *testing.T, h http.Handler, username string) *http.Cookie {
	t.Helper()
	resp, _ := postForm(t, h, "/login", url.Values{"username": {username}, "password": {testPassword}}, nil)
	c := sessionCookieOf(resp)
	if resp.StatusCode != http.StatusSeeOther || c == nil {
		t.Fatalf("sign in %s: status %d, cookie %v", username, resp.StatusCode, c)
	}
	return c
}

// TestPages checks that every page template is served at its route, as a
// whole document normally and as title plus body to htmx, and that every
// link on every page leads somewhere, for an account that may see them all.
func TestPages(t *testing.T) {
	h, st := newTestServer(t)
	addAccount(t, st, store.Account{Username: "root", Administrator: true, Gamemaster: true})
	c := signIn(t, h, "root")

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

		resp, doc := get(t, h, route, c, false)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s: status %d", route, resp.StatusCode)
			continue
		}
		if !strings.HasPrefix(doc, "<!doctype html>") || !strings.Contains(doc, `<script src="/static/htmx.min.js"`) {
			t.Errorf("GET %s: not a whole document loading htmx", route)
		}
		_, part := get(t, h, route, c, true)
		if strings.Contains(part, "<html") || !strings.HasPrefix(part, "<title>") || !strings.Contains(part, "<main>") {
			t.Errorf("GET %s from htmx: want title and body only, got %.80q", route, part)
		}
		for _, m := range href.FindAllStringSubmatch(doc, -1) {
			links[m[1]] = route
		}
	}
	for link, from := range links {
		if resp, _ := get(t, h, link, c, false); resp.StatusCode != http.StatusOK {
			t.Errorf("link %s on %s: status %d", link, from, resp.StatusCode)
		}
	}
	for _, u := range []string{"/index", "/player.html", "/no-such-page"} {
		if resp, _ := get(t, h, u, c, false); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", u, resp.StatusCode)
		}
	}
}

// TestAccess checks each access rule for a visitor, an account holder, a
// gamemaster, an administrator, and an account with both server roles, and
// that the header links only to the workspaces each may open.
func TestAccess(t *testing.T) {
	h, st := newTestServer(t)
	type viewer struct {
		name       string
		admin, gm  bool
		signedIn   bool
		headerWant []string
	}
	viewers := []viewer{
		{name: "visitor", headerWant: []string{"/login"}},
		{name: "holder", signedIn: true, headerWant: []string{"/dashboard", "/player"}},
		{name: "gamemaster", gm: true, signedIn: true, headerWant: []string{"/dashboard", "/gm", "/player"}},
		{name: "admin", admin: true, signedIn: true, headerWant: []string{"/dashboard", "/admin", "/player"}},
		{name: "both", admin: true, gm: true, signedIn: true, headerWant: []string{"/dashboard", "/admin", "/gm", "/player"}},
	}
	routes := []struct{ path, need string }{
		{"/", "public"}, {"/login", "public"}, {"/accept-invite", "public"}, {"/reset", "public"},
		{"/rules", "public"}, {"/about", "public"}, {"/static/style.css", "public"},
		{"/dashboard", "account"}, {"/security", "account"}, {"/sitemap", "account"},
		{"/player", "account"}, {"/player-orders", "account"},
		{"/gm", "gamemaster"}, {"/gm-create", "gamemaster"}, {"/gm-games", "gamemaster"},
		{"/admin", "admin"}, {"/admin-accounts", "admin"}, {"/admin-settings", "admin"},
	}
	headerHref := regexp.MustCompile(`href="(/[^"]*)"`)
	for _, v := range viewers {
		var c *http.Cookie
		if v.signedIn {
			addAccount(t, st, store.Account{Username: v.name, Administrator: v.admin, Gamemaster: v.gm})
			c = signIn(t, h, v.name)
		}
		for _, rt := range routes {
			allowed := rt.need == "public" ||
				rt.need == "account" && v.signedIn ||
				rt.need == "gamemaster" && v.gm ||
				rt.need == "admin" && v.admin
			resp, _ := get(t, h, rt.path, c, false)
			switch {
			case allowed:
				if resp.StatusCode != http.StatusOK {
					t.Errorf("%s GET %s: status %d, want 200", v.name, rt.path, resp.StatusCode)
				}
			case v.signedIn:
				if resp.StatusCode != http.StatusForbidden {
					t.Errorf("%s GET %s: status %d, want 403", v.name, rt.path, resp.StatusCode)
				}
			default:
				want := "/login?next=" + url.QueryEscape(rt.path)
				if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != want {
					t.Errorf("%s GET %s: status %d to %q, want 303 to %q", v.name, rt.path, resp.StatusCode, resp.Header.Get("Location"), want)
				}
				resp, _ = get(t, h, rt.path, nil, true)
				if got := resp.Header.Get("HX-Redirect"); got != want {
					t.Errorf("%s htmx GET %s: HX-Redirect %q, want %q", v.name, rt.path, got, want)
				}
			}
		}

		_, doc := get(t, h, "/rules", c, false)
		header := doc[strings.Index(doc, "<header>"):strings.Index(doc, "</header>")]
		var got []string
		for _, m := range headerHref.FindAllStringSubmatch(header, -1) {
			if m[1] != "/" {
				got = append(got, m[1])
			}
		}
		if strings.Join(got, " ") != strings.Join(v.headerWant, " ") {
			t.Errorf("%s header links %v, want %v", v.name, got, v.headerWant)
		}
		if signOut := strings.Contains(header, `action="/logout"`); signOut != v.signedIn {
			t.Errorf("%s header has sign-out button: %v", v.name, signOut)
		}
	}

	// The page asked for, query included, is where sign-in returns to.
	resp, _ := get(t, h, "/player-orders?turn=3", nil, false)
	if loc := resp.Header.Get("Location"); loc != "/login?next="+url.QueryEscape("/player-orders?turn=3") {
		t.Errorf("redirect to %q", loc)
	}
}

// TestSignIn checks signing in and out, the session cookie, the failures that
// must look alike, throttling, and refused sessions.
func TestSignIn(t *testing.T) {
	h, st := newTestServer(t)
	ctx := context.Background()
	orion := addAccount(t, st, store.Account{Username: "Orion", DisplayName: "Orion Collective"})
	ghost := addAccount(t, st, store.Account{Username: "ghost"})
	if err := st.SetAccountDisabled(ctx, ghost, true); err != nil {
		t.Fatal(err)
	}

	// Sign in returns to the page asked for, with the username in any case.
	resp, _ := postForm(t, h, "/login", url.Values{"username": {"orion"}, "password": {testPassword}, "next": {"/security"}}, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/security" {
		t.Fatalf("sign in: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	c := sessionCookieOf(resp)
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Secure || c.MaxAge <= 0 {
		t.Fatalf("session cookie over HTTP: %+v", c)
	}
	if _, doc := get(t, h, "/security", c, false); !strings.Contains(doc, "Orion Collective") {
		t.Error("signed-in page does not name the account")
	}

	// Over HTTPS, directly or through a proxy, the cookie is Secure.
	for _, tls := range []bool{true, false} {
		req := httptest.NewRequest("POST", "https://fh.example/login", strings.NewReader("username=orion&password="+url.QueryEscape(testPassword)))
		if !tls {
			req = httptest.NewRequest("POST", "http://fh.example/login", strings.NewReader("username=orion&password="+url.QueryEscape(testPassword)))
			req.Header.Set("X-Forwarded-Proto", "https")
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, _ := request(t, h, req, nil, false)
		if c := sessionCookieOf(resp); c == nil || !c.Secure {
			t.Errorf("session cookie over HTTPS (tls %v): %+v", tls, c)
		}
	}

	// htmx gets HX-Redirect; next must be a path on this site.
	req := httptest.NewRequest("POST", "/login", strings.NewReader("username=orion&next=%2F%2Fevil.example&password="+url.QueryEscape(testPassword)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, _ = request(t, h, req, nil, true)
	if resp.Header.Get("HX-Redirect") != "/dashboard" || sessionCookieOf(resp) == nil {
		t.Errorf("htmx sign in: status %d, HX-Redirect %q", resp.StatusCode, resp.Header.Get("HX-Redirect"))
	}

	// A wrong password, an unknown username and a disabled account fail alike.
	var first string
	for _, try := range []struct{ username, password string }{
		{"orion", "wrong password"},
		{"nobody", testPassword},
		{"ghost", testPassword},
	} {
		resp, body := postForm(t, h, "/login", url.Values{"username": {try.username}, "password": {try.password}}, nil)
		if resp.StatusCode != http.StatusOK || sessionCookieOf(resp) != nil || !strings.Contains(body, "Unknown username or wrong password.") {
			t.Errorf("sign in %s: status %d, cookie %v", try.username, resp.StatusCode, sessionCookieOf(resp))
		}
		body = strings.ReplaceAll(body, try.username, "USERNAME")
		if first == "" {
			first = body
		} else if body != first {
			t.Errorf("sign in %s: page differs from a wrong password's", try.username)
		}
	}

	// Repeated failures for one username are throttled; others are not.
	addAccount(t, st, store.Account{Username: "vega"})
	for range maxFailures {
		postForm(t, h, "/login", url.Values{"username": {"vega"}, "password": {"nope"}}, nil)
	}
	resp, body := postForm(t, h, "/login", url.Values{"username": {"VEGA"}, "password": {testPassword}}, nil)
	if sessionCookieOf(resp) != nil || !strings.Contains(body, "Too many failed sign-ins") {
		t.Errorf("throttled sign in: status %d, cookie %v", resp.StatusCode, sessionCookieOf(resp))
	}
	signIn(t, h, "orion")

	// A cross-origin POST is rejected and changes nothing.
	for _, target := range []string{"/login", "/logout"} {
		req := httptest.NewRequest("POST", target, strings.NewReader("username=orion&password="+url.QueryEscape(testPassword)))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		resp, _ := request(t, h, req, c, false)
		if resp.StatusCode != http.StatusForbidden || len(resp.Cookies()) != 0 {
			t.Errorf("cross-origin POST %s: status %d, cookies %v", target, resp.StatusCode, resp.Cookies())
		}
	}
	if resp, _ := get(t, h, "/security", c, false); resp.StatusCode != http.StatusOK {
		t.Errorf("session after cross-origin sign-out: status %d", resp.StatusCode)
	}

	// Signing out revokes the session and clears the cookie.
	resp, _ = postForm(t, h, "/logout", nil, c)
	if out := sessionCookieOf(resp); resp.StatusCode != http.StatusSeeOther || out == nil || out.MaxAge >= 0 {
		t.Errorf("sign out: status %d, cookie %+v", resp.StatusCode, out)
	}
	if resp, _ := get(t, h, "/security", c, false); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("revoked session: status %d, want 303 to sign in", resp.StatusCode)
	}

	// An expired session is refused, and so is one whose account is disabled.
	token, err := st.CreateSession(ctx, orion, "test", time.Now().Add(-sessionTTL-time.Minute), sessionTTL)
	if err != nil {
		t.Fatal(err)
	}
	if resp, _ := get(t, h, "/security", &http.Cookie{Name: sessionCookie, Value: token}, false); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("expired session: status %d, want 303 to sign in", resp.StatusCode)
	}
	c = signIn(t, h, "orion")
	if err := st.SetAccountDisabled(ctx, orion, true); err != nil {
		t.Fatal(err)
	}
	if resp, _ := get(t, h, "/security", c, false); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("disabled account's session: status %d, want 303 to sign in", resp.StatusCode)
	}
}
