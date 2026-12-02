package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/playbymail/fh/internal/data/serverdb"
)

// auditLines returns the audit log, oldest first, each event as
// "action|actor|account|game|detail" with the accounts by display name. A
// game whose rows are gone is "#" and its ID.
func auditLines(t *testing.T, st *serverdb.DB) []string {
	t.Helper()
	events, err := st.AuditEvents(context.Background(), 0, 10000)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ev := range slices.Backward(events) {
		game := ev.Game
		if game == "" && ev.GameID != 0 {
			game = fmt.Sprint("#", ev.GameID)
		}
		out = append(out, strings.Join([]string{string(ev.Action), ev.Actor, ev.Account, game, ev.Detail}, "|"))
	}
	return out
}

// sameLines reports a difference between two lists of lines.
func sameLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %s\nwant %s", what, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

// TestAuditLog checks the audit log page: what sign-in leaves in it, that it
// never holds a password or a session token, that it is read a page at a
// time, and that only an administrator reads it.
func TestAuditLog(t *testing.T) {
	t.Parallel()
	h, st := newTestServer(t)
	rootID := addAccount(t, st, serverdb.Account{Username: "root", DisplayName: "Root", Administrator: true})
	addAccount(t, st, serverdb.Account{Username: "morgan", DisplayName: "Morgan", Gamemaster: true})
	vega := addAccount(t, st, serverdb.Account{Username: "vega", DisplayName: "Vega"})

	// Only an administrator reads the log.
	root, morgan := signIn(t, h, "root"), signIn(t, h, "morgan")
	for _, target := range []string{"/admin-audit", "/admin-audit?before=3"} {
		if resp, _ := get(t, h, target, morgan, false); resp.StatusCode != http.StatusForbidden {
			t.Errorf("a gamemaster GET %s: status %d, want 403", target, resp.StatusCode)
		}
		if resp, _ := get(t, h, target, nil, false); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login?next="+url.QueryEscape(target) {
			t.Errorf("a visitor GET %s: status %d to %q", target, resp.StatusCode, resp.Header.Get("Location"))
		}
	}

	// Failed sign-ins are recorded: with the account when the username is
	// one's, and without what was typed when it is not.
	const typed, wrong = "typed-my-password-here", "wrong-password-marker"
	postForm(t, h, "/login", url.Values{"username": {"VEGA"}, "password": {wrong}}, nil)
	postForm(t, h, "/login", url.Values{"username": {typed}, "password": {testPassword}}, nil)
	if err := st.SetAccountDisabled(context.Background(), rootID, vega, true); err != nil {
		t.Fatal(err)
	}
	postForm(t, h, "/login", url.Values{"username": {"vega"}, "password": {testPassword}}, nil)
	// A throttled sign-in is refused before the password is looked at, and
	// leaves no event of its own.
	for range maxFailures + 2 {
		postForm(t, h, "/login", url.Values{"username": {"morgan"}, "password": {wrong}}, nil)
	}

	want := []string{
		"account.created||Root||administrator",
		"account.created||Morgan||gamemaster",
		"account.created||Vega||account holder",
		"sign-in.failed||Vega||wrong password",
		"sign-in.failed||||unknown username",
		"account.disabled|Root|Vega||",
		"sign-in.failed||Vega||account disabled",
	}
	for range maxFailures {
		want = append(want, "sign-in.failed||Morgan||wrong password")
	}
	sameLines(t, "the audit log", auditLines(t, st), want)

	_, doc := get(t, h, "/admin-audit", root, false)
	contains(t, "the audit log page", doc,
		"<td>—</td><td>Failed sign-in</td><td>Vega</td><td></td><td>wrong password</td>",
		"<td>—</td><td>Failed sign-in</td><td></td><td></td><td>unknown username</td>",
		"<td>Root</td><td>Disabled account</td><td>Vega</td><td></td><td></td>",
		"<td>—</td><td>Created account</td><td>Morgan</td><td></td><td>gamemaster</td>")
	lacks(t, "the audit log page", doc, "/ prototype", "data-demo", "Released Gamma", "Older", "Newest", "Nothing has been recorded")
	// The newest event is first.
	if first, last := strings.Index(doc, "<td>Morgan</td><td></td><td>wrong password</td>"), strings.Index(doc, "<td>Created account</td><td>Root</td>"); first < 0 || last < first {
		t.Errorf("the page is not newest first: the newest event at %d, the oldest at %d", first, last)
	}
	// Nothing secret is in the log or on its page.
	secrets := []string{testPassword, typed, wrong, root.Value, morgan.Value}
	for _, secret := range secrets {
		if strings.Contains(doc, secret) || strings.Contains(strings.Join(auditLines(t, st), "\n"), secret) {
			t.Errorf("the audit log holds %q", secret)
		}
	}
	// Every action the log can hold has a name on the page.
	for _, action := range serverdb.AuditActions() {
		if auditLabel(action) == string(action) {
			t.Errorf("the audit log page has no name for %s", action)
		}
	}

	// The log is read a page at a time, and a page ends at an event.
	for i := range auditPageSize + 3 {
		postForm(t, h, "/login", url.Values{"username": {fmt.Sprint("nobody", i)}, "password": {wrong}}, nil)
	}
	total := len(want) + auditPageSize + 3
	_, doc = get(t, h, "/admin-audit", root, false)
	older := fmt.Sprintf(`href="/admin-audit?before=%d"`, total-auditPageSize+1)
	if n := strings.Count(doc, "<td>Failed sign-in</td>"); n != auditPageSize || !strings.Contains(doc, older) || strings.Contains(doc, "Newest") {
		t.Errorf("the newest page: %d failed sign-ins, want %d and a link %s to the older ones", n, auditPageSize, older)
	}
	_, doc = get(t, h, fmt.Sprintf("/admin-audit?before=%d", total-auditPageSize+1), root, false)
	contains(t, "the older page", doc, "<td>Created account</td><td>Root</td>", `href="/admin-audit">Newest</a>`)
	if n := strings.Count(doc, "</td></tr>"); n != total-auditPageSize || strings.Contains(doc, "Older") {
		t.Errorf("the older page: %d events, want %d and no older page", n, total-auditPageSize)
	}
}

