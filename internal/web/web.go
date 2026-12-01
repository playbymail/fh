// Package web implements the pages "fh serve" renders (#62).
//
// Every page started as a copy of a docs/mockups page: templates/pages holds
// one template per page, defining "title" and "main", and
// templates/layout.gohtml supplies the header and workspace sidebar. The
// mockups stay untouched as the design reference. Pages are served at
// /<name> (index at /) and use htmx's hx-boost, so navigation fetches only
// the page body. docs/web-data-map.md maps each page to the engine data it
// will show.
//
// Accounts sign in with a username and password and get a session cookie
// (#79). One middleware, authorize, applies the access rules to every
// request; handlers do not check access themselves.
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
	"github.com/playbymail/fh/internal/data/serverdb"
)

//go:embed templates static
var files embed.FS

// access is what a viewer needs to reach a page.
type access int

const (
	public         access = iota // anyone, signed in or not
	signedIn                     // any account holder
	gamemasterOnly               // an account with the gamemaster role
	adminOnly                    // an account with the administrator role
)

// allows reports whether the viewer a, nil for a visitor, may reach a page
// that needs need.
func allows(a *serverdb.Account, need access) bool {
	switch need {
	case public:
		return true
	case signedIn:
		return a != nil
	case gamemasterOnly:
		return a != nil && a.Gamemaster
	case adminOnly:
		return a != nil && a.Administrator
	}
	return false
}

// navLink is one entry in a workspace's sidebar or the header.
type navLink struct {
	Label string
	Page  string
}

// Href returns the URL of the linked page.
func (l navLink) Href() string {
	if l.Page == "index" {
		return "/"
	}
	return "/" + l.Page
}

// workspace is a sidebar section, the pages it lists, and what a viewer needs
// to reach them.
type workspace struct {
	Name   string
	Access access
	Nav    []navLink
}

var (
	account = &workspace{Name: "Account", Access: signedIn, Nav: []navLink{
		{"Home", "index"},
		{"My games", "dashboard"},
		{"Game invitations", "game-invitations"},
		{"Account settings", "account"},
		{"Security", "security"},
		{"Rules", "rules"},
		{"About", "about"},
	}}
	admin = &workspace{Name: "Administration", Access: adminOnly, Nav: []navLink{
		{"Overview", "admin"},
		{"Accounts", "admin-accounts"},
		{"Invite account", "admin-invite"},
		{"Account details", "admin-account"},
		{"Password recovery", "admin-reset"},
		{"Invitations", "admin-invitations"},
		{"Games", "admin-games"},
		{"Gamemasters", "admin-gms"},
		{"Jobs", "admin-jobs"},
		{"Backups", "admin-backups"},
		{"Audit log", "admin-audit"},
		{"Server settings", "admin-settings"},
	}}
	// gamemaster needs the gamemaster role until games in the store (#84)
	// give each game its own gamemasters.
	gamemaster = &workspace{Name: "Gamemaster", Access: gamemasterOnly, Nav: []navLink{
		{"Managed games", "gm-games"},
		{"Create game", "gm-create"},
		{"Game dashboard", "gm"},
		{"Configuration", "gm-config"},
		{"Generate galaxy", "gm-generate"},
		{"Galaxy", "gm-galaxy"},
		{"Star system", "gm-system"},
		{"Players", "gm-players"},
		{"Invite player", "gm-invite"},
		{"Species details", "gm-species"},
		{"Launch game", "gm-launch"},
		{"Orders", "gm-orders"},
		{"Process turn", "gm-process"},
		{"Review results", "gm-review"},
		{"Player report preview", "gm-report"},
		{"Release turn", "gm-release"},
		{"Turn history", "gm-history"},
		{"Statistics", "gm-stats"},
		{"Game data", "gm-data"},
		{"Game settings", "gm-settings"},
	}}
	// player needs only a signed-in account until players in a game (#85).
	player = &workspace{Name: "Player", Access: signedIn, Nav: []navLink{
		{"Overview", "player"},
		{"Turn report", "player-report"},
		{"Galaxy", "player-galaxy"},
		{"Star systems", "player-systems"},
		{"System details", "player-system"},
		{"Planets", "player-planets"},
		{"Planet details", "player-planet"},
		{"Colonies", "player-colonies"},
		{"Colony details", "player-colony"},
		{"Starships", "player-ships"},
		{"Starship details", "player-ship"},
		{"Technology", "player-tech"},
		{"Inventory", "player-inventory"},
		{"Intelligence", "player-intel"},
		{"Diplomacy", "player-diplomacy"},
		{"Orders", "player-orders"},
		{"Turn history", "player-history"},
		{"Species setup", "player-setup"},
	}}
	// offNav are the pages no sidebar lists, with the workspace they show.
	offNav = map[string]*workspace{
		"login":         account,
		"accept-invite": account,
		"reset":         account,
		"sitemap":       account,
	}
	// publicPages are the pages a visitor may see. There is no public
	// registration.
	publicPages = map[string]bool{
		"index": true, "login": true, "accept-invite": true, "reset": true, "rules": true, "about": true,
	}
	// headerLinks are the workspaces the header links to, each shown only to
	// accounts that may open it.
	headerLinks = []struct {
		navLink
		ws *workspace
	}{
		{navLink{"Account", "dashboard"}, account},
		{navLink{"Admin", "admin"}, admin},
		{navLink{"GM", "gm"}, gamemaster},
		{navLink{"Player", "player"}, player},
	}
)

