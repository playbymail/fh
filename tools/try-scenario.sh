#!/usr/bin/env bash
#
# try-scenario.sh — run a hand-order scenario through the C engine and fhc,
# compare them, and report which order commands the scenario reaches.
#
# Usage:
#   tools/try-scenario.sh <name>
#
#   <name>   A scenario under testdata/scenarios/<name>/. Its orders are in
#            t1/, t2/, ... (sp01.ord .. sp04.ord each); the number of t<K>
#            directories is the number of turns. A scenario with no t<K>
#            directory is one turn, with its orders in <name>/ itself.
#            An optional <name>/setup.txt is applied to the post-setup
#            state before turn 1: each line that is not blank or a "#"
#            comment is the argument list of one `fh update` command, for
#            example "update species 1 ma 50".
#
# Use it while writing a scenario for #59, before adding the scenario to
# testdata/cref/generate.sh. It changes nothing outside tmp/.
#
# Both engines start from the post-setup state in testdata/cref/setup
# (run `make golden-ref` once to create it) and run the same pipeline as
# run_scenario_multi in generate.sh, under the same FH_SEED. Output:
#
#   tmp/scenarios/<name>/c/      the C engine's work directory
#   tmp/scenarios/<name>/go/     fhc's work directory
#   tmp/scenarios/<name>/cover/  fhc coverage data
#   tmp/scenarios/<name>/coverage.txt   line coverage (go tool cover format)
#
# It prints one line per differing file, then the coverage of every do_*
# command and combat function the run reached or missed. Exit status: 0 when
# the two engines agree on every file, 1 when they differ, 2 on a usage or
# set-up error.
#
# To see the uncovered lines of one function:
#   go tool cover -func=tmp/scenarios/<name>/coverage.txt | grep do_BASE
#   go tool cover -html=tmp/scenarios/<name>/coverage.txt -o tmp/cover.html
#
# Override the C engine path with FH=/path/to/fh.

set -euo pipefail

if [ $# -ne 1 ]; then
	printf 'usage: %s <scenario-name>\n' "$(basename "$0")" >&2
	exit 2
fi
NAME=$1

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
FH=${FH:-$ROOT/../Far-Horizons/build/fh}
SETUP=$ROOT/testdata/cref/setup
ORDERS=$ROOT/testdata/scenarios/$NAME
OUT=$ROOT/tmp/scenarios/$NAME
SEED=1924085713

[ -x "$FH" ] || { echo "error: C engine not found at $FH" >&2; exit 2; }
[ -f "$SETUP/galaxy.dat" ] || { echo "error: $SETUP missing; run make golden-ref" >&2; exit 2; }
[ -d "$ORDERS" ] || { echo "error: no scenario at $ORDERS" >&2; exit 2; }

NTURNS=0
while [ -d "$ORDERS/t$((NTURNS + 1))" ]; do NTURNS=$((NTURNS + 1)); done
SINGLE=0
if [ "$NTURNS" -eq 0 ]; then
	NTURNS=1
	SINGLE=1
fi

rm -rf "$OUT"
mkdir -p "$OUT/c" "$OUT/go" "$OUT/cover"

FHC=$OUT/fhc
(cd "$ROOT" && go build -cover -o "$FHC" ./cmd/fhc)

# run_pipeline ENGINE DIR runs every turn of the scenario in DIR.
run_pipeline() {
	engine=$1
	dir=$2
	cp "$SETUP/galaxy.dat" "$SETUP/stars.dat" "$SETUP/planets.dat" "$dir/"
	for sp in 01 02 03 04; do
		cp "$SETUP/sp$sp.dat" "$SETUP/sp$sp.log" "$dir/"
	done
	cd "$dir"
	# stdout and stderr go to separate files: C buffers a redirected stdout
	# and Go does not, so one shared file would differ in line order only.
	if [ -f "$ORDERS/setup.txt" ]; then
		while read -r line; do
			case "$line" in
			'' | '#'*) continue ;;
			update\ *) ;;
			*)
				echo "error: setup.txt: only update commands are allowed: $line" >&2
				exit 2
				;;
			esac
			# shellcheck disable=SC2086 # the line is an argument list
			"$engine" $line >> setup.log 2>> setup.err.log
		done < "$ORDERS/setup.txt"
	fi
	k=1
	while [ "$k" -le "$NTURNS" ]; do
		src=$ORDERS/t$k
		[ "$SINGLE" -eq 1 ] && src=$ORDERS
		"$engine" locations > "locations.t$k.log" 2>&1
		for sp in 01 02 03 04; do cp "$src/sp$sp.ord" "sp$sp.ord"; done
		"$engine" combat > "combat.t$k.log" 2>&1
		"$engine" pre-departure > "predeparture.t$k.log" 2>&1
		"$engine" jump > "jump.t$k.log" 2>&1
		"$engine" production > "production.t$k.log" 2>&1
		"$engine" post-arrival > "postarrival.t$k.log" 2>&1
		"$engine" locations > "strike-locations.t$k.log" 2>&1
		"$engine" combat --strike > "strike.t$k.log" 2>&1
		"$engine" finish > "finish.t$k.log" 2>&1
		"$engine" report > "report.t$k.log" 2>&1
		"$engine" stats > "stats.t$k.log" 2>&1
		"$engine" turn > "turn.t$k.log" 2>&1
		k=$((k + 1))
	done
	cd "$ROOT"
}

export FH_SEED=$SEED
run_pipeline "$FH" "$OUT/c"
GOCOVERDIR=$OUT/cover run_pipeline "$FHC" "$OUT/go"

status=0
if diff -rq "$OUT/c" "$OUT/go" > "$OUT/diff.txt" 2>&1; then
	echo "parity: C and fhc agree on every file ($NTURNS turn(s))"
else
	echo "parity: C and fhc DIFFER:"
	cat "$OUT/diff.txt"
	status=1
fi

(cd "$ROOT" && go tool covdata textfmt -i="$OUT/cover" -o="$OUT/coverage.txt")
echo
echo "coverage of order commands and combat functions:"
(cd "$ROOT" && go tool cover -func="$OUT/coverage.txt") |
	awk '$2 ~ /^(do_[A-Z]+_command|do_ambush|do_battle|do_bombardment|do_germ_warfare|do_round|do_siege|combat|fighting_params|withdrawal_check|disbanded_species_ship|bad_argument|bad_coordinates|bad_species|battle_error|auto_enemy|forced_jump_units_used|handle_intercept|regenerate_shields|consolidate_option)$/ {printf "  %-28s %s\n", $2, $3}'

exit $status
