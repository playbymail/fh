package serverdb

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
)

// testNow is the time the game tests create things at.
var testNow = time.Date(2026, 12, 2, 15, 4, 5, 0, time.UTC)

// newGame creates a game named name for the account.
func newGame(t *testing.T, st *DB, name string, by int64) int64 {
	t.Helper()
	id, err := st.CreateGame(context.Background(), Game{Name: name}, by, testNow)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// stateOf returns the state the registry gives a game.
func stateOf(t *testing.T, st *DB, id int64) GameState {
	t.Helper()
	g, err := st.Game(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return g.State
}

// managerNames returns the usernames of a game's managers, in order.
func managerNames(g *Game) string {
	var names []string
	for _, a := range g.Managers {
		names = append(names, a.Username)
	}
	return strings.Join(names, " ")
}

// TestCreateGame checks what creating a game writes, what the registry reads
// back, and which games an account manages.
func TestCreateGame(t *testing.T) {
	t.Parallel()
	st, conn, p := gamesStore(t)
	ctx := context.Background()

	id, err := st.CreateGame(ctx, Game{Name: "  Delta ", Description: "A new frontier", TurnFrequency: "Weekly", HouseRules: "Standard"}, p.gm, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if got := rows(t, conn, `SELECT name, description, turn_frequency, house_rules, state, is_active, created_by, created_at FROM game WHERE id = ?`, id); !slices.Equal(got, []string{"Delta|A new frontier|Weekly|Standard|setup|1|" + strconv.FormatInt(p.gm, 10) + "|2026-12-02T15:04:05Z"}) {
		t.Errorf("game row: %v", got)
	}
	if got := rows(t, conn, `SELECT account_id, is_active FROM game_manager WHERE game_id = ?`, id); !slices.Equal(got, []string{strconv.FormatInt(p.gm, 10) + "|1"}) {
		t.Errorf("game_manager rows: %v", got)
	}
	if got := rows(t, conn, `SELECT turn_no, released_at IS NULL FROM turn WHERE game_id = ?`, id); !slices.Equal(got, []string{"0|1"}) {
		t.Errorf("turn rows: %v, want turn 0 open", got)
	}
	seed := rows(t, conn, `SELECT seed FROM game WHERE id = ?`, id)[0]
	if _, err := strconv.ParseUint(seed, 10, 64); err != nil {
		t.Errorf("seed %q is not a uint64 in decimal: %v", seed, err)
	}

	g, err := st.Game(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if g.Name != "Delta" || g.Description != "A new frontier" || g.TurnFrequency != "Weekly" || g.HouseRules != "Standard" ||
		g.State != GameSetup || !g.CreatedAt.Equal(testNow) || managerNames(g) != "gm" ||
		!g.HasOpenTurn || g.OpenTurn != 0 || g.HasReleasedTurn || !g.OrdersDueAt.IsZero() || g.HasGalaxy || g.Species != 0 {
		t.Errorf("game read back: %+v", g)
	}
	if !g.ManagedBy(p.gm) || g.ManagedBy(p.other) {
		t.Errorf("ManagedBy: gm %v, other %v", g.ManagedBy(p.gm), g.ManagedBy(p.other))
	}
	if _, err := st.Game(ctx, id+1); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("a game that does not exist: %v, want ErrNotExist", err)
	}

	// The registry reads the turns, the species the engine has made and
	// whether there are stars, and nothing else of the world.
	run(t, conn, `UPDATE turn SET released_by = ?, released_at = '2026-12-03T00:00:00Z' WHERE game_id = ?`, p.gm, id)
	insert(t, conn, "turn", row{"game_id": id, "turn_no": 1, "orders_due_at": "2026-12-13T18:00:00Z"})
	insert(t, conn, "species", row{"game_id": id, "species_no": 1})
	insert(t, conn, "species", row{"game_id": id}) // invited, with no species yet
	insert(t, conn, "world_system", row{"game_id": id, "x": 1, "y": 2, "z": 3})
	g, err = st.Game(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !g.HasOpenTurn || g.OpenTurn != 1 || !g.HasReleasedTurn || g.ReleasedTurn != 0 ||
		!g.OrdersDueAt.Equal(time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)) || !g.HasGalaxy || g.Species != 1 {
		t.Errorf("game after turn 0 is released: %+v", g)
	}

	// Each account's games, and every game.
	newGame(t, st, "Epsilon", p.other)
	list := func(games []*Game, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, g := range games {
			names = append(names, g.Name+"("+managerNames(g)+")")
		}
		return strings.Join(names, " ")
	}
	if got := list(st.ManagedGames(ctx, p.gm)); got != "Delta(gm)" {
		t.Errorf("gm manages %q", got)
	}
	if got := list(st.ManagedGames(ctx, p.other)); got != "Epsilon(other)" {
		t.Errorf("other manages %q", got)
	}
	if got := list(st.ManagedGames(ctx, p.player)); got != "" {
		t.Errorf("player manages %q", got)
	}
	if got := list(st.Games(ctx)); got != "Delta(gm) Epsilon(other)" {
		t.Errorf("every game: %q", got)
	}

	// A game needs a name, and its text has limits.
	for _, bad := range []Game{{Name: ""}, {Name: "   "}, {Name: strings.Repeat("x", MaxGameName+1)}} {
		if _, err := st.CreateGame(ctx, bad, p.gm, testNow); !errors.Is(err, ErrBadGameName) {
			t.Errorf("create game named %.10q: %v, want ErrBadGameName", bad.Name, err)
		}
	}
	if _, err := st.CreateGame(ctx, Game{Name: "Zeta", HouseRules: strings.Repeat("x", MaxGameText+1)}, p.gm, testNow); !errors.Is(err, ErrGameTextTooLong) {
		t.Errorf("long house rules: %v, want ErrGameTextTooLong", err)
	}
	if _, err := st.CreateGame(ctx, Game{Name: strings.Repeat("é", MaxGameName)}, p.gm, testNow); err != nil {
		t.Errorf("a name of %d characters: %v", MaxGameName, err)
	}
	if err := st.RenameGame(ctx, NoAccount, id, " Delta Two "); err != nil {
		t.Fatal(err)
	}
	if err := st.RenameGame(ctx, NoAccount, id, ""); !errors.Is(err, ErrBadGameName) {
		t.Errorf("rename to nothing: %v, want ErrBadGameName", err)
	}
	if g, _ := st.Game(ctx, id); g.Name != "Delta Two" {
		t.Errorf("name after renaming: %q", g.Name)
	}
}

// TestGameStateChanges checks every pair of states: a change the table
// allows works, and one it does not is refused and changes nothing.
func TestGameStateChanges(t *testing.T) {
	t.Parallel()
	st, conn, p := gamesStore(t)
	ctx := context.Background()

	// allowed is the table as #84 has it, written out apart from the code's.
	allowed := map[string]bool{
		"setup>recruiting": true, "setup>deleted": true,
		"recruiting>setup": true, "recruiting>active": true, "recruiting>deleted": true,
		"active>paused": true, "active>ended": true,
		"paused>active": true, "paused>ended": true,
		"ended>archived": true, "ended>deleted": true,
		"archived>deleted": true,
	}
	states := []GameState{"setup", "recruiting", "active", "paused", "ended", "archived", "deleted"}
	if !slices.Equal(GameStates(), states) {
		t.Fatalf("GameStates() = %v, want %v", GameStates(), states)
	}
	// put puts a game in a state without going through the table.
	put := func(id int64, state GameState) {
		t.Helper()
		if state == GameDeleted {
			run(t, conn, `UPDATE game SET state = 'ended', is_active = 0 WHERE id = ?`, id)
		} else {
			run(t, conn, `UPDATE game SET state = ?, is_active = 1 WHERE id = ?`, string(state), id)
		}
	}
	works := 0
	for _, from := range states {
		for _, to := range append(slices.Clone(states), "", "launched") {
			id := newGame(t, st, string(from+">"+to), p.gm)
			put(id, from)
			err := st.SetGameState(ctx, NoAccount, id, to)
			want := allowed[string(from+">"+to)]
			if want != from.CanBecome(to) {
				t.Errorf("%s.CanBecome(%s) = %v, want %v", from, to, from.CanBecome(to), want)
			}
			switch {
			case want && err != nil:
				t.Errorf("%s to %s: %v", from, to, err)
			case want:
				works++
				if got := stateOf(t, st, id); got != to {
					t.Errorf("%s to %s: the game is %s", from, to, got)
				}
			case !errors.Is(err, ErrGameStateChange):
				t.Errorf("%s to %s: %v, want ErrGameStateChange", from, to, err)
			default:
				if got := stateOf(t, st, id); got != from {
					t.Errorf("%s to %s was refused but the game is %s", from, to, got)
				}
			}
		}
	}
	if works != len(allowed) {
		t.Errorf("%d changes worked, want %d", works, len(allowed))
	}

	// Deleting keeps the rows and the state the game was deleted from.
	id := newGame(t, st, "kept", p.gm)
	if err := st.SetGameState(ctx, NoAccount, id, GameDeleted); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, conn, `SELECT state, is_active FROM game WHERE id = ?`, id); !slices.Equal(got, []string{"setup|0"}) {
		t.Errorf("deleted game's row: %v", got)
	}
	if err := st.SetGameState(ctx, NoAccount, id+1000, GameRecruiting); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("a game that does not exist: %v, want ErrNotExist", err)
	}
}

// TestGamesDoNotAffectEachOther checks that everything the registry can do to
// one game, removing it included, leaves every row of another game as it
// was, in every table of the games migration.
func TestGamesDoNotAffectEachOther(t *testing.T) {
	t.Parallel()
	st, conn, p := gamesStore(t)
	ctx := context.Background()
	first, second := seedGame(t, conn, p), seedGame(t, conn, p)

	tables := gameTables(t, conn)
	before := map[string][]string{}
	for _, table := range tables {
		before[table] = gameRows(t, conn, table, second.id)
		if len(gameRows(t, conn, table, first.id)) == 0 || len(before[table]) == 0 {
			t.Fatalf("seedGame left %s empty: it must fill every table for this test to cover it", table)
		}
	}
	unchanged := func(after string) {
		t.Helper()
		for _, table := range tables {
			if got := gameRows(t, conn, table, second.id); !slices.Equal(got, before[table]) {
				t.Errorf("%s of the second game after %s:\n got %v\nwant %v", table, after, got, before[table])
			}
		}
	}
	step := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		unchanged(what)
	}

	// seedGame's games are active with turn 1 open and one manager.
	step("renaming", st.RenameGame(ctx, NoAccount, first.id, "Renamed"))
	step("setting the deadline", st.SetOrdersDue(ctx, NoAccount, first.id, testNow))
	step("adding a manager", st.AddGameManager(ctx, NoAccount, first.id, p.gm, testNow))
	run(t, conn, `UPDATE species_player SET is_active = 0 WHERE game_id = ?`, first.id) // no one plays, so anyone can manage
	step("adding a second manager", st.AddGameManager(ctx, NoAccount, first.id, p.other, testNow))
	step("removing a manager", st.RemoveGameManager(ctx, NoAccount, first.id, p.gm))
	step("pausing", st.SetGameState(ctx, NoAccount, first.id, GamePaused))
	step("ending", st.SetGameState(ctx, NoAccount, first.id, GameEnded))
	if err := st.RemoveGame(ctx, NoAccount, first.id); !errors.Is(err, ErrGameNotDeleted) {
		t.Errorf("removing a game that is not deleted: %v, want ErrGameNotDeleted", err)
	}
	unchanged("a refused removal")
	for _, table := range tables {
		if len(gameRows(t, conn, table, first.id)) == 0 {
			t.Errorf("a refused removal emptied %s of the first game", table)
		}
	}
	step("deleting", st.SetGameState(ctx, NoAccount, first.id, GameDeleted))
	step("removing", st.RemoveGame(ctx, NoAccount, first.id))

	for _, table := range tables {
		if left := gameRows(t, conn, table, first.id); len(left) != 0 {
			t.Errorf("%s still has rows of the removed game: %v", table, left)
		}
	}
	if got := rows(t, conn, `SELECT username FROM account ORDER BY id`); !slices.Equal(got, []string{"gm", "player", "other"}) {
		t.Errorf("accounts after removing a game: %v", got)
	}
	if broken := rows(t, conn, `PRAGMA foreign_key_check`); len(broken) != 0 {
		t.Errorf("foreign key check: %v", broken)
	}
	if _, err := st.Game(ctx, first.id); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("the removed game: %v, want ErrNotExist", err)
	}
	if err := st.RemoveGame(ctx, NoAccount, first.id); !errors.Is(err, ErrGameNotDeleted) {
		t.Errorf("removing it again: %v, want ErrGameNotDeleted", err)
	}
	// An ID is never given to a second game.
	if id := newGame(t, st, "later", p.gm); id <= second.id {
		t.Errorf("a game made after one was removed has ID %d, not after %d", id, second.id)
	}
}

