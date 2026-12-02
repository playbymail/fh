package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/playbymail/fh/internal/data/serverdb"
	"github.com/playbymail/fh/internal/engine"
)

// TestGMConfig checks /games/{game}/gm/config defaults, validation with engine
// error messages, saving game details + galaxy parameters + master seed, and
// persistence across server restarts (#86, #106).
func TestGMConfig(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := serverdb.Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	gmID := addAccount(t, st, serverdb.Account{Username: "gm", DisplayName: "Grace", Gamemaster: true})
	gameID, err := st.CreateGame(ctx, serverdb.Game{Name: "Tidepool"}, gmID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(st)
	if err != nil {
		t.Fatal(err)
	}
	gmCookie := signIn(t, h, "gm")

	// Before anything is saved, /gm/config shows SuggestGalaxy defaults (15, 90, 20).
	res, body := get(t, h, gmPath(gameID)+"/config", gmCookie, false)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /gm/config = %d, want 200", res.StatusCode)
	}
	for _, want := range []string{`value="15"`, `value="90"`, `value="20"`} {
		if !strings.Contains(body, want) {
			t.Errorf("default /gm/config missing %s", want)
		}
	}

	// Out-of-range parameters are refused with the engine's messages.
	for _, tc := range []struct {
		name    string
		species string
		stars   string
		radius  string
		want    string
	}{
		{"too many species", "999", "90", "20", "Species must be between 1 and 100."},
		{"too few stars", "5", "4", "12", "Galaxy must have between 12 and 1000 star systems."},
		{"radius too small", "5", "90", "3", "Galaxy must have a radius between 6 and 50 parsecs."},
		{"density too crowded", "15", "500", "10", "Galactic radius is too small for 500 stars."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, body := postForm(t, h, gmPath(gameID)+"/config", url.Values{
				"name":    {"Tidepool"},
				"seed":    {"197721"},
				"species": {tc.species},
				"stars":   {tc.stars},
				"radius":  {tc.radius},
			}, gmCookie)
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200 with validation error", res.StatusCode)
			}
			if !strings.Contains(body, tc.want) {
				t.Errorf("missing error %q in response", tc.want)
			}
		})
	}

	// Valid save persists details, galaxy parameters, and master seed.
	res, _ = postForm(t, h, gmPath(gameID)+"/config", url.Values{
		"name":           {"Tidepool Redux"},
		"description":    {"A test campaign"},
		"turn_frequency": {"Weekly"},
		"house_rules":    {"Be kind"},
		"seed":           {"197721"},
		"species":        {"8"},
		"stars":          {"72"},
		"radius":         {"18"},
		"less_crowded":   {"1"},
	}, gmCookie)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /gm/config valid = %d, want 303", res.StatusCode)
	}

	// Restart the server on the same database file; parameters survive and
	// /gm/generate uses them as its defaults.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st2, err := serverdb.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	h2, err := New(st2)
	if err != nil {
		t.Fatal(err)
	}
	gmCookie2 := signIn(t, h2, "gm")

	res, body = get(t, h2, gmPath(gameID)+"/generate", gmCookie2, false)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /gm/generate after restart = %d, want 200", res.StatusCode)
	}
	for _, want := range []string{`value="197721"`, `value="8"`, `value="72"`, `value="18"`, `checked`} {
		if !strings.Contains(body, want) {
			t.Errorf("/gm/generate after restart missing %s", want)
		}
	}
}

