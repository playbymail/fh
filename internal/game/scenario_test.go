package game

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Scenario golden tests drive the turn pipeline with committed, hand-written
// order files (testdata/scenarios/<name>/...) instead of the default orders
// `create orders` generates. They exercise order-processor paths the
// default-order pipeline tests never reach — do_BUILD_command/new_ship,
// jumps, cargo transfers, and combat resolution — and diff every turn
// artifact byte-for-byte against the C-engine reference in
// testdata/cref/<name>/ (produced by the run_scenario blocks in
// testdata/cref/generate.sh).

// setupDats are the post-setup files staged as a scenario's starting point:
// the shared binary game state, each species' record, and the sp0X.log
// species-creation logs (the report phase prepends each species' log, which
// holds its home-system scan, to its turn report).
var setupDats = []string{
	"galaxy.dat", "stars.dat", "planets.dat",
	"sp01.dat", "sp02.dat", "sp03.dat", "sp04.dat",
	"sp01.log", "sp02.log", "sp03.log", "sp04.log",
}

// stageSetupState lays down the post-setup game state from setupDir into the
// current working directory.
func stageSetupState(t *testing.T, setupDir string) {
	t.Helper()
	for _, f := range setupDats {
		copyRefFile(t, filepath.Join(setupDir, f), f)
	}
}

// stageOrders copies the four sp0X.ord order files from ordersDir into the
// current working directory (in place of `create orders`).
func stageOrders(t *testing.T, ordersDir string) {
	t.Helper()
	for n := 1; n <= 4; n++ {
		fn := fmt.Sprintf("sp%02d.ord", n)
		copyRefFile(t, filepath.Join(ordersDir, fn), fn)
	}
}

// runScenario stages the post-setup state and a single turn of committed hand
// orders (testdata/scenarios/<name>/sp0X.ord), runs locations followed by the
// combat..report turn tail (mirroring run_scenario in generate.sh), then diffs
// turnArtifacts(1) against testdata/cref/<name>/ byte-for-byte.
func runScenario(t *testing.T, name string) {
	t.Helper()
	setupDir := refDir(t, "setup")
	scenarioDir := refDir(t, name)
	requireRef(t, scenarioDir)
	ordersDir, err := filepath.Abs(filepath.Join("../../testdata/scenarios", name))
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("FH_SEED", "1924085713")
	t.Chdir(t.TempDir())
	stageSetupState(t, setupDir)
	stageOrders(t, ordersDir)
	silenceStdio(t)

	steps := append([]pipelineStep{
		{"locations", func() int { return locationCommand([]string{"locations"}) }},
	}, turnTail()...)
	runSteps(t, steps)

	compareOutputs(t, scenarioDir, turnArtifacts(1), nil)
}

// applyScenarioSetup runs the `update` commands in a scenario's setup.txt
// against the staged post-setup state, mirroring scenario_setup in
// generate.sh. Each line that is not blank or a "#" comment is the argument
// list of one command. A scenario without the file is left as staged.
func applyScenarioSetup(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		args := strings.Fields(line)
		if len(args) == 0 || strings.HasPrefix(args[0], "#") {
			continue
		}
		if args[0] != "update" {
			t.Fatalf("%s: only update commands are allowed: %q", path, line)
		}
		ResetState()
		if rc := updateCommand(args); rc != 0 {
			t.Fatalf("%s: %q returned %d", path, line, rc)
		}
	}
}

// runScenarioMulti stages the post-setup state and runs an N-turn hand-order
// scenario (mirroring run_scenario_multi in generate.sh): each turn k runs
// locations, applies the committed orders from testdata/scenarios/<name>/tk/,
// and runs the combat..report tail. The lastTurn artifacts are diffed against
// testdata/cref/<name>/ byte-for-byte. Used for scenarios that need an earlier
// turn to establish state the later turn acts on (e.g. build a ship in t1,
// jump it in t2).
func runScenarioMulti(t *testing.T, name string, nturns int) {
	t.Helper()
	setupDir := refDir(t, "setup")
	scenarioDir := refDir(t, name)
	requireRef(t, scenarioDir)
	base, err := filepath.Abs(filepath.Join("../../testdata/scenarios", name))
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("FH_SEED", "1924085713")
	t.Chdir(t.TempDir())
	stageSetupState(t, setupDir)
	silenceStdio(t)
	applyScenarioSetup(t, filepath.Join(base, "setup.txt"))

	for k := 1; k <= nturns; k++ {
		ResetState()
		if rc := locationCommand([]string{"locations"}); rc != 0 {
			t.Fatalf("turn %d: locations returned %d", k, rc)
		}
		stageOrders(t, filepath.Join(base, fmt.Sprintf("t%d", k)))
		runSteps(t, turnTail())
	}

	compareOutputs(t, scenarioDir, turnArtifacts(nturns), nil)
}