// gameEvents returns the audit log's events of games, oldest first.
func gameEvents(t *testing.T, st *serverdb.DB) []string {
	t.Helper()
	return slices.DeleteFunc(auditLines(t, st), func(line string) bool { return !strings.HasPrefix(line, "game.") })
}

// TestGameActionsAreAudited checks each gamemaster and administrator action
// on a game leaves one event with the account that did it, and a refused or
// empty change leaves none.
func TestGameActionsAreAudited(t *testing.T) {
	t.Parallel()
	h, st, dir := newFileServer(t)
	morganID := addAccount(t, st, serverdb.Account{Username: "morgan", Gamemaster: true})
	alexID := addAccount(t, st, serverdb.Account{Username: "alex", Gamemaster: true})
	addAccount(t, st, serverdb.Account{Username: "root", Administrator: true})
	morgan, alex, root := signIn(t, h, "morgan"), signIn(t, h, "alex"), signIn(t, h, "root")
	post := func(c *http.Cookie, target string, form url.Values, want int) {
		t.Helper()
		if resp, body := postForm(t, h, target, form, c); resp.StatusCode != want {
			t.Fatalf("POST %s %v: status %d, want %d: %.200s", target, form, resp.StatusCode, want, body)
		}
	}
	account := func(id int64) url.Values { return url.Values{"account": {fmt.Sprint(id)}} }

	id := createGame(t, h, morgan, "Gamma")
	gm := gmPath(id)
	post(morgan, gm+"/settings", url.Values{"name": {"Gamma Prime"}}, http.StatusSeeOther)
	post(morgan, gm+"/settings", url.Values{"name": {"Gamma Prime"}}, http.StatusSeeOther) // nothing changes
	post(morgan, gm+"/settings/gamemasters", url.Values{"username": {"alex"}}, http.StatusSeeOther)
	post(morgan, gm+"/settings/gamemasters", url.Values{"username": {"alex"}}, http.StatusSeeOther) // already one
	post(alex, gm+"/settings/state", url.Values{"to": {"recruiting"}}, http.StatusSeeOther)
	post(alex, gm+"/settings/gamemasters/remove", account(morganID), http.StatusSeeOther)
	// Refused: a change the table does not allow, the only gamemaster
	// leaving, and accounts that do not manage the game.
	post(alex, gm+"/settings/state", url.Values{"to": {"archived"}}, http.StatusOK)
	post(alex, gm+"/settings/gamemasters/remove", account(alexID), http.StatusOK)
	post(root, gm+"/settings", url.Values{"name": {"Taken"}}, http.StatusForbidden)
	post(morgan, gm+"/settings/state", url.Values{"to": {"deleted"}}, http.StatusForbidden)
	// The administrator takes the game over, and passes it from alex back to
	// morgan.
	post(root, fmt.Sprintf("/admin-games/%d/manage", id), nil, http.StatusSeeOther)
	post(root, "/admin-gms/transfer", url.Values{"game": {fmt.Sprint(id)}, "from": {fmt.Sprint(alexID)}, "to": {"morgan"}}, http.StatusSeeOther)
	// Launch the game the way #87 will, so it has a deadline to set.
	execSQL(t, dir, `UPDATE game SET state = 'active' WHERE id = ?`, id)
	execSQL(t, dir, `UPDATE turn SET released_by = ?, released_at = '2026-12-03T00:00:00Z' WHERE game_id = ?`, morganID, id)
	execSQL(t, dir, `INSERT INTO turn (game_id, turn_no) VALUES (?, 1)`, id)
	post(morgan, gm+"/settings", url.Values{"name": {"Gamma Prime"}, "orders_due": {"2026-12-13T18:00"}}, http.StatusSeeOther)
	post(morgan, gm+"/settings", url.Values{"name": {"Gamma Prime"}, "orders_due": {"2026-12-13T18:00"}}, http.StatusSeeOther) // nothing changes
	post(morgan, gm+"/settings/state", url.Values{"to": {"ended"}}, http.StatusSeeOther)
	post(morgan, gm+"/settings/state", url.Values{"to": {"deleted"}}, http.StatusSeeOther)

	want := []string{
		"game.created|morgan||Gamma Prime|Gamma",
		`game.renamed|morgan||Gamma Prime|"Gamma" to "Gamma Prime"`,
		"game.gamemaster-added|morgan|alex|Gamma Prime|",
		"game.state-changed|alex||Gamma Prime|setup to recruiting",
		"game.gamemaster-removed|alex|morgan|Gamma Prime|",
		"game.administrator-joined|root|root|Gamma Prime|",
		"game.transferred|root|morgan|Gamma Prime|from alex",
		"game.orders-due|morgan||Gamma Prime|turn 1: 2026-12-13T18:00:00Z",
		"game.state-changed|morgan||Gamma Prime|active to ended",
		"game.deleted|morgan||Gamma Prime|from ended",
	}
	sameLines(t, "the events of the game", gameEvents(t, st), want)

	// Removing the game's rows is recorded too, and the log keeps the game's
	// events: the page names the game by its ID once its name is gone.
	post(root, gm+"/remove", nil, http.StatusSeeOther)
	got := gameEvents(t, st)
	if last := fmt.Sprintf("game.removed|root||#%d|Gamma Prime", id); len(got) != len(want)+1 || got[len(got)-1] != last {
		t.Errorf("the events after the removal: %d, the last %q, want %d and %q", len(got), got[len(got)-1], len(want)+1, last)
	}
	_, doc := get(t, h, "/admin-audit", root, false)
	contains(t, "the audit log page", doc,
		fmt.Sprintf("<td>root</td><td>Removed game data</td><td></td><td>#%d</td><td>Gamma Prime</td>", id),
		fmt.Sprintf("<td>root</td><td>Became gamemaster as administrator</td><td>root</td><td>#%d</td><td></td>", id),
		fmt.Sprintf("<td>root</td><td>Transferred game to</td><td>morgan</td><td>#%d</td><td>from alex</td>", id),
		fmt.Sprintf("<td>alex</td><td>Changed game state</td><td></td><td>#%d</td><td>setup to recruiting</td>", id))
}

