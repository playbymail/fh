package engine

import (
	"strings"
	"testing"

	"github.com/playbymail/fh/internal/model"
)

// TestScanNearListsEveryShip checks that scan-near lists each ship in range
// once, wherever it is in its species' list and whether or not it has a
// destination (#118). The C engine left out the odd-numbered ships (the
// second, fourth, ...) that had one.
func TestScanNearListsEveryShip(t *testing.T) {
	ship := func(name string, pn, status, destX int) *model.Ship {
		return &model.Ship{Name: name, Class: 1, X: 5, Y: 5, Z: 5, PN: pn, Status: status, DestX: destX}
	}
	sp := &model.Species{
		ID: 1, Name: "One",
		Namplas: []*model.Nampla{
			{Name: "Home", X: 5, Y: 5, Z: 5, PN: 2, Status: model.HomePlanet | model.Populated},
		},
		Ships: []*model.Ship{
			ship("Even", 0, model.InDeepSpace, 9),
			ship("Odd", 0, model.InDeepSpace, 9),
			ship("Orbiter", 2, model.InOrbit, 0),
			ship("Lander", 2, model.OnSurface, 9),
			{Name: "Unused", PN: 99, X: 5, Y: 5, Z: 5},
			{Name: "Faraway", Class: 1, X: 9, Y: 9, Z: 9, Status: model.InDeepSpace, DestX: 9},
		},
	}
	sp.NumNamplas, sp.NumShips = len(sp.Namplas), len(sp.Ships)
	w := &model.World{Galaxy: model.Galaxy{NumSpecies: 1, Radius: 10}, Species: []*model.Species{sp}}

	got := ScanNear(w, 5, 5, 5, 1)
	for _, name := range []string{"Even", "Odd", "Orbiter", "Lander"} {
		if n := strings.Count(got, "CT "+name+" "); n != 1 {
			t.Errorf("CT %s is listed %d times, want once", name, n)
		}
	}
	for _, name := range []string{"Unused", "Faraway"} {
		if strings.Contains(got, name) {
			t.Errorf("%s is listed, and is not a ship in range", name)
		}
	}
	// The ships at the colony come under it, before the ships in deep space.
	colony, deep := strings.Index(got, "PL Home"), strings.Index(got, "CT Even")
	for _, name := range []string{"Orbiter", "Lander"} {
		if i := strings.Index(got, "CT "+name); i < colony || i > deep {
			t.Errorf("CT %s is not listed under its colony", name)
		}
	}
	if t.Failed() {
		t.Logf("scan-near printed:\n%s", got)
	}
}

// TestScanNearSystemsShowsEachOrbitsPlanet checks that scan-near --systems
// lists each system's own planets, orbit 1 first (#119). The C engine read
// one record early: orbit 1 showed the last planet of the system before, and
// a system's last planet was never shown.
func TestScanNearSystemsShowsEachOrbitsPlanet(t *testing.T) {
	planet := func(diameter int) *model.Planet {
		return &model.Planet{Diameter: diameter, Gravity: 100 + diameter, TemperatureClass: 3, PressureClass: 4, MiningDifficulty: 250}
	}
	w := &model.World{
		Galaxy: model.Galaxy{Radius: 10},
		Systems: []*model.System{
			{X: 1, Y: 1, Z: 1, Planets: []*model.Planet{planet(11), planet(12)}},
			{X: 5, Y: 5, Z: 5, Planets: []*model.Planet{planet(21), planet(22), planet(23)}},
		},
	}
	want := map[[3]int]string{
		{1, 1, 1}: "" +
			"\t1   11  1.11          3           4        2.50\n" +
			"\t2   12  1.12          3           4        2.50\n",
		{5, 5, 5}: "" +
			"\t1   21  1.21          3           4        2.50\n" +
			"\t2   22  1.22          3           4        2.50\n" +
			"\t3   23  1.23          3           4        2.50\n",
	}
	for at, rows := range want {
		got := ScanNearSystems(w, at[0], at[1], at[2], 1)
		head := "\t-----------------------------------------------\n"
		if !strings.HasSuffix(got, head+rows) {
			t.Errorf("scan-near --systems at %v printed:\n%swant it to end with the planets:\n%s", at, got, rows)
		}
	}
}

// TestListGalaxyFindsHomePlanetInItsOwnSystem checks which systems list
// galaxy treats as home systems, giving their planets an LSN column (#121):
// those with an ideal home planet or ideal colony of their own, in any
// orbit. The C engine looked in orbits 2 to n and at the next system's first
// planet.
func TestListGalaxyFindsHomePlanetInItsOwnSystem(t *testing.T) {
	planet := func(special, tc int) *model.Planet {
		return &model.Planet{Special: special, TemperatureClass: tc, PressureClass: 5, Diameter: 10, Gravity: 100, MiningDifficulty: 100}
	}
	w := &model.World{
		Galaxy: model.Galaxy{Radius: 10},
		Systems: []*model.System{
			// The home planet is in orbit 1.
			{X: 1, Y: 1, Z: 1, Planets: []*model.Planet{planet(1, 10), planet(0, 13)}},
			// No home planet, and the next system's first planet is one.
			{X: 2, Y: 2, Z: 2, Planets: []*model.Planet{planet(0, 3), planet(0, 4)}},
			// An ideal colony in orbit 1, and no system after it.
			{X: 3, Y: 3, Z: 3, Planets: []*model.Planet{planet(2, 20), planet(0, 21), planet(0, 22)}},
		},
	}
	got := ListGalaxy(w, true, false)
	// Each planet's line up to its atmosphere: the LSN is 2 for no oxygen,
	// and 2 for each temperature class from the system's special planet.
	for _, want := range []string{
		" HOM #1 dia= 10 g=1.00 tc=10 pc= 5 md=1.00   2 No atmosphere\n",
		"     #2 dia= 10 g=1.00 tc=13 pc= 5 md=1.00   8 No atmosphere\n",
		"     #1 dia= 10 g=1.00 tc= 3 pc= 5 md=1.00  No atmosphere\n",
		"     #2 dia= 10 g=1.00 tc= 4 pc= 5 md=1.00  No atmosphere\n",
		" COL #1 dia= 10 g=1.00 tc=20 pc= 5 md=1.00   2 No atmosphere\n",
		"     #2 dia= 10 g=1.00 tc=21 pc= 5 md=1.00   4 No atmosphere\n",
		"     #3 dia= 10 g=1.00 tc=22 pc= 5 md=1.00   6 No atmosphere\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("list galaxy does not print %q", want)
		}
	}
	if t.Failed() {
		t.Logf("list galaxy printed:\n%s", got)
	}
}