// TestBuildScenarioMatchesC drives the production phase with hand-written BUILD
// orders: each species builds colonial installations (IU/AU), one species also
// builds planetary defenses (PD), and each builds a ship of a different class
// (CT/ES/TR1/PB) — exercising do_BUILD_command and the new_ship slot
// allocation that the default-order pipeline never triggers.
func TestBuildScenarioMatchesC(t *testing.T) { runScenario(t, "build") }

// TestJumpScenarioMatchesC drives the jump pipeline over two turns: turn 1
// builds a fully-paid FTL corvette (CT) per species, turn 2 issues a JUMP
// order relocating each corvette to a nearby star — exercising
// do_JUMP_command, mishap-chance computation, and arrival/location handling.
// (Ships start under construction and jump runs before production, so a
// freshly built ship cannot jump the same turn it is built.)
func TestJumpScenarioMatchesC(t *testing.T) { runScenarioMulti(t, "jump", 2) }

// TestTransferScenarioMatchesC drives cargo handling over two turns: turn 1
// builds a TR3 transport and stocks 30 colonial mining units (IU) on the home
// planet, turn 2 TRANSFERs 20 IU from the planet onto the transport (a
// pre-departure load) and 5 IU back from the transport to the planet (a
// post-arrival return) — exercising do_TRANSFER_command in both directions and
// both phases, including the ship cargo-capacity accounting.
func TestTransferScenarioMatchesC(t *testing.T) { runScenarioMulti(t, "transfer", 2) }

// TestCombatScenarioMatchesC forces a deep-space battle between two species
// over three turns. The default 4-species setup places the home systems far
// apart, so the engagement is staged: turn 1 species 1 (Alderaan) and species 2
// (Bantustan) each build an escort (ES) warship; turn 2 both JUMP their escort
// to the same neutral star (20 25 24), chosen for low mishap from both homes
// (5.00% / 8.25%); turn 3 both issue BATTLE / ENGAGE 3 (deep-space fight) /
// ATTACK SP <other> orders, so the combat phase resolves a real battle. This
// exercises the combat-order parser (including best_species_index in ATTACK
// name resolution) and the round-by-round battle resolution. Species 3 and 4
// stay home with idle orders.
func TestCombatScenarioMatchesC(t *testing.T) { runScenarioMulti(t, "combat", 3) }

// The combat-* scenarios below are the combat coverage scenarios of #67. The
// combat phase has no do_* commands: combat1.go parses its orders inline, so
// the #59 scenarios leave most of it unreached.

