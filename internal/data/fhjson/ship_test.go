package fhjson

import (
	"encoding/json"
	"testing"

	"github.com/playbymail/fh/internal/model"
)

// TestJustJumpedRoundTrip checks that just_jumped keeps every value the C
// engine gives it. The C engine exports it as an int, and 50 (MOVE) and 99
// (wormhole) mean something different from 1 (JUMP), so it must not be read
// as a bool (#66).
func TestJustJumpedRoundTrip(t *testing.T) {
	for _, v := range []int{0, 1, 50, 99} {
		sp := &model.Species{ID: 1, Ships: []*model.Ship{{Name: "Ship", JustJumped: v}}}
		data, err := json.Marshal(buildSpeciesFile(sp))
		if err != nil {
			t.Fatalf("just_jumped %d: marshal: %v", v, err)
		}
		var sf speciesFile
		if err := json.Unmarshal(data, &sf); err != nil {
			t.Fatalf("just_jumped %d: unmarshal: %v", v, err)
		}
		got := buildSpecies(&sf)
		if len(got.Ships) != 1 {
			t.Fatalf("just_jumped %d: got %d ships, want 1", v, len(got.Ships))
		}
		if got.Ships[0].JustJumped != v {
			t.Errorf("just_jumped: got %d, want %d", got.Ships[0].JustJumped, v)
		}
	}
}

// TestJustJumpedFromC checks the field parses from the C engine's JSON, which
// writes it as a number.
func TestJustJumpedFromC(t *testing.T) {
	var sh shipJSON
	if err := json.Unmarshal([]byte(`{"name":"Ship","just_jumped":50}`), &sh); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if sh.JustJumped != 50 {
		t.Errorf("just_jumped: got %d, want 50", sh.JustJumped)
	}
}
