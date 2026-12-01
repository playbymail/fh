// Package behaviour_test holds fh's behaviour suite (#60): the tests that
// define "plays very closely to the original" without comparing report bytes,
// so they survive deliberate rule changes and replace the byte-parity gates
// at cutover (#61).
//
// Every game here is set up and played by fh alone, from the species
// configuration in testdata/behaviour, so the suite needs neither the C
// engine nor testdata/cref. The games are four turns of fh's default orders
// and every hand-order scenario in testdata/scenarios. The suite has three
// parts:
//
//   - rules_test.go: exact state checks of the dice-free rules, with every
//     expected value in the table in expect_test.go;
//   - dice_test.go: statistical checks of the random outcomes over many
//     seeds, against the bounds in the same table file;
//   - invariants_test.go: checks that hold after every phase of every game,
//     run by every test that plays a phase.
//
// reference_test.go ties the committed inputs and the expected rates to the
// C reference data, when testdata/cref and the C engine are there.
package behaviour_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/playbymail/fh/internal/config"
	"github.com/playbymail/fh/internal/data/store"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// Paths of the committed inputs, relative to this package.
const (
	speciesConfig = "../../../testdata/behaviour/species.cfg"
	noOrdersNote  = "../../../tools/noorders.txt"
	scenariosDir  = "../../../testdata/scenarios"
)

// The game every game starts from is the one generate.sh sets up with the C
// engine: `create galaxy --species=9`, the home system templates, and the
// species of species.cfg at least six parsecs apart.
const (
	galaxySpecies = 9
	speciesRadius = 6
)

// defaultGame is the name of the game whose species play fh's default
// orders (`fh create orders`), the fh analogue of internal/game's turn
// pipeline.
const (
	defaultGame  = "default-orders"
	defaultTurns = 4
)

// game is one game the suite plays: a starting state and each turn's orders.
type game struct {
	name string
	// setup lists the `fh update` argument lists applied to the start state
	// before turn 1 (a scenario's setup.txt).
	setup [][]string
	// turns holds each turn's orders. A nil entry is a turn of default
	// orders, which fh creates at the start of the turn.
	turns []engine.Orders
}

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
	games := []game{loadGame(t, defaultGame)}
	entries, err := os.ReadDir(scenariosDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			games = append(games, loadGame(t, e.Name()))
		}
	}
	return games
}

// loadGame reads the named game's orders and setup: a scenario's from
// testdata/scenarios/<name>, where its turns are its t<K> directories, or
// the scenario directory itself for a one-turn scenario. The default-orders
// game has no files.
func loadGame(t *testing.T, name string) game {
	t.Helper()
	if name == defaultGame {
		return game{name: name, turns: make([]engine.Orders, defaultTurns)}
	}
	dir := filepath.Join(scenariosDir, name)
	g := game{name: name}
	for k := 1; ; k++ {
		td := filepath.Join(dir, fmt.Sprintf("t%d", k))
		if _, err := os.Stat(td); err != nil {
			break
		}
		g.turns = append(g.turns, readOrders(t, td))
	}
	if len(g.turns) == 0 {
		g.turns = append(g.turns, readOrders(t, dir))
	}
	if b, err := os.ReadFile(filepath.Join(dir, "setup.txt")); err == nil {
		for line := range strings.Lines(string(b)) {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			g.setup = append(g.setup, strings.Fields(line))
		}
	}
	return g
}

// readOrders reads the sp0X.ord files in dir, keyed by species number.
func readOrders(t *testing.T, dir string) engine.Orders {
	t.Helper()
	orders := engine.Orders{}
	for n := 1; n <= 4; n++ {
		b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("sp%02d.ord", n)))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		orders[n] = b
	}
	if len(orders) == 0 {
		t.Fatalf("%s: no order files", dir)
	}
	return orders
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

// setUp creates g's starting state in eng's game as a gamemaster does with
// fh: the galaxy, the home system templates and the species, then the
// game's setup.txt through `fh update species`.
func setUp(t *testing.T, eng *engine.Engine, g game) {
	t.Helper()
	ctx := t.Context()
	if _, err := eng.CreateGalaxy(ctx, engine.GalaxyOptions{Species: galaxySpecies}); err != nil {
		t.Fatal(err)
	}
	if err := eng.CreateHomeSystemTemplates(ctx); err != nil {
		t.Fatal(err)
	}
	cfgs, err := config.ReadSpecies(speciesConfig)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateSpecies(ctx, cfgs, speciesRadius); err != nil {
		t.Fatal(err)
	}
	for _, args := range g.setup {
		if len(args) < 2 || args[0] != "update" || args[1] != "species" {
			t.Fatalf("%s: setup %q: only `update species N ...` is supported", g.name, strings.Join(args, " "))
		}
		if _, err := eng.UpdateSpecies(ctx, args[2:]); err != nil {
			t.Fatalf("%s: setup %q: %v", g.name, strings.Join(args, " "), err)
		}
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
// phase through the store, as `fh run` does. After every phase it checks the
// invariants, then calls visit, if not nil, with the step. It returns the
// final state.
func play(t *testing.T, g game, visit func(step)) *model.World {
	t.Helper()
	ctx := t.Context()
	eng := newEngine(t, engine.DefaultSeed)
	setUp(t, eng, g)
	note, err := os.ReadFile(noOrdersNote)
	if err != nil {
		t.Fatal(err)
	}
	var before *model.World
	for k, orders := range g.turns {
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
				t.Fatalf("%s/t%d: %v", g.name, k+1, err)
			}
			after, err := eng.LoadWorld(ctx)
			if err != nil {
				t.Fatal(err)
			}
			s := step{game: g.name, turn: k + 1, phase: phase, before: before, after: after, orders: orders}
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
