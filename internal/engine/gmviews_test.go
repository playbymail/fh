package engine_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// loadingLines matches the C engine's "loading ... data..." progress lines,
// which fh does not print.
var loadingLines = regexp.MustCompile(`(?m)^fh: .*: loading .*\n`)

// TestGMViewsMatchC checks fh's list, scan, scan-near and show views against
// the C engine's output for the same state: the end of turn 1 and the end of
// the combat-units scenario, and a galaxy with a home planet in orbit 1,
// which list galaxy's home-system check misses (Far-Horizons#25).
func TestGMViewsMatchC(t *testing.T) {
	requireCrefDir(t, "phases/combat-units")
	turn1 := filepath.Join(crefDir, "turn1")
	units := filepath.Join(crefDir, "combat-units")
	home := filepath.Join(crefDir, "home-orbit1")
	worlds := map[string]*model.World{}
	for dir, state := range map[string]string{
		turn1: turn1,
		units: filepath.Join(crefDir, "phases", "combat-units", "t5", "post-finish"),
		home:  home,
	} {
		w, err := engine.LoadWorldFromDir(state)
		if os.IsNotExist(err) {
			continue // the case below skips
		} else if err != nil {
			t.Fatal(err)
		}
		worlds[dir] = w
	}
	sp := func(w *model.World, n int) *model.Species { return w.SpeciesByNumber(n) }
	showValues := func(w *model.World) string {
		var vs []string
		for _, name := range []string{"num_stars", "num_species", "num_planets", "num_natural_wormholes", "radius", "d_num_species", "turn_number"} {
			v, err := engine.ShowValue(w, name)
			if err != nil {
				t.Fatal(err)
			}
			vs = append(vs, fmt.Sprint(v))
		}
		return strings.Join(vs, " ") + "\n"
	}
	t.Run("setup/inspect.log", func(t *testing.T) {
		want, err := os.ReadFile(filepath.Join(crefDir, "setup", "inspect.log"))
		if err != nil {
			t.Skipf("C reference output not available: %v (run make golden-ref)", err)
		}
		// fh lists only the .dat record sizes, the last lines of fhc's table.
		_, body, _ := strings.Cut(string(want), "inspect: sizeof(binary_")
		if got := engine.Inspect(); got != "inspect: sizeof(binary_"+body {
			t.Errorf("got:\n%s\nwant:\n%s", got, "inspect: sizeof(binary_"+body)
		}
	})
	for _, tc := range []struct {
		dir, log string
		view     func(w *model.World) string
	}{
		{turn1, "list_galaxy.log", func(w *model.World) string { return engine.ListGalaxy(w, true, false) }},
		{turn1, "list_galaxy_nopl.log", func(w *model.World) string { return engine.ListGalaxy(w, false, false) }},
		{turn1, "list_galaxy_worm.log", func(w *model.World) string { return engine.ListGalaxy(w, true, true) }},
		{turn1, "list_scanned_sp1.log", func(w *model.World) string { return engine.ListScanned(w, sp(w, 1)) }},
		{turn1, "list_scanned_sp2.log", func(w *model.World) string { return engine.ListScanned(w, sp(w, 2)) }},
		{turn1, "show_values.log", showValues},
		{turn1, "show_galaxy_ascii.log", engine.ShowGalaxyASCII},
		{turn1, "show_galaxy.map", func(w *model.World) string { m, _ := engine.ShowGalaxyMap(w); return m }},
		{turn1, "show_galaxy.log", func(w *model.World) string {
			_, pages := engine.ShowGalaxyMap(w)
			return fmt.Sprintf("\nI will generate %d page(s).\n\n", pages)
		}},
		{turn1, "scan_sp1.log", func(w *model.World) string { return engine.Scan(w, sp(w, 1), 22, 25, 25) }},
		{turn1, "scan_near.log", func(w *model.World) string { return engine.ScanNear(w, 22, 25, 25, 17) }},
		{turn1, "scan_near_systems.log", func(w *model.World) string { return engine.ScanNearSystems(w, 22, 25, 25, 10) }},
		{home, "list_galaxy.log", func(w *model.World) string { return engine.ListGalaxy(w, true, false) }},
		{units, "list_scanned_sp2.log", func(w *model.World) string { return engine.ListScanned(w, sp(w, 2)) }},
		{units, "scan_sp2.log", func(w *model.World) string { return engine.Scan(w, sp(w, 2), 20, 24, 26) }},
		{units, "scan_near.log", func(w *model.World) string { return engine.ScanNear(w, 20, 24, 26, 10) }},
		{units, "scan_near_systems.log", func(w *model.World) string { return engine.ScanNearSystems(w, 20, 24, 26, 10) }},
	} {
		t.Run(filepath.Base(tc.dir)+"/"+tc.log, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join(tc.dir, tc.log))
			if err != nil {
				t.Skipf("C reference output not available: %v (run make golden-ref)", err)
			}
			body := loadingLines.ReplaceAllString(string(want), "")
			if got := tc.view(worlds[tc.dir]); got != body {
				t.Errorf("got:\n%s\nwant:\n%s", got, body)
			}
		})
	}
}
