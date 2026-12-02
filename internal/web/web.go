// Package web implements the pages "fh serve" renders (#62).
//
// Every page started as a copy of a docs/mockups page: templates/pages holds
// one template per page, defining "title" and "main", and
// templates/layout.gohtml supplies the header and workspace sidebar. The
// mockups stay untouched as the design reference. Pages use htmx's hx-boost,
// so navigation fetches only the page body. docs/web-data-map.md maps each
// page to the engine data it will show.
//
// A page of the server is served at /<name> (index at /). A page of a game
// is served below the game (#84): the template gm-config at
// /games/<id>/gm/config, player-orders at /games/<id>/player/orders, and the
// game's two dashboards at /games/<id>/gm and /games/<id>/player.
//
// Accounts sign in with a username and password and get a session cookie
// (#79). One middleware, authorize, applies the access rules to every
// request, a game's included; handlers do not check access themselves.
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
	"strconv"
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
	public      access = iota // anyone, signed in or not
	signedIn                  // any account holder
	gameCreator               // an account that may create a game: a gamemaster or an administrator
	adminOnly                 // an account with the administrator role
)

// allows reports whether the viewer a, nil for a visitor, may reach a page
// that needs need.
func allows(a *serverdb.Account, need access) bool {
	switch need {
	case public:
		return true
	case signedIn:
		return a != nil
	case gameCreator:
		return a != nil && (a.Gamemaster || a.Administrator)
	case adminOnly:
		return a != nil && a.Administrator
	}
	return false
}

// navLink names a page in a workspace's sidebar or the header.
type navLink struct {
	Label string
	Page  string
}

// navItem is a link as a page shows it.
type navItem struct {
	Label  string
	Href   string
	Active bool // the link is to the page being shown
}

// scope says what a workspace's pages belong to.
type scope int

const (
	serverScope scope = iota // the server: pages at /<name>
	gmScope                  // a game, for its gamemasters: pages at /games/<id>/gm/...
	playerScope              // a game, for its players: pages at /games/<id>/player/...
)

// workspace is a sidebar section, its pages, and what a viewer needs to
// reach them. The pages of a game's workspace also need the game: authorize
// applies that rule (see gameFor).
type workspace struct {
	Name    string
	Access  access
	Scope   scope
	Nav     []navLink // the pages the sidebar lists
	Details []navLink // pages about one thing, which other pages link to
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
	// gamemaster is where an account creates a game or picks one it manages.
	gamemaster = &workspace{Name: "Gamemaster", Access: gameCreator, Nav: []navLink{
		{"Managed games", "gm-games"},
		{"Create game", "gm-create"},
	}}
	// gameGM is the Gamemaster pages of one game (#84). Only the game's
	// managers reach them, whatever their server roles.
	gameGM = &workspace{Name: "Gamemaster", Access: signedIn, Scope: gmScope, Nav: []navLink{
		{"Game dashboard", "gm"},
		{"Configuration", "gm-config"},
		{"Generate galaxy", "gm-generate"},
		{"Galaxy", "gm-galaxy"},
		{"Players", "gm-players"},
		{"Invite player", "gm-invite"},
		{"Launch game", "gm-launch"},
		{"Orders", "gm-orders"},
		{"Process turn", "gm-process"},
		{"Review results", "gm-review"},
		{"Release turn", "gm-release"},
		{"Turn history", "gm-history"},
		{"Statistics", "gm-stats"},
		{"Game data", "gm-data"},
		{"Game settings", "gm-settings"},
	}, Details: []navLink{
		{"Star system", "gm-system"},
		{"Species details", "gm-species"},
		{"Player report preview", "gm-report"},
	}}
	// gamePlayer is the Player pages of one game. They need only a signed-in
	// account until players in a game (#85) says who plays in it.
	gamePlayer = &workspace{Name: "Player", Access: signedIn, Scope: playerScope, Nav: []navLink{
		{"Overview", "player"},
		{"Turn report", "player-report"},
		{"Galaxy", "player-galaxy"},
		{"Star systems", "player-systems"},
		{"Planets", "player-planets"},
		{"Colonies", "player-colonies"},
		{"Starships", "player-ships"},
		{"Technology", "player-tech"},
		{"Inventory", "player-inventory"},
		{"Intelligence", "player-intel"},
		{"Diplomacy", "player-diplomacy"},
		{"Orders", "player-orders"},
		{"Turn history", "player-history"},
		{"Species setup", "player-setup"},
	}, Details: []navLink{
		{"System details", "player-system"},
		{"Planet details", "player-planet"},
		{"Colony details", "player-colony"},
		{"Starship details", "player-ship"},
	}}
	workspaces = []*workspace{account, admin, gamemaster, gameGM, gamePlayer}
	// offNav are the pages no workspace lists, with the workspace they show.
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
	// accounts that may open it. A game's workspaces are reached from its
	// game: there is no Player link, since no page lists the games an account
	// plays in until #85.
	headerLinks = []struct {
		navLink
		ws *workspace
	}{
		{navLink{"Account", "dashboard"}, account},
		{navLink{"Admin", "admin"}, admin},
		{navLink{"GM", "gm-games"}, gamemaster},
	}
)

