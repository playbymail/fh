#!/bin/sh
# Regenerates the C-engine reference data used to validate the Go port.
#
# Requires the C engine built at ../Far-Horizons/build/fh (cmake -S . -B
# build && cmake --build build). Everything is seeded with FH_SEED so the
# run is reproducible; the Go engine must produce byte-identical .dat
# files, logs, and reports at every step.
#
# Snapshots are written next to this script, one directory per stage:
#   galaxy/  just `create galaxy`
#   setup/   galaxy + templates + species, before any turn
#   turn1/   after locations, default orders, and a full turn 1 pipeline
#   turn2/   after a second turn (orders regenerated) from the turn1 state
#   turn3/   after a third turn, continuing the same run directory
#   turn4/   after a fourth turn, continuing the same run directory
#
# Per-phase snapshots, for the fh parity harness (#6), go under phases/:
#   phases/turnN/{pre,post}-<phase>/    turns 1-4 of the default-orders run
#   phases/<scenario>/tK/{pre,post}-<phase>/   turn K of each scenario
# where <phase> is one of locations, combat, pre-departure, jump, production,
# post-arrival, strike-locations, strike, finish. strike-locations is the
# second `locations` of a turn, which rebuilds the index after the jumps, and
# strike is `combat --strike`, which reads it. Each holds the full work directory at that moment
# (.dat files, orders, logs, locations.dat) plus an `export json` of it, so
# the harness can ingest the pre-phase state and diff against the post-phase
# state. The export runs inside the snapshot copy, never in the work
# directory, so the snapshots change no other output.
#
# Override the engine path with FH=/path/to/fh. The reference data is
# git-ignored (see testdata/.gitignore); run this to (re)create it locally.
set -e

HERE=$(cd "$(dirname "$0")" && pwd)
FH=${FH:-$HERE/../../../Far-Horizons/build/fh}
SEED=1924085713
EXAMPLES=$(dirname "$FH")/../examples

if [ ! -x "$FH" ]; then
	echo "error: C engine not found at $FH" >&2
	echo "build it: (cd ../Far-Horizons && cmake -S . -B build && cmake --build build)" >&2
	exit 1
fi

export FH_SEED=$SEED

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
cd "$WORK"

