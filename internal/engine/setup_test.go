package engine_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/playbymail/fh/internal/config"
	"github.com/playbymail/fh/internal/data/store"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// crefDir is the C reference data generate.sh writes.
const crefDir = "../../testdata/cref"

// requireCrefDir skips the test unless the reference directory dir exists.
func requireCrefDir(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(crefDir, dir)
	if _, err := os.Stat(path); err != nil {
		t.Skipf("C reference data not available: %v (run make golden-ref)", err)
	}
	return path
}

// loadDat loads the .dat files, logs and home system templates in dir
// through the binary store, from a copy so dir is left as it is.
func loadDat(t *testing.T, dir string) *model.World {
	t.Helper()
	tmp := t.TempDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if ext := filepath.Ext(e.Name()); ext == ".dat" || ext == ".log" && strings.HasPrefix(e.Name(), "sp") {
			b, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tmp, e.Name()), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	st, err := store.Create(t.Context(), tmp, store.CreateOptions{ID: "ref", Type: store.StoreBinary, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w, err := st.LoadWorld(t.Context(), "ref")
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// newSQLiteEngine returns an engine on a new, empty SQLite game.
func newSQLiteEngine(t *testing.T) *engine.Engine {
	t.Helper()
	st, err := store.NewSQLiteStore(filepath.Join(t.TempDir(), "fh.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.CreateGame(t.Context(), "g", "g"); err != nil {
		t.Fatal(err)
	}
	return engine.New(st, "g")
}

// stateJSON renders v as JSON with the back pointers that make a world
// cyclic left out.
func stateJSON(t *testing.T, v any) string {
	t.Helper()
	switch x := v.(type) {
	case *model.System:
		c := *x
		var planets []model.Planet
		for _, p := range x.Planets {
			pc := *p
			pc.System = nil
			planets = append(planets, pc)
		}
		c.Planets = nil
		v = struct {
			System  model.System
			Planets []model.Planet
		}{c, planets}
	case *model.Species:
		c := *x
		c.Log = nil
		var namplas []model.Nampla
		for _, np := range x.Namplas {
			nc := *np
			nc.Planet = nil
			namplas = append(namplas, nc)
		}
		c.Namplas = nil
		v = struct {
			Species model.Species
			Namplas []model.Nampla
		}{c, namplas}
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// sameWorld fails the test where got's galaxy, systems, species, logs or
// home system templates differ from want's.
func sameWorld(t *testing.T, got, want *model.World) {
	t.Helper()
	if got.Galaxy != want.Galaxy {
		t.Errorf("galaxy %+v, want %+v", got.Galaxy, want.Galaxy)
	}
	if len(got.Systems) != len(want.Systems) {
		t.Fatalf("%d systems, want %d", len(got.Systems), len(want.Systems))
	}
	for i, s := range got.Systems {
		if g, w := stateJSON(t, s), stateJSON(t, want.Systems[i]); g != w {
			t.Errorf("system %d:\n%s\nwant\n%s", i, g, w)
		}
	}
	if len(got.Species) != len(want.Species) {
		t.Fatalf("%d species, want %d", len(got.Species), len(want.Species))
	}
	for i, sp := range got.Species {
		if g, w := stateJSON(t, sp), stateJSON(t, want.Species[i]); g != w {
			t.Errorf("species %d:\n%s\nwant\n%s", sp.ID, g, w)
		}
		if g, w := string(sp.Log), string(want.Species[i].Log); g != w {
			t.Errorf("species %d log:\n%s\nwant\n%s", sp.ID, g, w)
		}
	}
	if g, w := stateJSON(t, got.HomeSystemTemplates), stateJSON(t, want.HomeSystemTemplates); g != w {
		t.Errorf("home system templates:\n%s\nwant\n%s", g, w)
	}
}

// TestSetupMatchesC creates a game with fh the way generate.sh creates the
// reference game with the C engine, and checks fh's state after each step
// equals the C engine's: the galaxy of `create galaxy --species=9`, the home
// system templates, and the species of examples/species.cfg with
// --radius=6, with their logs.
func TestSetupMatchesC(t *testing.T) {
	galaxyRef := requireCrefDir(t, "galaxy")
	setupRef := requireCrefDir(t, "setup")
	ctx := t.Context()
	eng := newSQLiteEngine(t)

	if _, err := eng.CreateGalaxy(ctx, engine.GalaxyOptions{Species: 9}); err != nil {
		t.Fatal(err)
	}
	got, err := eng.LoadWorld(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("galaxy", func(t *testing.T) { sameWorld(t, got, loadDat(t, galaxyRef)) })

	if err := eng.CreateHomeSystemTemplates(ctx); err != nil {
		t.Fatal(err)
	}
	cfgs, err := config.ReadSpecies(filepath.Join(setupRef, "species.cfg"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateSpecies(ctx, cfgs, 6); err != nil {
		t.Fatal(err)
	}
	if got, err = eng.LoadWorld(ctx); err != nil {
		t.Fatal(err)
	}
	t.Run("species", func(t *testing.T) { sameWorld(t, got, loadDat(t, setupRef)) })
}

// TestDefaultOrdersMatchC checks fh's default orders for each turn of the
// default-orders game, and the message they add to each species' log,
// against the C engine's `create orders`. Turn 1 makes them after
// locations; later turns make them first, from the state the previous turn
// finished with, so their pre-locations snapshot already has them.
func TestDefaultOrdersMatchC(t *testing.T) {
	requireCrefDir(t, "phases/turn1")
	for turn := 1; turn <= 4; turn++ {
		t.Run(fmt.Sprintf("turn%d", turn), func(t *testing.T) {
			ctx := t.Context()
			src := filepath.Join(crefDir, "phases", "turn1", "post-locations")
			ref := filepath.Join(crefDir, "phases", "turn1", "pre-combat")
			if turn > 1 {
				src = filepath.Join(crefDir, "phases", fmt.Sprintf("turn%d", turn-1), "post-finish")
				ref = filepath.Join(crefDir, "phases", fmt.Sprintf("turn%d", turn), "pre-locations")
			}
			eng := newSQLiteEngine(t)
			if err := eng.IngestDir(ctx, src); err != nil {
				t.Fatal(err)
			}
			message, err := os.ReadFile(filepath.Join(src, "noorders.txt"))
			if err != nil {
				t.Fatal(err)
			}
			orders, err := eng.CreateOrders(ctx, message, func(int) bool { return true })
			if err != nil {
				t.Fatal(err)
			}
			w, err := eng.LoadWorld(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, sp := range w.Species {
				want, err := os.ReadFile(filepath.Join(ref, fmt.Sprintf("sp%02d.ord", sp.ID)))
				if err != nil {
					t.Fatal(err)
				}
				if string(orders[sp.ID]) != string(want) {
					t.Errorf("sp%02d.ord:\n%s\nwant\n%s", sp.ID, orders[sp.ID], want)
				}
				want, err = os.ReadFile(filepath.Join(ref, fmt.Sprintf("sp%02d.log", sp.ID)))
				if err != nil {
					t.Fatal(err)
				}
				if string(sp.Log) != string(want) {
					t.Errorf("sp%02d.log:\n%s\nwant\n%s", sp.ID, sp.Log, want)
				}
			}
		})
	}
}

// TestStatsMatchC checks fh's statistics after every turn of every
// reference run against the C engine's `stats`, less its "loading" lines.
func TestStatsMatchC(t *testing.T) {
	requireCrefDir(t, "phases/turn1")
	for _, run := range phaseRuns() {
		t.Run(run.dir, func(t *testing.T) {
			name := fmt.Sprintf("stats.t%d.log", run.turn)
			if run.turn == 1 && (run.dir == "turn1" || !strings.Contains(run.orders, "/")) {
				name = "stats.log"
			}
			want, err := os.ReadFile(filepath.Join(crefDir, run.ref, name))
			if err != nil {
				t.Fatal(err)
			}
			w, err := engine.LoadWorldFromDir(filepath.Join(crefDir, "phases", run.dir, "post-finish"))
			if err != nil {
				t.Fatal(err)
			}
			_, body, _ := strings.Cut(string(want), "species  data...\n")
			if got := engine.Stats(w); got != body {
				t.Errorf("stats:\n%s\nwant\n%s", got, body)
			}
		})
	}
}