// TestCombatOrdersScenarioMatchesC covers the combat order loop over four
// turns: every "!!! Order ignored" path it can reach, and the success path of
// every order that needs no special units. Its setup.txt raises Alderaan's
// and Bantustan's gravitics so their jumps do not mis-jump.
// Turn 1: Alderaan and Bantustan each build an escort. Charabon gives every
// battle order before a BATTLE ("Missing BATTLE command!"), then BATTLE with
// bad coordinates and at a sector it is not in. Doop'ov-aci gives a command
// combat does not accept and an unrecognized one ("Invalid combat command.").
// Turn 2: each escort jumps to the other species' home system. Charabon's
// file opens with a MESSAGE whose text has a "start combat" line, which the
// search for the combat section must skip; its real section orders a battle
// at home, where there is no one to fight. Doop'ov-aci's combat section is
// the last in its file and has no END, so it ends at the end of the file.
// Turn 3: no shot is fired. Alderaan misses a BATTLE by one in y and in z,
// gives twenty-one ENGAGE orders (the last two are "Too many ENGAGE orders!")
// with repeated options to consolidate, and sets WITHDRAW and HAVEN.
// Bantustan takes the ENGAGE, WITHDRAW, HAVEN, TARGET, HIDE, ATTACK and HIJACK
// refusals. Each gives orders in one sector only, so the other is added to
// that battle with the defaults of a species that gave none.
// Turn 4: two battles. At Alderaan's home it defends (ENGAGE 0 and 2, HIDE of
// a landed transport, SUMMARY, TARGET 1, ATTACK 0 for its declared enemies)
// while Bantustan attacks (ENGAGE 3 and 4, TARGET 3, HIJACK SP name) and
// hijacks the transport. At Bantustan's home Alderaan attacks (ENGAGE 3 and
// 4, TARGET 2, ATTACK by distorted number, by name without SP, and of a
// species that is not there) and destroys an escort, while Bantustan defends
// (ENGAGE 1 and 2, TARGET 4, HIJACK 0).
//
// Checklist items of #67 covered: BATTLE; ENGAGE options 0-4; several ENGAGE
// orders in one battle; ATTACK SP name, ATTACK n and ATTACK 0; HIJACK (named
// and 0); HAVEN; HIDE; TARGET 1-4; SUMMARY; WITHDRAW; every refusal except
// the strike-phase one; a hijacked ship and a destroyed ship. A BATTLE with
// no ENGAGE is covered too, but its "default" is always present: the BATTLE
// order itself stores defense-in-place as option one, so the later loop that
// adds a default never runs.
//
// The distorted species number depends on Bantustan's life support level at
// the start of turn 4 (6, which gives 45). A change that moves its research
// results moves the number, and ATTACK SP 45 then names no one.
func TestCombatOrdersScenarioMatchesC(t *testing.T) {
	runScenarioMulti(t, "combat-orders", 4)
}

// TestCombatPlanetsScenarioMatchesC covers attacks on planets over five
// turns: ENGAGE options 4 to 7, do_bombardment, do_germ_warfare and do_siege,
// and a strike-phase battle. Its setup.txt gives Alderaan the tech levels
// and economic units for a battlecruiser and germ warfare bombs, and
// Bantustan the life support to keep two colonies in its home system.
// Turn 1: Alderaan builds a battlecruiser. Bantustan builds colonists,
// colonial units, 300 planetary defense units and a shipyard.
// Charabon builds a picket boat.
// Turn 2: the battlecruiser jumps to Bantustan's home system, and Alderaan
// builds a transport carrying two germ warfare bombs. Bantustan founds
// colonies on planets 3 (with 50 PDs) and 5 (which it hides). The picket boat
// jumps to Doop'ov-aci's home system.
// Turn 3: with TARGET 4 the battlecruiser destroys the PDs of the colony on
// planet 3 and bombs it until "everyone and everything was completely wiped
// out" (an ENGAGE 5 for planet 6, where there is no one, does nothing), then
// destroys the home planet's PDs and bombs it: its bases fall by a third and
// items and a shipyard are destroyed. Bantustan builds 60 more PDs and starts a ship. In
// the strike phase ENGAGE 5 and 7 are refused ("Invalid ENGAGE option for
// strike phase!") and ENGAGE 4 destroys the new PDs. The picket boat's
// bombardment of a home planet is "insignificant".
// Turn 4: the battlecruiser besieges the home planet (ENGAGE 7) and the
// transport's bombs wipe out the hidden colony, which cannot hide from an
// attack that names its planet; germ warfare on the home planet then fails
// for lack of bombs. In production the besieged planet is refused AMBUSH and
// INTERCEPT, and the ship and PDs it builds are detected and destroyed.
// Turn 5: a second transport's bombs wipe out the home planet, and Alderaan
// is paid for the siege and the looting.
//
// Checklist items of #67 covered: ENGAGE options 4-7; a strike-phase battle
// and its ENGAGE refusal; planet bombardment, germ warfare and siege; a
// planet's defenses destroyed. It also reaches the besieged-planet and
// bombed-home-planet branches that #59 left to combat.
func TestCombatPlanetsScenarioMatchesC(t *testing.T) {
	runScenarioMulti(t, "combat-planets", 5)
}

