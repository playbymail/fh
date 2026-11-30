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
func TestLocationsMatchesFhcState(t *testing.T) {
	phasesRoot(t)
	for _, run := range phaseRuns() {
		h := newHarness(t, run, nil)
		h.ingestPre(engine.PhaseLocations)
		h.runPhase(engine.PhaseLocations)
		got, err := h.eng.LoadWorld(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		want, err := engine.LoadWorldFromDir(h.snapshot("post", engine.PhaseLocations))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.Locations, want.Locations) {
			t.Errorf("%s: locations index differs from fhc\ngot:  %v\nwant: %v", run.dir, got.Locations, want.Locations)
		}
		for i, s := range want.Systems {
			for j, p := range s.Planets {
				if g := got.Systems[i].Planets[j].EconEfficiency; g != p.EconEfficiency {
					t.Errorf("%s: planet %d %d %d #%d: econ efficiency %d, want %d", run.dir, s.X, s.Y, s.Z, p.Orbit, g, p.EconEfficiency)
				}
			}
		}
	}
}
