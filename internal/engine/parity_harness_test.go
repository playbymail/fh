package engine_test

// The fh parity harness (#6) proves that fh computes what fhc computes, one
// phase at a time:
//
//	testdata/cref/phases/<run>/pre-<phase>    (fhc state before the phase)
//	  -> ingest into a SQLite store
//	  -> fh runs <phase> with that turn's orders (load -> mutate -> persist)
//	  -> render every species' report from the store
//	  -> diff against fhc's reports for the post-<phase> state
//
// fhc writes reports only after the finish phase. For the finish phase the
// reference is fhc's own sp0X.rpt.tN; for every other phase it is fh's
// renderer applied to fhc's post-phase snapshot. The renderer is held to
// fhc's bytes separately (TestPhaseSnapshotsRenderReports, TestReportMatchesC),
// so a difference here is a difference in the computed state.
//
// The harness chains phases through the Store with one Engine per game, the
// fh analogue of internal/game's turn_pipeline_test.go. It skips when
// testdata/cref has not been generated.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/playbymail/fh/internal/data/store"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// reportDiff is one species report where fh and fhc disagree.
type reportDiff struct {
	run     string // phases/<run> directory, e.g. "turn1" or "combat/t2"
	phase   string // phase after which the reports were compared
	species int
	ref     string // what the report was compared against
	got     []byte // fh's report
	want    []byte // fhc's report
}

// String describes the diff and shows both sides around the first divergence.
func (d reportDiff) String() string {
	at := firstDiff(d.got, d.want)
	return fmt.Sprintf("%s after %s: sp%02d report differs from %s (got %d bytes, want %d); first divergence at byte %d\ngot:\n%s\nwant:\n%s",
		d.run, d.phase, d.species, d.ref, len(d.got), len(d.want), at, excerpt(d.got, at), excerpt(d.want, at))
}

// harness drives one game through fh, starting from fhc's per-phase snapshots
// of one run.
type harness struct {
	t    *testing.T
	root string // testdata/cref/phases
	run  phaseRun
	eng  *engine.Engine
}

// newHarness creates a SQLite-backed engine for run with the given phase
// implementations registered. It skips the test when the reference data is
// absent.
func newHarness(t *testing.T, run phaseRun, phases engine.PhaseRegistry) *harness {
	t.Helper()
	root := phasesRoot(t)
	st, err := store.NewSQLiteStore(filepath.Join(t.TempDir(), "fh.db"), false)
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	const gameID = "parity"
	if err := st.CreateGame(t.Context(), gameID, "fh parity harness"); err != nil {
		t.Fatalf("create game: %v", err)
	}
	eng := engine.New(st, gameID)
	for name, fn := range phases {
		eng.WithPhase(name, fn)
	}
	return &harness{t: t, root: root, run: run, eng: eng}
}

// snapshot returns the directory of fhc's state on side ("pre" or "post") of
// phase.
func (h *harness) snapshot(side, phase string) string {
	return filepath.Join(h.root, h.run.dir, side+"-"+phase)
}

// ingestPre replaces the game state with fhc's state before phase.
func (h *harness) ingestPre(phase string) {
	h.t.Helper()
	if err := h.eng.IngestDir(h.t.Context(), h.snapshot("pre", phase)); err != nil {
		h.t.Fatalf("%s: ingest pre-%s: %v", h.run.dir, phase, err)
	}
}

// orders returns the orders phase runs with. A scenario turn reads its
// committed fixtures; a default-orders turn reads the order files fhc's
// `create orders` left in the pre-phase snapshot.
func (h *harness) orders(phase string) engine.Orders {
	h.t.Helper()
	dir := h.snapshot("pre", phase)
	if h.run.orders != "" {
		dir = filepath.Join(h.root, "..", "..", "scenarios", h.run.orders)
	}
	return readOrders(h.t, dir)
}

// readOrders reads the sp0X.ord files in dir, keyed by species number. A
// species without an order file is left out.
func readOrders(t *testing.T, dir string) engine.Orders {
	t.Helper()
	orders := engine.Orders{}
	for n := 1; n <= 4; n++ {
		b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("sp%02d.ord", n)))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatalf("read orders: %v", err)
		}
		orders[n] = b
	}
	return orders
}

// runPhase runs phase through fh against the state in the store.
func (h *harness) runPhase(phase string) {
	h.t.Helper()
	if err := h.eng.RunPhase(h.t.Context(), phase, h.orders(phase)); err != nil {
		h.t.Fatalf("%s: %v", h.run.dir, err)
	}
}