// TestCombatUnitsScenarioMatchesC covers the special units over five turns:
// forced_jump_units_used, do_ambush, and field-distorted ships in battle.
// Alderaan defends its home system with an escort and a starbase; Bantustan
// sends ships at it every turn. The setup.txt gives both gravitics 60, so
// a forced jump of a small ship succeeds about half the time, and gives
// Alderaan military 1, so its guns rarely end a battle before the starbase
// has used its units.
// Turn 1: Alderaan builds an escort, starbase units, and 30 forced jump and
// 30 forced misjump units. Bantustan builds an escort.
// Turn 2: Alderaan builds the starbase and loads both kinds of unit, and
// spends 1 on AMBUSH. Bantustan's escort arrives, and in the strike phase the
// ambush is "completely ineffective". Bantustan builds two corvettes whose
// field distortion units equal their tonnage.
// Turn 3: the starbase, carrying both kinds, picks one at random each time:
// a misjump attempt fails and a forced jump succeeds, so the escort leaves
// with status FORCED_JUMP. Alderaan unloads the misjump units and spends
// 1000 on AMBUSH. The corvettes arrive and are ambushed in the strike phase,
// as "SP 49", and aged without being destroyed.
// Turn 4: the corvettes fight as "SP 47" and "CT ???"; both are forced to
// jump. Alderaan swaps the forced jump units for the misjump units.
// Turn 5: the escort returns and is forced to misjump to a random sector far
// away. A third distorted corvette arrives and is destroyed in a 50000 ambush,
// which names it and lists its cargo.
//
// Checklist items of #67 covered: AMBUSH spent in combat by do_ambush,
// including the "completely ineffective" case; forced jump and forced
// misjump; field distortion in battle; a second strike-phase battle.
// internal/engine's TestLocationsMatchesFhcState runs on every scenario, so
// it checks the locations index around the FORCED_JUMP ships, as #67 asks.
//
// The species number a distorted fleet shows (49, 47, 56) follows Bantustan's
// life support level, and every forced-jump result follows the random
// sequence, so reordering orders in a turn can change which attempts succeed.
func TestCombatUnitsScenarioMatchesC(t *testing.T) {
	runScenarioMulti(t, "combat-units", 5)
}

// TestCombatOutcomesScenarioMatchesC covers battle outcomes over five turns,
// with three species in Bantustan's home system. Its setup.txt gives
// Alderaan and Charabon safe jumps, Alderaan life support 100 so its escort
// outlasts the battles, and Bantustan a colony and two ships a turn.
// Turn 1: Alderaan and Charabon each build an escort; Bantustan builds a
// corvette and colonial units.
// Turn 2: both escorts jump to Bantustan's home system. Bantustan founds a
// colony on planet 3 and builds a second corvette and a transport.
// Turn 3: Alderaan declares Bantustan and Charabon allies, and Charabon
// declares Bantustan an ally. Bantustan lands the transport on the colony.
// Turn 4: Alderaan attacks Bantustan's home planet. Charabon gave no orders
// and is Bantustan's ally, so it is drawn into the battle and "taken by
// surprise". Bantustan fights with WITHDRAW 0 100 40: when one of its two
// corvettes is destroyed the fleet has lost 50%, and the other jumps away to
// its HAVEN. Bantustan disbands the colony. In the strike phase Alderaan
// gives ENGAGE 3 and 4 and Bantustan ENGAGE 1 and 2: the fight starts in deep
// space, where Charabon's escort is destroyed, and moves to planet 3, where
// the transport on the disbanded colony is left out of the battle
// (disbanded_species_ship) and a new Bantustan escort is destroyed.
// Turn 5: the withdrawn corvette is at its haven, and a second Charabon
// escort arrives. Bantustan declares Alderaan an ally and builds an escort.
// In the strike phase Bantustan attacks Charabon, which declared it an ally
// on turn 3 and gave no BATTLE order: a betrayal. Charabon, and Alderaan
// (Charabon's ally, so drawn in), are taken by surprise. Charabon declares
// Bantustan an enemy, and auto_enemy makes Alderaan, an ally of both that
// has met both, do the same; each gets the "Enmity has been automatically
// declared" warning.
// Turn 6: Bantustan builds an escort and gives a strike BATTLE order;
// Alderaan attacks it in the strike phase. Bantustan declared Alderaan an
// ally on turn 5, so this is a betrayal too, but its BATTLE order means it
// cannot be surprised. Bantustan declares Alderaan an enemy.
//
// Checklist items of #67 covered: a whole fleet hitting its WITHDRAW
// percentage; a ship of a disbanded colony in battle; surprise in do_round;
// strike battles with ENGAGE options 1-3; an attack by an ally, on a species
// with and without a BATTLE order (betrayal, auto_enemy, #73).
func TestCombatOutcomesScenarioMatchesC(t *testing.T) {
	runScenarioMulti(t, "combat-outcomes", 6)
}

