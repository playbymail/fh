package scripting

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGame is an in-memory Game for exercising the host's sandbox and scope
// policy without a real engine. Turns 1 (resolved) and 2 (pending) exist for
// species 1 and 8.
type fakeGame struct{}

func (fakeGame) CurrentTurn() (int, error) { return 2, nil }

func (fakeGame) TurnStatus(turn int) (string, error) {
	switch turn {
	case 1:
		return TurnResolved, nil
	case 2:
		return TurnPending, nil
	default:
		return "", fmt.Errorf("turn %d does not exist", turn)
	}
}

func (fakeGame) SpeciesIDs() ([]int, error) { return []int{1, 8}, nil }

func (fakeGame) Orders(turn, species int) (string, bool, error) {
	if turn == 1 {
		return fmt.Sprintf("orders for sp%02d turn %d", species, turn), true, nil
	}
	return "", false, nil
}

func (fakeGame) Report(turn, species int) (string, error) {
	if turn != 1 {
		return "", fmt.Errorf("turn %d is not resolved", turn)
	}
	return fmt.Sprintf("report for sp%02d turn %d", species, turn), nil
}

func (fakeGame) SpeciesStats(turn, species int) (SpeciesStats, error) {
	return SpeciesStats{
		Species:         species,
		Name:            fmt.Sprintf("Species %02d", species),
		Tech:            map[string]int{"MI": 10, "MA": 10, "ML": 1, "GV": 1, "LS": 1, "BI": 10},
		TotalProduction: 100 * species,
		NumPlanets:      1,
		EconUnits:       species,
	}, nil
}

// writeScript writes a Starlark script into a temp dir and returns its path.
func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.star")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write script: %v", err)
	}
	return path
}

// run runs a script body on host h, discarding print output, and returns any
// error from the host (a script error surfaces here).
func run(t *testing.T, h *Host, body string) error {
	t.Helper()
	h.SetOutput(&bytes.Buffer{})
	return h.Run(writeScript(t, body))
}

// runGM / runPlayer run a script body under the respective scope.
func runGM(t *testing.T, body string) error {
	t.Helper()
	return run(t, NewHost(fakeGame{}, ScopeGM, 0), body)
}

func runPlayer(t *testing.T, id int, body string) error {
	t.Helper()
	return run(t, NewHost(fakeGame{}, ScopePlayer, id), body)
}

// TestQueryVerbs checks the read verbs return the expected values under GM scope.
func TestQueryVerbs(t *testing.T) {
	body := `
if fh.current_turn() != 2: fail("current_turn")
if fh.turn_status(1) != "resolved": fail("turn_status(1)")
if fh.turn_status(2) != "pending": fail("turn_status(2)")
if fh.orders(1, 8) != "orders for sp08 turn 1": fail("orders(1,8)")
if fh.orders(1, species = 8) != "orders for sp08 turn 1": fail("orders(1,species=8)")
if fh.orders(2, 8) != None: fail("orders(2,8) should be None")
if fh.report(1, 8) != "report for sp08 turn 1": fail("report(1,8)")
s = fh.species_stats(1, 8)
if s.species != 8: fail("stats.species")
if s.total_production != 800: fail("stats.total_production")
if s.tech.MI != 10: fail("stats.tech.MI")
`
	if err := runGM(t, body); err != nil {
		t.Fatalf("gm query script: %v", err)
	}
}

// TestReportUnresolvedFails checks fh.report on a pending turn is an error.
func TestReportUnresolvedFails(t *testing.T) {
	if err := runGM(t, `fh.report(2, 8)`); err == nil {
		t.Fatal("report on pending turn: want error")
	}
}

// TestTurnStatusMissingFails checks an absent turn surfaces as an error.
func TestTurnStatusMissingFails(t *testing.T) {
	if err := runGM(t, `fh.turn_status(99)`); err == nil {
		t.Fatal("turn_status on missing turn: want error")
	}
}

// TestVerbArgumentErrors checks bad argument shapes are rejected rather than
// silently coerced.
func TestVerbArgumentErrors(t *testing.T) {
	for _, verb := range []string{
		`fh.turn_status()`,
		`fh.turn_status("1")`,
		`fh.current_turn(1)`,
		`fh.orders(1, 8, 9)`,
		`fh.report(1, bogus = 8)`,
	} {
		if err := runGM(t, verb); err == nil {
			t.Errorf("%s: want argument error", verb)
		}
	}
}

// TestPlayerScopeOwnSpecies checks a player may read its own species, with the
// id implied or stated explicitly.
func TestPlayerScopeOwnSpecies(t *testing.T) {
	body := `
if fh.orders(1) != "orders for sp08 turn 1": fail("implied id")
if fh.orders(1, 8) != "orders for sp08 turn 1": fail("explicit id")
if fh.species_stats(1).species != 8: fail("species_stats implied")
`
	if err := runPlayer(t, 8, body); err != nil {
		t.Fatalf("player own-species script: %v", err)
	}
}

