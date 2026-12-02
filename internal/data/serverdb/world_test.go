package serverdb

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/playbymail/fh/internal/data/store"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/engine/behaviour"
	"github.com/playbymail/fh/internal/model"
	"zombiezen.com/go/sqlite"
)

// A WorldStore is the engine's store.
var _ store.Store = (*WorldStore)(nil)

// repoRoot is the root of the repository, relative to this package.
const repoRoot = "../../.."

// worldGame is a game in a private in-memory database, made the way the
// server will: a game row, its species rows, and turn 0 open.
type worldGame struct {
	db   *DB
	conn *sqlite.Conn // for the test's own statements
	id   int64
	gm   int64
}

// newWorldGame makes a game with numSpecies species rows, numbered from 1.
func newWorldGame(t *testing.T, numSpecies int) *worldGame {
	t.Helper()
	ctx := context.Background()
	db, err := OpenMemory("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	g := &worldGame{db: db}
	if g.gm, err = db.CreateAccount(ctx, NoAccount, Account{Username: "gm"}, "pw"); err != nil {
		t.Fatal(err)
	}
	if g.conn, err = db.pool.Take(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.pool.Put(g.conn) })
	g.id = insert(t, g.conn, "game", row{"state": "setup", "is_active": 1, "created_by": g.gm})
	for no := 1; no <= numSpecies; no++ {
		insert(t, g.conn, "species", row{"game_id": g.id, "species_no": no})
	}
	insert(t, g.conn, "turn", row{"game_id": g.id, "turn_no": 0})
	return g
}

// engine returns an engine on the game's world at a turn.
func (g *worldGame) engine(turn int) *engine.Engine {
	return engine.New(g.db.WorldStore(g.id, turn), fmt.Sprint(g.id))
}

// release releases the game's open turn and opens the next, which it
// returns.
func (g *worldGame) release(t *testing.T, turn int) int {
	t.Helper()
	run(t, g.conn, `UPDATE turn SET released_by = ?, released_at = '2026-12-04T00:00:00Z' WHERE game_id = ? AND turn_no = ?`, g.gm, g.id, turn)
	insert(t, g.conn, "turn", row{"game_id": g.id, "turn_no": turn + 1})
	return turn + 1
}

// turnRowCounts returns how many rows a turn has in each world table that
// has turns, leaving out the tables with none.
func (g *worldGame) turnRowCounts(t *testing.T, turn int) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, table := range worldTurnTables {
		if n := len(rows(t, g.conn, "SELECT 1 FROM "+table+" WHERE game_id = ? AND turn_no = ?", g.id, turn)); n > 0 {
			counts[table] = n
		}
	}
	return counts
}

// turnRows returns every row of a turn in the world tables that have turns.
func (g *worldGame) turnRows(t *testing.T, turn int) []string {
	t.Helper()
	var out []string
	for _, table := range worldTurnTables {
		for _, r := range rows(t, g.conn, "SELECT * FROM "+table+" WHERE game_id = ? AND turn_no = ?", g.id, turn) {
			out = append(out, table+"|"+r)
		}
	}
	slices.Sort(out)
	return out
}

