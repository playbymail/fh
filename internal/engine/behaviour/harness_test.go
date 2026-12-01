// Package behaviour_test holds fh's behaviour suite (#60): the tests that
// define "plays very closely to the original" without comparing report bytes,
// so they survive deliberate rule changes and replace the byte-parity gates
// at cutover (#61).
//
// Every game here starts from committed state in testdata/behaviour (copied
// from the C reference data by tools/behaviour-fixtures.sh) and runs through
// fh alone, so the suite needs neither the C engine nor testdata/cref. The
// games are the four default-orders turns and every hand-order scenario in
// testdata/scenarios. The suite has three parts:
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
	"strconv"
	"strings"
	"testing"

	"github.com/playbymail/fh/internal/data/store"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// Paths of the committed inputs, relative to this package.
const (
	startDir      = "../../../testdata/behaviour/start"
	defaultOrders = "../../../testdata/behaviour/default-orders"
	scenariosDir  = "../../../testdata/scenarios"
)

// defaultGame is the name of the game that runs the orders fhc's `create
// orders` wrote, the fh analogue of internal/game's turn pipeline.
const defaultGame = "default-orders"

// game is one game the suite plays: a starting state and each turn's orders.
type game struct {
	name string
	// setup lists the `fh update` argument lists applied to the start state
	// before turn 1 (a scenario's setup.txt).
	setup [][]string
	turns []engine.Orders
}

// step is one phase of one turn of a game, with the state before and after
// it.
type step struct {
	game          string
	turn          int // 1-based turn of the game, not the galaxy's turn number
	phase         string
	before, after *model.World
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

// loadGame reads the named game's orders and setup: the default-orders game
// from testdata/behaviour/default-orders, a scenario from
// testdata/scenarios/<name>. A scenario's turns are its t<K> directories, or
// the scenario directory itself for a one-turn scenario.
func loadGame(t *testing.T, name string) game {
	t.Helper()
	dir := filepath.Join(scenariosDir, name)
	if name == defaultGame {
		dir = defaultOrders
	}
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

// startWorld returns the committed start state with the game's setup
// applied.
func startWorld(t *testing.T, g game) *model.World {
	t.Helper()
	w, err := engine.LoadWorldFromDir(startDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range g.setup {
		if err := applyUpdate(w, args); err != nil {
			t.Fatalf("%s: setup %q: %v", g.name, strings.Join(args, " "), err)
		}
	}
	return w
}

// applyUpdate applies one `fh update species N <field> <value>...` command,
// the only kind a scenario's setup.txt uses: it sets tech levels (bi gv ls
// ma mi ml) and economic units (eu), as fhc's update command does.
func applyUpdate(w *model.World, args []string) error {
	if len(args) < 3 || args[0] != "update" || args[1] != "species" {
		return fmt.Errorf("only `update species N ...` is supported")
	}
	n, err := strconv.Atoi(args[2])
	if err != nil {
		return err
	}
	sp := w.SpeciesByNumber(n)
	if sp == nil {
		return fmt.Errorf("no species %d", n)
	}
	techs := map[string]int{"mi": model.MI, "ma": model.MA, "ml": model.ML, "gv": model.GV, "ls": model.LS, "bi": model.BI}
	rest := args[3:]
	for len(rest) > 0 {
		if len(rest) < 2 {
			return fmt.Errorf("%s has no value", rest[0])
		}
		v, err := strconv.Atoi(rest[1])
		if err != nil || v < 0 {
			return fmt.Errorf("bad value %q for %s", rest[1], rest[0])
		}
		if i, ok := techs[rest[0]]; ok {
			sp.TechLevel[i] = v
		} else if rest[0] == "eu" {
			sp.EconUnits = v
		} else {
			return fmt.Errorf("unknown field %s", rest[0])
		}
		rest = rest[2:]
	}
	return nil
}

// newEngine returns an engine on a fresh SQLite store holding w.
func newEngine(t *testing.T, w *model.World, seed uint64) *engine.Engine {
	t.Helper()
	st, err := store.NewSQLiteStore(filepath.Join(t.TempDir(), "fh.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.CreateGame(t.Context(), "behaviour", "behaviour suite"); err != nil {
		t.Fatal(err)
	}
	eng := engine.New(st, "behaviour").WithSeed(seed)
	if err := eng.IngestWorld(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	return eng
}

// play runs every turn of g through fh with the default seed, phase by
// phase through the store, as `fh run` does. After every phase it checks the
// invariants, then calls visit, if not nil, with the step. It returns the
// final state.
func play(t *testing.T, g game, visit func(step)) *model.World {
	t.Helper()
	ctx := t.Context()
	eng := newEngine(t, startWorld(t, g), engine.DefaultSeed)
	before, err := eng.LoadWorld(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for k, orders := range g.turns {
		for _, phase := range engine.PhaseNames() {
			if err := eng.RunPhase(ctx, phase, orders); err != nil {
				t.Fatalf("%s/t%d: %v", g.name, k+1, err)
			}
			after, err := eng.LoadWorld(ctx)
			if err != nil {
				t.Fatal(err)
			}
			s := step{game: g.name, turn: k + 1, phase: phase, before: before, after: after}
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
