package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
	"github.com/playbymail/fh/internal/data/serverdb"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// newFileServer returns the handler web.New makes on a new database file,
// the database, and the directory the file is in.
func newFileServer(t *testing.T) (http.Handler, *serverdb.DB, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := serverdb.Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	return newServerOn(t, st), st, dir
}

// execSQL runs one statement on the database file in dir, through a
// connection of its own. Tests use it for what no page can do yet: launching
// a game is #87 and releasing a turn is #96.
func execSQL(t *testing.T, dir, query string, args ...any) {
	t.Helper()
	conn, err := sqlite.OpenConn(filepath.Join(dir, serverdb.DatabaseName), sqlite.OpenReadWrite|sqlite.OpenWAL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := sqlitex.Execute(conn, query, &sqlitex.ExecOptions{Args: args}); err != nil {
		t.Fatalf("%s %v: %v", query, args, err)
	}
}

// createGame creates a game through the Create game page and returns its ID.
func createGame(t *testing.T, h http.Handler, c *http.Cookie, name string) int64 {
	t.Helper()
	resp, body := postForm(t, h, "/gm-create", url.Values{"name": {name}}, c)
	id, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(resp.Header.Get("Location"), "/games/"), "/gm"), 10, 64)
	if resp.StatusCode != http.StatusSeeOther || err != nil {
		t.Fatalf("create game %s: status %d to %q: %.200s", name, resp.StatusCode, resp.Header.Get("Location"), body)
	}
	return id
}

// gameOfStore returns a game from the database.
func gameOfStore(t *testing.T, st *serverdb.DB, id int64) *serverdb.Game {
	t.Helper()
	g, err := st.Game(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// setState takes a game through the changes of state in order.
func setState(t *testing.T, st *serverdb.DB, id int64, states ...serverdb.GameState) {
	t.Helper()
	for _, to := range states {
		if err := st.SetGameState(context.Background(), serverdb.NoAccount, id, to); err != nil {
			t.Fatal(err)
		}
	}
}

// contains reports each of want that doc lacks.
func contains(t *testing.T, what, doc string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(doc, w) {
			t.Errorf("%s: no %q", what, w)
		}
	}
}

// lacks reports each of unwanted that doc has.
func lacks(t *testing.T, what, doc string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(doc, u) {
			t.Errorf("%s: has %q", what, u)
		}
	}
}