// TestAdministratorTakesOverGame checks the one way the administrator role
// leads into a game: the administrator makes themselves its gamemaster,
// after a confirmation, and the audit log records it.
func TestAdministratorTakesOverGame(t *testing.T) {
	t.Parallel()
	h, st := newTestServer(t)
	addAccount(t, st, serverdb.Account{Username: "morgan", Gamemaster: true})
	rootID := addAccount(t, st, serverdb.Account{Username: "root", Administrator: true})
	addAccount(t, st, serverdb.Account{Username: "holder"})
	morgan, root, holder := signIn(t, h, "morgan"), signIn(t, h, "root"), signIn(t, h, "holder")
	gamma, gone := createGame(t, h, morgan, "Gamma"), createGame(t, h, morgan, "Gone")
	setState(t, st, gone, serverdb.GameDeleted)
	manage := fmt.Sprintf("/admin-games/%d/manage", gamma)
	joined := func() int {
		t.Helper()
		n := 0
		for _, line := range gameEvents(t, st) {
			if strings.HasPrefix(line, "game.administrator-joined|") {
				n++
			}
		}
		return n
	}

	// The role alone opens nothing, and asking changes nothing: the page
	// offers the takeover and asks to confirm it.
	if resp, _ := get(t, h, gmPath(gamma), root, false); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the administrator before the takeover: status %d, want 403", resp.StatusCode)
	}
	_, doc := get(t, h, "/admin-games", root, false)
	contains(t, "hosted games", doc, fmt.Sprintf(`href="/admin-games?manage=%d">Become gamemaster</a>`, gamma))
	lacks(t, "hosted games", doc, `/manage"`, "Become a gamemaster of", fmt.Sprintf("manage=%d", gone))
	_, doc = get(t, h, fmt.Sprintf("/admin-games?manage=%d", gamma), root, false)
	contains(t, "confirming the takeover", doc, "<h2>Become a gamemaster of Gamma?</h2>", "The audit log records it.", `action="`+manage+`"`)
	_, doc = get(t, h, fmt.Sprintf("/admin-games?manage=%d", gone), root, false)
	lacks(t, "asking to take over a deleted game", doc, `/manage"`, "Become a gamemaster of")
	if g := gameOfStore(t, st, gamma); g.ManagedBy(rootID) || joined() != 0 {
		t.Fatal("asking to confirm made the administrator a gamemaster")
	}

	// Only an administrator takes a game over, and only one that can be
	// opened.
	for _, c := range []*http.Cookie{morgan, holder} {
		if resp, _ := postForm(t, h, manage, nil, c); resp.StatusCode != http.StatusForbidden {
			t.Errorf("an account without the role taking a game over: status %d, want 403", resp.StatusCode)
		}
	}
	if resp, _ := postForm(t, h, manage, nil, nil); resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
		t.Errorf("a visitor taking a game over: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, target := range []string{fmt.Sprintf("/admin-games/%d/manage", gone), "/admin-games/999/manage", "/admin-games/x/manage"} {
		if resp, _ := postForm(t, h, target, nil, root); resp.StatusCode != http.StatusNotFound {
			t.Errorf("POST %s: status %d, want 404", target, resp.StatusCode)
		}
	}
	if joined() != 0 {
		t.Fatalf("the refused takeovers left %d events", joined())
	}

	// The takeover: the administrator is one of the game's gamemasters, the
	// game's own stay, and there is one event with the administrator as its
	// actor.
	resp, _ := postForm(t, h, manage, nil, root)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != gmPath(gamma) {
		t.Fatalf("the takeover: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	postForm(t, h, manage, nil, root) // already a gamemaster: nothing changes
	if resp, _ := get(t, h, gmPath(gamma)+"/settings", root, false); resp.StatusCode != http.StatusOK {
		t.Errorf("the administrator after the takeover: status %d", resp.StatusCode)
	}
	if g := gameOfStore(t, st, gamma); len(g.Managers) != 2 || g.Managers[0].Username != "morgan" || g.Managers[1].ID != rootID {
		t.Errorf("gamemasters after the takeover: %+v", g.Managers)
	}
	if got := gameEvents(t, st); joined() != 1 || got[len(got)-1] != "game.administrator-joined|root|root|Gamma|" {
		t.Errorf("the events after the takeover: %v", got)
	}
	_, doc = get(t, h, "/admin-games", root, false)
	contains(t, "hosted games after the takeover", doc, "<td>morgan, root</td>", "You are a gamemaster")
	lacks(t, "hosted games after the takeover", doc, fmt.Sprintf("manage=%d", gamma))
}

// TestTransferGame checks the Gamemasters page: the games each gamemaster
// manages, and an administrator passing a game to another gamemaster.
func TestTransferGame(t *testing.T) {
	t.Parallel()
	h, st := newTestServer(t)
	morganID := addAccount(t, st, serverdb.Account{Username: "morgan", DisplayName: "Morgan", Gamemaster: true})
	alexID := addAccount(t, st, serverdb.Account{Username: "alex", DisplayName: "Alex", Gamemaster: true})
	addAccount(t, st, serverdb.Account{Username: "root", Administrator: true})
	addAccount(t, st, serverdb.Account{Username: "holder"})
	morgan, root := signIn(t, h, "morgan"), signIn(t, h, "root")
	gamma, delta := createGame(t, h, morgan, "Gamma"), createGame(t, h, morgan, "Delta")
	transfer := func(c *http.Cookie, game, from int64, to string) (*http.Response, string) {
		t.Helper()
		return postForm(t, h, "/admin-gms/transfer", url.Values{"game": {fmt.Sprint(game)}, "from": {fmt.Sprint(from)}, "to": {to}}, c)
	}
	managers := func(id int64) string {
		t.Helper()
		var names []string
		for _, a := range gameOfStore(t, st, id).Managers {
			names = append(names, a.Username)
		}
		return strings.Join(names, " ")
	}

	_, doc := get(t, h, "/admin-gms", root, false)
	contains(t, "gamemasters", doc, "<td>Morgan</td><td>morgan</td><td>2</td>", "<td>Alex</td><td>alex</td><td>0</td>",
		"<td>Gamma</td><td>Morgan</td>", "<td>Delta</td><td>Morgan</td>")
	lacks(t, "gamemasters", doc, "<td>holder</td>", "<td>root</td>", "Transfer game ownership", "/games/")

	// Only an administrator transfers a game, to an enabled account with the
	// gamemaster role, from an account that manages it.
	if resp, _ := transfer(morgan, gamma, morganID, "alex"); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a gamemaster transferring a game: status %d, want 403", resp.StatusCode)
	}
	if resp, _ := transfer(nil, gamma, morganID, "alex"); resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
		t.Errorf("a visitor transferring a game: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, to := range []string{"holder", "root", "nobody", ""} {
		if resp, body := transfer(root, gamma, morganID, to); resp.StatusCode != http.StatusOK || !strings.Contains(body, "No account with the gamemaster role has that username.") {
			t.Errorf("transfer to %q: status %d", to, resp.StatusCode)
		}
	}
	for what, try := range map[string][2]int64{"from an account that does not manage it": {gamma, alexID}, "of a game that does not exist": {999, morganID}} {
		if resp, body := transfer(root, try[0], try[1], "alex"); resp.StatusCode != http.StatusOK || !strings.Contains(body, "That account is not a gamemaster of that game.") {
			t.Errorf("transfer %s: status %d", what, resp.StatusCode)
		}
	}
	if resp, body := postForm(t, h, "/admin-gms/transfer", url.Values{"game": {"x"}, "from": {"y"}, "to": {"alex"}}, root); resp.StatusCode != http.StatusOK || !strings.Contains(body, "That account is not a gamemaster of that game.") {
		t.Errorf("a transfer that names no game: status %d", resp.StatusCode)
	}
	if managers(gamma) != "morgan" || len(gameEvents(t, st)) != 2 {
		t.Fatalf("after the refused transfers: gamemasters %q, events %v", managers(gamma), gameEvents(t, st))
	}

	// The transfer moves one game and leaves the other where it was.
	if resp, _ := transfer(root, gamma, morganID, " ALEX "); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/admin-gms" {
		t.Fatalf("the transfer: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if managers(gamma) != "alex" || managers(delta) != "morgan" {
		t.Errorf("gamemasters after the transfer: Gamma %q, Delta %q", managers(gamma), managers(delta))
	}
	if got := gameEvents(t, st); len(got) != 3 || got[2] != "game.transferred|root|Alex|Gamma|from morgan" {
		t.Errorf("the events after the transfer: %v", got)
	}
	if resp, _ := get(t, h, gmPath(gamma), morgan, false); resp.StatusCode != http.StatusForbidden {
		t.Errorf("the old gamemaster after the transfer: status %d, want 403", resp.StatusCode)
	}
	_, doc = get(t, h, "/admin-gms", root, false)
	contains(t, "gamemasters after the transfer", doc, "<td>Morgan</td><td>morgan</td><td>1</td>", "<td>Alex</td><td>alex</td><td>1</td>", "<td>Gamma</td><td>Alex</td>")
}