// sessionCookie names the cookie that carries the session token.
const sessionCookie = "fh_session"

// sessionTTL is how long a session lasts after sign-in.
const sessionTTL = 30 * 24 * time.Hour

// pageData is what the layout and page templates are executed with.
type pageData struct {
	Page      string
	Workspace *workspace
	Account   *serverdb.Account // nil for a visitor
	Nav       []navLink         // the sidebar links the viewer may follow
	Header    []navLink         // the workspaces the viewer may open
	Login     loginForm         // the sign-in form, on the login page
}

// loginForm is the state of the sign-in form.
type loginForm struct {
	Next     string
	Username string
	Error    string
}

// page is a parsed page template and what a viewer needs to see it.
type page struct {
	name   string
	ws     *workspace
	access access
	tmpl   *template.Template
}

// server serves the pages for the accounts in the server database.
type server struct {
	st       *serverdb.DB
	pages    map[string]*page
	throttle *throttle
}

// viewerKey is the context key for the signed-in account.
type viewerKey struct{}

// viewer returns the account signed in for r, or nil for a visitor.
func viewer(r *http.Request) *serverdb.Account {
	a, _ := r.Context().Value(viewerKey{}).(*serverdb.Account)
	return a
}

// New parses every page template and returns the handler that serves them
// and the static assets to the accounts in st.
func New(st *serverdb.DB) (http.Handler, error) {
	s := &server{st: st, pages: map[string]*page{}, throttle: newThrottle()}
	add := func(name string, ws *workspace) error {
		t, err := template.ParseFS(files, "templates/layout.gohtml", "templates/pages/"+name+".gohtml")
		if err != nil {
			return err
		}
		need := ws.Access
		if publicPages[name] {
			need = public
		}
		s.pages[name] = &page{name: name, ws: ws, access: need, tmpl: t}
		return nil
	}
	for _, ws := range []*workspace{account, admin, gamemaster, player} {
		for _, l := range ws.Nav {
			if err := add(l.Page, ws); err != nil {
				return nil, err
			}
		}
	}
	for name, ws := range offNav {
		if err := add(name, ws); err != nil {
			return nil, err
		}
	}

	// Every page template must have a route, or it would be silently unreachable.
	tmpls, err := fs.Glob(files, "templates/pages/*.gohtml")
	if err != nil {
		return nil, err
	}
	if len(tmpls) != len(s.pages) {
		return nil, fmt.Errorf("web: %d page templates but %d routed pages", len(tmpls), len(s.pages))
	}

	static, err := fs.Sub(files, "static")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("POST /logout", s.logout)
	if st.InMemory() {
		mux.HandleFunc("GET /__dev/log-me-in/{login}", s.devLogIn)
	}
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		s.render(w, r, s.pages["login"], loginForm{Next: safeNext(r.URL.Query().Get("next"))})
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		s.render(w, r, s.pages["index"], loginForm{})
	})
	mux.HandleFunc("GET /{page}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.pages[r.PathValue("page")]
		if !ok || p.name == "index" {
			http.NotFound(w, r)
			return
		}
		s.render(w, r, p, loginForm{})
	})
	return http.NewCrossOriginProtection().Handler(s.authorize(mux)), nil
}

