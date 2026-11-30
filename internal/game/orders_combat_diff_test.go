package game

// Differential test: fh's combat order parsers (internal/engine/orders)
// against this package's combat order loop, which is byte-faithful to the C
// engine. Each order line runs through fhc's combat phase on a real game
// state, and the log lines fhc writes for it must be the ones the parsed
// order implies. This file only reads fhc; it changes nothing in it. It goes
// away with the rest of internal/game at cutover (#61).

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/playbymail/fh/internal/engine/orders"
)

// The combat-orders scenario's turn 3 pre-combat state. Species 2
// (Bantustan) has a ship at each of the two battle sectors below: Defiant in
// deep space at 22 25 25, and Sentry landed at 16 21 23.
const (
	combatDiffRun     = "phases/combat-orders/t3/pre-combat"
	combatDiffSpecies = 2
	combatDiffBattle  = "BATTLE 22 25 25"
)

// combatDiffShip is what the oracle needs to know about one of the species'
// ships to predict a HIDE order's log.
type combatDiffShip struct {
	name, id string // the name as stored, and ship_name's display form
	landed   bool
}

// combatDiffWorld is the game state the expected log lines depend on: the
// sectors the species is in, its ships, and the species names and
// distorted numbers ATTACK and HIJACK resolve against.
type combatDiffWorld struct {
	sectors   map[[3]int]bool
	ships     []combatDiffShip
	species   []string // by species index
	distorted []int    // by species index, up to MAX_SPECIES
}

// loadCombatDiffWorld reads the state from the staged files in the working
// directory.
func loadCombatDiffWorld(t *testing.T) combatDiffWorld {
	t.Helper()
	ResetState()
	defer ResetState()
	get_galaxy_data()
	get_planet_data()
	get_location_data()
	get_species_data()
	w := combatDiffWorld{sectors: map[[3]int]bool{}}
	for i := 0; i < num_locs; i++ {
		if l := loc[i]; l.s == combatDiffSpecies {
			w.sectors[[3]int{l.x, l.y, l.z}] = true
		}
	}
	sp := &spec_data[combatDiffSpecies-1]
	for i := 0; i < sp.num_ships; i++ {
		s := ship_data[combatDiffSpecies-1][i]
		if s.pn == 99 {
			continue
		}
		w.ships = append(w.ships, combatDiffShip{name: s.name, id: ship_name(s), landed: s.status == ON_SURFACE})
	}
	for i := 0; i < galaxy.num_species; i++ {
		w.species = append(w.species, spec_data[i].name)
	}
	// undistorted tries every species number up to MAX_SPECIES, not only
	// the species in the game.
	for i := 0; i < MAX_SPECIES; i++ {
		w.distorted = append(w.distorted, distorted(i+1))
	}
	return w
}

// expectedLog returns the log lines fhc writes for entry e, as fh's parse of
// it implies, resolving names against w the way the combat phase will. It
// reports false when the entry names something the oracle does not resolve
// (a misspelled name), which is a bad test input.
func (w combatDiffWorld) expectedLog(e orders.Entry) (string, bool) {
	if e.Err != nil {
		ig, ok := errors.AsType[*orders.IgnoredError](e.Err)
		if !ok {
			return "", false
		}
		return ig.Log(), true
	}
	reject := func(reason string) (string, bool) { return orders.IgnoredLog(e.Line, reason), true }
	switch o := e.Order.(type) {
	case orders.BattleOrder:
		if !w.sectors[[3]int{o.X, o.Y, o.Z}] {
			return reject("Your species is not at this location!")
		}
		return fmt.Sprintf("  A battle order was issued for sector %d %d %d.\n", o.X, o.Y, o.Z), true
	case orders.SummaryOrder:
		return "    Summary mode was specified.\n", true
	case orders.WithdrawOrder:
		return fmt.Sprintf("    Withdrawal conditions were set to %d %d %d.\n", o.TransportAge, o.WarshipAge, o.FleetPercentage), true
	case orders.HavenOrder:
		return fmt.Sprintf("    Haven location set to sector %d %d %d.\n", o.X, o.Y, o.Z), true
	case orders.EngageOrder:
		if o.Planet != 0 {
			return fmt.Sprintf("    Engagement order %d %d was specified.\n", o.Option, o.Planet), true
		}
		return fmt.Sprintf("    Engagement order %d was specified.\n", o.Option), true
	case orders.TargetOrder:
		return fmt.Sprintf("    Strategic target %d was specified.\n", o.Target), true
	case orders.HideShipOrder:
		// get_ship tries the name after the abbreviation, then, unless the
		// abbreviation is a ship class, the whole reference.
		names := []string{o.Ship.Name}
		if o.Ship.Abbr.Kind != orders.AbbrShip {
			names = append(names, o.Ship.Bare)
		}
		for _, n := range names {
			for _, s := range w.ships {
				if strings.EqualFold(s.name, n) {
					if !s.landed {
						return reject("Ship must be landed to HIDE!")
					}
					return "    " + s.id + " will attempt to stay out of the battle.\n", true
				}
			}
		}
		return "", false
	case orders.AttackOrder:
		verb := "attack"
		if o.Kind == orders.Hijack {
			verb = "hijack"
		}
		if o.All {
			return "    An order was given to " + verb + " all declared enemies.\n", true
		}
		if o.HasNumber {
			for _, d := range w.distorted {
				if d == o.Number {
					return fmt.Sprintf("    An order was given to %s SP %d.\n", verb, o.Number), true
				}
			}
		}
		if len(o.Name) < 5 {
			return reject("Invalid species name!")
		}
		for _, n := range w.species {
			if strings.EqualFold(n, o.Name) {
				return "    An order was given to " + verb + " SP " + n + ".\n", true
			}
		}
		return "", false
	}
	return "", false
}

