package web

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/playbymail/fh/internal/data/serverdb"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// Turn 0 galaxy configuration and generation (#86, #106).

// galaxyFixed reports whether a game's galaxy can no longer be replaced:
// once species have been initialized (#87) or turn 0 has been released, the
// galaxy is fixed.
func galaxyFixed(g *serverdb.Game) bool {
	return g.Species > 0 || g.HasReleasedTurn || (g.State != serverdb.GameSetup && g.State != serverdb.GameRecruiting)
}

// defaultGalaxyConfig returns engine.SuggestGalaxy's defaults paired with
// seed.
func defaultGalaxyConfig(seed uint64) serverdb.GalaxyConfig {
	o, _ := engine.SuggestGalaxy(engine.GalaxyOptions{Species: 15}, true)
	return serverdb.GalaxyConfig{
		Species:     o.Species,
		Stars:       o.Stars,
		Radius:      o.Radius,
		LessCrowded: o.LessCrowded,
		Seed:        seed,
	}
}

// randomSeed returns a cryptographically random uint64 engine seed.
func randomSeed() uint64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return binary.BigEndian.Uint64(b[:])
}

// galaxySummary holds the metrics shown for a previewed or committed galaxy.
type galaxySummary struct {
	Species     int
	Stars       int
	Radius      int
	Planets     int
	Wormholes   int
	HomeSystems int
}

func summarizeWorld(w *model.World) *galaxySummary {
	if w == nil {
		return nil
	}
	s := &galaxySummary{
		Species: w.Galaxy.DNumSpecies,
		Stars:   len(w.Systems),
		Radius:  w.Galaxy.Radius,
	}
	for _, sys := range w.Systems {
		s.Planets += len(sys.Planets)
		if sys.WormHere {
			s.Wormholes++
		}
		if sys.HomeSystem {
			s.HomeSystems++
		}
	}
	s.Wormholes /= 2
	return s
}

// svgStar is one star plotted on the XY preview map.
type svgStar struct {
	CX         int
	CY         int
	R          string
	Fill       string
	Title      string
	HomeSystem bool
	WormHere   bool
}

// svgLink is one natural wormhole pair plotted on the XY preview map.
type svgLink struct {
	X1, Y1, X2, Y2 int
}

// svgMap is the server-rendered SVG XY projection partial (#86), which #91
// will replace with the full viewer.
type svgMap struct {
	Radius int
	Stars  []svgStar
	Links  []svgLink
}

// buildPreviewMap projects a World's stars onto a 760x440 SVG viewport
// centered at (380, 220) with galactic radius 196.
func buildPreviewMap(w *model.World) *svgMap {
	if w == nil || w.Galaxy.Radius <= 0 {
		return nil
	}
	const (
		cx0  = 380.0
		cy0  = 220.0
		mapR = 196.0
	)
	r := float64(w.Galaxy.Radius)
	project := func(x, y int) (int, int) {
		px := cx0 + ((float64(x)-r)/r)*mapR
		py := cy0 + ((float64(y)-r)/r)*mapR
		return int(px + 0.5), int(py + 0.5)
	}

	m := &svgMap{Radius: w.Galaxy.Radius}
	for _, sys := range w.Systems {
		px, py := project(sys.X, sys.Y)
		st := svgStar{
			CX:         px,
			CY:         py,
			R:          "2.5",
			Fill:       "#9baec1",
			HomeSystem: sys.HomeSystem,
			WormHere:   sys.WormHere,
		}
		title := fmt.Sprintf("(%d, %d, %d) · %d planets", sys.X, sys.Y, sys.Z, len(sys.Planets))
		if sys.HomeSystem {
			st.R = "5"
			st.Fill = "#74d6db"
			title += " · Home system"
		} else if sys.WormHere {
			st.R = "3.5"
			st.Fill = "#e9bc71"
			title += " · Wormhole"
		}
		st.Title = title
		m.Stars = append(m.Stars, st)

		if sys.WormHere && (sys.X < sys.WormX || (sys.X == sys.WormX && sys.Y < sys.WormY)) {
			x2, y2 := project(sys.WormX, sys.WormY)
			m.Links = append(m.Links, svgLink{X1: px, Y1: py, X2: x2, Y2: y2})
		}
	}
	return m
}