// diffReports renders every species' report from the store and compares it
// with fhc's report for the state after phase.
func (h *harness) diffReports(phase string) []reportDiff {
	h.t.Helper()
	ctx := h.t.Context()
	post, err := engine.LoadWorldFromDir(h.snapshot("post", phase))
	if err != nil {
		h.t.Fatalf("%s: load post-%s: %v", h.run.dir, phase, err)
	}
	var diffs []reportDiff
	for _, sp := range post.Species {
		got, err := h.eng.RenderReport(ctx, sp.ID, engine.ReportOptions{})
		if err != nil {
			h.t.Fatalf("%s after %s: sp%02d: render: %v", h.run.dir, phase, sp.ID, err)
		}
		ref, want := h.reference(phase, post, sp)
		if !bytes.Equal(got, want) {
			diffs = append(diffs, reportDiff{run: h.run.dir, phase: phase, species: sp.ID, ref: ref, got: got, want: want})
		}
	}
	return diffs
}

// reference returns fhc's report for sp after phase, and where it came from.
func (h *harness) reference(phase string, post *model.World, sp *model.Species) (string, []byte) {
	h.t.Helper()
	if phase == engine.PhaseFinish {
		path := filepath.Join(h.root, "..", h.run.ref, fmt.Sprintf("sp%02d.rpt.t%d", sp.ID, h.run.turn))
		want, err := os.ReadFile(path)
		if err != nil {
			h.t.Fatalf("%s: read reference report: %v", h.run.dir, err)
		}
		return path, want
	}
	return "post-" + phase + " snapshot", engine.RenderReport(post, sp, engine.ReportOptions{})
}

// checkPhase ingests fhc's state before phase, runs phase through fh, and
// returns the report differences against fhc.
func (h *harness) checkPhase(phase string) []reportDiff {
	h.t.Helper()
	h.ingestPre(phase)
	h.runPhase(phase)
	return h.diffReports(phase)
}

// checkChain ingests fhc's state before the first of phases, then runs each
// phase in turn on the state fh produced, comparing reports after every one.
// phases must be consecutive in turn order.
func (h *harness) checkChain(phases []string) []reportDiff {
	h.t.Helper()
	if len(phases) == 0 {
		return nil
	}
	h.ingestPre(phases[0])
	return h.runChain("", phases)
}

// checkTurns runs consecutive turns of one game through fh on this harness's
// Engine and store: it ingests fhc's state before the first turn's locations
// phase, then runs every phase of every turn on the state fh produced,
// comparing reports after every phase. phasesFor gives the phases to run each
// turn with (see withStandIns).
func (h *harness) checkTurns(runs []phaseRun, phasesFor func(phaseRun) engine.PhaseRegistry) []reportDiff {
	h.t.Helper()
	var diffs []reportDiff
	prev := ""
	for i, run := range runs {
		h.run = run
		for name, fn := range phasesFor(run) {
			h.eng.WithPhase(name, fn)
		}
		if i == 0 {
			h.ingestPre(engine.PhaseLocations)
		}
		diffs = append(diffs, h.runChain(prev, engine.PhaseNames())...)
		prev = h.snapshot("post", engine.PhaseFinish)
	}
	return diffs
}

// runChain runs phases in turn on the state in the store, comparing reports
// after each one. prev is fhc's snapshot of the state just before the first
// phase's pre-phase snapshot was taken, or "" if the store was just loaded
// from that snapshot.
//
// fhc runs steps between phases that are not phases: `create orders` appends
// the gamemaster's late-orders note to each species log (between locations
// and combat on turn 1, before locations on later turns), and `report`,
// `stats` and `turn` run between turns. Only the logs change
// (TestPhaseSnapshotsChain). Wherever fhc's logs differ between one step's
// post-phase snapshot and the next one's pre-phase snapshot, the harness takes
// the logs from the pre-phase snapshot. Reports are compared before that, so
// a phase's own log output is still checked.
func (h *harness) runChain(prev string, phases []string) []reportDiff {
	h.t.Helper()
	var diffs []reportDiff
	for _, phase := range phases {
		pre := h.snapshot("pre", phase)
		if prev != "" && h.logsDiffer(prev, pre) {
			h.copyLogsFrom(pre)
		}
		h.runPhase(phase)
		diffs = append(diffs, h.diffReports(phase)...)
		prev = h.snapshot("post", phase)
	}
	return diffs
}

