package engine_test

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/playbymail/fh/internal/engine"
)

// withStandIns returns the phases to run a whole turn of run with: fh's own
// phases where fh implements them, and fhc's post-phase snapshot standing in
// for the rest. It also returns the names of the stand-ins, in turn order.
//
// The harness compares reports after every phase, so a ported phase that
// computes the wrong state is reported where it goes wrong, even though a
// stand-in after it restores fhc's state. As phases are ported the stand-ins
// disappear and the turn runs entirely through fh.
func withStandIns(root string, run phaseRun) (engine.PhaseRegistry, []string) {
	phases := oraclePhases(root, run)
	ported := engine.DefaultPhases()
	maps.Copy(phases, ported)
	var standIns []string
	for _, name := range engine.PhaseNames() {
		if ported[name] == nil {
			standIns = append(standIns, name)
		}
	}
	return phases, standIns
}

// TestScenarioFixturesMatchReference checks that the committed order fixtures
// under testdata/scenarios are the orders fhc ran when testdata/cref was
// generated. If they differ, the reference data is stale: run make
// golden-ref.
//
// generate.sh copies a scenario turn's orders in after the locations phase,
// so every later phase's snapshot holds them.
func TestScenarioFixturesMatchReference(t *testing.T) {
	root := phasesRoot(t)
	for _, run := range phaseRuns() {
		if run.orders == "" {
			continue
		}
		fixtures := readOrders(t, filepath.Join(root, "..", "..", "scenarios", run.orders))
		if len(fixtures) == 0 {
			t.Errorf("%s: no order fixtures in testdata/scenarios/%s", run.dir, run.orders)
		}
		for _, phase := range engine.PhaseNames()[1:] {
			snap := readOrders(t, filepath.Join(root, run.dir, "pre-"+phase))
			if !maps.EqualFunc(fixtures, snap, slices.Equal) {
				t.Errorf("%s: testdata/scenarios/%s differs from the orders in pre-%s; regenerate testdata/cref (make golden-ref)",
					run.dir, run.orders, phase)
			}
		}
	}
}

// TestTurnsThroughFh runs every turn of every run, the hand-order scenarios
// and the default-orders turns, through fh as a whole: it ingests fhc's state
// before locations, then runs each phase in turn on the state fh produced,
// on one Engine and store, comparing reports with fhc's after every phase.
// After finish the comparison is with fhc's own sp0X.rpt.tN.
//
// Scenario turns run with the committed fixtures in testdata/scenarios.
// Phases fh does not implement yet are stood in for by fhc's result and
// logged; the turn runs entirely through fh once every phase is ported.
func TestTurnsThroughFh(t *testing.T) {
	root := phasesRoot(t)
	for _, run := range phaseRuns() {
		t.Run(run.dir, func(t *testing.T) {
			phases, standIns := withStandIns(root, run)
			if len(standIns) > 0 {
				t.Logf("fhc stands in for the phases fh does not implement yet: %v", standIns)
			}
			reportDiffs(t, newHarness(t, run, phases).checkChain(engine.PhaseNames()))
		})
	}
}

// TestMultiTurnThroughFh runs each game's turns back to back through fh on
// one Engine and store, the fh analogue of internal/game's
// turn_pipeline_test.go: the four default-orders turns, and each multi-turn
// scenario. Each turn starts from the state fh produced at the end of the one
// before, and reports are compared with fhc's after every phase of every
// turn. fhc stands in for phases fh does not implement yet (see
// withStandIns).
func TestMultiTurnThroughFh(t *testing.T) {
	root := phasesRoot(t)
	for _, seq := range turnSequences() {
		if len(seq) < 2 {
			continue
		}
		name := seq[0].ref
		if seq[0].orders == "" {
			name = "default-orders"
		}
		t.Run(name, func(t *testing.T) {
			phasesFor := func(run phaseRun) engine.PhaseRegistry {
				phases, _ := withStandIns(root, run)
				return phases
			}
			if _, standIns := withStandIns(root, seq[0]); len(standIns) > 0 {
				t.Logf("fhc stands in for the phases fh does not implement yet: %v", standIns)
			}
			h := newHarness(t, seq[0], nil)
			reportDiffs(t, h.checkTurns(seq, phasesFor))
		})
	}
}
