package engine_test

import (
	"slices"
	"testing"

	"github.com/playbymail/fh/internal/engine"
)

// TestLocationsMatchesFhcState checks the locations phase's state, not just
// its reports: after fh runs it from fhc's pre-locations snapshot, the
// locations index and every planet's economic efficiency equal fhc's
// post-locations snapshot. The reports do not show every change to the index
// (combat reads it), so the report gate alone would miss an error there.
//
// It checks both runs of the phase in a turn: the one before combat and the
// one before the strikes, which sees the ships where their jumps left them.
func TestLocationsMatchesFhcState(t *testing.T) {
	phasesRoot(t)
	for _, run := range phaseRuns() {
		for _, phase := range []string{engine.PhaseLocations, engine.PhaseStrikeLocs} {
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
			if !slices.Equal(got.Locations, want.Locations) {
				t.Errorf("%s: locations index differs from fhc\ngot:  %v\nwant: %v", label, got.Locations, want.Locations)
			}
			for i, s := range want.Systems {
				for j, p := range s.Planets {
					if g := got.Systems[i].Planets[j].EconEfficiency; g != p.EconEfficiency {
						t.Errorf("%s: planet %d %d %d #%d: econ efficiency %d, want %d", label, s.X, s.Y, s.Z, p.Orbit, g, p.EconEfficiency)
					}
				}
			}
		}
	}
}
