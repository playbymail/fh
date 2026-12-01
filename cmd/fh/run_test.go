package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/peterbourgon/ff/v4"
)

// runFH runs one fh command line in-process.
func runFH(t *testing.T, args ...string) {
	t.Helper()
	rootFlags := ff.NewFlagSet("fh")
	root := &ff.Command{Name: "fh", Flags: rootFlags, Subcommands: buildSubcommands(rootFlags)}
	if err := root.ParseAndRun(t.Context(), args); err != nil {
		t.Fatalf("fh %v: %v", args, err)
	}
}

// TestReplay replays whole turns with `fh replay` from fhc's state at the
// start of the turn and checks the reports are byte-identical to the C
// engine's: a default-orders turn, whose orders sit in the state directory,
// and a scenario turn with its committed orders. It skips when testdata/cref
// has not been generated.
func TestReplay(t *testing.T) {
	cref, err := filepath.Abs("../../testdata/cref")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cref, "phases", "turn2", "pre-locations")); err != nil {
		t.Skipf("reference data not available: %v (run make golden-ref)", err)
	}
	for _, tc := range []struct {
		name, state, orders, ref string
		turn                     int
	}{
		{"default-turn2", "phases/turn2/pre-locations", "", "turn2", 2},
		{"combat-t2", "phases/combat/t2/pre-locations", "../../testdata/scenarios/combat/t2", "combat", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "reports")
			args := []string{"replay", "--state", filepath.Join(cref, tc.state), "--out", out}
			if tc.orders != "" {
				args = append(args, "--orders", tc.orders)
			}
			runFH(t, args...)
			names, _ := filepath.Glob(filepath.Join(out, fmt.Sprintf("sp*.rpt.t%d", tc.turn)))
			if len(names) != 4 {
				t.Fatalf("replay wrote %d reports, want 4", len(names))
			}
			runFH(t, "diff", "--reports", out, "--ref", filepath.Join(cref, tc.ref))
		})
	}
}

// TestRunTurn runs every turn of the combat scenario through the `fh run`
// subcommands, in the order fhc runs a turn (the first locations phase as
// `fh create locations`, which is the same phase), and checks that the reports
// `fh create reports` then writes are byte-identical to the C engine's. It
// skips when testdata/cref has not been generated.
func TestRunTurn(t *testing.T) {
	cref, err := filepath.Abs("../../testdata/cref")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cref, "phases", "combat", "t1", "pre-locations")); err != nil {
		t.Skipf("reference data not available: %v (run make golden-ref)", err)
	}
	for turn := 1; turn <= 3; turn++ {
		t.Run(fmt.Sprintf("t%d", turn), func(t *testing.T) {
			game, out := filepath.Join(t.TempDir(), "game"), t.TempDir()
			orders := fmt.Sprintf("../../testdata/scenarios/combat/t%d", turn)
			runFH(t, "create", "game", "--path", game, "--id", "combat", "--store-type", "sqlite")
			runFH(t, "import", "json", "--path", game, "--dir", filepath.Join(cref, "phases", "combat", fmt.Sprintf("t%d", turn), "pre-locations"))
			for _, phase := range [][]string{
				{"combat"}, {"pre-departure"}, {"jump"}, {"production"},
				{"post-arrival"}, {"locations"}, {"combat", "--strike"}, {"finish"},
			} {
				if phase[0] == "combat" && len(phase) == 1 {
					runFH(t, "create", "locations", "--path", game)
				}
				runFH(t, append(append([]string{"run"}, phase...), "--path", game, "--orders", orders)...)
			}
			runFH(t, "create", "reports", "--path", game, "--out", out)

			for sp := 1; sp <= 4; sp++ {
				name := fmt.Sprintf("sp%02d.rpt.t%d", sp, turn)
				got, err := os.ReadFile(filepath.Join(out, name))
				if err != nil {
					t.Fatal(err)
				}
				want, err := os.ReadFile(filepath.Join(cref, "combat", name))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, want) {
					t.Errorf("%s differs from the C engine's (got %d bytes, want %d)", name, len(got), len(want))
				}
			}
		})
	}
}

// TestGameWithFhAlone plays the default-orders game the way a gamemaster
// would with fh alone, in the order generate.sh runs fhc: setup, then four
// turns of default orders. It checks every report against the C engine's.
// It skips when testdata/cref has not been generated.
func TestGameWithFhAlone(t *testing.T) {
	cref, err := filepath.Abs("../../testdata/cref")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cref, "turn4")); err != nil {
		t.Skipf("reference data not available: %v (run make golden-ref)", err)
	}
	game, out := filepath.Join(t.TempDir(), "game"), t.TempDir()
	runFH(t, "create", "game", "--path", game, "--id", "default", "--store-type", "sqlite")
	runFH(t, "create", "galaxy", "--path", game, "--species", "9")
	runFH(t, "create", "home-system-templates", "--path", game)
	runFH(t, "create", "species", "--path", game, "--config", "../../testdata/behaviour/species.cfg", "--radius", "6")

	phases := [][]string{
		{"combat"}, {"pre-departure"}, {"jump"}, {"production"},
		{"post-arrival"}, {"locations"}, {"combat", "--strike"}, {"finish"},
	}
	createOrders := []string{"create", "orders", "--path", game, "--message", "../../tools/noorders.txt"}
	for turn := 1; turn <= 4; turn++ {
		// Turn 1 makes its orders after locations, later turns before.
		if turn == 1 {
			runFH(t, "run", "locations", "--path", game)
			runFH(t, createOrders...)
		} else {
			for sp := 1; sp <= 4; sp++ {
				if err := os.Remove(filepath.Join(game, fmt.Sprintf("sp%02d.ord", sp))); err != nil {
					t.Fatal(err)
				}
			}
			runFH(t, createOrders...)
			runFH(t, "run", "locations", "--path", game)
		}
		for _, phase := range phases {
			runFH(t, append(append([]string{"run"}, phase...), "--path", game)...)
		}
		runFH(t, "create", "reports", "--path", game, "--out", out)
		runFH(t, "diff", "--reports", out, "--ref", filepath.Join(cref, fmt.Sprintf("turn%d", turn)))
		if err := os.RemoveAll(out); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(out, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}
