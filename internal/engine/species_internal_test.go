package engine

import (
	"testing"

	"github.com/playbymail/fh/internal/config"
	"github.com/playbymail/fh/internal/model"
)

// TestCreateSpeciesNeedsLifeSupport checks that a species cannot be created
// with a life support level of 0 (#112): the engine divides by it.
func TestCreateSpeciesNeedsLifeSupport(t *testing.T) {
	const want = "species life support tech level must be at least 1"
	base := config.SpeciesConfig{Name: "Alderaan", GovtName: "His Majesty", GovtType: "Monarchy", Homeworld: "Optimus", ML: 5, GV: 5, BI: 5}
	for _, tc := range []struct {
		name       string
		ls, techLS int
		refused    bool
	}{
		{"no ls", 0, 0, true},
		{"ls", 1, 0, false},
		{"x-tech-ls only", 0, 3, false},
	} {
		c := base
		c.ML -= tc.ls
		c.LS = tc.ls
		c.Experimental.TechLS = tc.techLS
		// With no star system the creation fails after the checks, with
		// another error.
		w := &model.World{Galaxy: model.Galaxy{DNumSpecies: 1}}
		_, err := createSpecies(dice{}, w, &c, 1)
		if got := err != nil && err.Error() == want; got != tc.refused {
			t.Errorf("%s: error %v, refused for life support = %v, want %v", tc.name, err, got, tc.refused)
		}
	}
}

// TestUpdateSpeciesNeedsLifeSupport checks that update species refuses a life
// support level of 0 and changes nothing (#112), and still takes 0 for the
// other levels.
func TestUpdateSpeciesNeedsLifeSupport(t *testing.T) {
	sp := &model.Species{ID: 1}
	sp.TechLevel[model.LS] = 4
	sp.TechLevel[model.BI] = 4
	w := &model.World{Galaxy: model.Galaxy{NumSpecies: 1}, Species: []*model.Species{sp}}
	if _, err := UpdateSpecies(w, []string{"1", "ls", "0"}); err == nil || err.Error() != "life support tech level must be at least 1" {
		t.Errorf("ls 0: error %v", err)
	}
	if sp.TechLevel[model.LS] != 4 {
		t.Errorf("ls 0: life support is now %d, want 4", sp.TechLevel[model.LS])
	}
	if _, err := UpdateSpecies(w, []string{"1", "ls", "1", "bi", "0"}); err != nil {
		t.Errorf("ls 1 bi 0: %v", err)
	}
	if sp.TechLevel[model.LS] != 1 || sp.TechLevel[model.BI] != 0 {
		t.Errorf("ls 1 bi 0: life support %d, biology %d", sp.TechLevel[model.LS], sp.TechLevel[model.BI])
	}
}