// runCombatLine runs fhc's combat phase (or strike phase) with orders for
// the species of a BATTLE line followed by line, and returns what it logged
// for line. Only the species' own orders are staged, so no other species
// gives orders.
func runCombatLine(t *testing.T, dir string, s orders.Section, line string) string {
	t.Helper()
	for _, f := range []string{"galaxy.dat", "stars.dat", "planets.dat", "locations.dat",
		"sp01.dat", "sp02.dat", "sp03.dat", "sp04.dat", "sp02.log"} {
		copyRefFile(t, filepath.Join(dir, f), f)
	}
	_ = os.Remove("interspecies.dat")
	src := "START " + s.String() + "\n" + combatDiffBattle + "\n" + line + "\nEND\n"
	if err := os.WriteFile("sp02.ord", []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"combat"}
	if s == orders.SectionStrike {
		args = append(args, "--strike")
	}
	ResetState()
	if rc := combatCommand(args); rc != 0 {
		t.Fatalf("combat %q returned %d", line, rc)
	}
	before, err := os.ReadFile(filepath.Join(dir, "sp02.log"))
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile("sp02.log")
	if err != nil {
		t.Fatal(err)
	}
	logged := string(after[len(before):])
	marker := "  A battle order was issued for sector 22 25 25.\n"
	i := strings.Index(logged, marker)
	if i < 0 {
		t.Fatalf("combat %q: no battle order in the log:\n%s", line, logged)
	}
	return logged[i+len(marker):]
}

// combatDiffLines are hand-picked lines for each combat verb: valid
// orders, every rejection, and the argument quirks of fhc's loop.
var combatDiffLines = []string{
	"BATTLE 16 21 23", "BATTLE 1 2 3", "BATTLE 16 21", "BATTLE x",
	"SUMMARY", "SUMMARY 5",
	"WITHDRAW 0 100 50", "WITHDRAW 0,100,50", "WITHDRAW 101 0 0", "WITHDRAW 50 -1 0",
	"WITHDRAW 50 60 x", "WITHDRAW", "WITHDRAW +7 -0 100",
	"HAVEN 16 21 23", "HAVEN 16 21", "HAVEN 16 x 23", "HAVEN -1 +2 3",
	"ENGAGE 0", "ENGAGE 1", "ENGAGE 3 5", "ENGAGE 2 9", "ENGAGE 2 0", "ENGAGE 2",
	"ENGAGE 4 10", "ENGAGE 5 1", "ENGAGE 6 3", "ENGAGE 7 1", "ENGAGE 8", "ENGAGE -1",
	"ENGAGE", "ENGAGE x", "ENGAGE 4,3",
	"TARGET 1", "TARGET 4", "TARGET 0", "TARGET 5", "TARGET",
	"HIDE Sentry", "HIDE DD Sentry", "HIDE Defiant", "HIDE PL Sentry",
	"ATTACK 0", "HIJACK 0", "ATTACK SP Charabon", "ATTACK Charabon", "attack sp charabon",
	"ATTACK The Charabon", "ATTACK SP Doop'ov-aci", "HIJACK SP Alderaan",
	"ATTACK SP Zz", "ATTACK", "ATTACK 12", "ATTACK SP 12", "ATTACK SP 12Charabon",
	"ATTACK SP 12 Charabon", "ATTACK 22 Charabon", "ATTACK 12 Charabon",
}