// sessionCookie names the cookie that carries the session token.
const sessionCookie = "fh_session"

// sessionTTL is how long a session lasts after sign-in.
const sessionTTL = 30 * 24 * time.Hour

// pageData is what the layout and page templates are executed with.
type pageData struct {
	Page       string
	Workspace  *workspace
	Account    *serverdb.Account    // nil for a visitor
	Nav        []navItem            // the sidebar links the viewer may follow
	Header     []navItem            // the workspaces the viewer may open
	Back       *navItem             // on a game's page, the list of games it was picked from
	Game       *serverdb.Game       // the game the page belongs to, or nil
	Membership *serverdb.GamePlayer // on a Player page, the viewer's species record
	GM         string               // where the game's Gamemaster pages start
	Player     string               // where the game's Player pages start
	View       any                  // what the page itself shows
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
	view   func(*server, *http.Request) (any, error) // loads the page's View; nil for a page with none
}

// gmPath returns where the Gamemaster pages of the game with the ID start.
func gmPath(gameID int64) string {
	return fmt.Sprintf("/games/%d/gm", gameID)
}

// playerPath returns where the Player pages of the game with the ID start.
func playerPath(gameID int64) string {
	return fmt.Sprintf("/games/%d/player", gameID)
}

// path returns the URL of the page, in the game with the ID when the page
// belongs to a game.
func (p *page) path(gameID int64) string {
	switch p.ws.Scope {
	case gmScope:
		return gmPath(gameID) + strings.Replace(strings.TrimPrefix(p.name, "gm"), "-", "/", 1)
	case playerScope:
		return playerPath(gameID) + strings.Replace(strings.TrimPrefix(p.name, "player"), "-", "/", 1)
	}
	if p.name == "index" {
		return "/"
	}
	return "/" + p.name
}