// gmConfigView is the /games/{game}/gm/config page (#86, #106).
type gmConfigView struct {
	Name          string
	Description   string
	TurnFrequency string
	HouseRules    string
	Seed          string
	Species       string
	Stars         string
	Radius        string
	LessCrowded   bool

	// Engine bounds for display and HTML min/max attributes.
	MinSpecies, MaxSpecies int
	MinStars, MaxStars     int
	MinRadius, MaxRadius   int

	HasGalaxy   bool
	Fixed       bool
	Committed   *galaxySummary
	SavedNotice bool
	Error       string
}

func configBounds(v *gmConfigView) {
	v.MinSpecies, v.MaxSpecies = engine.MinGalaxySpecies, engine.MaxGalaxySpecies
	v.MinStars, v.MaxStars = engine.MinGalaxyStars, engine.MaxGalaxyStars
	v.MinRadius, v.MaxRadius = engine.MinGalaxyRadius, engine.MaxGalaxyRadius
}

// gmConfig loads /games/{game}/gm/config.
func (s *server) gmConfig(r *http.Request) (any, error) {
	g := gameOf(r)
	cfg, saved, err := s.st.GalaxyConfig(r.Context(), g.ID)
	if err != nil {
		return nil, err
	}
	if !saved {
		cfg = defaultGalaxyConfig(cfg.Seed)
	}
	v := gmConfigView{
		Name:          g.Name,
		Description:   g.Description,
		TurnFrequency: g.TurnFrequency,
		HouseRules:    g.HouseRules,
		Seed:          strconv.FormatUint(cfg.Seed, 10),
		Species:       strconv.Itoa(cfg.Species),
		Stars:         strconv.Itoa(cfg.Stars),
		Radius:        strconv.Itoa(cfg.Radius),
		LessCrowded:   cfg.LessCrowded,
		HasGalaxy:     g.HasGalaxy,
		Fixed:         galaxyFixed(g),
		SavedNotice:   r.URL.Query().Get("saved") == "1",
	}
	configBounds(&v)
	if g.HasGalaxy {
		w, err := s.st.WorldStore(g.ID, 0).LoadWorld(r.Context(), "")
		if err != nil {
			return nil, err
		}
		v.Committed = summarizeWorld(w)
		// Once the galaxy is committed, show the values the world holds (#106).
		v.Species = strconv.Itoa(v.Committed.Species)
		v.Stars = strconv.Itoa(v.Committed.Stars)
		v.Radius = strconv.Itoa(v.Committed.Radius)
	}
	return v, nil
}

// parseGalaxyForm parses seed and GalaxyOptions from a form submission.
func parseGalaxyForm(r *http.Request) (seed uint64, opts engine.GalaxyOptions, err error) {
	seedText := strings.TrimSpace(r.PostFormValue("seed"))
	if seedText == "" {
		seed = randomSeed()
	} else {
		seed, err = strconv.ParseUint(seedText, 10, 64)
		if err != nil {
			return 0, engine.GalaxyOptions{}, errors.New("master seed must be a non-negative integer")
		}
	}
	species, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("species")))
	if err != nil {
		return 0, engine.GalaxyOptions{}, fmt.Errorf("species must be between %d and %d", engine.MinGalaxySpecies, engine.MaxGalaxySpecies)
	}
	starsText := strings.TrimSpace(r.PostFormValue("stars"))
	stars := 0
	if starsText != "" {
		stars, err = strconv.Atoi(starsText)
		if err != nil {
			return 0, engine.GalaxyOptions{}, fmt.Errorf("galaxy must have between %d and %d star systems", engine.MinGalaxyStars, engine.MaxGalaxyStars)
		}
	}
	radiusText := strings.TrimSpace(r.PostFormValue("radius"))
	radius := 0
	if radiusText != "" {
		radius, err = strconv.Atoi(radiusText)
		if err != nil {
			return 0, engine.GalaxyOptions{}, fmt.Errorf("galaxy must have a radius between %d and %d parsecs", engine.MinGalaxyRadius, engine.MaxGalaxyRadius)
		}
	}
	opts = engine.GalaxyOptions{
		Species:     species,
		Stars:       stars,
		Radius:      radius,
		LessCrowded: r.PostFormValue("less_crowded") != "",
	}
	opts, err = engine.ValidateGalaxyOptions(opts)
	if err != nil {
		return 0, engine.GalaxyOptions{}, err
	}
	return seed, opts, nil
}

