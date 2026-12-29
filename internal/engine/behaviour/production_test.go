package behaviour_test

import (
	"strings"
	"testing"

	"github.com/playbymail/fh/internal/engine"
)

// TestRefusedProductionEndsNoPlanet checks that END ends production only on
// a planet that produced (#113). In orders-production, species 4's turn 1
// and species 2's turn 3 end with refused PRODUCTION orders; the C engine
// then logged "End of production" for a planet that never produced: the
// one its search for the name stopped at.
func TestRefusedProductionEndsNoPlanet(t *testing.T) {
	cases := map[int]struct {
		species int
		planet  string // the planet the C engine ended production on
		ends    int    // the planets that produced
	}{
		1: {species: 4, planet: "Beta", ends: 1},
		3: {species: 2, planet: "Outpost", ends: 1},
	}
	seen := 0
	play(t, loadGame(t, "orders-production"), func(s step) {
		c, ok := cases[s.turn]
		if !ok || s.phase != engine.PhaseProduction {
			return
		}
		seen++
		before := string(s.before.SpeciesByNumber(c.species).Log)
		log := strings.TrimPrefix(string(s.after.SpeciesByNumber(c.species).Log), before)
		if !strings.Contains(log, "PRODUCTION") || !strings.Contains(log, "!!! Order ignored:") {
			t.Fatalf("%s: SP %d's log has no refused PRODUCTION order:\n%s", s, c.species, log)
		}
		if n := strings.Count(log, "End of production on PL "); n != c.ends {
			t.Errorf("%s: SP %d's log ends production %d times, want %d:\n%s", s, c.species, n, c.ends, log)
		}
		if strings.Contains(log, "End of production on PL "+c.planet+".") {
			t.Errorf("%s: SP %d's log ends production on PL %s, which did not produce", s, c.species, c.planet)
		}
	})
	if seen != len(cases) {
		t.Errorf("checked %d production phases, want %d", seen, len(cases))
	}
}