// dumpWorld renders everything in a World as text, a line per thing, so two
// worlds can be compared and the first difference shown. The contact, ally,
// enemy and visit bits of species numbers with no species are left out: the
// server database does not keep them, and no rule reads them.
func dumpWorld(w *model.World) []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	known := func(bits [model.NumContactWords]uint32) []int {
		var nos []int
		for _, sp := range w.Species {
			if model.ContactBit(bits, sp.ID-1) {
				nos = append(nos, sp.ID)
			}
		}
		slices.Sort(nos)
		return nos
	}
	planet := func(p *model.Planet) model.Planet {
		c := *p
		c.System = nil
		return c
	}
	add("galaxy %+v", w.Galaxy)
	for _, s := range w.Systems {
		c := *s
		c.Planets, c.VisitedBy = nil, [model.NumContactWords]uint32{}
		add("system %+v visited by %v", c, known(s.VisitedBy))
		for _, p := range s.Planets {
			if p.System != s {
				add("planet %d of system %d %d %d belongs to another system", p.Orbit, s.X, s.Y, s.Z)
			}
			add("planet %d %d %d %+v", s.X, s.Y, s.Z, planet(p))
		}
	}
	for _, n := range slices.Sorted(maps.Keys(w.HomeSystemTemplates)) {
		for _, p := range w.HomeSystemTemplates[n] {
			add("template %d %+v", n, planet(p))
		}
	}
	for _, sp := range w.Species {
		c := *sp
		c.Namplas, c.Ships, c.Log = nil, nil, nil
		c.Contact, c.Ally, c.Enemy = [model.NumContactWords]uint32{}, [model.NumContactWords]uint32{}, [model.NumContactWords]uint32{}
		add("species %+v contact %v ally %v enemy %v", c, known(sp.Contact), known(sp.Ally), known(sp.Enemy))
		add("species %d log %q", sp.ID, sp.Log)
		for i, np := range sp.Namplas {
			c := *np
			c.Planet = nil
			if np.Planet != nil {
				add("species %d colony %d is on planet %d of %d %d %d", sp.ID, i, np.Planet.Orbit, np.Planet.System.X, np.Planet.System.Y, np.Planet.System.Z)
			}
			add("species %d colony %d %+v", sp.ID, i, c)
		}
		for i, sh := range sp.Ships {
			add("species %d ship %d %+v", sp.ID, i, *sh)
		}
	}
	for i, l := range w.Locations {
		add("location %d %+v", i, l)
	}
	for i, tr := range w.Transactions {
		add("transaction %d %+v", i, tr)
	}
	for _, n := range slices.Sorted(maps.Keys(w.Messages)) {
		add("message %d %q", n, w.Messages[n])
	}
	return out
}

// sameWorld fails the test unless two worlds are the same, and says where
// they first differ.
func sameWorld(t *testing.T, what string, got, want *model.World) {
	t.Helper()
	g, w := dumpWorld(got), dumpWorld(want)
	if slices.Equal(g, w) {
		return
	}
	for i := 0; i < len(g) || i < len(w); i++ {
		var a, b string
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Fatalf("%s: line %d of %d and %d differs:\n got %s\nwant %s", what, i+1, len(g), len(w), a, b)
		}
	}
}