// TestGameManagers checks giving and taking the right to run a game.
func TestGameManagers(t *testing.T) {
	t.Parallel()
	st, conn, p := gamesStore(t)
	ctx := context.Background()
	id := newGame(t, st, "Delta", p.gm)
	names := func() string {
		t.Helper()
		g, err := st.Game(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return managerNames(g)
	}

	if err := st.RemoveGameManager(ctx, NoAccount, id, p.gm); !errors.Is(err, ErrLastGameManager) {
		t.Errorf("removing the only manager: %v, want ErrLastGameManager", err)
	}
	if err := st.RemoveGameManager(ctx, NoAccount, id, p.other); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("removing an account that is not a manager: %v, want ErrNotExist", err)
	}
	later := testNow.Add(time.Hour)
	if err := st.AddGameManager(ctx, NoAccount, id, p.other, later); err != nil {
		t.Fatal(err)
	}
	if err := st.AddGameManager(ctx, NoAccount, id, p.other, later.Add(time.Hour)); err != nil { // already one: nothing changes
		t.Fatal(err)
	}
	if got := names(); got != "gm other" {
		t.Errorf("managers after adding one: %q", got)
	}
	if got := rows(t, conn, `SELECT created_at FROM game_manager WHERE game_id = ? AND account_id = ?`, id, p.other); !slices.Equal(got, []string{"2026-12-02T16:04:05Z"}) {
		t.Errorf("adding a manager twice changed its row: %v", got)
	}

	// The first manager hands the game over. The row is kept, inactive.
	if err := st.RemoveGameManager(ctx, NoAccount, id, p.gm); err != nil {
		t.Fatal(err)
	}
	if got := names(); got != "other" {
		t.Errorf("managers after the handover: %q", got)
	}
	if got := rows(t, conn, `SELECT account_id, is_active FROM game_manager WHERE game_id = ? ORDER BY account_id`, id); len(got) != 2 {
		t.Errorf("game_manager rows after the handover: %v, want both kept", got)
	}
	if games, _ := st.ManagedGames(ctx, p.gm); len(games) != 0 {
		t.Errorf("the old manager still manages %d games", len(games))
	}
	if err := st.RemoveGameManager(ctx, NoAccount, id, p.gm); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("removing a manager twice: %v, want ErrNotExist", err)
	}
	// Given the right again, the account is the newest manager.
	if err := st.AddGameManager(ctx, NoAccount, id, p.gm, later.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := names(); got != "other gm" {
		t.Errorf("managers after giving the right back: %q", got)
	}

	// An account that plays in the game cannot manage it; one that plays in
	// another game, or no longer plays, can.
	elsewhere := newGame(t, st, "Epsilon", p.gm)
	species := insert(t, conn, "species", row{"game_id": id})
	insert(t, conn, "species_player", row{"game_id": id, "species_id": species, "turn_no": 0, "account_id": p.player, "state": "invited", "is_active": 1})
	if err := st.AddGameManager(ctx, NoAccount, id, p.player, later); !errors.Is(err, ErrGameManagerPlays) {
		t.Errorf("a player as manager: %v, want ErrGameManagerPlays", err)
	}
	if err := st.AddGameManager(ctx, NoAccount, elsewhere, p.player, later); err != nil {
		t.Errorf("a player of another game as manager: %v", err)
	}
	run(t, conn, `UPDATE species_player SET is_active = 0 WHERE game_id = ?`, id)
	if err := st.AddGameManager(ctx, NoAccount, id, p.player, later); err != nil {
		t.Errorf("an account that no longer plays as manager: %v", err)
	}
}