// The four orders-* scenarios below are the order-command coverage scenarios
// of #59, one per order phase. Each drives the commands of its phase down
// their success paths and their main refusal paths, on all four species over
// several turns. testdata/scenarios/README.md lists, command by command, what
// each scenario reaches, the coverage it gives, and the branches no
// scenario can reach from the post-setup state. Write and tune a scenario
// with tools/try-scenario.sh before adding it to generate.sh.

// TestOrdersPreDepartureScenarioMatchesC covers BASE, DEEP, DESTROY, DISBAND,
// INSTALL, LAND, NAME, ORBIT, REPAIR, SCAN and UNLOAD over four turns.
// Turn 1: Alderaan gives every command a ship or planet that does not exist,
// and BASE, DISBAND and INSTALL its healthy home planet; the others build a
// PB, a TR1 and a TR2 with colonists and mining and manufacturing units.
// Turn 2: Alderaan tries the ship commands on a ship under construction;
// Bantustan moves a PB and is refused ORBIT after the MOVE; Charabon jumps to
// Doop'ov-aci's home system and is denied a landing; Doop'ov-aci runs the
// colony sequence (every NAME form, ORBIT, LAND, UNLOAD, every INSTALL
// variant) and builds a starbase.
// Turn 3: the ship-source BASE refusals, DESTROY, the wrong-sector ORBIT,
// LAND and UNLOAD refusals, the alien-home refusals, DISBAND of a colony and
// the salvage and starbase refusals; a landing is granted after ALLY.
// Turn 4: the ships are old enough for REPAIR to get past "too new" and be
// refused for lack of damage repair units, and a NAME reuses the disbanded
// colony's slot.
func TestOrdersPreDepartureScenarioMatchesC(t *testing.T) {
	runScenarioMulti(t, "orders-predeparture", 4)
}

// TestOrdersJumpScenarioMatchesC covers MOVE, VISITED and WORMHOLE and widens
// JUMP and PJUMP over four turns.
// Turn 1: Bantustan names a planet at the wormhole star 17 25 24, and each
// species builds one ship (one of them sub-light).
// Turn 2: the sub-light and jump-portal refusals, a MOVE and the
// already-moved refusals, every VISITED case, a JUMP to a named planet and the
// already-jumped refusals; Charabon and Doop'ov-aci jump to the same
// deep-space sector.
// Turn 3: those two fight with WITHDRAW 0 0 0, so both ships leave the battle
// with status JUMPED_IN_COMBAT: one is jumped to its haven by an explicit
// JUMP, the other by the end-of-orders pass. Other ships mis-jump, take the
// under-construction and starbase refusals, and go through the wormhole.
// Turn 4: a jump at 100% mishap chance self-destructs, PJUMP is refused for
// lack of portal units through an allied starbase, and the two fleets fight
// again and submit orders with no JUMPS section at all.
//
// Two upstream quirks are pinned here, the same in C and fhc. A withdrawn
// ship whose species has no JUMPS section has its jump logged but not saved,
// so it stays in transit. And a withdrawn ship whose haven is the battle
// sector is refused with "!!! END" quoted as the order.
//
// The mishap results depend on the order of the jump orders within a turn, so
// reordering them changes which ships mis-jump.
func TestOrdersJumpScenarioMatchesC(t *testing.T) {
	runScenarioMulti(t, "orders-jump", 4)
}