// server serves the pages for the accounts in the server database.
type server struct {
	st       *serverdb.DB
	jobs     *jobRunner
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

// gameKey is the context key for the game a request is for.
type gameKey struct{}

// gameOf returns the game r is for, which authorize has checked the viewer
// may reach, or nil for a request that is not below /games/.
func gameOf(r *http.Request) *serverdb.Game {
	g, _ := r.Context().Value(gameKey{}).(*serverdb.Game)
	return g
}

// playerKey is the context key for the viewer's player record in a game.
type playerKey struct{}

// playerOf returns the viewer's player record for a Player page request,
// resolved by authorize from the signed-in account (never from a request
// parameter) (#85).
func playerOf(r *http.Request) *serverdb.GamePlayer {
	p, _ := r.Context().Value(playerKey{}).(*serverdb.GamePlayer)
	return p
}

// New parses every page template and returns the handler that serves them
// and the static assets to the accounts in st.
func New(st *serverdb.DB) (http.Handler, error) {
	jobs, err := newJobRunner(st)
	if err != nil {
		return nil, err
	}
	s := &server{st: st, jobs: jobs, pages: map[string]*page{}, throttle: newThrottle()}
	add := func(name string, ws *workspace) error {
		t, err := template.New("layout.gohtml").Funcs(funcs).ParseFS(files, "templates/layout.gohtml", "templates/partials/*.gohtml", "templates/pages/"+name+".gohtml")
		if err != nil {
			return err
		}
		need := ws.Access
		if publicPages[name] {
			need = public
		}
		s.pages[name] = &page{name: name, ws: ws, access: need, tmpl: t, view: views[name]}
		return nil
	}
	for _, ws := range workspaces {
		for _, l := range append(append([]navLink{}, ws.Nav...), ws.Details...) {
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
		s.show(w, r, s.pages["index"])
	})
	mux.HandleFunc("GET /{page}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.pages[r.PathValue("page")]
		if !ok || p.name == "index" || p.ws.Scope != serverScope {
			http.NotFound(w, r)
			return
		}
		s.show(w, r, p)
	})
	mux.HandleFunc("POST /gm-create", s.createGame)
	mux.HandleFunc("POST /admin-games/{game}/manage", s.joinGame)
	mux.HandleFunc("POST /admin-gms/transfer", s.transferGame)
	mux.HandleFunc("POST /game-invitations/{game}/{species}/accept", s.acceptInvitation)
	mux.HandleFunc("POST /game-invitations/{game}/{species}/decline", s.declineInvitation)

	// A game's pages (#84, #85, #86).
	mux.HandleFunc("GET /games/{game}/gm", s.gamePage("gm"))
	mux.HandleFunc("GET /games/{game}/gm/{page}", s.gamePage("gm"))
	mux.HandleFunc("GET /games/{game}/player", s.gamePage("player"))
	mux.HandleFunc("GET /games/{game}/player/{page}", s.gamePage("player"))
	mux.HandleFunc("POST /games/{game}/gm/config", s.saveConfig)
	mux.HandleFunc("POST /games/{game}/gm/generate", s.previewGalaxy)
	mux.HandleFunc("POST /games/{game}/gm/generate/commit", s.commitGalaxy)
	mux.HandleFunc("POST /games/{game}/gm/invite", s.invitePlayer)
	mux.HandleFunc("POST /games/{game}/gm/players/state", s.changePlayerState)
	mux.HandleFunc("POST /games/{game}/gm/players/revoke", s.revokeInvitation)
	mux.HandleFunc("POST /games/{game}/gm/players/transfer", s.transferSpecies)
	mux.HandleFunc("POST /games/{game}/gm/settings", s.saveSettings)
	mux.HandleFunc("POST /games/{game}/gm/settings/state", s.changeState)
	mux.HandleFunc("POST /games/{game}/gm/settings/gamemasters", s.addGamemaster)
	mux.HandleFunc("POST /games/{game}/gm/settings/gamemasters/remove", s.removeGamemaster)
	mux.HandleFunc("POST /games/{game}/gm/remove", s.removeGame)
	return http.NewCrossOriginProtection().Handler(s.authorize(mux)), nil
}

// gamePage returns the handler for a game's pages whose templates are named
// prefix and prefix-<page>.
func (s *server) gamePage(prefix string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := prefix
		if sub := r.PathValue("page"); sub != "" {
			name += "-" + sub
		}
		p, ok := s.pages[name]
		if !ok || p.ws.Scope == serverScope {
			http.NotFound(w, r)
			return
		}
		s.show(w, r, p)
	}
}