// TestIsGamePlayer checks who plays in a game is read from the latest row of
// each species.
func TestIsGamePlayer(t *testing.T) {
	t.Parallel()
	conn, p := gamesDB(t)
	g, other := seedGame(t, conn, p), seedGame(t, conn, p)
	plays := func(game, account int64) bool {
		t.Helper()
		ok, err := isGamePlayer(conn, game, account)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	// seedGame: player plays species 1 and other plays species 2, from turn 0.
	if !plays(g.id, p.player) || !plays(g.id, p.other) || plays(g.id, p.gm) {
		t.Errorf("players of the seeded game: player %v, other %v, gm %v", plays(g.id, p.player), plays(g.id, p.other), plays(g.id, p.gm))
	}
	// From turn 1 species 1 passes to the gm account, and no one plays
	// species 2.
	insert(t, conn, "species_player", row{"game_id": g.id, "species_id": g.species1, "turn_no": 1, "account_id": p.gm, "is_active": 1})
	insert(t, conn, "species_player", row{"game_id": g.id, "species_id": g.species2, "turn_no": 1, "account_id": p.other, "is_active": 0})
	if plays(g.id, p.player) || plays(g.id, p.other) || !plays(g.id, p.gm) {
		t.Errorf("players after the handover: player %v, other %v, gm %v", plays(g.id, p.player), plays(g.id, p.other), plays(g.id, p.gm))
	}
	if !plays(other.id, p.player) || plays(other.id, p.gm) {
		t.Error("the handover changed who plays in another game")
	}
}

// TestOrdersDue checks the orders deadline belongs to an open turn that
// collects orders.
func TestOrdersDue(t *testing.T) {
	t.Parallel()
	st, conn, p := gamesStore(t)
	ctx := context.Background()
	due := time.Date(2026, 12, 13, 18, 0, 0, 0, time.FixedZone("EST", -5*3600))

	setup := newGame(t, st, "Delta", p.gm)
	if err := st.SetOrdersDue(ctx, NoAccount, setup, due); !errors.Is(err, ErrNoOrdersTurn) {
		t.Errorf("a deadline during turn 0: %v, want ErrNoOrdersTurn", err)
	}

	g := seedGame(t, conn, p) // active, turn 0 released, turn 1 open
	dueAt := func() []string {
		t.Helper()
		return rows(t, conn, `SELECT turn_no, orders_due_at FROM turn WHERE game_id = ? ORDER BY turn_no`, g.id)
	}
	if err := st.SetOrdersDue(ctx, NoAccount, g.id, due); err != nil {
		t.Fatal(err)
	}
	if got := dueAt(); !slices.Equal(got, []string{"0|NULL", "1|2026-12-13T23:00:00Z"}) {
		t.Errorf("turns after setting the deadline: %v", got)
	}
	if game, _ := st.Game(ctx, g.id); !game.OrdersDueAt.Equal(due) || !game.CollectsOrders() {
		t.Errorf("deadline read back: %v, collects orders %v", game.OrdersDueAt, game.CollectsOrders())
	}
	if err := st.SetOrdersDue(ctx, NoAccount, g.id, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got := dueAt(); !slices.Equal(got, []string{"0|NULL", "1|NULL"}) {
		t.Errorf("turns after clearing the deadline: %v", got)
	}

	// A paused game still has its deadline; an ended one has none to set.
	if err := st.SetGameState(ctx, NoAccount, g.id, GamePaused); err != nil {
		t.Fatal(err)
	}
	if err := st.SetOrdersDue(ctx, NoAccount, g.id, due); err != nil {
		t.Errorf("a deadline for a paused game: %v", err)
	}
	if err := st.SetGameState(ctx, NoAccount, g.id, GameEnded); err != nil {
		t.Fatal(err)
	}
	if err := st.SetOrdersDue(ctx, NoAccount, g.id, time.Time{}); !errors.Is(err, ErrNoOrdersTurn) {
		t.Errorf("a deadline for an ended game: %v, want ErrNoOrdersTurn", err)
	}
	if got := dueAt(); !slices.Equal(got, []string{"0|NULL", "1|2026-12-13T23:00:00Z"}) {
		t.Errorf("turns after a refused deadline: %v", got)
	}
}

// TestAuditGames checks each change to a game leaves one event with the
// account that made it, a change that changes nothing leaves none, and a
// change that cannot be recorded is not made.
func TestAuditGames(t *testing.T) {
	t.Parallel()
	st, conn, p := gamesStore(t)
	ctx := context.Background()
	do := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	run(t, conn, `DELETE FROM audit_event`) // the three accounts gamesStore made

	id := newGame(t, st, "Delta", p.gm)
	do("rename", st.RenameGame(ctx, p.gm, id, "Delta Two"))
	do("rename to the same name", st.RenameGame(ctx, p.gm, id, " Delta Two "))
	do("add a gamemaster", st.AddGameManager(ctx, p.gm, id, p.other, testNow))
	do("add them again", st.AddGameManager(ctx, p.gm, id, p.other, testNow))
	do("remove a gamemaster", st.RemoveGameManager(ctx, p.other, id, p.gm))
	do("open recruiting", st.SetGameState(ctx, p.other, id, GameRecruiting))
	// Launch as #87 will, so the game collects orders.
	do("launch", st.SetGameState(ctx, p.other, id, GameActive))
	run(t, conn, `UPDATE turn SET released_by = ?, released_at = '2026-12-03T00:00:00Z' WHERE game_id = ?`, p.other, id)
	insert(t, conn, "turn", row{"game_id": id, "turn_no": 1})
	due := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	do("set the deadline", st.SetOrdersDue(ctx, p.other, id, due))
	do("set the same deadline", st.SetOrdersDue(ctx, p.other, id, due))
	do("clear the deadline", st.SetOrdersDue(ctx, p.other, id, time.Time{}))
	do("clear it again", st.SetOrdersDue(ctx, p.other, id, time.Time{}))
	do("end", st.SetGameState(ctx, p.other, id, GameEnded))
	// Refused changes are not recorded.
	if err := st.SetGameState(ctx, p.other, id, GameActive); !errors.Is(err, ErrGameStateChange) {
		t.Fatalf("resuming an ended game: %v", err)
	}
	if err := st.RemoveGameManager(ctx, p.other, id, p.other); !errors.Is(err, ErrLastGameManager) {
		t.Fatalf("removing the only gamemaster: %v", err)
	}
	if err := st.RemoveGame(ctx, p.other, id); !errors.Is(err, ErrGameNotDeleted) {
		t.Fatalf("removing a game that is not deleted: %v", err)
	}
	do("delete", st.SetGameState(ctx, p.other, id, GameDeleted))

	sameLines(t, "the audit log before the removal", auditLines(t, st), []string{
		"game.created|gm||Delta Two|Delta",
		`game.renamed|gm||Delta Two|"Delta" to "Delta Two"`,
		"game.gamemaster-added|gm|other|Delta Two|",
		"game.gamemaster-removed|other|gm|Delta Two|",
		"game.state-changed|other||Delta Two|setup to recruiting",
		"game.state-changed|other||Delta Two|recruiting to active",
		"game.orders-due|other||Delta Two|turn 1: 2026-12-13T18:00:00Z",
		"game.orders-due|other||Delta Two|turn 1: cleared",
		"game.state-changed|other||Delta Two|active to ended",
		"game.deleted|other||Delta Two|from ended",
	})
	if got := rows(t, conn, `SELECT occurred_at FROM audit_event WHERE action IN ('game.created', 'game.gamemaster-added')`); !slices.Equal(got, []string{"2026-12-02T15:04:05Z", "2026-12-02T15:04:05Z"}) {
		t.Errorf("the events of changes made at a given time: %v", got)
	}

	// The log outlives the game's rows, and the removal keeps its name.
	do("remove", st.RemoveGame(ctx, p.other, id))
	got := auditLines(t, st)
	want := fmt.Sprintf("game.removed|other||#%d|Delta Two", id)
	if len(got) != 11 || got[10] != want || got[0] != fmt.Sprintf("game.created|gm||#%d|Delta", id) {
		t.Errorf("the audit log after the removal: %d events, the first %q and the last %q, want the last %q", len(got), got[0], got[len(got)-1], want)
	}

	// A change that cannot be recorded is not made.
	kept := newGame(t, st, "Kept", p.gm)
	run(t, conn, `DROP TABLE audit_event`)
	if _, err := st.CreateGame(ctx, Game{Name: "Late"}, p.gm, testNow); err == nil {
		t.Error("a game was created without a record")
	}
	for what, err := range map[string]error{
		"rename":           st.RenameGame(ctx, p.gm, kept, "Changed"),
		"state":            st.SetGameState(ctx, p.gm, kept, GameRecruiting),
		"delete":           st.SetGameState(ctx, p.gm, kept, GameDeleted),
		"add a gamemaster": st.AddGameManager(ctx, p.gm, kept, p.other, testNow),
		"transfer":         st.TransferGame(ctx, p.gm, kept, p.gm, p.other, testNow),
	} {
		if err == nil {
			t.Errorf("%s was done without a record", what)
		}
	}
	if got := rows(t, conn, `SELECT name, state, is_active FROM game`); !slices.Equal(got, []string{"Kept|setup|1"}) {
		t.Errorf("games after the changes that could not be recorded: %v", got)
	}
	if got := rows(t, conn, `SELECT account_id, is_active FROM game_manager WHERE game_id = ?`, kept); !slices.Equal(got, []string{strconv.FormatInt(p.gm, 10) + "|1"}) {
		t.Errorf("gamemasters after the changes that could not be recorded: %v", got)
	}
}

// TestJoinGameAsAdministrator checks the one way the administrator role
// leads into a game, and its record.
func TestJoinGameAsAdministrator(t *testing.T) {
	t.Parallel()
	st, conn, p := gamesStore(t)
	ctx := context.Background()
	root, err := st.CreateAccount(ctx, NoAccount, Account{Username: "root", Administrator: true}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	id := newGame(t, st, "Delta", p.gm)
	other := newGame(t, st, "Epsilon", p.gm)
	run(t, conn, `DELETE FROM audit_event`)

	// Only an enabled administrator, and only into a game that can be opened.
	if err := st.JoinGameAsAdministrator(ctx, p.other, id, testNow); !errors.Is(err, ErrNotAdministrator) {
		t.Errorf("an account holder taking a game: %v, want ErrNotAdministrator", err)
	}
	if err := st.JoinGameAsAdministrator(ctx, root, id+100, testNow); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("taking a game that does not exist: %v, want ErrNotExist", err)
	}
	if err := st.SetGameState(ctx, NoAccount, other, GameDeleted); err != nil {
		t.Fatal(err)
	}
	if err := st.JoinGameAsAdministrator(ctx, root, other, testNow); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("taking a deleted game: %v, want ErrNotExist", err)
	}
	species := insert(t, conn, "species", row{"game_id": id})
	insert(t, conn, "species_player", row{"game_id": id, "species_id": species, "turn_no": 0, "account_id": root, "state": "accepted", "is_active": 1})
	if err := st.JoinGameAsAdministrator(ctx, root, id, testNow); !errors.Is(err, ErrGameManagerPlays) {
		t.Errorf("an administrator who plays in the game taking it: %v, want ErrGameManagerPlays", err)
	}
	run(t, conn, `DELETE FROM audit_event`)
	if g, _ := st.Game(ctx, id); g.ManagedBy(root) {
		t.Fatal("a refused takeover made the administrator a gamemaster")
	}

	run(t, conn, `UPDATE species_player SET is_active = 0 WHERE game_id = ?`, id)
	for range 2 { // the second changes and records nothing
		if err := st.JoinGameAsAdministrator(ctx, root, id, testNow); err != nil {
			t.Fatal(err)
		}
	}
	if g, _ := st.Game(ctx, id); managerNames(g) != "gm root" {
		t.Errorf("gamemasters after the takeover: %q", managerNames(g))
	}
	sameLines(t, "the audit log", auditLines(t, st), []string{"game.administrator-joined|root|root|Delta|"})
}

// TestTransferGame checks passing a game from one manager to another
// account, and the games each gamemaster manages.
func TestTransferGame(t *testing.T) {
	t.Parallel()
	st, conn, p := gamesStore(t)
	ctx := context.Background()
	run(t, conn, `UPDATE account SET gamemaster = 1 WHERE id IN (?, ?)`, p.gm, p.other)
	delta, epsilon := newGame(t, st, "Delta", p.gm), newGame(t, st, "Epsilon", p.gm)
	gone := newGame(t, st, "Gone", p.gm)
	if err := st.SetGameState(ctx, NoAccount, gone, GameDeleted); err != nil {
		t.Fatal(err)
	}
	run(t, conn, `DELETE FROM audit_event`)
	counts := func() string {
		t.Helper()
		gms, err := st.Gamemasters(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, g := range gms {
			out = append(out, fmt.Sprintf("%s:%d", g.Account.Username, g.Games))
		}
		return strings.Join(out, " ")
	}
	// Deleted games are not counted, and only accounts with the role are listed.
	if got := counts(); got != "gm:2 other:0" {
		t.Errorf("games managed before the transfers: %q", got)
	}

	for what, c := range map[string]struct {
		game, from, to int64
		want           error
	}{
		"from an account that is not its manager": {delta, p.other, p.player, cerrs.ErrNotExist},
		"a deleted game":             {gone, p.gm, p.other, cerrs.ErrNotExist},
		"a game that does not exist": {gone + 100, p.gm, p.other, cerrs.ErrNotExist},
	} {
		if err := st.TransferGame(ctx, p.player, c.game, c.from, c.to, testNow); !errors.Is(err, c.want) {
			t.Errorf("transferring %s: %v, want %v", what, err, c.want)
		}
	}
	species := insert(t, conn, "species", row{"game_id": delta})
	insert(t, conn, "species_player", row{"game_id": delta, "species_id": species, "turn_no": 0, "account_id": p.player, "state": "accepted", "is_active": 1})
	if err := st.TransferGame(ctx, p.player, delta, p.gm, p.player, testNow); !errors.Is(err, ErrGameManagerPlays) {
		t.Errorf("transferring to a player of the game: %v, want ErrGameManagerPlays", err)
	}
	if err := st.TransferGame(ctx, p.player, delta, p.gm, p.gm, testNow); err != nil {
		t.Errorf("transferring to the manager itself: %v", err)
	}
	if g, _ := st.Game(ctx, delta); managerNames(g) != "gm" || len(auditLines(t, st)) != 0 {
		t.Fatalf("after the refused transfers: gamemasters %q, events %v", managerNames(g), auditLines(t, st))
	}

	// The transfer is one step, and leaves the game's other managers and the
	// account's other games alone.
	if err := st.AddGameManager(ctx, NoAccount, delta, p.player, testNow); !errors.Is(err, ErrGameManagerPlays) {
		t.Fatal(err)
	}
	run(t, conn, `UPDATE species_player SET is_active = 0 WHERE game_id = ?`, delta)
	if err := st.AddGameManager(ctx, NoAccount, delta, p.player, testNow); err != nil {
		t.Fatal(err)
	}
	run(t, conn, `DELETE FROM audit_event`)
	if err := st.TransferGame(ctx, p.player, delta, p.gm, p.other, testNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if g, _ := st.Game(ctx, delta); managerNames(g) != "player other" {
		t.Errorf("Delta's gamemasters after the transfer: %q", managerNames(g))
	}
	if g, _ := st.Game(ctx, epsilon); managerNames(g) != "gm" {
		t.Errorf("Epsilon's gamemasters after Delta's transfer: %q", managerNames(g))
	}
	if got := counts(); got != "gm:1 other:1" {
		t.Errorf("games managed after the transfer: %q", got)
	}
	// To an account that already manages the game, the manager only leaves.
	if err := st.TransferGame(ctx, p.player, delta, p.player, p.other, testNow.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if g, _ := st.Game(ctx, delta); managerNames(g) != "other" {
		t.Errorf("Delta's gamemasters after the second transfer: %q", managerNames(g))
	}
	// An account that no longer manages the game has nothing to transfer.
	if err := st.TransferGame(ctx, p.player, delta, p.gm, p.player, testNow.Add(3*time.Hour)); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("transferring from an account that no longer manages the game: %v, want ErrNotExist", err)
	}
	if g, _ := st.Game(ctx, delta); managerNames(g) != "other" {
		t.Errorf("Delta's gamemasters after the refused transfer: %q", managerNames(g))
	}
	sameLines(t, "the audit log", auditLines(t, st), []string{
		"game.transferred|player|other|Delta|from gm",
		"game.transferred|player|other|Delta|from player",
	})
}
