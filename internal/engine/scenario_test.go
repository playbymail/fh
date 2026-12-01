package engine_test

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/playbymail/fh/internal/engine"
)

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

// TestTurnsThroughFh is the final parity gate for a single turn (#29): it
// runs every turn of every run, the hand-order scenarios and the
// default-orders turns, entirely through fh. It ingests fhc's state before
// locations, then runs each of fh's phases in turn on the state fh produced,
// on one Engine and store, comparing reports with fhc's after every phase.
// After finish the comparison is with fhc's own sp0X.rpt.tN.
//
// Scenario turns run with the committed fixtures in testdata/scenarios. No
// phase is stood in for by fhc's state: a phase missing from DefaultPhases
// fails the run.
func TestTurnsThroughFh(t *testing.T) {
	phasesRoot(t)
	for _, run := range phaseRuns() {
		t.Run(run.dir, func(t *testing.T) {
			reportDiffs(t, newHarness(t, run, nil).checkChain(engine.PhaseNames()))
		})
	}
}

// TestMultiTurnThroughFh is the final parity gate across turns (#29): it runs
// each game's turns back to back through fh on one Engine and store, the fh
// analogue of internal/game's turn_pipeline_test.go: the four default-orders
// turns, and each multi-turn scenario. Each turn starts from the state fh
// produced at the end of the one before, and reports are compared with fhc's
// after every phase of every turn.
func TestMultiTurnThroughFh(t *testing.T) {
	phasesRoot(t)
	for _, seq := range turnSequences() {
		if len(seq) < 2 {
			continue
		}
		name := seq[0].ref
		if seq[0].orders == "" {
			name = "default-orders"
		}
		t.Run(name, func(t *testing.T) {
			reportDiffs(t, newHarness(t, seq[0], nil).checkTurns(seq))
		})
	}
}