// required returns what a viewer needs to reach path. Every path of a game
// needs an account; gameFor then applies the game's own rule. A path below a
// page of the server, such as an action of the page, needs what the page
// does. Other paths are public; the mux answers them or gives 404.
func (s *server) required(path string) access {
	if strings.HasPrefix(path, "/games/") {
		return signedIn
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if p, ok := s.pages[name]; ok {
		return p.access
	}
	return public
}

// gameFor returns the game a request below /games/ is for, or the status
// that refuses the request:
//
//   - a game that does not exist, or a deleted one, is 404 for everyone. The
//     one request a deleted game answers is its manager removing its rows;
//   - the Gamemaster pages and actions are for the game's managers alone. The
//     administrator role gives no access to a game: an administrator first
//     makes themselves its gamemaster (joinGame), which is recorded;
//   - the Player pages need the account to be a player of the game (#85).
//     The server maps the account to its species; no request parameter chooses
//     the species.
func (s *server) gameFor(r *http.Request, acct *serverdb.Account) (*serverdb.Game, *serverdb.GamePlayer, int) {
	id, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/games/"), "/")
	gameID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return nil, nil, http.StatusNotFound
	}
	g, err := s.st.Game(r.Context(), gameID)
	if errors.Is(err, cerrs.ErrNotExist) {
		return nil, nil, http.StatusNotFound
	}
	if err != nil {
		return nil, nil, http.StatusInternalServerError
	}
	role, _, _ := strings.Cut(rest, "/")
	manages := g.ManagedBy(acct.ID)
	removing := r.Method == http.MethodPost && rest == "gm/remove" && manages
	switch {
	case g.State == serverdb.GameDeleted && !removing:
		return nil, nil, http.StatusNotFound
	case role == "gm" && !manages:
		return nil, nil, http.StatusForbidden
	case role == "player":
		player, err := s.st.PlayerInGame(r.Context(), g.ID, acct.ID)
		if errors.Is(err, cerrs.ErrNotExist) {
			return nil, nil, http.StatusForbidden
		}
		if err != nil {
			return nil, nil, http.StatusInternalServerError
		}
		return g, player, 0
	case role != "gm":
		return nil, nil, http.StatusNotFound
	}
	return g, nil, 0
}

// authorize finds the account signed in for the request and applies the
// access rules. A visitor asking for a protected page is sent to sign in and
// returned to the page afterwards; an account without the role, or one that
// does not manage the game, gets 403.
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
		ctx := context.WithValue(r.Context(), viewerKey{}, acct)
		if strings.HasPrefix(r.URL.Path, "/games/") {
			g, player, status := s.gameFor(r, acct)
			switch status {
			case 0:
				ctx = context.WithValue(ctx, gameKey{}, g)
				if player != nil {
					ctx = context.WithValue(ctx, playerKey{}, player)
				}
			case http.StatusForbidden:
				http.Error(w, "Your account does not have access to this page.", status)
				return
			case http.StatusNotFound:
				http.NotFound(w, r)
				return
			default:
				http.Error(w, "game lookup failed", status)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(ctx))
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

// show renders a page with the view it loads, if it has one.
func (s *server) show(w http.ResponseWriter, r *http.Request, p *page) {
	var view any
	if p.view != nil {
		v, err := p.view(s, r)
		if err != nil {
			http.Error(w, "the page could not be loaded", http.StatusInternalServerError)
			return
		}
		view = v
	}
	s.render(w, r, p, view)
}

// render renders the whole document, or only the title and body when htmx
// asks for the page.
func (s *server) render(w http.ResponseWriter, r *http.Request, p *page, view any) {
	acct := viewer(r)
	data := pageData{Page: p.name, Workspace: p.ws, Account: acct, Game: gameOf(r), Membership: playerOf(r), View: view}
	var gameID int64
	if g := data.Game; g != nil {
		gameID = g.ID
		data.GM, data.Player = gmPath(g.ID), playerPath(g.ID)
		data.Back = &navItem{Label: "My games", Href: "/dashboard"}
		if p.ws.Scope == gmScope && allows(acct, gamemaster.Access) {
			data.Back = &navItem{Label: "Managed games", Href: "/gm-games"}
		}
	}
	for _, l := range p.ws.Nav {
		if to := s.pages[l.Page]; allows(acct, to.access) {
			data.Nav = append(data.Nav, navItem{Label: l.Label, Href: to.path(gameID), Active: to == p})
		}
	}
	if acct != nil {
		for _, h := range headerLinks {
			if allows(acct, h.ws.Access) {
				data.Header = append(data.Header, navItem{Label: h.Label, Href: s.pages[h.Page].path(0)})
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