// randomCombatLine builds a combat line from a verb and random number-like
// arguments, to probe the numeric checks and separators.
func randomCombatLine(r *rand.Rand) string {
	verbs := []string{"BATTLE", "WITHDRAW", "HAVEN", "ENGAGE", "TARGET", "SUMMARY", "ATTACK", "HIJACK"}
	args := []string{"0", "1", "2", "3", "4", "5", "7", "8", "9", "10", "16", "21", "22", "23", "25",
		"-1", "+3", "-0", "99", "100", "101", "x", ",", " ", "\t", "SP", "; note"}
	var b strings.Builder
	b.WriteString(verbs[r.IntN(len(verbs))])
	for range r.IntN(5) {
		b.WriteString([]string{" ", ",", ", ", "\t"}[r.IntN(4)])
		b.WriteString(args[r.IntN(len(args))])
	}
	return b.String()
}

// TestCombatOrdersMatchC runs each combat order line through fhc and
// checks that it logs what fh's parse of the line implies.
func TestCombatOrdersMatchC(t *testing.T) {
	defer ResetState()
	dir := refDir(t, combatDiffRun)
	requireRef(t, dir)
	t.Setenv("FH_SEED", "1924085713")
	t.Chdir(t.TempDir())
	silenceStdio(t)
	for _, f := range []string{"galaxy.dat", "stars.dat", "planets.dat", "locations.dat",
		"sp01.dat", "sp02.dat", "sp03.dat", "sp04.dat"} {
		copyRefFile(t, filepath.Join(dir, f), f)
	}
	w := loadCombatDiffWorld(t)

	type tc struct {
		s    orders.Section
		line string
	}
	var cases []tc
	for _, l := range combatDiffLines {
		cases = append(cases, tc{orders.SectionCombat, l})
	}
	for _, l := range []string{"ENGAGE 4 3", "ENGAGE 5 3", "ENGAGE 8", "HIJACK 0", "TARGET 2"} {
		cases = append(cases, tc{orders.SectionStrike, l})
	}
	r := rand.New(rand.NewPCG(13, 67))
	for range 150 {
		cases = append(cases, tc{orders.SectionCombat, randomCombatLine(r)})
	}

	for _, c := range cases {
		o := orders.Parse([]byte("START "+c.s.String()+"\n"+c.line+"\nEND\n"), orders.GrammarFor(c.s))
		if len(o.Entries) != 1 {
			t.Errorf("%s %q: %d entries; want 1", c.s, c.line, len(o.Entries))
			continue
		}
		e := o.Entries[0]
		want, ok := w.expectedLog(e)
		if !ok {
			t.Errorf("%s %q: the oracle cannot resolve order %#v; pick another test line", c.s, c.line, e.Order)
			continue
		}
		got := runCombatLine(t, dir, c.s, c.line)
		if !strings.HasPrefix(got, want) {
			t.Errorf("%s %q: fh parsed %#v, err %v\nfhc logged:\n%s\nwant it to start with:\n%s",
				c.s, c.line, e.Order, e.Err, firstLines(got, 3), want)
			continue
		}
		checkPartialSettings(t, c.line, e)
	}
}

// checkPartialSettings checks the WITHDRAW and HAVEN values fhc left in the
// battle against the ones fh's order says it applied, which matters for a
// rejected order that applies the values read before its bad one.
func checkPartialSettings(t *testing.T, line string, e orders.Entry) {
	t.Helper()
	var bat *battle_data_t
	for _, b := range battle_base {
		if b.x == 22 && b.y == 25 && b.z == 25 && b.spec_num[0] == combatDiffSpecies {
			bat = b
			break
		}
	}
	if bat == nil {
		return
	}
	switch o := e.Order.(type) {
	case orders.WithdrawOrder:
		want := [3]int{0, 100, 100} // the defaults
		got := [3]int{bat.transport_withdraw_age[0], bat.warship_withdraw_age[0], bat.fleet_withdraw_percentage[0]}
		copy(want[:o.Set], []int{o.TransportAge, o.WarshipAge, o.FleetPercentage}[:o.Set])
		if got != want {
			t.Errorf("%q: fhc withdraw settings %v; fh's order %+v implies %v", line, got, o, want)
		}
	case orders.HavenOrder:
		// The battle fills in an unset haven later, so only the
		// coordinates the order set are checked.
		got := [3]int{bat.haven_x[0], bat.haven_y[0], bat.haven_z[0]}
		want := got
		copy(want[:o.Set], []int{o.X, o.Y, o.Z}[:o.Set])
		if got != want {
			t.Errorf("%q: fhc haven %v; fh's order %+v implies %v", line, got, o, want)
		}
	}
}

func firstLines(s string, n int) string {
	lines := strings.SplitAfter(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "")
}