// saveConfig handles POST /games/{game}/gm/config (#86, #106).
func (s *server) saveConfig(w http.ResponseWriter, r *http.Request) {
	g := gameOf(r)
	v := gmConfigView{
		Name:          r.PostFormValue("name"),
		Description:   r.PostFormValue("description"),
		TurnFrequency: r.PostFormValue("turn_frequency"),
		HouseRules:    r.PostFormValue("house_rules"),
		Seed:          strings.TrimSpace(r.PostFormValue("seed")),
		Species:       strings.TrimSpace(r.PostFormValue("species")),
		Stars:         strings.TrimSpace(r.PostFormValue("stars")),
		Radius:        strings.TrimSpace(r.PostFormValue("radius")),
		LessCrowded:   r.PostFormValue("less_crowded") != "",
		HasGalaxy:     g.HasGalaxy,
		Fixed:         galaxyFixed(g),
	}
	configBounds(&v)
	refuse := func(err error) {
		if g.HasGalaxy {
			if world, werr := s.st.WorldStore(g.ID, 0).LoadWorld(r.Context(), ""); werr == nil {
				v.Committed = summarizeWorld(world)
				v.Species = strconv.Itoa(v.Committed.Species)
				v.Stars = strconv.Itoa(v.Committed.Stars)
				v.Radius = strconv.Itoa(v.Committed.Radius)
			}
		}
		v.Error = sentence(err)
		s.render(w, r, s.pages["gm-config"], v)
	}

	// Validate galaxy parameters before making any change when the galaxy has
	// not been committed yet.
	var cfg serverdb.GalaxyConfig
	if !g.HasGalaxy {
		seed, opts, err := parseGalaxyForm(r)
		if err != nil {
			refuse(err)
			return
		}
		cfg = serverdb.GalaxyConfig{
			Species:     opts.Species,
			Stars:       opts.Stars,
			Radius:      opts.Radius,
			LessCrowded: opts.LessCrowded,
			Seed:        seed,
		}
	}

	if err := s.st.UpdateGameDetails(r.Context(), viewer(r).ID, g.ID, v.Name, v.Description, v.TurnFrequency, v.HouseRules); err != nil {
		if errors.Is(err, serverdb.ErrBadGameName) || errors.Is(err, serverdb.ErrGameTextTooLong) {
			refuse(err)
			return
		}
		http.Error(w, "the configuration could not be saved", http.StatusInternalServerError)
		return
	}
	if !g.HasGalaxy {
		if err := s.st.SetGalaxyConfig(r.Context(), viewer(r).ID, g.ID, cfg); err != nil {
			http.Error(w, "the galaxy parameters could not be saved", http.StatusInternalServerError)
			return
		}
	}
	redirect(w, r, gmPath(g.ID)+"/config?saved=1")
}

// gmGenerateView is the /games/{game}/gm/generate page (#86).
type gmGenerateView struct {
	Seed        string
	Species     string
	Stars       string
	Radius      string
	LessCrowded bool

	MinSpecies, MaxSpecies int
	MinStars, MaxStars     int
	MinRadius, MaxRadius   int

	HasGalaxy       bool
	Fixed           bool
	Preview         bool // true when showing an unsaved preview
	CommittedNotice bool
	Summary         *galaxySummary
	Map             *svgMap
	Error           string
}

func generateBounds(v *gmGenerateView) {
	v.MinSpecies, v.MaxSpecies = engine.MinGalaxySpecies, engine.MaxGalaxySpecies
	v.MinStars, v.MaxStars = engine.MinGalaxyStars, engine.MaxGalaxyStars
	v.MinRadius, v.MaxRadius = engine.MinGalaxyRadius, engine.MaxGalaxyRadius
}

// gmGenerate loads /games/{game}/gm/generate.
func (s *server) gmGenerate(r *http.Request) (any, error) {
	g := gameOf(r)
	cfg, saved, err := s.st.GalaxyConfig(r.Context(), g.ID)
	if err != nil {
		return nil, err
	}
	if !saved {
		cfg = defaultGalaxyConfig(cfg.Seed)
	}
	v := gmGenerateView{
		Seed:            strconv.FormatUint(cfg.Seed, 10),
		Species:         strconv.Itoa(cfg.Species),
		Stars:           strconv.Itoa(cfg.Stars),
		Radius:          strconv.Itoa(cfg.Radius),
		LessCrowded:     cfg.LessCrowded,
		HasGalaxy:       g.HasGalaxy,
		Fixed:           galaxyFixed(g),
		CommittedNotice: r.URL.Query().Get("committed") == "1",
	}
	generateBounds(&v)
	if g.HasGalaxy {
		w, err := s.st.WorldStore(g.ID, 0).LoadWorld(r.Context(), "")
		if err != nil {
			return nil, err
		}
		v.Summary = summarizeWorld(w)
		v.Map = buildPreviewMap(w)
	}
	return v, nil
}