// TestOrdersProductionScenarioMatchesC covers AMBUSH, DEVELOP, ESTIMATE, HIDE,
// INTERCEPT, RECYCLE, RESEARCH, SHIPYARD and UPGRADE, reaches
// handle_intercept, and widens BUILD, CONTINUE, IBUILD, ICONTINUE and
// PRODUCTION, over five turns. It needs five because a ship is first aged two
// turns after it is built, and a colony gains population the turn after it
// stops being a mining colony.
// Turn 1: a starbase, a shipyard, research, an ambush and the item-class,
// amount and funds refusals; Bantustan gives every production command before
// any PRODUCTION order; Doop'ov-aci starts a colony.
// Turn 2: the starbase grows to its tonnage limit, a ship is started with a
// part payment, the ship-name, class and tonnage refusals, item recycling,
// and a mining colony developed; Charabon's transport reaches Doop'ov-aci's
// home system (first contact).
// Turn 3: CONTINUE, recycling ships under construction, a colony disbanded;
// Doop'ov-aci declares Charabon an enemy and its INTERCEPT destroys two
// arriving ships; both species ESTIMATE each other.
// Turn 4: research from taught knowledge, intercepts from two planets of one
// system (one ship destroyed, one too costly), UPGRADE and RECYCLE of a
// loaded transport.
// Turn 5: every UPGRADE branch on aged ships and a starbase, three more
// arrivals intercepted, and DEVELOP on a colony with population.
//
// Several orders leave out the comma between arguments, so fix_separator
// repairs them. The logged order line must stay as the player wrote it (#68).
func TestOrdersProductionScenarioMatchesC(t *testing.T) {
	runScenarioMulti(t, "orders-production", 5)
}

// TestOrdersPostArrivalScenarioMatchesC covers ALLY, ENEMY, NEUTRAL, MESSAGE,
// SEND, TEACH, TELESCOPE and TERRAFORM, the post-arrival AUTO order and
// TRANSFER refusals, over four turns. ALLY, ENEMY, NEUTRAL, MESSAGE and SEND
// are also given in the pre-departure and production sections.
// Turn 1: no species has met another, so Alderaan runs every no-contact and
// bad-argument refusal; Bantustan's file ends in a MESSAGE with no ZZZ.
// Turn 2: Alderaan jumps a ship to Bantustan's home system, which gives the
// two contact in the finish phase.
// Turn 3: the same orders now succeed: ALLY, SEND in each form, TEACH in each
// form, MESSAGE; then ENEMY, after which SEND and TEACH are refused.
// Turn 4: Bantustan's research uses the knowledge it was taught, which shows
// the turn-3 TEACH end to end.
//
// A message line that reads "start production" (Charabon, turn 2) makes the
// production phase start there, because its section search does not skip
// message text. C and fhc agree on it.
//
// do_TECH_command has no coverage and cannot have any: its call is commented
// out in postarrival.c, so TECH is "Invalid post-arrival command".
func TestOrdersPostArrivalScenarioMatchesC(t *testing.T) {
	runScenarioMulti(t, "orders-postarrival", 4)
}

// TestOrdersTransferScenarioMatchesC widens TRANSFER over three turns, in both
// the pre-departure and post-arrival sections: planet to ship, ship to planet,
// ship to ship, planet to planet in one system, and a starbase at either end.
// Turn 1: Alderaan names three planets and gives every parse-level refusal
// while its home planet holds nothing; after production it loads and unloads
// a transport (capacity and substitution warnings, a full ship, the
// missing-comma retry, a source left out) and moves units to a second planet.
// Bantustan overfills a picket boat.
// Turn 2: a source left out and found on another planet of the sector,
// colonists landed on and taken off a colony (populating and depopulating
// it), the different-sector and other-species refusals, starbase transfers,
// and a ship under construction at either end.
// Turn 3: transport to starbase to planet, a transfer at a distant star, and
// the source-has-none refusals.
//
// Orders that leave out the source end in ",", ";" or the newline. Before
// v7.5.13 the C engine could not pin the last kind: its scan for a second
// argument read past the end of its line buffer (#70).
func TestOrdersTransferScenarioMatchesC(t *testing.T) {
	runScenarioMulti(t, "orders-transfer", 3)
}

