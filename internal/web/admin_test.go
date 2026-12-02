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