// previewGalaxy handles POST /games/{game}/gm/generate: generates a galaxy
// without saving anything to the store and renders the SVG preview (#86).
func (s *server) previewGalaxy(w http.ResponseWriter, r *http.Request) {
	g := gameOf(r)
	v := gmGenerateView{
		Seed:        strings.TrimSpace(r.PostFormValue("seed")),
		Species:     strings.TrimSpace(r.PostFormValue("species")),
		Stars:       strings.TrimSpace(r.PostFormValue("stars")),
		Radius:      strings.TrimSpace(r.PostFormValue("radius")),
		LessCrowded: r.PostFormValue("less_crowded") != "",
		HasGalaxy:   g.HasGalaxy,
		Fixed:       galaxyFixed(g),
	}
	generateBounds(&v)

	if v.Fixed {
		v.Error = "The galaxy is fixed because species have been initialized."
		if world, err := s.st.WorldStore(g.ID, 0).LoadWorld(r.Context(), ""); err == nil {
			v.Summary = summarizeWorld(world)
			v.Map = buildPreviewMap(world)
		}
		s.render(w, r, s.pages["gm-generate"], v)
		return
	}

	if r.PostFormValue("action") == "random" {
		v.Seed = strconv.FormatUint(randomSeed(), 10)
		// Overwrite form value for parseGalaxyForm by parsing directly.
		r.PostForm.Set("seed", v.Seed)
	}

	seed, opts, err := parseGalaxyForm(r)
	if err != nil {
		v.Error = sentence(err)
		s.render(w, r, s.pages["gm-generate"], v)
		return
	}
	world, err := engine.GenerateGalaxy(seed, opts)
	if err != nil {
		v.Error = sentence(err)
		s.render(w, r, s.pages["gm-generate"], v)
		return
	}

	v.Seed = strconv.FormatUint(seed, 10)
	v.Species = strconv.Itoa(opts.Species)
	v.Stars = strconv.Itoa(opts.Stars)
	v.Radius = strconv.Itoa(opts.Radius)
	v.Preview = true
	v.Summary = summarizeWorld(world)
	v.Map = buildPreviewMap(world)
	s.render(w, r, s.pages["gm-generate"], v)
}

// commitGalaxy handles POST /games/{game}/gm/generate/commit: persists the
// seed and runs galaxy creation + home system templates as a #98 job (#86).
func (s *server) commitGalaxy(w http.ResponseWriter, r *http.Request) {
	g := gameOf(r)
	v := gmGenerateView{
		Seed:        strings.TrimSpace(r.PostFormValue("seed")),
		Species:     strings.TrimSpace(r.PostFormValue("species")),
		Stars:       strings.TrimSpace(r.PostFormValue("stars")),
		Radius:      strings.TrimSpace(r.PostFormValue("radius")),
		LessCrowded: r.PostFormValue("less_crowded") != "",
		HasGalaxy:   g.HasGalaxy,
		Fixed:       galaxyFixed(g),
	}
	generateBounds(&v)

	if v.Fixed {
		v.Error = "The galaxy is fixed because species have been initialized."
		if world, err := s.st.WorldStore(g.ID, 0).LoadWorld(r.Context(), ""); err == nil {
			v.Summary = summarizeWorld(world)
			v.Map = buildPreviewMap(world)
		}
		s.render(w, r, s.pages["gm-generate"], v)
		return
	}

	seed, opts, err := parseGalaxyForm(r)
	if err != nil {
		v.Error = sentence(err)
		s.render(w, r, s.pages["gm-generate"], v)
		return
	}
	if err := s.st.SetGameSeed(r.Context(), viewer(r).ID, g.ID, seed); err != nil {
		http.Error(w, "the game seed could not be saved", http.StatusInternalServerError)
		return
	}
	if _, _, err := s.jobs.GenerateGalaxy(r.Context(), g.ID, viewer(r).ID, seed, opts); err != nil {
		v.Error = sentence(err)
		s.render(w, r, s.pages["gm-generate"], v)
		return
	}
	redirect(w, r, gmPath(g.ID)+"/generate?committed=1")
}