// TestOrdersHighTechScenarioMatchesC covers the orders whose success paths
// need units no species can build from the post-setup state: BASE (starbase
// units), REPAIR (damage repair units), TELESCOPE (gravitic telescopes),
// TERRAFORM (terraforming plants), PJUMP and fail-safe jumps, and IBUILD and
// ICONTINUE. The scenario's setup.txt raises tech levels with `update
// species` before turn 1; runScenarioMulti applies it.
// Turn 1: Alderaan builds a large transport loaded with special units,
// stocks more on its home planet, and terraforms two colonies; Doop'ov-aci,
// with no gravitics, is refused an FTL ship.
// Turn 2: the BASE cases from a planet's units, a PJUMP through its own
// portal, an interception the arriving ship is too large for, the TELESCOPE
// refusals and a telescope that detects nothing; Charabon's ship spends a
// fail-safe unit on a mishap.
// Turn 3: a starbase built in deep space from a ship's units, the IBUILD
// refusals, then items and a ship built for an ally, a field-distorted ship
// intercepted, and two telescopes operated.
// Turn 4: the single-ship REPAIR cases, ICONTINUE of a starbase and a ship,
// terraforming of a planet with a gas at the wrong percentage, and a PJUMP
// through an ally's portal.
// Turn 5: pool repairs that are limited by repair units, skip ships that are
// too big and draw units from several ships; a ship on a disbanded colony is
// refused a JUMP as salvage; the telescopes observe ships in nearby sectors.
//
// The mishap and the telescope detections depend on the random sequence, so
// reordering orders changes them.
func TestOrdersHighTechScenarioMatchesC(t *testing.T) {
	runScenarioMulti(t, "orders-hightech", 5)
}

// TestOrdersNoNewlineScenarioMatchesC ends order files on a line with no
// trailing newline, and gives one a line longer than the 1023 bytes readln
// takes at a time. Before v7.5.14 the C engine stepped over the NUL that ends
// such a line and read whatever followed it (#71), so none of this could be
// pinned.
// Turn 1: Alderaan's file ends on a BUILD of a ship whose name runs to the
// end of the file, with no longer line before it. Bantustan's ends the same
// way after a longer line, whose tail the old scan took as part of the name.
// Charabon's ends on "END" and Doop'ov-aci's on "AUTO", a command word that
// is skipped up to the NUL.
// Turn 2: Alderaan ends on a TRANSFER that leaves out the source, Bantustan
// on a JUMP whose missing commas fix_separator adds, and Charabon on an ALLY
// that is refused; the refusal quotes the order, which has no newline. Since
// v7.5.16 (#74) the quoted copy gets one, so the message starts on its own
// line; before, it ran onto the order's line. Doop'ov-aci builds a
// ship on a line padded past 1023 bytes: the name ends at the cut, and the
// rest of the line is read as a blank one.
func TestOrdersNoNewlineScenarioMatchesC(t *testing.T) {
	// The fixtures are the point of the scenario: all but the long-line file
	// must end without a newline. Checked before the goldens are required, so
	// an editor that adds one is caught even when testdata/cref is absent.
	files, err := filepath.Glob("../../testdata/scenarios/orders-nonewline/t*/sp*.ord")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 8 {
		t.Fatalf("found %d order files, want 8", len(files))
	}
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		long := strings.HasSuffix(filepath.ToSlash(name), "t2/sp04.ord")
		if endsInNewline := strings.HasSuffix(string(src), "\n"); endsInNewline != long {
			t.Errorf("%s: ends in a newline = %v, want %v", name, endsInNewline, long)
		}
		if long && !strings.Contains(string(src), strings.Repeat(" ", 1100)) {
			t.Errorf("%s: the line padded past 1023 bytes is gone", name)
		}
	}

	runScenarioMulti(t, "orders-nonewline", 2)
}
