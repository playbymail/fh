// Package behaviour_test holds fh's behaviour suite (#60): the tests that
// define "plays very closely to the original" without comparing report bytes,
// so they survive deliberate rule changes and replace the byte-parity gates
// at cutover (#61).
//
// Every game here is set up and played by fh alone, from the species
// configuration in testdata/behaviour. The games are four turns of fh's
// default orders and every hand-order scenario in testdata/scenarios. The
// suite has three parts:
//
//   - rules_test.go: exact state checks of the dice-free rules, with every
//     expected value in the table in expect_test.go;
//   - dice_test.go: statistical checks of the random outcomes over many
//     seeds, against the bounds in the same table file;
//   - invariants_test.go: checks that hold after every phase of every game,
//     run by every test that plays a phase.
package behaviour_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/playbymail/fh/internal/data/store"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/engine/behaviour"
	"github.com/playbymail/fh/internal/model"
)

// root is the root of the repository, relative to this package.
const root = "../../.."

// game is one game the suite plays.
type game = behaviour.Game

// step is one phase of one turn of a game, with the state before and after
// it.
type step struct {
	game          string
	turn          int // 1-based turn of the game, not the galaxy's turn number
	phase         string
	before, after *model.World
	orders        engine.Orders // the turn's orders
}

// String names the step for failure messages, e.g. "jump/t2 after jump".
func (s step) String() string {
	return fmt.Sprintf("%s/t%d after %s", s.game, s.turn, s.phase)
}

// allGames returns the default-orders game and every scenario under
// testdata/scenarios, in name order.
func allGames(t *testing.T) []game {
	t.Helper()
	games, err := behaviour.AllGames(root)
	if err != nil {
		t.Fatal(err)
	}
	return games
}

// loadGame reads the named game's orders and setup.
func loadGame(t *testing.T, name string) game {
	t.Helper()
	g, err := behaviour.LoadGame(root, name)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// newEngine returns an engine on a fresh, empty SQLite game.
func newEngine(t *testing.T, seed uint64) *engine.Engine {
	t.Helper()
	st, err := store.NewSQLiteStore(filepath.Join(t.TempDir(), "fh.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.CreateGame(t.Context(), "behaviour", "behaviour suite"); err != nil {
		t.Fatal(err)
	}
	return engine.New(st, "behaviour").WithSeed(seed)
}

// setUp creates g's starting state in eng's game.
func setUp(t *testing.T, eng *engine.Engine, g game) {
	t.Helper()
	if err := behaviour.SetUp(t.Context(), eng, g, root); err != nil {
		t.Fatal(err)
	}
}

// startWorld returns g's starting state.
func startWorld(t *testing.T, g game) *model.World {
	t.Helper()
	eng := newEngine(t, engine.DefaultSeed)
	setUp(t, eng, g)
	w, err := eng.LoadWorld(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// play runs every turn of g through fh with the default seed, phase by
// phase through the store, as `fh run` does, closing the turn before (setup)
// and between turns (#78). After every phase it checks the invariants, then
// calls visit, if not nil, with the step. It returns the final state.
func play(t *testing.T, g game, visit func(step)) *model.World {
	t.Helper()
	ctx := t.Context()
	eng := newEngine(t, engine.DefaultSeed)
	setUp(t, eng, g)
	note, err := behaviour.NoOrdersNote(root)
	if err != nil {
		t.Fatal(err)
	}
	var before *model.World
	for k, orders := range g.Turns {
		if err := eng.CloseTurn(ctx); err != nil {
			t.Fatal(err)
		}
		if orders == nil {
			if orders, err = eng.CreateOrders(ctx, note, func(int) bool { return true }); err != nil {
				t.Fatal(err)
			}
		}
		if before, err = eng.LoadWorld(ctx); err != nil {
			t.Fatal(err)
		}
		for _, phase := range engine.PhaseNames() {
			if err := eng.RunPhase(ctx, phase, orders); err != nil {
				t.Fatalf("%s/t%d: %v", g.Name, k+1, err)
			}
			after, err := eng.LoadWorld(ctx)
			if err != nil {
				t.Fatal(err)
			}
			s := step{game: g.Name, turn: k + 1, phase: phase, before: before, after: after, orders: orders}
			for _, msg := range checkInvariants(s) {
				t.Errorf("%s: invariant: %s", s, msg)
			}
			if visit != nil {
				visit(s)
			}
			before = after
		}
	}
	return before
}