// required returns what a viewer needs to reach path. Paths that are not
// pages are public; the mux answers them or gives 404.
func (s *server) required(path string) access {
	if p, ok := s.pages[strings.TrimPrefix(path, "/")]; ok {
		return p.access
	}
	return public
}

// authorize finds the account signed in for the request and applies the
// access rules. A visitor asking for a protected page is sent to sign in and
// returned to the page afterwards; an account without the role gets 403.
func (s *server) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var acct *serverdb.Account
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			acct, err = s.st.SessionAccount(r.Context(), c.Value, time.Now())
			if err != nil && !errors.Is(err, cerrs.ErrNotExist) {
				http.Error(w, "session lookup failed", http.StatusInternalServerError)
				return
			}
		}
		if need := s.required(r.URL.Path); !allows(acct, need) {
			if acct != nil {
				http.Error(w, "Your account does not have access to this page.", http.StatusForbidden)
				return
			}
			target := r.URL.Path
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			loginURL := "/login?next=" + url.QueryEscape(target)
			if isHTMX(r) {
				w.Header().Set("HX-Redirect", loginURL)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, loginURL, http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), viewerKey{}, acct)))
	})
}

// login signs an account in: on success it starts a session and goes to the
// page the visitor asked for; otherwise it shows the form again with one
// message that does not say whether the username exists.
func (s *server) login(w http.ResponseWriter, r *http.Request) {
	form := loginForm{
		Next:     safeNext(r.PostFormValue("next")),
		Username: strings.TrimSpace(r.PostFormValue("username")),
	}
	now := time.Now()
	if !s.throttle.allow(form.Username, now) {
		form.Error = "Too many failed sign-ins for this username. Try again in a few minutes."
		s.render(w, r, s.pages["login"], form)
		return
	}
	acct, err := s.st.Authenticate(r.Context(), form.Username, r.PostFormValue("password"))
	if errors.Is(err, serverdb.ErrBadCredentials) {
		s.throttle.fail(form.Username, now)
		form.Error = "Unknown username or wrong password."
		s.render(w, r, s.pages["login"], form)
		return
	}
	if err != nil {
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	s.throttle.reset(form.Username)
	if err := s.startSession(w, r, acct); err != nil {
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	next := form.Next
	if next == "" {
		next = "/dashboard"
	}
	redirect(w, r, next)
}

// startSession starts a session for acct and sets its cookie on w.
func (s *server) startSession(w http.ResponseWriter, r *http.Request, acct *serverdb.Account) error {
	token, err := s.st.CreateSession(r.Context(), acct.ID, r.UserAgent(), time.Now(), sessionTTL)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// logout ends the request's session and clears its cookie.
func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if err := s.st.DeleteSession(r.Context(), c.Value); err != nil {
			http.Error(w, "sign-out failed", http.StatusInternalServerError)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	redirect(w, r, "/")
}

// redirect sends the browser to a local URL after a form post: htmx gets
// HX-Redirect so the whole page, header included, loads again.
func redirect(w http.ResponseWriter, r *http.Request, to string) {
	if isHTMX(r) {
		w.Header().Set("HX-Redirect", to)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// safeNext returns next if it is a path on this site, and "" otherwise, so
// sign-in cannot be used to send someone to another site.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n") {
		return ""
	}
	return next
}

// isHTMX reports whether r is an htmx request for part of a page.
func isHTMX(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true"
}

// isHTTPS reports whether the browser reached the server over HTTPS, directly
// or through a reverse proxy such as Caddy.
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// render renders the whole document, or only the title and body when htmx
// asks for the page.
func (s *server) render(w http.ResponseWriter, r *http.Request, p *page, form loginForm) {
	acct := viewer(r)
	data := pageData{Page: p.name, Workspace: p.ws, Account: acct, Login: form}
	for _, l := range p.ws.Nav {
		if allows(acct, s.pages[l.Page].access) {
			data.Nav = append(data.Nav, l)
		}
	}
	if acct != nil {
		for _, h := range headerLinks {
			if allows(acct, h.ws.Access) {
				data.Header = append(data.Header, h.navLink)
			}
		}
	}

	name := "document"
	if isHTMX(r) {
		name = "boosted"
	}
	var buf bytes.Buffer
	if err := p.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Vary", "HX-Request, Cookie")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = buf.WriteTo(w)
}
