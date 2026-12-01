package engine_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// TestPhasesMatchFhcState checks the phases' state, not just their reports:
// after fh runs a phase from fhc's pre-phase snapshot, every species, colony
// and ship equals fhc's post-phase snapshot. Later phases read state the
// reports do not show, such as where a withdrawing ship jumps to, which
// colonies are besieged, and where a transport loaded its colonists; and the
// interspecies transactions and message texts, which later phases act on.
func TestPhasesMatchFhcState(t *testing.T) {
	phasesRoot(t)
	for _, run := range phaseRuns() {
		for _, phase := range []string{engine.PhaseCombat, engine.PhasePreDeparture, engine.PhaseJump, engine.PhaseProduction, engine.PhasePostArrival, engine.PhaseStrike, engine.PhaseFinish} {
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
			if !reflect.DeepEqual(got.Transactions, want.Transactions) {
				t.Errorf("%s: transactions differ:\ngot  %+v\nwant %+v", label, got.Transactions, want.Transactions)
			}
			if !reflect.DeepEqual(got.Messages, want.Messages) {
				t.Errorf("%s: messages differ:\ngot  %v\nwant %v", label, got.Messages, want.Messages)
			}
			if d := systemsDiff(got.Systems, want.Systems); d != "" {
				t.Errorf("%s: %s", label, d)
			}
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
	// The JSON export lists species numbers only up to MaxSpecies, so the
	// bits past it, which ENEMY n sets, are not in the snapshot.
	for _, bits := range []*[model.NumContactWords]uint32{&g.Contact, &g.Ally, &g.Enemy} {
		bits[model.NumContactWords-1] &= 1<<(model.MaxSpecies%32) - 1
	}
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

// systemsDiff describes the first difference between two lists of star
// systems and their planets.
func systemsDiff(got, want []*model.System) string {
	if len(got) != len(want) {
		return "system count differs"
	}
	for i, ws := range want {
		g, w := *got[i], *ws
		g.Planets, w.Planets = nil, nil
		if !reflect.DeepEqual(g, w) || len(got[i].Planets) != len(ws.Planets) {
			return fmt.Sprintf("system at %d %d %d differs", ws.X, ws.Y, ws.Z)
		}
		for j, wp := range ws.Planets {
			a, b := *got[i].Planets[j], *wp
			a.System, b.System = nil, nil
			if a != b {
				return fmt.Sprintf("planet %d at %d %d %d differs", wp.Orbit, ws.X, ws.Y, ws.Z)
			}
		}
	}
	return ""
}