# snapshot copies the entire working directory into a fresh stage dir.
snapshot() {
	rm -rf "$HERE/$1"
	mkdir -p "$HERE/$1"
	cp ./* "$HERE/$1/"
}

PHASES="$HERE/phases"
rm -rf "$PHASES"

# phase_snapshot copies the current directory into phases/$1 and exports that
# copy to JSON there. export json only reads the .dat files and writes JSON to
# its own directory, so running it in the copy leaves the work directory as
# it was.
phase_snapshot() {
	dst="$PHASES/$1"
	rm -rf "$dst"
	mkdir -p "$dst"
	cp ./* "$dst/"
	(cd "$dst" && "$FH" export json > export_json.log 2>&1)
}

# phase PREFIX NAME LOG [CMD ARG...] runs one pipeline phase, logging to LOG,
# and snapshots the state before and after it into
# phases/PREFIX/{pre,post}-NAME. The phase is the fh command CMD ARG..., or
# NAME itself when none is given.
phase() {
	phase_prefix=$1
	phase_name=$2
	phase_log=$3
	shift 3
	[ $# -gt 0 ] || set -- "$phase_name"
	phase_snapshot "$phase_prefix/pre-$phase_name"
	"$FH" "$@" > "$phase_log" 2>&1
	phase_snapshot "$phase_prefix/post-$phase_name"
}

# strike_phases PREFIX SUFFIX runs the strike part of a turn, between
# post-arrival and finish: `locations` again, because ships have jumped since
# the first one, then `combat --strike`, which runs the START STRIKES orders.
# Logs go to strike-locations.SUFFIXlog and strike.SUFFIXlog.
strike_phases() {
	phase "$1" strike-locations "strike-locations.$2log" locations
	phase "$1" strike "strike.$2log" combat --strike
}

# --- galaxy: just create the galaxy ---
"$FH" create galaxy --species=9 > create_galaxy.log 2>&1
snapshot galaxy

# --- setup: add home-system templates and the species ---
"$FH" create home-system-templates > create_templates.log 2>&1
cp "$EXAMPLES/species.cfg" .
"$FH" create species --config=species.cfg --radius=6 > create_species.log 2>&1
# logrnd is state-independent (it seeds from the historical default seed),
# so capture it here once and keep it with the setup snapshot.
"$FH" logrnd > logrnd.log 2>&1
# version is state-independent too; it prints the engine version and exits 2
# (a quirk of version.c), so guard the non-zero status against `set -e`.
"$FH" version > version.log 2>&1 || true
# inspect is state-independent; it prints a fixed table of C sizeof() values.
"$FH" inspect > inspect.log 2>&1
snapshot setup

# --- turn1: locations, default orders, and the full turn pipeline ---
cp "$EXAMPLES/noorders.txt" .
phase turn1 locations locations.log
"$FH" create orders > create_orders.log 2>&1
for sp in 01 02 03 04; do cp sp$sp.ord sp$sp.t1.ord; done

phase turn1 combat combat.log
phase turn1 pre-departure predeparture.log
phase turn1 jump jump.log
phase turn1 production production.log
phase turn1 post-arrival postarrival.log
strike_phases turn1 ""
phase turn1 finish finish.log
"$FH" report > report.log 2>&1
"$FH" stats > stats.log 2>&1
"$FH" turn > turn.log 2>&1
# list/show are read-only reports over the post-turn-1 state; capture a few
# variants covering each output branch. list galaxy (default, with planets),
# the wormhole branch, and the per-species scanned branch.
"$FH" list galaxy > list_galaxy.log 2>&1
"$FH" list galaxy --planets=false > list_galaxy_nopl.log 2>&1
"$FH" list galaxy --wormholes=true > list_galaxy_worm.log 2>&1
"$FH" list scanned --species=1 > list_scanned_sp1.log 2>&1
"$FH" list scanned --species=2 > list_scanned_sp2.log 2>&1
# show: game-value queries, the ASCII map, the paged map (also writes
# galaxy.map, preserved as show_galaxy.map for the file-comparison test), and
# the help text.
"$FH" show num_stars num_species num_planets num_natural_wormholes radius d_num_species turn_number > show_values.log 2>&1
"$FH" show galaxy --ascii > show_galaxy_ascii.log 2>&1
"$FH" show galaxy > show_galaxy.log 2>&1
cp galaxy.map show_galaxy.map
"$FH" show help > show_help.log 2>&1
# scan and scan-near: SP 1's scan of its home system, everything near it, and
# the systems near it (a radius that leaves out the first star, which
# scan-near --systems would read before the planets, Far-Horizons#23).
"$FH" scan 1 22 25 25 > scan_sp1.log 2>&1
"$FH" scan-near --x=22 --y=25 --z=25 --radius=17 > scan_near.log 2>&1
"$FH" scan-near --x=22 --y=25 --z=25 --radius=10 --systems > scan_near_systems.log 2>&1
# export the post-turn-1 state to JSON (galaxy.json, systems.json,
# species.NNN.json). The idiomatic `fh` engine ingests these (plus sp0X.log
# and locations.dat) to validate its report renderer against this stage.
"$FH" export json > export_json.log 2>&1
snapshot turn1

# run_turn N runs one later turn (N >= 2) of the pipeline in the same
# accumulating work directory, then snapshots it into turnN/. The combat
# (etc.) phases do not consume sp0X.ord, so the previous turn's orders are
# removed first to force `create orders` to regenerate fresh defaults from
# the current state. Command order matches turn 1 except that `create
# orders` runs before `locations` (turn 1 generated locations from setup
# before any orders existed). Logs/locations/transactions accumulate.
run_turn() {
	n=$1
	rm -f sp01.ord sp02.ord sp03.ord sp04.ord
	"$FH" create orders > create_orders.t$n.log 2>&1
	for sp in 01 02 03 04; do cp sp$sp.ord sp$sp.t$n.ord; done

	phase turn$n locations locations.t$n.log
	phase turn$n combat combat.t$n.log
	phase turn$n pre-departure predeparture.t$n.log
	phase turn$n jump jump.t$n.log
	phase turn$n production production.t$n.log
	phase turn$n post-arrival postarrival.t$n.log
	strike_phases turn$n "t$n."
	phase turn$n finish finish.t$n.log
	"$FH" report > report.t$n.log 2>&1
	"$FH" stats > stats.t$n.log 2>&1
	"$FH" turn > turn.t$n.log 2>&1
	snapshot turn$n
}

run_turn 2
run_turn 3
run_turn 4

# --- scenarios: hand-written-order parity scenarios ---
#
# Each scenario starts from a FRESH copy of the post-setup state (NOT the
# accumulating turn1-4 run directory), runs locations, then drops the
# committed hand-written orders from testdata/scenarios/<name>/ in place of
# `create orders`, and runs the same combat..strike..report tail plus stats/turn as
# turn 1. Because every "$FH" invocation re-seeds from FH_SEED and chains
# through the .dat/.ord files, the scenario run is isolated from the
# galaxy/setup/turn1-4 stages above. The hand orders are tracked fixtures
# (inputs); this only captures the C-engine reference outputs that the
# scenario golden tests diff against.
SCENARIOS="$HERE/../scenarios"

run_scenario() {
	name=$1
	sdir="$WORK/scenario_$name"
	rm -rf "$sdir"
	mkdir -p "$sdir"
	# Fresh post-setup state: shared galaxy + per-species .dat plus the
	# species-creation logs the report phase prepends to each report.
	cp "$HERE/setup/galaxy.dat" "$HERE/setup/stars.dat" "$HERE/setup/planets.dat" "$sdir/"
	for sp in 01 02 03 04; do
		cp "$HERE/setup/sp$sp.dat" "$HERE/setup/sp$sp.log" "$sdir/"
	done
	cd "$sdir"

	phase "$name/t1" locations locations.log
	# Hand-written orders replace `create orders`.
	for sp in 01 02 03 04; do cp "$SCENARIOS/$name/sp$sp.ord" "$sdir/sp$sp.ord"; done

	phase "$name/t1" combat combat.log
	phase "$name/t1" pre-departure predeparture.log
	phase "$name/t1" jump jump.log
	phase "$name/t1" production production.log
	phase "$name/t1" post-arrival postarrival.log
	strike_phases "$name/t1" ""
	phase "$name/t1" finish finish.log
	"$FH" report > report.log 2>&1
	"$FH" stats > stats.log 2>&1
	"$FH" turn > turn.log 2>&1

	rm -rf "$HERE/$name"
	mkdir -p "$HERE/$name"
	cp "$sdir"/* "$HERE/$name/"
	cd "$WORK"
}

# scenario_setup NAME applies testdata/scenarios/NAME/setup.txt, if the
# scenario has one, to the post-setup state in the current directory before
# turn 1. Each line that is not blank or a "#" comment is the argument list of
# one `fh update` command (for example "update species 1 ma 50"). A scenario
# uses it to reach orders that need more than the post-setup state offers,
# such as tech levels no species could research in a few turns.
scenario_setup() {
	[ -f "$SCENARIOS/$1/setup.txt" ] || return 0
	while read -r line; do
		case "$line" in
		'' | '#'*) continue ;;
		update\ *) ;;
		*)
			echo "error: $1/setup.txt: only update commands are allowed: $line" >&2
			exit 1
			;;
		esac
		# shellcheck disable=SC2086 # the line is an argument list
		"$FH" $line >> setup.log 2>> setup.err.log
	done < "$SCENARIOS/$1/setup.txt"
}

# run_scenario_multi runs an N-turn hand-order scenario. Like run_scenario it
# starts from a fresh post-setup state, but it runs $2 turns: each turn k runs
# locations, drops in the committed orders from testdata/scenarios/<name>/tk/,
# and runs the combat..report tail plus stats/turn. Per-turn logs are suffixed
# .tk; the final-turn state is snapshotted into testdata/cref/<name>/. Used by
# scenarios that need an earlier turn to set up state the later turn acts on
# (e.g. build a ship in t1, jump it in t2 — ships start under construction and
# jump runs before production, so a freshly built ship cannot jump same turn).
run_scenario_multi() {
	name=$1
	nturns=$2
	sdir="$WORK/scenario_$name"
	rm -rf "$sdir"
	mkdir -p "$sdir"
	cp "$HERE/setup/galaxy.dat" "$HERE/setup/stars.dat" "$HERE/setup/planets.dat" "$sdir/"
	for sp in 01 02 03 04; do
		cp "$HERE/setup/sp$sp.dat" "$HERE/setup/sp$sp.log" "$sdir/"
	done
	cd "$sdir"
	scenario_setup "$name"

	k=1
	while [ "$k" -le "$nturns" ]; do
		phase "$name/t$k" locations locations.t$k.log
		for sp in 01 02 03 04; do cp "$SCENARIOS/$name/t$k/sp$sp.ord" "$sdir/sp$sp.ord"; done
		phase "$name/t$k" combat combat.t$k.log
		phase "$name/t$k" pre-departure predeparture.t$k.log
		phase "$name/t$k" jump jump.t$k.log
		phase "$name/t$k" production production.t$k.log
		phase "$name/t$k" post-arrival postarrival.t$k.log
		strike_phases "$name/t$k" "t$k."
		phase "$name/t$k" finish finish.t$k.log
		"$FH" report > report.t$k.log 2>&1
		"$FH" stats > stats.t$k.log 2>&1
		"$FH" turn > turn.t$k.log 2>&1
		k=$((k + 1))
	done

	rm -rf "$HERE/$name"
	mkdir -p "$HERE/$name"
	cp "$sdir"/* "$HERE/$name/"
	cd "$WORK"
}

run_scenario build
run_scenario_multi jump 2
run_scenario_multi transfer 2
run_scenario_multi combat 3
# Order-command coverage scenarios (#59), one per order phase. Write and tune
# them with tools/try-scenario.sh; testdata/scenarios/README.md lists what
# each one reaches.
run_scenario_multi orders-predeparture 4
run_scenario_multi orders-jump 4
run_scenario_multi orders-production 5
run_scenario_multi orders-postarrival 4
run_scenario_multi orders-transfer 3
# orders-hightech has a setup.txt that raises tech levels, for the orders
# whose success paths need units no species can build after set-up.
run_scenario_multi orders-hightech 5
# orders-nonewline ends order files on a line with no trailing newline (#71).
# Its fixtures must keep that: do not let an editor add the newline.
run_scenario_multi orders-nonewline 2
# Combat coverage scenarios (#67). combat-orders is the combat order loop:
# every refusal and the orders that need no special units.
run_scenario_multi combat-orders 4
# combat-planets: planet attack, bombardment, germ warfare, siege, and the
# strike phase. combat-units: forced jump and misjump units, ambush, and
# field-distorted ships. Both raise tech levels in a setup.txt.
run_scenario_multi combat-planets 5
run_scenario_multi combat-units 5
# list scanned, scan and scan-near over combat-units' end state. SP 2's ship
# Ghost is field-distorted, and it is an odd-numbered ship with a destination,
# which scan-near leaves out (Far-Horizons#22).
(
	cd "$HERE/combat-units"
	"$FH" list scanned --species=2 > list_scanned_sp2.log 2>&1
	"$FH" scan 2 20 24 26 > scan_sp2.log 2>&1
	"$FH" scan-near --x=20 --y=24 --z=26 --radius=10 > scan_near.log 2>&1
	"$FH" scan-near --x=20 --y=24 --z=26 --radius=10 --systems > scan_near_systems.log 2>&1
)
# combat-outcomes: surprise, a fleet reaching its WITHDRAW percentage, a ship
# on a disbanded colony, strike battles with ENGAGE 1-3, and attacks on an
# ally (betrayal and auto_enemy, #73).
run_scenario_multi combat-outcomes 6

# --- home-orbit1: list galaxy with a home planet in orbit 1 ---
# list galaxy looks for a system's home planet in orbits 2 to n and the next
# system's orbit 1 (Far-Horizons#25), so it misses a home planet in orbit 1
# and lists the system before it with LSNs. The setup galaxy never has one,
# but seed 5's 4-planet template does: apply it to system 14 (12 30 17) of
# the bare galaxy, whose system 13 has no home planet.
hdir="$WORK/home-orbit1"
rm -rf "$hdir"
mkdir -p "$hdir"
cp "$HERE/galaxy/galaxy.dat" "$HERE/galaxy/stars.dat" "$HERE/galaxy/planets.dat" "$hdir/"
(
	cd "$hdir"
	FH_SEED=5 "$FH" create home-system-templates > create_templates.log 2>&1
	FH_SEED=5 "$FH" update home-system --system=12,30,17 --force > update_home_system.log 2>&1
	"$FH" list galaxy > list_galaxy.log 2>&1
	"$FH" export json > export_json.log 2>&1
)
rm -rf "$HERE/home-orbit1"
mkdir -p "$HERE/home-orbit1"
cp "$hdir"/* "$HERE/home-orbit1/"

echo "reference data written to $HERE/{galaxy,setup,turn1,turn2,turn3,turn4,build,jump,transfer,combat,orders-predeparture,orders-jump,orders-production,orders-postarrival,orders-transfer,orders-hightech,orders-nonewline,combat-orders,combat-planets,combat-units,combat-outcomes,home-orbit1,phases}"