// logsDiffer reports whether the species logs in fhc snapshot dirs a and b
// differ.
func (h *harness) logsDiffer(a, b string) bool {
	h.t.Helper()
	for n := 1; n <= 4; n++ {
		name := fmt.Sprintf("sp%02d.log", n)
		la, errA := os.ReadFile(filepath.Join(a, name))
		lb, errB := os.ReadFile(filepath.Join(b, name))
		if os.IsNotExist(errA) && os.IsNotExist(errB) {
			continue
		}
		if errA != nil || errB != nil || !bytes.Equal(la, lb) {
			return true
		}
	}
	return false
}

// copyLogsFrom replaces each species' log in the store with the one in dir.
func (h *harness) copyLogsFrom(dir string) {
	h.t.Helper()
	ctx := h.t.Context()
	src, err := engine.LoadWorldFromDir(dir)
	if err != nil {
		h.t.Fatalf("%s: load %s: %v", h.run.dir, dir, err)
	}
	w, err := h.eng.LoadWorld(ctx)
	if err != nil {
		h.t.Fatalf("%s: load world: %v", h.run.dir, err)
	}
	for _, sp := range w.Species {
		if s := src.SpeciesByNumber(sp.ID); s != nil {
			sp.Log = s.Log
		}
	}
	if err := h.eng.IngestWorld(ctx, w); err != nil {
		h.t.Fatalf("%s: persist logs: %v", h.run.dir, err)
	}
}

// reportDiffs fails the test with every diff.
func reportDiffs(t *testing.T, diffs []reportDiff) {
	t.Helper()
	for _, d := range diffs {
		t.Error(d.String())
	}
}

// oraclePhases returns, for every phase, an implementation that replaces the
// World with fhc's post-phase snapshot of run. It stands in for fh's phases so
// the harness itself can be tested before any phase is ported.
func oraclePhases(root string, run phaseRun) engine.PhaseRegistry {
	phases := engine.PhaseRegistry{}
	for _, name := range engine.PhaseNames() {
		phases[name] = func(_ context.Context, st *engine.PhaseState) error {
			post, err := engine.LoadWorldFromDir(filepath.Join(root, run.dir, "post-"+name))
			if err != nil {
				return err
			}
			*st.World = *post
			return nil
		}
	}
	return phases
}

// noopPhases returns, for every phase, an implementation that changes nothing.
func noopPhases() engine.PhaseRegistry {
	phases := engine.PhaseRegistry{}
	for _, name := range engine.PhaseNames() {
		phases[name] = func(context.Context, *engine.PhaseState) error { return nil }
	}
	return phases
}

// TestParityHarnessOracle checks that the harness round-trips state without
// loss: when a phase produces exactly fhc's post-phase state, every report
// matches fhc, for every phase of every run, run singly and chained.
func TestParityHarnessOracle(t *testing.T) {
	root := phasesRoot(t)
	for _, run := range phaseRuns() {
		t.Run(run.dir, func(t *testing.T) {
			phases := oraclePhases(root, run)
			for _, phase := range engine.PhaseNames() {
				reportDiffs(t, newHarness(t, run, phases).checkPhase(phase))
			}
			reportDiffs(t, newHarness(t, run, phases).checkChain(engine.PhaseNames()))
		})
	}
}

// TestParityHarnessDetectsDiffs checks that the harness reports a difference
// when a phase computes the wrong state: a phase that does nothing must fail
// exactly where fhc's phase changed what the reports show.
func TestParityHarnessDetectsDiffs(t *testing.T) {
	phasesRoot(t) // skip when the reference data is absent
	detected := 0
	for _, run := range phaseRuns() {
		for _, phase := range engine.PhaseNames() {
			h := newHarness(t, run, noopPhases())
			diffs := h.checkPhase(phase)

			pre, err := engine.LoadWorldFromDir(h.snapshot("pre", phase))
			if err != nil {
				t.Fatal(err)
			}
			post, err := engine.LoadWorldFromDir(h.snapshot("post", phase))
			if err != nil {
				t.Fatal(err)
			}
			var want []int
			for _, sp := range post.Species {
				_, ref := h.reference(phase, post, sp)
				before := engine.RenderReport(pre, pre.SpeciesByNumber(sp.ID), engine.ReportOptions{})
				if !bytes.Equal(before, ref) {
					want = append(want, sp.ID)
				}
			}
			var got []int
			for _, d := range diffs {
				got = append(got, d.species)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s/%s: no-op phase reported diffs for species %v, want %v", run.dir, phase, got, want)
			}
			detected += len(got)
		}
	}
	t.Logf("no-op phases differed from fhc in %d species reports", detected)
	if detected == 0 {
		t.Error("no-op phases matched fhc everywhere; the harness detects nothing")
	}
}

