#!/usr/bin/env bash
#
# behaviour-fixtures.sh — refresh the committed starting state of the
# behaviour suite (internal/engine/behaviour) from the C reference data.
#
# Usage:
#   tools/behaviour-fixtures.sh
#
# The behaviour suite runs without the C engine or testdata/cref, so it keeps
# its own copy of the two things it cannot produce itself:
#
#   testdata/behaviour/start/           the post-setup state every game
#                                       starts from (the export json of
#                                       testdata/cref/phases/turn1/pre-locations,
#                                       and the species logs)
#   testdata/behaviour/default-orders/t<N>/
#                                       the orders fhc's `create orders` wrote
#                                       for turn N of the default-orders run
#
# Run it after `make golden-ref` when the reference data changes (a new
# upstream release, a new seed), then run the behaviour suite and its
# reference check:
#
#   go test ./internal/engine/behaviour/
#
# It changes nothing outside testdata/behaviour. Exit status: 0 on success,
# 2 when the reference data has not been generated.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
phases="$repo_root/testdata/cref/phases"
out="$repo_root/testdata/behaviour"

if [ ! -d "$phases/turn1/pre-locations" ]; then
	echo "behaviour-fixtures: $phases has not been generated; run make golden-ref" >&2
	exit 2
fi

rm -rf "$out/start" "$out/default-orders"
mkdir -p "$out/start"
src="$phases/turn1/pre-locations"
cp "$src/galaxy.json" "$src/systems.json" "$src"/species.*.json "$src"/sp??.log "$out/start/"

for t in 1 2 3 4; do
	mkdir -p "$out/default-orders/t$t"
	cp "$phases/turn$t/pre-combat"/sp??.ord "$out/default-orders/t$t/"
done

echo "behaviour-fixtures: refreshed $out"
