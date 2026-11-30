package engine_test

import (
	"reflect"
	"testing"

	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// TestCombatMatchesFhcState checks the combat and strike phases' state, not
// just their reports: after fh runs them from fhc's pre-phase snapshot, every
// species, colony and ship equals fhc's post-phase snapshot. Later phases read
// state the reports do not show, such as where a withdrawing ship jumps to
// and which colonies are besieged.
func TestCombatMatchesFhcState(t *testing.T) {
	phasesRoot(t)
	for _, run := range phaseRuns() {
		for _, phase := range []string{engine.PhaseCombat, engine.PhaseStrike} {
			h := newHarness(t, run, nil)
			h.ingestPre(phase)
			h.runPhase(phase)
			got, err := h.eng.LoadWorld(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			want, err := engine.LoadWorldFromDir(h.snapshot("post", phase))
			if err != nil {
				t.Fatal(err)
			}
			label := run.dir + " " + phase
			for _, ws := range want.Species {
				gs := got.SpeciesByNumber(ws.ID)
				if d := speciesDiff(gs, ws); d != "" {
					t.Errorf("%s: sp%02d: %s", label, ws.ID, d)
				}
			}
		}
	}
}

// speciesDiff describes the first difference between two species' state,
// leaving out the log, which the report gate checks.
func speciesDiff(got, want *model.Species) string {
	g, w := *got, *want
	g.Log, w.Log = nil, nil
	g.Namplas, w.Namplas = nil, nil
	g.Ships, w.Ships = nil, nil
	if !reflect.DeepEqual(g, w) {
		return "species record differs"
	}
	if len(got.Namplas) != len(want.Namplas) || len(got.Ships) != len(want.Ships) {
		return "colony or ship count differs"
	}
	for i, np := range want.Namplas {
		a, b := *got.Namplas[i], *np
		a.Planet, b.Planet = nil, nil
		if a != b {
			return "colony " + np.Name + " differs"
		}
	}
	for i, sh := range want.Ships {
		if *got.Ships[i] != *sh {
			return "ship " + sh.Name + " differs"
		}
	}
	return ""
}
