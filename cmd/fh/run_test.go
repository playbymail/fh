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

// TestRunTurn runs every turn of the combat scenario through the `fh run`
// subcommands, in the order fhc runs a turn, and checks that the reports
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
				{"locations"}, {"combat"}, {"pre-departure"}, {"jump"}, {"production"},
				{"post-arrival"}, {"locations"}, {"combat", "--strike"}, {"finish"},
			} {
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