// TestGMGeneratePreviewAndCommit checks that previewing renders an SVG map
// without modifying the store, committing runs as a #98 job and produces the
// exact same galaxy as engine.GenerateGalaxy plus home system templates, and
// replacing works before species are initialized (#86, #98, #106).
func TestGMGeneratePreviewAndCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, st := newTestServer(t)

	gmID := addAccount(t, st, serverdb.Account{Username: "gm", DisplayName: "Grace", Gamemaster: true})
	gameID, err := st.CreateGame(ctx, serverdb.Game{Name: "Tidepool"}, gmID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	gmCookie := signIn(t, h, "gm")

	// Save initial config inputs so we can verify committing does not alter them (#106).
	savedCfg := serverdb.GalaxyConfig{Species: 6, Stars: 36, Radius: 14, LessCrowded: false, Seed: 777}
	if err := st.SetGalaxyConfig(ctx, gmID, gameID, savedCfg); err != nil {
		t.Fatal(err)
	}

	// Preview renders an SVG map and changes nothing in the store.
	const seed uint64 = 424242
	opts := engine.GalaxyOptions{Species: 4, Stars: 24, Radius: 12}
	res, body := postForm(t, h, gmPath(gameID)+"/generate", url.Values{
		"seed":    {"424242"},
		"species": {"4"},
		"stars":   {"24"},
		"radius":  {"12"},
	}, gmCookie)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("POST /gm/generate preview = %d, want 200", res.StatusCode)
	}
	if !strings.Contains(body, `<svg class="map"`) || !strings.Contains(body, "Preview only") {
		t.Errorf("preview response missing SVG map or preview notice")
	}
	g, err := st.Game(ctx, gameID)
	if err != nil {
		t.Fatal(err)
	}
	if g.HasGalaxy {
		t.Fatal("preview modified the store: HasGalaxy = true, want false")
	}
	if jobs, _ := st.Jobs(ctx, 10); len(jobs) != 0 {
		t.Errorf("preview created %d jobs, want 0", len(jobs))
	}

	// Out-of-range preview is refused with the engine's message.
	res, body = postForm(t, h, gmPath(gameID)+"/generate", url.Values{
		"seed":    {"424242"},
		"species": {"4"},
		"stars":   {"5"},
		"radius":  {"12"},
	}, gmCookie)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "Galaxy must have between 12 and 1000 star systems.") {
		t.Errorf("out-of-range preview: status=%d, missing engine error", res.StatusCode)
	}

	// Commit generates the galaxy + home system templates as a #98 job.
	res, _ = postForm(t, h, gmPath(gameID)+"/generate/commit", url.Values{
		"seed":    {"424242"},
		"species": {"4"},
		"stars":   {"24"},
		"radius":  {"12"},
	}, gmCookie)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /gm/generate/commit = %d, want 303", res.StatusCode)
	}

	// Committed world matches engine.GenerateGalaxy for the same seed and options.
	expected, err := engine.GenerateGalaxy(seed, opts)
	if err != nil {
		t.Fatal(err)
	}
	gotWorld, err := st.WorldStore(gameID, 0).LoadWorld(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if gotWorld.Galaxy.DNumSpecies != expected.Galaxy.DNumSpecies ||
		gotWorld.Galaxy.Radius != expected.Galaxy.Radius ||
		len(gotWorld.Systems) != len(expected.Systems) {
		t.Fatalf("committed galaxy = (%d species, %d stars, r=%d), want (%d, %d, r=%d)",
			gotWorld.Galaxy.DNumSpecies, len(gotWorld.Systems), gotWorld.Galaxy.Radius,
			expected.Galaxy.DNumSpecies, len(expected.Systems), expected.Galaxy.Radius)
	}
	for i := range expected.Systems {
		a, b := gotWorld.Systems[i], expected.Systems[i]
		if a.X != b.X || a.Y != b.Y || a.Z != b.Z || len(a.Planets) != len(b.Planets) {
			t.Fatalf("system %d = (%d,%d,%d %dp), want (%d,%d,%d %dp)",
				i, a.X, a.Y, a.Z, len(a.Planets), b.X, b.Y, b.Z, len(b.Planets))
		}
	}
	if len(gotWorld.HomeSystemTemplates) == 0 {
		t.Errorf("home system templates were not created")
	}

	// A completed #98 job was recorded.
	jobs, err := st.Jobs(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].Kind != serverdb.JobGenerateGalaxy || jobs[0].Status != serverdb.JobCompleted {
		t.Errorf("jobs after commit = %+v, want 1 completed generate-galaxy job", jobs)
	}

	// Game seed was persisted, while saved config inputs were not overwritten (#106).
	cfgAfter, saved, err := st.GalaxyConfig(ctx, gameID)
	if err != nil {
		t.Fatal(err)
	}
	if !saved || cfgAfter.Seed != seed {
		t.Errorf("after commit: saved=%v seed=%d, want true and %d", saved, cfgAfter.Seed, seed)
	}
	if cfgAfter.Species != savedCfg.Species || cfgAfter.Stars != savedCfg.Stars || cfgAfter.Radius != savedCfg.Radius {
		t.Errorf("committing overwrote saved config inputs: got %+v, want inputs (%d, %d, %d)",
			cfgAfter, savedCfg.Species, savedCfg.Stars, savedCfg.Radius)
	}

	// /gm/config now shows the committed world's values and read-only inputs.
	res, body = get(t, h, gmPath(gameID)+"/config", gmCookie, false)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /gm/config after commit = %d, want 200", res.StatusCode)
	}
	if !strings.Contains(body, "Committed galaxy") || !strings.Contains(body, "24 stars") || !strings.Contains(body, "readonly") {
		t.Errorf("/gm/config after commit should show committed world values as readonly")
	}

	// Replacing the galaxy before species are initialized works and leaves a second job.
	res, _ = postForm(t, h, gmPath(gameID)+"/generate/commit", url.Values{
		"seed":    {"999999"},
		"species": {"5"},
		"stars":   {"30"},
		"radius":  {"14"},
	}, gmCookie)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("replace commit = %d, want 303", res.StatusCode)
	}
	replacedWorld, err := st.WorldStore(gameID, 0).LoadWorld(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(replacedWorld.Systems) != 30 || replacedWorld.Galaxy.Radius != 14 {
		t.Errorf("replaced galaxy = (%d stars, r=%d), want (30, 14)", len(replacedWorld.Systems), replacedWorld.Galaxy.Radius)
	}
	jobs, _ = st.Jobs(ctx, 10)
	if len(jobs) != 2 {
		t.Errorf("jobs after replace = %d, want 2", len(jobs))
	}
}
