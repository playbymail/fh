// Package web implements the pages "fh serve" renders (#62).
//
// Every page started as a copy of a docs/mockups page: templates/pages holds
// one template per page, defining "title" and "main", and
// templates/layout.gohtml supplies the header and workspace sidebar. The
// mockups stay untouched as the design reference. Pages are served at
// /<name> (index at /) and use htmx's hx-boost, so navigation fetches only
// the page body. docs/web-data-map.md maps each page to the engine data it
// will show.
package web

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
)

//go:embed templates static
var files embed.FS

// navLink is one entry in a workspace's sidebar.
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

// workspace is a sidebar section and the pages it lists.
type workspace struct {
	Name string
	Nav  []navLink
}

var (
	account = &workspace{Name: "Account", Nav: []navLink{
		{"Home", "index"},
		{"My games", "dashboard"},
		{"Game invitations", "game-invitations"},
		{"Account settings", "account"},
		{"Security", "security"},
		{"Rules", "rules"},
		{"About", "about"},
	}}
	admin = &workspace{Name: "Administration", Nav: []navLink{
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
	gamemaster = &workspace{Name: "Gamemaster", Nav: []navLink{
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
	player = &workspace{Name: "Player", Nav: []navLink{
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
)

// pageData is what the layout and page templates are executed with.
type pageData struct {
	Page      string
	Workspace *workspace
}

// page is a parsed page template and the data it renders with.
type page struct {
	tmpl *template.Template
	data pageData
}

// New parses every page template and returns the handler that serves them
// and the static assets.
func New() (http.Handler, error) {
	pages := map[string]*page{}
	add := func(name string, ws *workspace) error {
		t, err := template.ParseFS(files, "templates/layout.gohtml", "templates/pages/"+name+".gohtml")
		if err != nil {
			return err
		}
		pages[name] = &page{tmpl: t, data: pageData{Page: name, Workspace: ws}}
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
	if len(tmpls) != len(pages) {
		return nil, fmt.Errorf("web: %d page templates but %d routed pages", len(tmpls), len(pages))
	}

	static, err := fs.Sub(files, "static")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		pages["index"].serve(w, r)
	})
	mux.HandleFunc("GET /{page}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := pages[r.PathValue("page")]
		if !ok || p.data.Page == "index" {
			http.NotFound(w, r)
			return
		}
		p.serve(w, r)
	})
	return mux, nil
}

// serve renders the whole document, or only the title and body when htmx
// asks for the page.
func (p *page) serve(w http.ResponseWriter, r *http.Request) {
	name := "document"
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true" {
		name = "boosted"
	}
	var buf bytes.Buffer
	if err := p.tmpl.ExecuteTemplate(&buf, name, p.data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Vary", "HX-Request")
	_, _ = buf.WriteTo(w)
}
