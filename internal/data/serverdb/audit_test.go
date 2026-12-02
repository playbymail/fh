package serverdb

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
)

// auditLines returns the audit log, oldest first, each event as
// "action|actor|account|game|detail" with the accounts by display name.
func auditLines(t *testing.T, st *DB) []string {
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

// TestAuditAccounts checks what the account and sign-in methods record: one
// event for each change, with who did it, and nothing a visitor typed.
func TestAuditAccounts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := OpenMemory("")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	const password, typed = "correct horse battery", "hunter2-typed-as-a-username"
	root, err := st.CreateAccount(ctx, NoAccount, Account{Username: "root", DisplayName: "Root", Administrator: true, Gamemaster: true}, password)
	if err != nil {
		t.Fatal(err)
	}
	vega, err := st.CreateAccount(ctx, root, Account{Username: "vega", DisplayName: "Vega"}, password)
	if err != nil {
		t.Fatal(err)
	}
	// Refused accounts are not recorded.
	if _, err := st.CreateAccount(ctx, root, Account{Username: "VEGA"}, password); !errors.Is(err, cerrs.ErrExists) {
		t.Fatalf("a taken username: %v", err)
	}
	if _, err := st.CreateAccount(ctx, root, Account{Username: "no password"}, ""); err == nil {
		t.Fatal("an account with a bad username was created")
	}

	// A sign-in that works is not recorded; each one that fails is, with its
	// account when the username has one.
	if _, err := st.Authenticate(ctx, "vega", password); err != nil {
		t.Fatal(err)
	}
	for _, try := range []struct{ username, password string }{
		{"Vega", "wrong-password-marker"},
		{typed, password},
		{"vega", strings.Repeat("x", MaxPasswordBytes+1)},
	} {
		if _, err := st.Authenticate(ctx, try.username, try.password); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("sign in %s: %v", try.username, err)
		}
	}
	// Disabling records a change, not a repeat of the state.
	for _, disabled := range []bool{true, true, false, false, true} {
		if err := st.SetAccountDisabled(ctx, root, vega, disabled); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Authenticate(ctx, "vega", password); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("a disabled account signing in: %v", err)
	}

	got := auditLines(t, st)
	sameLines(t, "the audit log", got, []string{
		"account.created||Root||administrator, gamemaster",
		"account.created|Root|Vega||account holder",
		"sign-in.failed||Vega||wrong password",
		"sign-in.failed||||unknown username",
		"sign-in.failed||Vega||wrong password",
		"account.disabled|Root|Vega||",
		"account.reactivated|Root|Vega||",
		"account.disabled|Root|Vega||",
		"sign-in.failed||Vega||account disabled",
	})
	// No password is in the log, and neither is what a visitor typed as a
	// username: it is as likely to be a password.
	for _, line := range got {
		for _, secret := range []string{password, typed, "wrong-password-marker", "xxxx"} {
			if strings.Contains(line, secret) {
				t.Errorf("the log holds %q: %s", secret, line)
			}
		}
	}
	// Every action recorded is one the log lists.
	for _, line := range got {
		action, _, _ := strings.Cut(line, "|")
		if !slices.Contains(AuditActions(), AuditAction(action)) {
			t.Errorf("AuditActions lacks %s", action)
		}
	}
}

// TestAuditRows checks what recording an event stores: its time, the
// accounts, and no game when it has none.
func TestAuditRows(t *testing.T) {
	t.Parallel()
	conn, p := gamesDB(t)
	at := time.Date(2026, 12, 2, 15, 4, 5, 0, time.UTC)
	for i := range 7 {
		ev := AuditEvent{At: at.Add(time.Duration(i) * time.Minute), Action: AuditAccountDisabled, ActorID: p.gm, AccountID: p.player, Detail: fmt.Sprint("event ", i)}
		if err := recordAudit(conn, ev); err != nil {
			t.Fatal(err)
		}
	}
	// gamesDB made three accounts first, each recorded.
	if got := rows(t, conn, `SELECT COUNT(*), MIN(id), MAX(id) FROM audit_event`); !slices.Equal(got, []string{"10|1|10"}) {
		t.Fatalf("events recorded: %v", got)
	}
	if got := rows(t, conn, `SELECT occurred_at, actor_id, account_id, game_id FROM audit_event WHERE id = 10`); !slices.Equal(got, []string{fmt.Sprintf("2026-12-02T15:10:05Z|%d|%d|NULL", p.gm, p.player)}) {
		t.Errorf("the newest event's row: %v", got)
	}
}

// TestAuditEventsPaging checks AuditEvents returns the events before a given
// one, newest first, and no more than asked for.
func TestAuditEventsPaging(t *testing.T) {
	t.Parallel()
	st, conn, p := gamesStore(t) // records three account.created events
	ctx := context.Background()
	at := time.Date(2026, 12, 2, 15, 4, 5, 0, time.UTC)
	for i := range 7 {
		if err := recordAudit(conn, AuditEvent{At: at.Add(time.Duration(i) * time.Minute), Action: AuditAccountDisabled, ActorID: p.gm, AccountID: p.player}); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(before int64, limit int) string {
		t.Helper()
		events, err := st.AuditEvents(ctx, before, limit)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, ev := range events {
			out = append(out, fmt.Sprint(ev.ID))
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		before int64
		limit  int
		want   string
	}{
		{0, 4, "10 9 8 7"},
		{7, 4, "6 5 4 3"},
		{3, 4, "2 1"},
		{1, 4, ""},
		{0, 100, "10 9 8 7 6 5 4 3 2 1"},
	} {
		if got := ids(c.before, c.limit); got != c.want {
			t.Errorf("AuditEvents(before %d, limit %d) = %q, want %q", c.before, c.limit, got, c.want)
		}
	}
	events, err := st.AuditEvents(ctx, 0, 1)
	if err != nil || len(events) != 1 {
		t.Fatal(events, err)
	}
	if ev := events[0]; !ev.At.Equal(at.Add(6*time.Minute)) || ev.Actor != "gm" || ev.Account != "player" || ev.ActorID != p.gm || ev.AccountID != p.player {
		t.Errorf("the newest event: %+v", ev)
	}
}

// TestAuditFailureFailsTheAction checks a change that cannot be recorded is
// not made.
func TestAuditFailureFailsTheAction(t *testing.T) {
	t.Parallel()
	st, conn, p := gamesStore(t)
	ctx := context.Background()
	run(t, conn, `DROP TABLE audit_event`)

	if _, err := st.CreateAccount(ctx, p.gm, Account{Username: "late"}, "pw"); err == nil {
		t.Error("an account was created without a record")
	}
	if err := st.SetAccountDisabled(ctx, p.gm, p.player, true); err == nil {
		t.Error("an account was disabled without a record")
	}
	if got := rows(t, conn, `SELECT username, disabled FROM account ORDER BY id`); !slices.Equal(got, []string{"gm|0", "player|0", "other|0"}) {
		t.Errorf("accounts after the changes that could not be recorded: %v", got)
	}
	if _, err := st.Authenticate(ctx, "gm", "wrong"); err == nil || errors.Is(err, ErrBadCredentials) {
		t.Errorf("a failed sign-in that could not be recorded: %v, want the failure to record", err)
	}
}