// TestRunPhaseUnknown checks that running an unregistered phase is an error
// and leaves the store alone.
func TestRunPhaseUnknown(t *testing.T) {
	st, err := store.NewSQLiteStore(filepath.Join(t.TempDir(), "fh.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	eng := engine.New(st, "g")
	err = eng.RunPhase(t.Context(), "no-such-phase", nil)
	if e, ok := errors.AsType[*engine.UnknownPhaseError](err); !ok || e.Name != "no-such-phase" {
		t.Fatalf("RunPhase: got %v, want UnknownPhaseError", err)
	}
}

// TestRunPhasePersists checks that RunPhase hands the phase the stored World
// and the orders, and persists what the phase changed.
func TestRunPhasePersists(t *testing.T) {
	ctx := t.Context()
	st, err := store.NewSQLiteStore(filepath.Join(t.TempDir(), "fh.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreateGame(ctx, "g", "run phase test"); err != nil {
		t.Fatal(err)
	}
	eng := engine.New(st, "g")
	if err := eng.IngestWorld(ctx, &model.World{Galaxy: model.Galaxy{TurnNumber: 3, Radius: 10}}); err != nil {
		t.Fatal(err)
	}
	var gotOrders []byte
	eng.WithPhase(engine.PhaseFinish, func(_ context.Context, st *engine.PhaseState) error {
		gotOrders = st.Orders[1]
		st.World.Galaxy.TurnNumber++
		return nil
	})
	if err := eng.RunPhase(ctx, engine.PhaseFinish, engine.Orders{1: []byte("START COMBAT\n")}); err != nil {
		t.Fatal(err)
	}
	if string(gotOrders) != "START COMBAT\n" {
		t.Errorf("phase saw orders %q", gotOrders)
	}
	w, err := eng.LoadWorld(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if w.Galaxy.TurnNumber != 4 {
		t.Errorf("turn number after phase = %d, want 4", w.Galaxy.TurnNumber)
	}
}

// TestPhaseParity is the parity gate for fh's phases: every phase in
// DefaultPhases, run from fhc's pre-phase state of every run, must produce
// reports byte-identical to fhc's. A phase is under the gate as soon as it is
// registered; phases fh does not implement yet are skipped.
func TestPhaseParity(t *testing.T) {
	phasesRoot(t)
	implemented := engine.DefaultPhases()
	for _, phase := range engine.PhaseNames() {
		t.Run(phase, func(t *testing.T) {
			if implemented[phase] == nil {
				t.Skipf("fh does not implement the %s phase yet", phase)
			}
			for _, run := range phaseRuns() {
				reportDiffs(t, newHarness(t, run, nil).checkPhase(phase))
			}
		})
	}
}

// TestRunPhaseLogAllBackends checks that what a phase appends to a species
// log persists through every store backend.
func TestRunPhaseLogAllBackends(t *testing.T) {
	ctx := t.Context()
	for _, typ := range []store.StoreType{store.StoreBinary, store.StoreJSON, store.StoreSQLite} {
		t.Run(string(typ), func(t *testing.T) {
			st, err := store.Create(ctx, filepath.Join(t.TempDir(), "game"), store.CreateOptions{ID: "g", Type: typ})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			eng := engine.New(st, "g")
			w := &model.World{
				Galaxy:  model.Galaxy{TurnNumber: 1, NumSpecies: 1, DNumSpecies: 1, Radius: 10},
				Species: []*model.Species{{ID: 1, Name: "Humans", Log: []byte("Start of turn.\n")}},
			}
			if err := eng.IngestWorld(ctx, w); err != nil {
				t.Fatal(err)
			}
			eng.WithPhase(engine.PhaseCombat, func(_ context.Context, st *engine.PhaseState) error {
				st.World.SpeciesByNumber(1).Logf("Battle at %d %d %d.\n", 1, 2, 3)
				return nil
			})
			if err := eng.RunPhase(ctx, engine.PhaseCombat, nil); err != nil {
				t.Fatal(err)
			}
			got, err := eng.LoadWorld(ctx)
			if err != nil {
				t.Fatal(err)
			}
			const want = "Start of turn.\nBattle at 1 2 3.\n"
			if log := string(got.SpeciesByNumber(1).Log); log != want {
				t.Errorf("log = %q, want %q", log, want)
			}
		})
	}
}