// TestCreateGame checks who may create a game, what creating one makes, that
// it writes nothing outside the database, and the pages that then show the
// game from the registry.
func TestCreateGame(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work) // a file a handler wrote by a relative path would land here
	h, st, dir := newFileServer(t)
	ctx := context.Background()
	morgan := addAccount(t, st, serverdb.Account{Username: "morgan", DisplayName: "Morgan", Gamemaster: true})
	root := addAccount(t, st, serverdb.Account{Username: "root", Administrator: true})
	addAccount(t, st, serverdb.Account{Username: "holder"})
	gm, admin, holder := signIn(t, h, "morgan"), signIn(t, h, "root"), signIn(t, h, "holder")
	games := func() int {
		t.Helper()
		all, err := st.Games(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}
	form := url.Values{"name": {" Delta "}, "description": {"A new frontier"}, "turn_frequency": {"Weekly"}, "house_rules": {"No alliances\nbefore turn 5"}}

	// Only an account that may create games creates one.
	if resp, _ := postForm(t, h, "/gm-create", form, holder); resp.StatusCode != http.StatusForbidden {
		t.Errorf("an account holder creating a game: status %d, want 403", resp.StatusCode)
	}
	if resp, _ := postForm(t, h, "/gm-create", form, nil); resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
		t.Errorf("a visitor creating a game: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	req := httptest.NewRequest("POST", "/gm-create", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if resp, _ := request(t, h, req, gm, false); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a cross-origin POST: status %d, want 403", resp.StatusCode)
	}
	// A game needs a name; the form comes back with what was typed.
	resp, body := postForm(t, h, "/gm-create", url.Values{"name": {"  "}, "description": {"A new frontier"}}, gm)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a game with no name: status %d", resp.StatusCode)
	}
	contains(t, "a game with no name", body, "A game needs a name of at most 80 characters.", `value="A new frontier"`)
	if n := games(); n != 0 {
		t.Fatalf("%d games after the refused requests", n)
	}

	// The game exists as soon as the form is saved: in setup, turn 0 open,
	// and the account that made it is its gamemaster.
	resp, _ = postForm(t, h, "/gm-create", form, gm)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/games/1/gm" {
		t.Fatalf("create game: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	g := gameOfStore(t, st, 1)
	if g.Name != "Delta" || g.Description != "A new frontier" || g.TurnFrequency != "Weekly" || g.HouseRules != "No alliances\nbefore turn 5" ||
		g.State != serverdb.GameSetup || !g.HasOpenTurn || g.OpenTurn != 0 || g.HasReleasedTurn ||
		len(g.Managers) != 1 || g.Managers[0].ID != morgan {
		t.Errorf("the game created: %+v", g)
	}
	// htmx is sent to the game with HX-Redirect, and an administrator may
	// create a game too.
	req = httptest.NewRequest("POST", "/gm-create", strings.NewReader("name=Epsilon"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if resp, _ := request(t, h, req, admin, true); resp.Header.Get("HX-Redirect") != "/games/2/gm" {
		t.Errorf("htmx create game: status %d, HX-Redirect %q", resp.StatusCode, resp.Header.Get("HX-Redirect"))
	}
	if g := gameOfStore(t, st, 2); !g.ManagedBy(root) || g.ManagedBy(morgan) {
		t.Errorf("the administrator's game is managed by %+v", g.Managers)
	}

	// Nothing was written outside the database.
	if left, err := os.ReadDir(work); err != nil || len(left) != 0 {
		t.Errorf("the working directory after creating games: %v, %v", left, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !strings.HasPrefix(f.Name(), serverdb.DatabaseName) {
			t.Errorf("the database directory has %s", f.Name())
		}
	}

	// The game's dashboard: its state, turn and deadline, and as the next
	// action the next unfinished step of setup. Nothing of the mockup.
	_, doc := get(t, h, "/games/1/gm", gm, false)
	contains(t, "dashboard", doc, "<title>Delta · Game dashboard", "Setup · Turn 0 · A new frontier", "Turns: Weekly", "Set when the game launches",
		`<p>Configure and generate the galaxy.</p><a class="button " href="/games/1/gm/config">Continue setup</a>`,
		`<a href="/games/1/gm/settings">Game identity</a></td><td><span class="pill ">Done</span>`,
		`<a class="active" href="/games/1/gm">Game dashboard</a>`, `<a href="/gm-games">‹ Managed games</a>`, "Gamemaster · Delta</h4>")
	lacks(t, "dashboard", doc, "/ prototype", "data-demo", "Gamma", "Orion", "15/18", `href="/gm"`)

	// The lists of games: an account's own, and every game for the
	// administrator, who gets metadata and no way into a game.
	_, doc = get(t, h, "/gm-games", gm, false)
	contains(t, "morgan's managed games", doc, "<h2>Delta</h2>", "Setup · Turn 0 · 0 species", `href="/games/1/gm"`)
	lacks(t, "morgan's managed games", doc, "Epsilon", "/ prototype", "Gamma", "Deleted games")
	_, doc = get(t, h, "/gm-games", admin, false)
	contains(t, "root's managed games", doc, "<h2>Epsilon</h2>", `href="/games/2/gm"`)
	lacks(t, "root's managed games", doc, "Delta")
	_, doc = get(t, h, "/dashboard", gm, false)
	contains(t, "morgan's dashboard", doc, "<h2>Delta · Gamemaster</h2>", "Setup · Turn 0", `href="/games/1/gm"`)
	lacks(t, "morgan's dashboard", doc, "Epsilon", "Gamma")
	_, doc = get(t, h, "/dashboard", holder, false)
	lacks(t, "an account holder's dashboard", doc, "Delta", "Epsilon", "/games/")

	_, doc = get(t, h, "/admin-games", admin, false)
	contains(t, "hosted games", doc,
		`<tr><td>Delta</td><td>Morgan</td><td><span class="pill warn">Setup</span></td><td>Turn 0</td><td><a class="button secondary" href="/admin-games?manage=1">Become gamemaster</a></td></tr>`,
		`<tr><td>Epsilon</td><td>root</td><td><span class="pill warn">Setup</span></td><td>Turn 0</td><td><span class="muted">You are a gamemaster</span></td></tr>`)
	lacks(t, "hosted games", doc, "/games/", "/ prototype", "Gamma", "No games are hosted yet")
	_, doc = get(t, h, "/admin", admin, false)
	contains(t, "admin overview", doc, `<h2>Games</h2><span class="metric">2</span><small>0 active</small>`)
}

// TestGameAccess checks who reaches a game's pages and actions: its
// gamemasters and no one else, an administrator and the gamemaster of
// another game included.
func TestGameAccess(t *testing.T) {
	t.Parallel()
	h, st := newTestServer(t)
	ctx := context.Background()
	addAccount(t, st, serverdb.Account{Username: "morgan", Gamemaster: true})
	addAccount(t, st, serverdb.Account{Username: "alex", Gamemaster: true})
	addAccount(t, st, serverdb.Account{Username: "root", Administrator: true})
	helper := addAccount(t, st, serverdb.Account{Username: "helper"})
	addAccount(t, st, serverdb.Account{Username: "holder"})
	morgan, alex, root, helperC, holder := signIn(t, h, "morgan"), signIn(t, h, "alex"), signIn(t, h, "root"), signIn(t, h, "helper"), signIn(t, h, "holder")
	gamma, delta := createGame(t, h, morgan, "Gamma"), createGame(t, h, alex, "Delta")
	// The right to run a game is the game's: an account given it needs no
	// server role.
	if err := st.AddGameManager(ctx, serverdb.NoAccount, gamma, helper, time.Now()); err != nil {
		t.Fatal(err)
	}

	var gmPages []string
	for _, l := range append(append([]navLink{}, gameGM.Nav...), gameGM.Details...) {
		gmPages = append(gmPages, strings.Replace(strings.TrimPrefix(l.Page, "gm"), "-", "/", 1))
	}
	if len(gmPages) != 18 {
		t.Fatalf("%d Gamemaster pages of a game, want 18", len(gmPages))
	}
	viewers := []struct {
		name   string
		c      *http.Cookie
		status int // of every Gamemaster page of Gamma
	}{
		{"its gamemaster", morgan, http.StatusOK},
		{"its gamemaster without a server role", helperC, http.StatusOK},
		{"the gamemaster of another game", alex, http.StatusForbidden},
		{"an administrator", root, http.StatusForbidden},
		{"an account holder", holder, http.StatusForbidden},
		{"a visitor", nil, http.StatusSeeOther},
	}
	actions := []struct {
		path string
		form url.Values
	}{
		{"/settings", url.Values{"name": {"Taken"}}},
		{"/settings/state", url.Values{"to": {"deleted"}}},
		{"/settings/gamemasters", url.Values{"username": {"alex"}}},
		{"/settings/gamemasters/remove", url.Values{"account": {strconv.FormatInt(helper, 10)}}},
		{"/remove", nil},
	}
	before := gameOfStore(t, st, gamma)
	for _, v := range viewers {
		for _, sub := range gmPages {
			target := gmPath(gamma) + sub
			resp, _ := get(t, h, target, v.c, false)
			if resp.StatusCode != v.status {
				t.Errorf("%s GET %s: status %d, want %d", v.name, target, resp.StatusCode, v.status)
			}
			if want := "/login?next=" + url.QueryEscape(target); v.c == nil && resp.Header.Get("Location") != want {
				t.Errorf("%s GET %s: sent to %q, want %q", v.name, target, resp.Header.Get("Location"), want)
			}
		}
		if v.status == http.StatusOK {
			continue
		}
		for _, a := range actions {
			if resp, _ := postForm(t, h, gmPath(gamma)+a.path, a.form, v.c); resp.StatusCode != v.status {
				t.Errorf("%s POST %s: status %d, want %d", v.name, a.path, resp.StatusCode, v.status)
			}
		}
		if after := gameOfStore(t, st, gamma); !reflect.DeepEqual(after, before) {
			t.Errorf("%s changed the game:\n got %+v\nwant %+v", v.name, after, before)
		}
	}
	// Each gamemaster reaches their own game, and an account without a
	// server role goes back to its dashboard, not to Managed games.
	if resp, _ := get(t, h, gmPath(delta)+"/settings", alex, false); resp.StatusCode != http.StatusOK {
		t.Errorf("alex GET Delta's settings: status %d", resp.StatusCode)
	}
	if resp, _ := get(t, h, gmPath(delta), morgan, false); resp.StatusCode != http.StatusForbidden {
		t.Errorf("morgan GET Delta's dashboard: status %d, want 403", resp.StatusCode)
	}
	_, doc := get(t, h, gmPath(gamma), helperC, false)
	contains(t, "the dashboard for a gamemaster without a role", doc, `<a href="/dashboard">‹ My games</a>`)

	// A game that does not exist is 404 to an account, and a visitor is sent
	// to sign in first.
	for _, target := range []string{"/games/999/gm", "/games/999/player", "/games/x/gm", "/games/1x/gm/settings"} {
		if resp, _ := get(t, h, target, morgan, false); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", target, resp.StatusCode)
		}
		if resp, _ := get(t, h, target, nil, false); resp.StatusCode != http.StatusSeeOther {
			t.Errorf("a visitor GET %s: status %d, want 303", target, resp.StatusCode)
		}
	}
	if resp, _ := get(t, h, "/games/999/gm", nil, true); resp.Header.Get("HX-Redirect") != "/login?next="+url.QueryEscape("/games/999/gm") {
		t.Errorf("a visitor's htmx GET of a game: HX-Redirect %q", resp.Header.Get("HX-Redirect"))
	}

	// Player pages require the account to be a player of the game (#85).
	for _, v := range viewers {
		want := http.StatusForbidden
		if v.c == nil {
			want = http.StatusSeeOther
		}
		for _, sub := range []string{"", "/orders", "/colony"} {
			if resp, _ := get(t, h, playerPath(gamma)+sub, v.c, false); resp.StatusCode != want {
				t.Errorf("%s GET Gamma's player page %q: status %d, want %d", v.name, sub, resp.StatusCode, want)
			}
		}
	}
}

// TestGameStateChanges checks, through the settings page, every change of
// state from every state: one the table allows works, and any other is
// refused and changes nothing. Launching is not done from the settings.
func TestGameStateChanges(t *testing.T) {
	t.Parallel()
	h, st := newTestServer(t)
	ctx := context.Background()
	gm := addAccount(t, st, serverdb.Account{Username: "morgan", Gamemaster: true})
	c := signIn(t, h, "morgan")

	// allowed is #84's table without the launch, written out apart from the
	// code's.
	allowed := map[string]bool{
		"setup>recruiting": true, "setup>deleted": true,
		"recruiting>setup": true, "recruiting>deleted": true,
		"active>paused": true, "active>ended": true,
		"paused>active": true, "paused>ended": true,
		"ended>archived": true, "ended>deleted": true,
		"archived>deleted": true,
	}
	// reach is how a new game gets to each state.
	reach := map[serverdb.GameState][]serverdb.GameState{
		"setup":      nil,
		"recruiting": {"recruiting"},
		"active":     {"recruiting", "active"},
		"paused":     {"recruiting", "active", "paused"},
		"ended":      {"recruiting", "active", "ended"},
		"archived":   {"recruiting", "active", "ended", "archived"},
		"deleted":    {"deleted"},
	}
	states := serverdb.GameStates()
	if len(states) != len(reach) {
		t.Fatalf("the states are %v", states)
	}
	worked := 0
	for _, from := range states {
		for _, to := range append(states, "", "launched") {
			change := string(from + ">" + to)
			id, err := st.CreateGame(ctx, serverdb.Game{Name: change}, gm, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			setState(t, st, id, reach[from]...)
			settings := gmPath(id) + "/settings"

			// The page offers the change exactly when it is allowed, and asks
			// to confirm it before anything is posted.
			if from != serverdb.GameDeleted {
				_, doc := get(t, h, settings, c, false)
				_, confirm := get(t, h, settings+"?confirm="+url.QueryEscape(string(to)), c, false)
				offered := strings.Contains(doc, `href="`+settings+`?confirm=`+string(to)+`"`)
				asks := strings.Contains(confirm, `<input type="hidden" name="to" value="`+string(to)+`">`)
				if offered != allowed[change] || asks != allowed[change] || strings.Contains(doc, `name="to"`) {
					t.Errorf("%s: offered %v, asks to confirm %v, want %v; the plain page posts a change: %v",
						change, offered, asks, allowed[change], strings.Contains(doc, `name="to"`))
				}
			}

			resp, body := postForm(t, h, settings+"/state", url.Values{"to": {string(to)}}, c)
			after := gameOfStore(t, st, id).State
			switch {
			case from == serverdb.GameDeleted:
				if resp.StatusCode != http.StatusNotFound || after != from {
					t.Errorf("%s: status %d and the game is %s, want 404 and deleted", change, resp.StatusCode, after)
				}
			case allowed[change]:
				worked++
				want := settings
				if to == serverdb.GameDeleted {
					want = "/gm-games"
				}
				if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != want || after != to {
					t.Errorf("%s: status %d to %q and the game is %s", change, resp.StatusCode, resp.Header.Get("Location"), after)
				}
			default:
				if resp.StatusCode != http.StatusOK || !strings.Contains(body, "The game cannot change to that state.") || after != from {
					t.Errorf("%s: status %d and the game is %s, want it refused", change, resp.StatusCode, after)
				}
			}
		}
	}
	if worked != len(allowed) {
		t.Errorf("%d changes worked, want %d", worked, len(allowed))
	}
}

// TestGameSettings checks renaming a game and setting the deadline of the
// open turn's orders, and that the dashboard labels turns by their number.
func TestGameSettings(t *testing.T) {
	t.Parallel()
	h, st, dir := newFileServer(t)
	gm := addAccount(t, st, serverdb.Account{Username: "morgan", Gamemaster: true})
	c := signIn(t, h, "morgan")
	id := createGame(t, h, c, "Gamma")
	settings := gmPath(id) + "/settings"
	save := func(form url.Values) (*http.Response, string) {
		t.Helper()
		return postForm(t, h, settings, form, c)
	}

	_, doc := get(t, h, settings, c, false)
	contains(t, "settings during setup", doc, `name="name" value="Gamma"`, "Manage the lifecycle of Gamma.", "The order deadline is set when the game launches.",
		`<span class="pill warn">Setup</span> · Turn 0`, "<td>morgan</td>")
	lacks(t, "settings during setup", doc, "orders_due", "/ prototype", "data-demo", "Pause game")

	// Rename. A name the game cannot have changes nothing.
	if resp, _ := save(url.Values{"name": {" Gamma Two "}, "orders_due": {"2026-12-13T18:00"}}); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != settings {
		t.Fatalf("rename: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if g := gameOfStore(t, st, id); g.Name != "Gamma Two" || !g.OrdersDueAt.IsZero() {
		t.Errorf("after renaming during setup: name %q, deadline %v, want no deadline", g.Name, g.OrdersDueAt)
	}
	for _, bad := range []string{"", strings.Repeat("x", 81)} {
		resp, body := save(url.Values{"name": {bad}})
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "A game needs a name of at most 80 characters.") {
			t.Errorf("rename to %.10q: status %d", bad, resp.StatusCode)
		}
	}
	if g := gameOfStore(t, st, id); g.Name != "Gamma Two" {
		t.Errorf("name after refused renames: %q", g.Name)
	}

	// Launch the game the way #87 will: turn 0 released, turn 1 open.
	execSQL(t, dir, `UPDATE game SET state = 'active' WHERE id = ?`, id)
	execSQL(t, dir, `UPDATE turn SET released_by = ?, released_at = '2026-12-03T00:00:00Z' WHERE game_id = ?`, gm, id)
	execSQL(t, dir, `INSERT INTO turn (game_id, turn_no) VALUES (?, 1)`, id)

	_, doc = get(t, h, settings, c, false)
	contains(t, "settings of a running game", doc, `Order deadline for turn 1 (UTC)`, `name="orders_due" type="datetime-local" value=""`,
		`<span class="pill ">Active</span> · Released turn 0 · orders for turn 1`, "Pause game", "End game")
	lacks(t, "settings of a running game", doc, "The order deadline is set when the game launches.", "Delete game", "Archive game")
	_, doc = get(t, h, gmPath(id), c, false)
	contains(t, "dashboard of a running game", doc, "Active · Released turn 0 · orders for turn 1", "No deadline set for turn 1", "Turn 0 released")
	lacks(t, "dashboard of a running game", doc, "Continue setup", "Next action")

	// Set the deadline, which is read as UTC.
	due := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	if resp, _ := save(url.Values{"name": {"Gamma Two"}, "orders_due": {"2026-12-13T18:00"}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("set the deadline: status %d", resp.StatusCode)
	}
	if g := gameOfStore(t, st, id); !g.OrdersDueAt.Equal(due) {
		t.Errorf("deadline %v, want %v", g.OrdersDueAt, due)
	}
	_, doc = get(t, h, settings, c, false)
	contains(t, "settings with a deadline", doc, `name="orders_due" type="datetime-local" value="2026-12-13T18:00"`)
	_, doc = get(t, h, gmPath(id), c, false)
	contains(t, "dashboard with a deadline", doc, `<span class="metric">Dec 13, 2026</span><small>18:00 UTC · turn 1</small>`)
	_, doc = get(t, h, "/gm-games", c, false)
	contains(t, "managed games", doc, "Active · Released turn 0 · orders for turn 1 · 0 species")

	// A deadline that is not a date and time changes nothing, the name included.
	resp, body := save(url.Values{"name": {"Other"}, "orders_due": {"next friday"}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "The order deadline must be a date and a time") || !strings.Contains(body, `value="next friday"`) {
		t.Errorf("a bad deadline: status %d", resp.StatusCode)
	}
	if g := gameOfStore(t, st, id); g.Name != "Gamma Two" || !g.OrdersDueAt.Equal(due) {
		t.Errorf("after a bad deadline: name %q, deadline %v", g.Name, g.OrdersDueAt)
	}
	// An empty deadline clears it.
	if resp, _ := save(url.Values{"name": {"Gamma Two"}, "orders_due": {""}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("clear the deadline: status %d", resp.StatusCode)
	}
	if g := gameOfStore(t, st, id); !g.OrdersDueAt.IsZero() {
		t.Errorf("deadline after clearing it: %v", g.OrdersDueAt)
	}

	// A paused game says what to do next.
	setState(t, st, id, serverdb.GamePaused)
	_, doc = get(t, h, gmPath(id), c, false)
	contains(t, "dashboard of a paused game", doc, "Paused · Released turn 0 · orders for turn 1", "The game is paused", `href="`+settings+`">Game settings</a>`)
}

// TestGamemasters checks giving the right to run a game to another
// gamemaster, taking it away, and handing the game over.
func TestGamemasters(t *testing.T) {
	t.Parallel()
	h, st := newTestServer(t)
	morganID := addAccount(t, st, serverdb.Account{Username: "morgan", Gamemaster: true})
	alexID := addAccount(t, st, serverdb.Account{Username: "Alex", DisplayName: "Alex R", Gamemaster: true})
	addAccount(t, st, serverdb.Account{Username: "root", Administrator: true})
	addAccount(t, st, serverdb.Account{Username: "holder"})
	gone := addAccount(t, st, serverdb.Account{Username: "gone", Gamemaster: true})
	if err := st.SetAccountDisabled(context.Background(), serverdb.NoAccount, gone, true); err != nil {
		t.Fatal(err)
	}
	morgan, alex := signIn(t, h, "morgan"), signIn(t, h, "alex")
	id := createGame(t, h, morgan, "Gamma")
	settings := gmPath(id) + "/settings"
	managers := func() string {
		t.Helper()
		var names []string
		for _, a := range gameOfStore(t, st, id).Managers {
			names = append(names, a.Username)
		}
		return strings.Join(names, " ")
	}
	remove := func(c *http.Cookie, account int64) (*http.Response, string) {
		t.Helper()
		return postForm(t, h, settings+"/gamemasters/remove", url.Values{"account": {strconv.FormatInt(account, 10)}}, c)
	}

	// Only an enabled account with the gamemaster role can be added, and one
	// message covers every other username.
	for _, username := range []string{"holder", "root", "gone", "nobody", ""} {
		resp, body := postForm(t, h, settings+"/gamemasters", url.Values{"username": {username}}, morgan)
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "No account with the gamemaster role has that username.") {
			t.Errorf("add %q: status %d", username, resp.StatusCode)
		}
	}
	// The only gamemaster cannot be removed, and an account that is not one
	// cannot be either.
	if resp, body := remove(morgan, morganID); resp.StatusCode != http.StatusOK || !strings.Contains(body, "A game needs at least one gamemaster.") {
		t.Errorf("remove the only gamemaster: status %d", resp.StatusCode)
	}
	if resp, body := remove(morgan, alexID); resp.StatusCode != http.StatusOK || !strings.Contains(body, "That account is not a gamemaster of this game.") {
		t.Errorf("remove an account that is not a gamemaster: status %d", resp.StatusCode)
	}
	if got := managers(); got != "morgan" {
		t.Fatalf("gamemasters after the refused changes: %q", got)
	}

	// Add another gamemaster, by username in any case. They reach the game.
	if resp, _ := get(t, h, settings, alex, false); resp.StatusCode != http.StatusForbidden {
		t.Errorf("alex before being added: status %d, want 403", resp.StatusCode)
	}
	if resp, _ := postForm(t, h, settings+"/gamemasters", url.Values{"username": {" alex "}}, morgan); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != settings {
		t.Fatalf("add alex: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if got := managers(); got != "morgan Alex" {
		t.Errorf("gamemasters after adding one: %q", got)
	}
	_, doc := get(t, h, settings, alex, false)
	contains(t, "settings for the added gamemaster", doc, "<td>Alex R</td><td>Alex</td>", `name="account" value="`+strconv.FormatInt(alexID, 10)+`"`)
	_, doc = get(t, h, "/gm-games", alex, false)
	contains(t, "the added gamemaster's games", doc, "<h2>Gamma</h2>")

	// Taking the right away closes the game to the account.
	if resp, _ := remove(morgan, alexID); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != settings {
		t.Errorf("remove alex: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := get(t, h, settings, alex, false); resp.StatusCode != http.StatusForbidden {
		t.Errorf("alex after being removed: status %d, want 403", resp.StatusCode)
	}

	// Handing the game over: add the other gamemaster, then leave. The one
	// who left goes back to their list of games and cannot open the game.
	postForm(t, h, settings+"/gamemasters", url.Values{"username": {"alex"}}, morgan)
	if resp, _ := remove(morgan, morganID); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/gm-games" {
		t.Errorf("morgan leaves: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if got := managers(); got != "Alex" {
		t.Errorf("gamemasters after the handover: %q", got)
	}
	if resp, _ := get(t, h, gmPath(id), morgan, false); resp.StatusCode != http.StatusForbidden {
		t.Errorf("morgan after the handover: status %d, want 403", resp.StatusCode)
	}
	_, doc = get(t, h, "/gm-games", morgan, false)
	contains(t, "morgan's games after the handover", doc, "You do not manage a game yet.")
}

// TestDeleteGame checks the two steps of deleting a game, and that
// everything done to one game leaves another exactly as it was.
func TestDeleteGame(t *testing.T) {
	t.Parallel()
	h, st := newTestServer(t)
	ctx := context.Background()
	addAccount(t, st, serverdb.Account{Username: "morgan", Gamemaster: true})
	addAccount(t, st, serverdb.Account{Username: "alex", Gamemaster: true})
	addAccount(t, st, serverdb.Account{Username: "root", Administrator: true})
	morgan, alex, root := signIn(t, h, "morgan"), signIn(t, h, "alex"), signIn(t, h, "root")
	gamma, delta := createGame(t, h, morgan, "Gamma"), createGame(t, h, morgan, "Delta")
	other := gameOfStore(t, st, delta)
	unchanged := func(after string) {
		t.Helper()
		if got := gameOfStore(t, st, delta); !reflect.DeepEqual(got, other) {
			t.Errorf("the other game after %s:\n got %+v\nwant %+v", after, got, other)
		}
	}
	post := func(c *http.Cookie, target string, form url.Values, want int) {
		t.Helper()
		if resp, body := postForm(t, h, target, form, c); resp.StatusCode != want {
			t.Fatalf("POST %s %v: status %d, want %d: %.200s", target, form, resp.StatusCode, want, body)
		}
	}
	settings := gmPath(gamma) + "/settings"

	post(morgan, settings, url.Values{"name": {"Gamma Prime"}}, http.StatusSeeOther)
	unchanged("renaming")
	post(morgan, settings+"/gamemasters", url.Values{"username": {"alex"}}, http.StatusSeeOther)
	unchanged("adding a gamemaster")
	post(morgan, settings+"/state", url.Values{"to": {"recruiting"}}, http.StatusSeeOther)
	unchanged("opening recruiting")

	// A game that is not deleted cannot be removed.
	post(morgan, gmPath(gamma)+"/remove", nil, http.StatusConflict)
	if g := gameOfStore(t, st, gamma); g.State != serverdb.GameRecruiting {
		t.Errorf("the game after a refused removal is %s", g.State)
	}

	// Deleting marks the game at once: no one can open it, its gamemasters
	// included, and its rows are kept.
	_, doc := get(t, h, settings+"?confirm=deleted", morgan, false)
	contains(t, "confirming the deletion", doc, "<h2>Delete game?</h2>", "No one will be able to open the game.", `<button type="submit" class="danger">Delete game</button>`)
	post(morgan, settings+"/state", url.Values{"to": {"deleted"}}, http.StatusSeeOther)
	unchanged("deleting")
	if g := gameOfStore(t, st, gamma); g.State != serverdb.GameDeleted || g.Name != "Gamma Prime" {
		t.Errorf("the deleted game: %+v", g)
	}
	for _, c := range []*http.Cookie{morgan, alex, root} {
		for _, target := range []string{gmPath(gamma), settings, playerPath(gamma)} {
			if resp, _ := get(t, h, target, c, false); resp.StatusCode != http.StatusNotFound {
				t.Errorf("GET %s of a deleted game: status %d, want 404", target, resp.StatusCode)
			}
		}
	}
	post(morgan, settings, url.Values{"name": {"Back"}}, http.StatusNotFound)
	post(morgan, settings+"/state", url.Values{"to": {"setup"}}, http.StatusNotFound)

	// It is listed as deleted, to its gamemasters with the second step.
	_, doc = get(t, h, "/gm-games", morgan, false)
	contains(t, "managed games with a deleted one", doc, "<h2>Deleted games</h2>", "<td>Gamma Prime</td>",
		fmt.Sprintf(`href="/gm-games?remove=%d"`, gamma), "<h2>Delta</h2>")
	lacks(t, "managed games with a deleted one", doc, "<h2>Gamma Prime</h2>", gmPath(gamma), "Remove permanently")
	_, doc = get(t, h, "/admin-games", root, false)
	contains(t, "hosted games with a deleted one", doc, `<td>Gamma Prime</td><td>morgan, alex</td><td><span class="pill warn">Deleted</span>`)
	_, doc = get(t, h, "/admin", root, false)
	contains(t, "admin overview with a deleted game", doc, `<span class="metric">1</span><small>0 active</small>`)
	_, doc = get(t, h, "/dashboard", morgan, false)
	lacks(t, "the dashboard with a deleted game", doc, "Gamma Prime")

	// Removing its rows is a second, confirmed step, for its gamemasters.
	_, doc = get(t, h, fmt.Sprintf("/gm-games?remove=%d", gamma), morgan, false)
	contains(t, "confirming the removal", doc, "<h2>Remove Gamma Prime?</h2>", `action="`+gmPath(gamma)+`/remove"`, "Remove permanently")
	_, doc = get(t, h, fmt.Sprintf("/gm-games?remove=%d", delta), morgan, false)
	lacks(t, "asking to remove a game that is not deleted", doc, "Remove permanently")
	post(root, gmPath(gamma)+"/remove", nil, http.StatusNotFound)
	if _, err := st.Game(ctx, gamma); err != nil {
		t.Fatalf("the deleted game after an administrator's removal: %v", err)
	}
	resp, _ := postForm(t, h, gmPath(gamma)+"/remove", nil, alex)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/gm-games" {
		t.Errorf("remove: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, err := st.Game(ctx, gamma); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("the removed game: %v, want ErrNotExist", err)
	}
	unchanged("removing")
	_, doc = get(t, h, "/gm-games", morgan, false)
	contains(t, "managed games after the removal", doc, "<h2>Delta</h2>")
	lacks(t, "managed games after the removal", doc, "Gamma Prime", "Deleted games")
	post(morgan, gmPath(gamma)+"/remove", nil, http.StatusNotFound)
}
