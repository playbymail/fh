#!/usr/bin/env bash
#
# order-coverage.sh — print the statement coverage that the internal/game
# tests give each order command and combat function, as a Markdown table.
#
# Usage:
#   tools/order-coverage.sh
#
# Run it after `make golden-ref`: the scenario golden tests skip without the C
# reference data, and a skipped test covers nothing. Use the table to update
# testdata/scenarios/README.md (#59) and the combat checklist (#67).
#
# It writes the coverage profile to tmp/order-coverage.out; to see the
# uncovered lines of a command:
#   go tool cover -html=tmp/order-coverage.out -o tmp/order-coverage.html
#
# Exit status: 0 on success, 1 when the tests fail, 2 when the reference data
# is missing.

set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

[ -f testdata/cref/setup/galaxy.dat ] || { echo "error: testdata/cref missing; run make golden-ref" >&2; exit 2; }

mkdir -p tmp
go test -count=1 -coverprofile=tmp/order-coverage.out ./internal/game > tmp/order-coverage.log 2>&1 || {
	echo "error: go test failed; see tmp/order-coverage.log" >&2
	exit 1
}

echo "| function | coverage |"
echo "|---|---|"
go tool cover -func=tmp/order-coverage.out |
	awk '$2 ~ /^(do_[A-Z]+_command|do_ambush|do_battle|do_bombardment|do_germ_warfare|do_round|do_siege|combat|fighting_params|withdrawal_check|disbanded_species_ship|bad_argument|bad_coordinates|bad_species|battle_error|auto_enemy|forced_jump_units_used|handle_intercept)$/ {print $2, $3}' |
	sort |
	awk '{printf "| `%s` | %s |\n", $1, $2}'
awk '/^total:/ {print; exit}' <(go tool cover -func=tmp/order-coverage.out | sed -n 's/^total:.*statements)[[:space:]]*/total: /p')
