package engine_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/playbymail/fh/internal/data/store"
	"github.com/playbymail/fh/internal/engine"
)

// pipelinePhases lists the turn phases generate.sh snapshots, in run order.
// Each name is the fhc subcommand that runs the phase.
var pipelinePhases = engine.PhaseNames()

// phaseRun is one run of the turn pipeline that generate.sh snapshots per
// phase: phases/<dir>/{pre,post}-<phase>. Its reports are in
// testdata/cref/<ref>/sp0X.rpt.t<turn>.
type phaseRun struct {
	dir  string
	ref  string
	turn int
	// orders is the committed directory of hand-written sp0X.ord fixtures,
	// relative to testdata/scenarios, for a scenario turn; it is empty for
	// a default-orders turn, whose orders fhc's `create orders` wrote.
	orders string
}

// scenario is a hand-order scenario: testdata/scenarios/<name>, run by
// generate.sh for nturns turns from the post-setup state.
type scenario struct {
	name   string
	nturns int
}

// scenarios lists the hand-order scenarios generate.sh runs. A one-turn
// scenario keeps its orders in testdata/scenarios/<name>; a longer one keeps
// each turn's in testdata/scenarios/<name>/t<K>.
var scenarios = []scenario{
	{"build", 1}, {"jump", 2}, {"transfer", 2}, {"combat", 3},
	{"orders-predeparture", 4}, {"orders-jump", 4}, {"orders-production", 5}, {"orders-postarrival", 4}, {"orders-transfer", 3},
	{"orders-hightech", 5}, {"orders-nonewline", 2},
	{"combat-orders", 4}, {"combat-planets", 5}, {"combat-units", 5}, {"combat-outcomes", 6},
}

// phaseRuns lists every run that generate.sh snapshots per phase: the four
// default-orders turns and each turn of the hand-order scenarios.
func phaseRuns() []phaseRun {
	runs := []phaseRun{
		{"turn1", "turn1", 1, ""}, {"turn2", "turn2", 2, ""}, {"turn3", "turn3", 3, ""}, {"turn4", "turn4", 4, ""},
	}
	for _, sc := range scenarios {
		for k := 1; k <= sc.nturns; k++ {
			orders := sc.name
			if sc.nturns > 1 {
				orders = fmt.Sprintf("%s/t%d", sc.name, k)
			}
			runs = append(runs, phaseRun{fmt.Sprintf("%s/t%d", sc.name, k), sc.name, k, orders})
		}
	}
	return runs
}

// turnSequences groups phaseRuns into games: the four default-orders turns,
// and each scenario's turns, each in turn order.
func turnSequences() [][]phaseRun {
	var seqs [][]phaseRun
	for _, run := range phaseRuns() {
		if n := len(seqs); n > 0 && seqs[n-1][0].ref == run.ref ||
			n > 0 && seqs[n-1][0].orders == "" && run.orders == "" {
			seqs[n-1] = append(seqs[n-1], run)
			continue
		}
		seqs = append(seqs, []phaseRun{run})
	}
	return seqs
}

// phasesRoot returns the per-phase snapshot root, skipping the test when
// generate.sh has not produced it.
func phasesRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../../testdata/cref/phases")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "turn1", "pre-locations")); err != nil {
		t.Skipf("per-phase reference data not available in %s: %v (run make golden-ref)", root, err)
	}
	return root
}

// TestPhaseSnapshotsLoad checks that every pre- and post-phase snapshot
// exists and ingests into a model.World. The parity harness (#6) starts each
// phase from these.
func TestPhaseSnapshotsLoad(t *testing.T) {
	root := phasesRoot(t)
	for _, run := range phaseRuns() {
		for _, ph := range pipelinePhases {
			for _, side := range []string{"pre", "post"} {
				dir := filepath.Join(root, run.dir, side+"-"+ph)
				if _, err := engine.LoadWorldFromDir(dir); err != nil {
					t.Errorf("%s/%s-%s: %v", run.dir, side, ph, err)
				}
			}
		}
	}
}

// stateFile matches the files that hold game state: the binary .dat records,
// the per-species logs the report prepends, and the JSON export of them.
var stateFile = regexp.MustCompile(`^(.*\.dat|sp\d\d\.log|galaxy\.json|systems\.json|species\.\d{3}\.json)$`)

// speciesLog matches the per-species logs the report prepends.
var speciesLog = regexp.MustCompile(`^sp\d\d\.log$`)

