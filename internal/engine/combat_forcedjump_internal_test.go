package engine

import (
	"testing"

	"github.com/playbymail/fh/internal/engine/rng"
	"github.com/playbymail/fh/internal/model"
)

// TestForcedJumpStaysInGalaxy checks where forced jump and forced misjump
// units send a ship (#116): a forced jump goes one or two parsecs along each
// axis and stops at the galaxy's edges, and a forced misjump goes anywhere
// in the galaxy. A galaxy's coordinates run from 0 to twice its radius less
// one.
func TestForcedJumpStaysInGalaxy(t *testing.T) {
	const radius = 6
	const far = 2*radius - 1
	for _, tc := range []struct {
		name    string
		item    int
		x, y, z int // the battle
	}{
		{"forced jump at the far corner", model.FJ, far, far, far},
		{"forced jump at the near corner", model.FJ, 0, 0, 0},
		{"forced jump next to the edges", model.FJ, far - 1, 1, far},
		{"forced misjump", model.FM, radius, radius, radius},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := map[int]bool{} // the x coordinates ships were sent to
			jumps := 0
			for seed := range uint64(500) {
				c := &combatPhase{
					w:    &model.World{Galaxy: model.Galaxy{Radius: radius}},
					rand: rng.NewAlgorithmM(seed),
				}
				c.log.init()
				base := &model.Ship{Name: "Bulwark", Class: model.BA, ShipType: model.Starbase, Tonnage: 20, X: tc.x, Y: tc.y, Z: tc.z}
				base.ItemQuantity[tc.item] = 60
				target := &model.Ship{Name: "Raider", Class: 2 /* an escort */, Tonnage: 5, X: tc.x, Y: tc.y, Z: tc.z}
				b := &battle{x: tc.x, y: tc.y, z: tc.z, who: []*combatant{
					{sp: &model.Species{ID: 1, Name: "One"}}, {sp: &model.Species{ID: 2, Name: "Two"}},
				}}
				att, def := &unit{sp: 0, ship: base}, &unit{sp: 1, ship: target, shotsLeft: 1}
				total := 1
				if !c.forcedJump(att, def, &total, b) {
					t.Fatalf("seed %d: the units were not used", seed)
				}
				if target.Status != model.ForcedJump {
					continue // The attempt failed.
				}
				jumps++
				if target.PN != 0 {
					t.Errorf("seed %d: the ship waits at orbit %d, want 0", seed, target.PN)
				}
				dest := [3]int{target.DestX, target.DestY, target.DestZ}
				for i, from := range [3]int{tc.x, tc.y, tc.z} {
					v := dest[i]
					if v < 0 || v > far {
						t.Fatalf("seed %d: sent to %v, outside a galaxy of radius %d", seed, dest, radius)
					}
					if d := max(v-from, from-v); tc.item == model.FJ && d > 2 {
						t.Fatalf("seed %d: forced to jump from %d %d %d to %v, more than 2 parsecs on an axis", seed, tc.x, tc.y, tc.z, dest)
					}
				}
				seen[dest[0]] = true
			}
			if jumps < 100 {
				t.Fatalf("%d of 500 attempts succeeded; want most of them", jumps)
			}
			// A misjump reaches every coordinate; a forced jump at the far
			// edge reaches the edge itself.
			if tc.item == model.FM && len(seen) != 2*radius {
				t.Errorf("misjumps reached %d x coordinates, want all %d", len(seen), 2*radius)
			}
			if tc.item == model.FJ && tc.x == far && !seen[far] {
				t.Errorf("no forced jump from x = %d stayed at the edge", far)
			}
		})
	}
}
