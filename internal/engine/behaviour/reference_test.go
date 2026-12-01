package behaviour_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// The tests in this file tie the suite's committed inputs to the C reference
// data while it exists. They skip when testdata/cref has not been generated,
// and go away with it at cutover (#61).

const crefPhases = "../../../testdata/cref/phases"

// requireCref skips the test when the per-phase reference data is absent.
func requireCref(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(crefPhases, "turn1", "pre-locations")); err != nil {
		t.Skipf("reference data not available: %v (run make golden-ref)", err)
	}
}

// crefRun returns the reference directory of turn k of game g.
func crefRun(g string, k int) string {
	if g == defaultGame {
		return filepath.Join(crefPhases, fmt.Sprintf("turn%d", k))
	}
	return filepath.Join(crefPhases, g, fmt.Sprintf("t%d", k))
}

// TestFixturesMatchReference checks that testdata/behaviour holds what
// tools/behaviour-fixtures.sh would copy from the reference data now.
func TestFixturesMatchReference(t *testing.T) {
	requireCref(t)
	entries, err := os.ReadDir(startDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		sameFile(t, filepath.Join(startDir, e.Name()), filepath.Join(crefPhases, "turn1", "pre-locations", e.Name()))
	}
	for k := 1; k <= 4; k++ {
		for n := 1; n <= 4; n++ {
			name := fmt.Sprintf("sp%02d.ord", n)
			sameFile(t, filepath.Join(defaultOrders, fmt.Sprintf("t%d", k), name), filepath.Join(crefRun(defaultGame, k), "pre-combat", name))
		}
	}
}

// sameFile fails the test when the two files differ.
func sameFile(t *testing.T, got, want string) {
	t.Helper()
	a, errA := os.ReadFile(got)
	b, errB := os.ReadFile(want)
	if errA != nil || errB != nil || !bytes.Equal(a, b) {
		t.Errorf("%s differs from %s; run tools/behaviour-fixtures.sh", got, want)
	}
}

// TestGamesMatchReference checks that the games the suite plays are the
// games fhc played: from the committed start state, with each scenario's
// setup applied by applyUpdate, fh's state after every phase of every turn
// matches fhc's snapshot of it. The species logs are left out, as fhc's
// `create orders` adds to them between phases; reports are the parity gates'
// business.
func TestGamesMatchReference(t *testing.T) {
	requireCref(t)
	for _, g := range allGames(t) {
		t.Run(g.name, func(t *testing.T) {
			play(t, g, func(s step) {
				dir := filepath.Join(crefRun(g.name, s.turn), "post-"+s.phase)
				want, err := engine.LoadWorldFromDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				if d := worldDiff(s.after, want); d != "" {
					t.Errorf("%s: fh's state differs from %s: %s", s, dir, d)
				}
			})
		})
	}
}

// cEngine is the C engine generate.sh builds.
const cEngine = "../../../../Far-Horizons/build/fh"

// TestDiceOddsMatchC measures each statistical check's outcome rates in the
// C engine, under the seeds fh runs it with, from fhc's snapshot of the state
// before the phase, and checks them against diceOdds. Run it with -v to see
// the rates, for instance to refill diceOdds after a change of seed or
// check.
func TestDiceOddsMatchC(t *testing.T) {
	requireCref(t)
	fh, err := filepath.Abs(cEngine)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(fh); err != nil {
		t.Skipf("C engine not available: %v", err)
	}
	args := map[string][]string{engine.PhaseCombat: {"combat"}, engine.PhaseJump: {"jump"}, engine.PhaseStrike: {"combat", "--strike"}}
	for _, c := range diceChecks {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			src := filepath.Join(crefRun(c.game, c.turn), "pre-"+c.phase)
			entries, err := os.ReadDir(src)
			if err != nil {
				t.Fatal(err)
			}
			counts := map[string]int{}
			for i := range diceSeeds {
				dir := t.TempDir()
				for _, e := range entries {
					if ext := filepath.Ext(e.Name()); ext == ".dat" || ext == ".ord" || ext == ".msg" {
						b, err := os.ReadFile(filepath.Join(src, e.Name()))
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(dir, e.Name()), b, 0o644); err != nil {
							t.Fatal(err)
						}
					}
				}
				for n, o := range c.orders {
					if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("sp%02d.ord", n)), o, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				for _, cmd := range [][]string{args[c.phase], {"export", "json"}} {
					run := exec.Command(fh, cmd...)
					run.Dir = dir
					run.Env = append(os.Environ(), fmt.Sprintf("FH_SEED=%d", diceSeed(i)))
					if out, err := run.CombinedOutput(); err != nil {
						t.Fatalf("fh %v: %v\n%s", cmd, err, out)
					}
				}
				w, err := engine.LoadWorldFromDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				for _, o := range c.outcomes(w) {
					counts[o]++
				}
			}
			got := map[string]float64{}
			for o, n := range counts {
				got[o] = float64(n) / diceSeeds
			}
			t.Logf("C engine rates over %d seeds: %v", diceSeeds, formatRates(got))
			checkRates(t, c.name, got)
		})
	}
}

// worldDiff describes the first difference between two worlds' galaxy,
// systems and species, logs aside, or returns "".
func worldDiff(a, b *model.World) string {
	if a.Galaxy != b.Galaxy {
		return fmt.Sprintf("galaxy %+v, want %+v", a.Galaxy, b.Galaxy)
	}
	if len(a.Systems) != len(b.Systems) || len(a.Species) != len(b.Species) {
		return "different numbers of systems or species"
	}
	for i, s := range a.Systems {
		if sa, sb := systemState(s), systemState(b.Systems[i]); sa != sb {
			return fmt.Sprintf("system %d %d %d:\n%s\nwant\n%s", s.X, s.Y, s.Z, sa, sb)
		}
	}
	for i, sp := range a.Species {
		if sa, sb := speciesState(sp), speciesState(b.Species[i]); sa != sb {
			return fmt.Sprintf("SP %s:\n%s\nwant\n%s", sp.Name, sa, sb)
		}
	}
	return ""
}

// systemState renders a system and its planets, without back pointers.
func systemState(s *model.System) string {
	c := *s
	c.Planets = nil
	out := fmt.Sprintf("%+v\n", c)
	for _, p := range s.Planets {
		pc := *p
		pc.System = nil
		out += fmt.Sprintf("%+v\n", pc)
	}
	return out
}