// TestPlayerScopeDeniesOtherSpecies checks a player cannot read another species.
func TestPlayerScopeDeniesOtherSpecies(t *testing.T) {
	for _, verb := range []string{`fh.orders(1, 1)`, `fh.report(1, 1)`, `fh.species_stats(1, 1)`} {
		if err := runPlayer(t, 8, verb); err == nil {
			t.Errorf("%s under player scope 8: want denial", verb)
		}
	}
}

// TestGMRequiresSpeciesForPerSpeciesVerbs checks GM scope demands a species id
// for the per-species verbs (orders/report), since there is no implied one.
func TestGMRequiresSpeciesForPerSpeciesVerbs(t *testing.T) {
	for _, verb := range []string{`fh.orders(1)`, `fh.report(1)`} {
		if err := runGM(t, verb); err == nil {
			t.Errorf("%s under gm scope: want error (species required)", verb)
		}
	}
}

// TestGMSpeciesStatsAllSpecies checks GM species_stats with no id returns a list
// covering every species in the roster, ascending.
func TestGMSpeciesStatsAllSpecies(t *testing.T) {
	body := `
all = fh.species_stats(1)
if len(all) != 2: fail("want 2 species, got %d" % len(all))
if all[0].species != 1: fail("all[0].species != 1")
if all[1].species != 8: fail("all[1].species != 8")
`
	if err := runGM(t, body); err != nil {
		t.Fatalf("gm all-species stats: %v", err)
	}
}

// TestStatsAreImmutable checks a script cannot modify the stats it is handed.
func TestStatsAreImmutable(t *testing.T) {
	if err := runGM(t, "s = fh.species_stats(1, 8)\ns.econ_units = 1"); err == nil {
		t.Fatal("assigning to a stats field: want error")
	}
}

// TestSandboxDangerousNamesAbsent checks there is no filesystem, OS, clock,
// randomness, or code-loading facility in the sandbox. Starlark resolves names
// before running, so referencing any of them is an error.
func TestSandboxDangerousNamesAbsent(t *testing.T) {
	cases := map[string]string{
		"os":          `os`,
		"io":          `io`,
		"open":        `open("x")`,
		"time":        `time.now()`,
		"random":      `random`,
		"math.random": `math.random()`,
		"exec":        `exec("1")`,
		"eval":        `eval("1")`,
		"__import__":  `__import__("os")`,
		"load":        `load("x.star", "y")`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if err := runGM(t, body); err == nil {
				t.Errorf("sandbox %s: want error, script ran", name)
			}
		})
	}
}

// TestSandboxAllowedFeaturesWork is the positive control: the builtins, the math
// and json modules, and the enabled dialect options (top-level control flow,
// while, recursion, global reassignment, set) all work.
func TestSandboxAllowedFeaturesWork(t *testing.T) {
	body := `
print("hello")
if "ab".upper() != "AB": fail("upper")
if math.floor(1.9) != 1: fail("math.floor")
if json.encode({"a": 1}) != '{"a":1}': fail("json.encode")
n = 0
while n < 3:
    n += 1
def fact(k):
    return 1 if k <= 1 else k * fact(k - 1)
if fact(5) != 120: fail("recursion")
for i in range(2):
    n = n + i
if n != 4: fail("reassign")
if len(set([1, 1, 2])) != 2: fail("set")
`
	if err := runGM(t, body); err != nil {
		t.Errorf("allowed-features script: %v", err)
	}
}

// TestIntegersAreExact checks integer arithmetic does not lose precision beyond
// 2^53, where a float64-based runtime would round.
func TestIntegersAreExact(t *testing.T) {
	body := `
big = 9007199254740993
if big + 0 != 9007199254740993: fail("lost precision")
if str(big) != "9007199254740993": fail("str")
`
	if err := runGM(t, body); err != nil {
		t.Errorf("integer precision: %v", err)
	}
}

// TestPrintGoesToOutput checks print writes to the host's output writer.
func TestPrintGoesToOutput(t *testing.T) {
	var buf bytes.Buffer
	h := NewHost(fakeGame{}, ScopeGM, 0)
	h.SetOutput(&buf)
	if err := h.Run(writeScript(t, `print("turn", fh.current_turn())`)); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "turn 2\n" {
		t.Errorf("output = %q, want %q", got, "turn 2\n")
	}
}

// TestStepCapStopsRunawayScript checks an infinite loop is stopped by the
// execution-step cap instead of hanging.
func TestStepCapStopsRunawayScript(t *testing.T) {
	h := NewHost(fakeGame{}, ScopeGM, 0)
	h.maxSteps = 10_000
	err := run(t, h, "while True:\n    pass")
	if err == nil {
		t.Fatal("infinite loop: want step-cap error")
	}
	if !strings.Contains(err.Error(), "too many steps") {
		t.Errorf("error = %v, want a step-cap error", err)
	}
}
