package web

import (
	"context"
	"fmt"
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

	"github.com/playbymail/fh/internal/data/serverdb"
)

const testPassword = "correct horse battery staple"

// newTestServer returns the handler web.New makes on a new private
// in-memory database, and the database.
func newTestServer(t *testing.T) (http.Handler, *serverdb.DB) {
	t.Helper()
	st, err := serverdb.OpenMemory("")
	if err != nil {
		t.Fatal(err)
	}
	return newServerOn(t, st), st
}

// newServerOn returns the handler web.New makes on st, and closes st when
// the test ends.
func newServerOn(t *testing.T, st *serverdb.DB) http.Handler {
	t.Helper()
	t.Cleanup(func() { st.Close() })
	h, err := New(st)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// addAccount creates an account with testPassword.
func addAccount(t *testing.T, st *serverdb.DB, a serverdb.Account) int64 {
	t.Helper()
	id, err := st.CreateAccount(context.Background(), serverdb.NoAccount, a, testPassword)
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
// link on every page leads somewhere, for an account that may see them all:
// one with both server roles that manages a game.
func TestPages(t *testing.T) {
	t.Parallel()
	h, st := newTestServer(t)
	root := addAccount(t, st, serverdb.Account{Username: "root", Administrator: true, Gamemaster: true})
	player := addAccount(t, st, serverdb.Account{Username: "player"})
	c := signIn(t, h, "root")
	pc := signIn(t, h, "player")
	ctx := context.Background()
	game, err := st.CreateGame(ctx, serverdb.Game{Name: "Delta"}, root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetGameState(ctx, root, game, serverdb.GameRecruiting); err != nil {
		t.Fatal(err)
	}
	spID, err := st.InvitePlayer(ctx, root, game, player, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AcceptInvitation(ctx, player, game, spID); err != nil {
		t.Fatal(err)
	}

	tmpls, err := fs.Glob(files, "templates/pages/*.gohtml")
	if err != nil {
		t.Fatal(err)
	}
	// route returns where a page template is served: a game's pages below
	// the game, the others at their name.
	route := func(name string) string {
		for prefix, base := range map[string]string{"gm": gmPath(game), "player": playerPath(game)} {
			if name == prefix {
				return base
			}
			if sub, ok := strings.CutPrefix(name, prefix+"-"); ok && name != "gm-games" && name != "gm-create" {
				return base + "/" + sub
			}
		}
		if name == "index" {
			return "/"
		}
		return "/" + name
	}
	links := map[string]string{}
	href := regexp.MustCompile(`href="(/[^"]*)"`)
	for _, f := range tmpls {
		name := strings.TrimSuffix(path.Base(f), ".gohtml")
		route := route(name)
		cookie := c
		if strings.HasPrefix(route, playerPath(game)) {
			cookie = pc
		}

		resp, doc := get(t, h, route, cookie, false)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s: status %d", route, resp.StatusCode)
			continue
		}
		if !strings.HasPrefix(doc, "<!doctype html>") || !strings.Contains(doc, `<script src="/static/htmx.min.js"`) {
			t.Errorf("GET %s: not a whole document loading htmx", route)
		}
		if strings.Contains(doc, "{{") {
			t.Errorf("GET %s: the page shows template code", route)
		}
		_, part := get(t, h, route, cookie, true)
		if strings.Contains(part, "<html") || !strings.HasPrefix(part, "<title>") || !strings.Contains(part, "<main>") {
			t.Errorf("GET %s from htmx: want title and body only, got %.80q", route, part)
		}
		// On a game's page the sidebar marks the page, or none for a page
		// about one thing.
		if strings.HasPrefix(route, "/games/") {
			active := regexp.MustCompile(`<a class="active" href="([^"]*)"`).FindAllStringSubmatch(doc, -1)
			if len(active) > 1 || len(active) == 1 && active[0][1] != route {
				t.Errorf("GET %s: sidebar marks %v", route, active)
			}
		}
		for _, m := range href.FindAllStringSubmatch(doc, -1) {
			links[m[1]] = route
		}
	}
	for link, from := range links {
		cookie := c
		if strings.HasPrefix(link, playerPath(game)) {
			cookie = pc
		}
		if resp, _ := get(t, h, link, cookie, false); resp.StatusCode != http.StatusOK {
			t.Errorf("link %s on %s: status %d", link, from, resp.StatusCode)
		}
	}
	// A game's pages are served below their game and nowhere else, and the
	// pages of the server are not below a game.
	for _, u := range []string{"/index", "/player.html", "/no-such-page", "/gm", "/gm-settings", "/player", "/player-orders",
		gmPath(game) + "/games", gmPath(game) + "/create", gmPath(game) + "/no-such-page", playerPath(game) + "/no-such-page",
		"/games", fmt.Sprintf("/games/%d", game), fmt.Sprintf("/games/%d/admin", game)} {
		cookie := c
		if strings.HasPrefix(u, playerPath(game)) {
			cookie = pc
		}
		if resp, _ := get(t, h, u, cookie, false); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", u, resp.StatusCode)
		}
	}
}

// TestAccess checks each access rule of the server's pages for a visitor, an
// account holder, a gamemaster, an administrator, and an account with both
// server roles, and that the header links only to the workspaces each may
// open. TestGameAccess has the rules of a game's pages.
func TestAccess(t *testing.T) {
	t.Parallel()
	h, st := newTestServer(t)
	type viewer struct {
		name       string
		admin, gm  bool
		signedIn   bool
		headerWant []string
	}
	viewers := []viewer{
		{name: "visitor", headerWant: []string{"/login"}},
		{name: "holder", signedIn: true, headerWant: []string{"/dashboard"}},
		{name: "gamemaster", gm: true, signedIn: true, headerWant: []string{"/dashboard", "/gm-games"}},
		{name: "admin", admin: true, signedIn: true, headerWant: []string{"/dashboard", "/admin", "/gm-games"}},
		{name: "both", admin: true, gm: true, signedIn: true, headerWant: []string{"/dashboard", "/admin", "/gm-games"}},
	}
	// An administrator may create a game, so "creator" pages are open to
	// either server role.
	routes := []struct{ path, need string }{
		{"/", "public"}, {"/login", "public"}, {"/accept-invite", "public"}, {"/reset", "public"},
		{"/rules", "public"}, {"/about", "public"}, {"/static/style.css", "public"},
		{"/dashboard", "account"}, {"/security", "account"}, {"/sitemap", "account"},
		{"/gm-create", "creator"}, {"/gm-games", "creator"},
		{"/admin", "admin"}, {"/admin-accounts", "admin"}, {"/admin-games", "admin"}, {"/admin-settings", "admin"},
	}
	headerHref := regexp.MustCompile(`href="(/[^"]*)"`)
	for _, v := range viewers {
		var c *http.Cookie
		if v.signedIn {
			addAccount(t, st, serverdb.Account{Username: v.name, Administrator: v.admin, Gamemaster: v.gm})
			c = signIn(t, h, v.name)
		}
		for _, rt := range routes {
			allowed := rt.need == "public" ||
				rt.need == "account" && v.signedIn ||
				rt.need == "creator" && (v.gm || v.admin) ||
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
	resp, _ := get(t, h, "/gm-games?remove=3", nil, false)
	if loc := resp.Header.Get("Location"); loc != "/login?next="+url.QueryEscape("/gm-games?remove=3") {
		t.Errorf("redirect to %q", loc)
	}
}

// TestSignIn checks signing in and out, the session cookie, the failures that
// must look alike, throttling, and refused sessions.
func TestSignIn(t *testing.T) {
	t.Parallel()
	h, st := newTestServer(t)
	ctx := context.Background()
	orion := addAccount(t, st, serverdb.Account{Username: "Orion", DisplayName: "Orion Collective"})
	ghost := addAccount(t, st, serverdb.Account{Username: "ghost"})
	if err := st.SetAccountDisabled(ctx, serverdb.NoAccount, ghost, true); err != nil {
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
	addAccount(t, st, serverdb.Account{Username: "vega"})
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
	if err := st.SetAccountDisabled(ctx, serverdb.NoAccount, orion, true); err != nil {
		t.Fatal(err)
	}
	if resp, _ := get(t, h, "/security", c, false); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("disabled account's session: status %d, want 303 to sign in", resp.StatusCode)
	}
}

// TestDevLogIn checks the development sign-in route: absent unless the
// database is in memory, and otherwise signing in by username or email,
// creating the account with the roles asked for.
func TestDevLogIn(t *testing.T) {
	t.Parallel()
	file, err := serverdb.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := newServerOn(t, file)
	if resp, _ := get(t, h, "/__dev/log-me-in/ada?returnTo=/admin", nil, false); resp.StatusCode != http.StatusNotFound || sessionCookieOf(resp) != nil {
		t.Fatalf("file database: status %d, want 404 and no session", resp.StatusCode)
	}

	h, st := newTestServer(t)
	ctx := context.Background()
	addAccount(t, st, serverdb.Account{Username: "plain"})

	// logIn signs in through target; status is the status of GET path.
	logIn := func(target string) *http.Cookie {
		t.Helper()
		resp, _ := get(t, h, target, nil, false)
		c := sessionCookieOf(resp)
		if resp.StatusCode != http.StatusSeeOther || c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
			t.Fatalf("GET %s: status %d, cookie %+v", target, resp.StatusCode, c)
		}
		return c
	}
	status := func(c *http.Cookie, path string) int {
		resp, _ := get(t, h, path, c, false)
		return resp.StatusCode
	}

	// A new account by email: both roles, username from the email, and the
	// redirect goes to returnTo.
	resp, _ := get(t, h, "/__dev/log-me-in/ada%40example.com?returnTo=/gm-games", nil, false)
	if resp.Header.Get("Location") != "/gm-games" {
		t.Errorf("returnTo: redirect to %q", resp.Header.Get("Location"))
	}
	c := sessionCookieOf(resp)
	if status(c, "/admin") != http.StatusOK || status(c, "/gm-create") != http.StatusOK {
		t.Error("new account without role parameters lacks a server role")
	}
	ada, err := st.FindAccount(ctx, "ADA")
	if err != nil || ada.Email != "ada@example.com" {
		t.Fatalf("account for ada@example.com: %+v, %v", ada, err)
	}
	// The same email, and its username, find that account again.
	for _, login := range []string{"Ada%40Example.com", "ada"} {
		logIn("/__dev/log-me-in/" + login)
		if again, _ := st.FindAccount(ctx, "ada"); again.ID != ada.ID {
			t.Errorf("%s: signed in as a new account", login)
		}
	}

	// Role parameters choose a new account's roles.
	c = logIn("/__dev/log-me-in/root?admin=1")
	if status(c, "/admin") != http.StatusOK {
		t.Error("?admin=1: want an administrator")
	}
	if root, err := st.FindAccount(ctx, "root"); err != nil || !root.Administrator || root.Gamemaster {
		t.Errorf("?admin=1: want administrator only, got %+v, %v", root, err)
	}
	c = logIn("/__dev/log-me-in/runner?gm=1")
	if status(c, "/admin") != http.StatusForbidden || status(c, "/gm-create") != http.StatusOK {
		t.Error("?gm=1: want gamemaster only")
	}
	// An existing account keeps its roles.
	c = logIn("/__dev/log-me-in/plain?admin=1&gm=1")
	if status(c, "/admin") != http.StatusForbidden || status(c, "/dashboard") != http.StatusOK {
		t.Error("existing account's roles changed")
	}

	// returnTo off this site goes to / instead.
	for _, to := range []string{"//evil.example", "https://evil.example/", "admin"} {
		resp, _ := get(t, h, "/__dev/log-me-in/ada?returnTo="+url.QueryEscape(to), nil, false)
		if resp.Header.Get("Location") != "/" {
			t.Errorf("returnTo %q: redirect to %q, want /", to, resp.Header.Get("Location"))
		}
	}
}