// TestPhaseSnapshotsChain checks that within a turn, the state after each
// phase is the state before the next one, so a harness that chains phases
// sees the same inputs fhc did.
//
// One step between phases is not a phase: on turn 1 of the default-orders
// run, `create orders` runs between locations and combat, and it appends the
// gamemaster's late-orders note (from noorders.txt) to each species log. The
// pre-combat snapshot holds what combat saw, so only the logs are excused
// there. On later turns `create orders` runs before locations, and the
// scenarios copy in hand-written orders, which changes no state file.
//
// It also checks the boundary between consecutive turns of one game, where
// only the logs may change.
func TestPhaseSnapshotsChain(t *testing.T) {
	root := phasesRoot(t)
	for _, run := range phaseRuns() {
		for i := 0; i+1 < len(pipelinePhases); i++ {
			post := filepath.Join(root, run.dir, "post-"+pipelinePhases[i])
			pre := filepath.Join(root, run.dir, "pre-"+pipelinePhases[i+1])
			var skip *regexp.Regexp
			if run.dir == "turn1" && pipelinePhases[i] == "locations" {
				skip = speciesLog
			}
			compareStateFiles(t, run.dir, post, pre, skip)
		}
	}
	// Between turns fhc runs report, stats and turn, and on the default-orders
	// run create orders, which appends the late-orders note to the logs.
	for _, seq := range turnSequences() {
		for i := 0; i+1 < len(seq); i++ {
			post := filepath.Join(root, seq[i].dir, "post-"+pipelinePhases[len(pipelinePhases)-1])
			pre := filepath.Join(root, seq[i+1].dir, "pre-"+pipelinePhases[0])
			compareStateFiles(t, seq[i].dir+" -> "+seq[i+1].dir, post, pre, speciesLog)
		}
	}
}

// compareStateFiles reports any state file that differs between dirs a and b,
// or that only one of them has. Files matching skip, if not nil, are not
// compared.
func compareStateFiles(t *testing.T, label, a, b string, skip *regexp.Regexp) {
	t.Helper()
	names := map[string]bool{}
	for _, dir := range []string{a, b} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		for _, e := range entries {
			if stateFile.MatchString(e.Name()) && (skip == nil || !skip.MatchString(e.Name())) {
				names[e.Name()] = true
			}
		}
	}
	for name := range names {
		da, errA := os.ReadFile(filepath.Join(a, name))
		db, errB := os.ReadFile(filepath.Join(b, name))
		if errA != nil || errB != nil {
			t.Errorf("%s: %s is missing from %s or %s", label, name, filepath.Base(a), filepath.Base(b))
			continue
		}
		if !bytes.Equal(da, db) {
			t.Errorf("%s: %s differs between %s and %s", label, name, filepath.Base(a), filepath.Base(b))
		}
	}
}

// TestPhaseSnapshotsRenderReports checks that the post-finish snapshot holds
// the state fhc reported from: fh's renderer, given that state, reproduces
// fhc's reports byte for byte.
func TestPhaseSnapshotsRenderReports(t *testing.T) {
	root := phasesRoot(t)
	ctx := context.Background()
	for _, run := range phaseRuns() {
		t.Run(run.dir, func(t *testing.T) {
			st, err := store.NewSQLiteStore(filepath.Join(t.TempDir(), "fh.db"), false)
			if err != nil {
				t.Fatalf("create store: %v", err)
			}
			defer st.Close()
			const gameID = "test"
			if err := st.CreateGame(ctx, gameID, "phase snapshot test"); err != nil {
				t.Fatalf("create game: %v", err)
			}
			eng := engine.New(st, gameID)
			if err := eng.IngestDir(ctx, filepath.Join(root, run.dir, "post-finish")); err != nil {
				t.Fatalf("ingest: %v", err)
			}
			for n := 1; n <= 4; n++ {
				got, err := eng.RenderReport(ctx, n, engine.ReportOptions{})
				if err != nil {
					t.Fatalf("sp%02d: render report: %v", n, err)
				}
				refPath := filepath.Join(root, "..", run.ref, fmt.Sprintf("sp%02d.rpt.t%d", n, run.turn))
				want, err := os.ReadFile(refPath)
				if err != nil {
					t.Fatalf("sp%02d: read reference report: %v", n, err)
				}
				if !bytes.Equal(got, want) {
					d := firstDiff(got, want)
					t.Errorf("sp%02d: rendered report differs from %s (got %d bytes, want %d); first divergence at byte %d",
						n, refPath, len(got), len(want), d)
					t.Logf("got:\n%s", excerpt(got, d))
					t.Logf("want:\n%s", excerpt(want, d))
				}
			}
		})
	}
}