// TestWorldStoreMatchesCommandLineStore plays every game of the behaviour
// suite twice, through the command line's SQLite store and through a
// WorldStore, and checks the two worlds are the same after setup and after
// every phase of every turn. The command line's game closes each turn with
// engine.CloseTurn; the server's releases the turn and opens the next, which
// starts with no log and no transactions (#78).
func TestWorldStoreMatchesCommandLineStore(t *testing.T) {
	games, err := behaviour.AllGames(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	if testing.Short() {
		games = games[:2]
	}
	note, err := behaviour.NoOrdersNote(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, game := range games {
		t.Run(game.Name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			cli, err := store.NewSQLiteStore(filepath.Join(t.TempDir(), "game.db"), false)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { cli.Close() })
			if err := cli.CreateGame(ctx, "cli", "cli"); err != nil {
				t.Fatal(err)
			}
			want := engine.New(cli, "cli")
			g := newWorldGame(t, 4)
			turn := 0
			got := g.engine(turn)

			// same compares the two games. The locations index is a turn's
			// alone in the server's database and is kept between turns by
			// the command line's store, so it is left out at the start of a
			// turn; the turn's first phase makes it again.
			same := func(what string, locations bool) {
				t.Helper()
				a, err := got.LoadWorld(ctx)
				if err != nil {
					t.Fatalf("%s: %v", what, err)
				}
				b, err := want.LoadWorld(ctx)
				if err != nil {
					t.Fatalf("%s: %v", what, err)
				}
				if !locations {
					a.Locations, b.Locations = nil, nil
				}
				sameWorld(t, what, a, b)
			}
			for _, eng := range []*engine.Engine{got, want} {
				if err := behaviour.SetUp(ctx, eng, game, repoRoot); err != nil {
					t.Fatal(err)
				}
			}
			same("after setup", true)

			for k, orders := range game.Turns {
				if err := want.CloseTurn(ctx); err != nil {
					t.Fatal(err)
				}
				turn = g.release(t, turn)
				got = g.engine(turn)
				same(fmt.Sprintf("at the start of turn %d", turn), false)
				if n := g.turnRowCounts(t, turn); len(n) != 0 {
					t.Fatalf("turn %d starts with rows of its own: %v", turn, n)
				}

				theirs := orders
				if orders == nil {
					all := func(int) bool { return true }
					if orders, err = got.CreateOrders(ctx, note, all); err != nil {
						t.Fatal(err)
					}
					if theirs, err = want.CreateOrders(ctx, note, all); err != nil {
						t.Fatal(err)
					}
					if !maps.EqualFunc(orders, theirs, func(a, b []byte) bool { return string(a) == string(b) }) {
						t.Fatalf("turn %d: the default orders differ", k+1)
					}
				}
				for _, phase := range engine.PhaseNames() {
					if err := got.RunPhase(ctx, phase, orders); err != nil {
						t.Fatal(err)
					}
					if err := want.RunPhase(ctx, phase, theirs); err != nil {
						t.Fatal(err)
					}
					same(fmt.Sprintf("turn %d after %s", turn, phase), true)
				}
				// The reports of the two are the same too. RenderReport
				// changes the World it is given, so each is rendered from a
				// fresh load.
				for sp := 1; sp <= 4; sp++ {
					a, err := got.RenderReport(ctx, sp, engine.ReportOptions{})
					if err != nil {
						t.Fatal(err)
					}
					b, err := want.RenderReport(ctx, sp, engine.ReportOptions{})
					if err != nil {
						t.Fatal(err)
					}
					if string(a) != string(b) {
						t.Errorf("turn %d: species %d's report differs between the stores", turn, sp)
					}
				}
			}

			// Every earlier turn still reads as it did: the state as of a
			// released turn has that turn's number.
			for past := 0; past < turn; past++ {
				w, err := g.engine(past).LoadWorld(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if w.Galaxy.TurnNumber != past {
					t.Errorf("the state as of turn %d has turn number %d", past, w.Galaxy.TurnNumber)
				}
			}
			if broken := rows(t, g.conn, `PRAGMA foreign_key_check`); len(broken) != 0 {
				t.Errorf("foreign key check: %v", broken)
			}
		})
	}
}

// playedGame returns a game set up as the behaviour suite's are, with turn 0
// released and the first turn of the named game played but not released, and
// the number of that open turn.
func playedGame(t *testing.T, name string) (*worldGame, int) {
	t.Helper()
	ctx := t.Context()
	game, err := behaviour.LoadGame(repoRoot, name)
	if err != nil {
		t.Fatal(err)
	}
	g := newWorldGame(t, 4)
	if err := behaviour.SetUp(ctx, g.engine(0), game, repoRoot); err != nil {
		t.Fatal(err)
	}
	turn := g.release(t, 0)
	for _, phase := range engine.PhaseNames() {
		if err := g.engine(turn).RunPhase(ctx, phase, game.Turns[0]); err != nil {
			t.Fatal(err)
		}
	}
	return g, turn
}

// TestWorldStoreWritesOnlyChanges checks a turn's rows are only what changed
// in it: saving a world that has not changed writes nothing, a turn of play
// writes far fewer rows than the world has, and saving the same world again
// writes the same rows.
func TestWorldStoreWritesOnlyChanges(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	game, err := behaviour.LoadGame(repoRoot, "jump")
	if err != nil {
		t.Fatal(err)
	}
	g := newWorldGame(t, 4)
	if err := behaviour.SetUp(ctx, g.engine(0), game, repoRoot); err != nil {
		t.Fatal(err)
	}
	setup := g.turnRowCounts(t, 0)
	if setup["world_planet"] < 100 || setup["world_planet_gas"] < 100 || setup["world_species"] != 4 || setup["world_species_log"] != 4 {
		t.Fatalf("setup wrote %v; want the whole world", setup)
	}
	turn := g.release(t, 0)
	ws := g.db.WorldStore(g.id, turn)

	w, err := ws.LoadWorld(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.IngestWorld(ctx, "", w); err != nil {
		t.Fatal(err)
	}
	if n := g.turnRowCounts(t, turn); len(n) != 0 {
		t.Errorf("saving an unchanged world wrote %v", n)
	}

	// Turn 1 gives every planet its economic efficiency, which setup leaves
	// at zero, so it is turn 2 that shows how little a turn writes.
	var played map[string]int
	for _, orders := range game.Turns {
		if turn == 2 {
			ws = g.db.WorldStore(g.id, turn)
		}
		for _, phase := range engine.PhaseNames() {
			if err := g.engine(turn).RunPhase(ctx, phase, orders); err != nil {
				t.Fatal(err)
			}
		}
		played = g.turnRowCounts(t, turn)
		if played["world_galaxy"] != 1 || played["world_species"] != 4 || played["world_ship"] == 0 {
			t.Errorf("turn %d wrote %v; want the galaxy's turn number, the species and their ships", turn, played)
		}
		for _, table := range []string{"world_planet_gas", "world_species_neutral_gas", "world_species_poison_gas"} {
			if played[table] != 0 {
				t.Errorf("turn %d wrote %d rows of %s, which it did not change", turn, played[table], table)
			}
		}
		if turn == 1 {
			turn = g.release(t, turn)
		}
	}
	total := 0
	for _, n := range played {
		total += n
	}
	if played["world_planet"] != 0 || total > 40 {
		t.Errorf("turn 2 wrote %d rows, %v; setup wrote %v, and little of that changed", total, played, setup)
	}

	before := g.turnRows(t, turn)
	if w, err = ws.LoadWorld(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := ws.IngestWorld(ctx, "", w); err != nil {
		t.Fatal(err)
	}
	if after := g.turnRows(t, turn); !slices.Equal(after, before) {
		t.Errorf("saving the turn's world again changed its rows: %d rows, then %d", len(before), len(after))
	}
	if got := g.turnRowCounts(t, 0); !maps.Equal(got, setup) {
		t.Errorf("turn 0's rows after two turns were played: %v, want %v", got, setup)
	}
}

// TestWorldStoreEndsWhatStops checks how a turn records that something
// stopped: an item used up is a row with quantity 0, a relation that ended is
// a row with is_active 0, and both read back as nothing.
func TestWorldStoreEndsWhatStops(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	g, turn := playedGame(t, "build")
	turn = g.release(t, turn)
	ws := g.db.WorldStore(g.id, turn)
	w, err := ws.LoadWorld(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	sp := w.SpeciesByNumber(1)
	home := sp.Namplas[0]
	if home.ItemQuantity[model.IU] == 0 {
		t.Fatal("the build scenario left species 1 no IUs at home")
	}
	home.ItemQuantity[model.IU] = 0
	model.SetSpeciesBit(&sp.Ally, 2)
	if err := ws.IngestWorld(ctx, "", w); err != nil {
		t.Fatal(err)
	}
	turn = g.release(t, turn)
	ws = g.db.WorldStore(g.id, turn)
	if w, err = ws.LoadWorld(ctx, ""); err != nil {
		t.Fatal(err)
	}
	sp = w.SpeciesByNumber(1)
	if !model.ContactBit(sp.Ally, 1) || sp.Namplas[0].ItemQuantity[model.IU] != 0 {
		t.Fatalf("the alliance or the empty stock did not carry into turn %d", turn)
	}
	sp.Ally = [model.NumContactWords]uint32{}
	if err := ws.IngestWorld(ctx, "", w); err != nil {
		t.Fatal(err)
	}
	if got, want := rows(t, g.conn, `SELECT turn_no, quantity FROM world_nampla_item i JOIN species s ON s.id = i.species_id
		WHERE i.game_id = ? AND s.species_no = 1 AND idx = 0 AND item = ? ORDER BY turn_no`, g.id, model.IU), []string{"1|20", "2|0"}; !slices.Equal(got, want) {
		t.Errorf("the home planet's IU rows: %v, want %v", got, want)
	}
	if got, want := rows(t, g.conn, `SELECT turn_no, is_active FROM world_species_ally WHERE game_id = ? ORDER BY turn_no`, g.id), []string{"2|1", "3|0"}; !slices.Equal(got, want) {
		t.Errorf("the alliance's rows: %v, want %v", got, want)
	}
	if w, err = ws.LoadWorld(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if model.ContactBit(w.SpeciesByNumber(1).Ally, 1) {
		t.Error("the alliance that ended reads back as holding")
	}
}

// TestWorldStoreReleasedTurn checks nothing writes to a released turn, and
// that it still reads.
func TestWorldStoreReleasedTurn(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	g, turn := playedGame(t, "build")
	ws := g.db.WorldStore(g.id, turn)
	want, err := ws.LoadWorld(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	before := g.turnRows(t, turn)
	g.release(t, turn)

	changed, err := ws.LoadWorld(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	changed.SpeciesByNumber(1).EconUnits += 1000
	if err := ws.IngestWorld(ctx, "", changed); !errors.Is(err, ErrTurnReleased) {
		t.Errorf("saving to a released turn: %v, want ErrTurnReleased", err)
	}
	if err := g.engine(turn).RunPhase(ctx, engine.PhaseLocations, nil); !errors.Is(err, ErrTurnReleased) {
		t.Errorf("running a phase on a released turn: %v, want ErrTurnReleased", err)
	}
	if after := g.turnRows(t, turn); !slices.Equal(after, before) {
		t.Error("the released turn's rows changed")
	}
	got, err := ws.LoadWorld(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	sameWorld(t, "the released turn", got, want)

	if _, err := g.db.WorldStore(g.id, 7).LoadWorld(ctx, ""); err == nil || !strings.Contains(err.Error(), "no turn 7") {
		t.Errorf("loading a turn the game does not have: %v", err)
	}
}

// TestWorldStoreDiscard checks discarding a turn's rows leaves the state as
// of that turn what it was at the turn before, less what belongs to a turn
// alone.
func TestWorldStoreDiscard(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	g, turn := playedGame(t, "build")
	released, err := g.db.WorldStore(g.id, turn-1).LoadWorld(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := deleteTurnRows(g.conn, g.id, turn); err != nil {
		t.Fatal(err)
	}
	got, err := g.db.WorldStore(g.id, turn).LoadWorld(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	engine.CloseTurn(released)
	released.Locations = nil
	sameWorld(t, "after the discard", got, released)
}

// TestWorldStoreNeedsSpeciesRows checks the store does not make a species
// row: a world with a species the game has no row for is refused, and
// nothing of it is saved.
func TestWorldStoreNeedsSpeciesRows(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	game, err := behaviour.LoadGame(repoRoot, "build")
	if err != nil {
		t.Fatal(err)
	}
	g := newWorldGame(t, 3) // the games have four species
	err = behaviour.SetUp(ctx, g.engine(0), game, repoRoot)
	if err == nil || !strings.Contains(err.Error(), "species 4") {
		t.Fatalf("setting up four species with three species rows: %v", err)
	}
	w, err := g.engine(0).LoadWorld(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Species) != 0 || len(w.Systems) == 0 {
		t.Errorf("after the refused save the game has %d species and %d stars; want the galaxy alone", len(w.Species), len(w.Systems))
	}
}

// TestWorldStoreFixedAfterSetup checks the stars cannot change after turn 0,
// and that setup can replace the galaxy during it.
func TestWorldStoreFixedAfterSetup(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	g := newWorldGame(t, 4)
	eng := g.engine(0)
	if _, err := eng.CreateGalaxy(ctx, engine.GalaxyOptions{Species: 9}); err != nil {
		t.Fatal(err)
	}
	first, err := eng.LoadWorld(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.WithSeed(7).CreateGalaxy(ctx, engine.GalaxyOptions{Species: 4}); err != nil {
		t.Fatal(err)
	}
	second, err := eng.LoadWorld(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Systems) >= len(first.Systems) || second.Galaxy.DNumSpecies != 4 {
		t.Errorf("the second galaxy has %d stars for %d species; the first had %d", len(second.Systems), second.Galaxy.DNumSpecies, len(first.Systems))
	}

	turn := g.release(t, 0)
	ws := g.db.WorldStore(g.id, turn)
	w, err := ws.LoadWorld(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	w.Systems[0].Color++
	if err := ws.IngestWorld(ctx, "", w); err == nil || !strings.Contains(err.Error(), "fixed after turn 0") {
		t.Errorf("changing a star after turn 0: %v", err)
	}
}
