# Far Horizons (Go Rewrite)

**Repository:** [github.com/playbymail/fh](https://github.com/playbymail/fh)

`fh` is a reimplementation in Go of the classic play-by-mail game **Far Horizons**, originally written in C.
It is a game engine that a gamemaster drives from the command line: it sets up a galaxy and its species, processes each turn's orders phase by phase, and writes each player's report.

## Status

The engine is complete: it plays whole games from setup to turn reports.
The open work is the bugs it copied from the C engine, listed under "Differences from the C engine" below.

## Overview

- **One engine, one binary.**
  `fh` (`cmd/fh`, `internal/...`) was ported from version 7.5.17 of the C engine and plays very closely to it.
- **Deterministic.**
  Every setup command and turn phase draws its random numbers from a seed (`--seed`).
  The same state, orders and seed always give the same result, and `fh replay` re-runs a turn from them.
- **Sequential turn phases.**
  A turn is locations, combat, pre-departure, jump, production, post-arrival, locations, strike combat and finish, each run with `fh run <phase>`, followed by `fh close turn`.
- **Pluggable storage.**
  A game directory holds its state in one of three stores, chosen with `fh create game --store-type`: the classic binary `.dat` files (the default), JSON files, or a SQLite database.
- **Plain-text input and output.**
  Species are configured from a `.cfg` text file or JSON, players' orders are read from `sp0X.ord` files, and reports are written as `sp0X.rpt.tN` files.

## Building and running

`fh` needs the Go toolchain that `go.mod` names.

```sh
make build                      # builds dist/local/fh
go run ./cmd/fh <command> ...   # or run it without building
go test ./...                   # all tests, including the behaviour suite
```

A short game:

```sh
fh create game --path GAMEDIR --id gamma
fh create galaxy --path GAMEDIR --num-species 9
fh create home-system-templates --path GAMEDIR
fh create species --path GAMEDIR --config species.cfg --min-distance 6
fh close turn --path GAMEDIR    # writes the setup reports
```

[docs/GM_MANUAL.md](docs/GM_MANUAL.md) has the full procedure for setting up a game, running a turn, replaying a turn and looking at a game.
`fh --help` lists every command.

## Tests

The behaviour suite (`internal/engine/behaviour`, `make test-behaviour`) is the gate for the game's rules.
It plays games of default orders and the hand-written scenarios in `testdata/scenarios`, and checks game invariants after every phase, exact dice-free rules, and the rates of random outcomes against the C engine's.

## Differences from the C engine

`fh` matched the C engine's reports byte for byte when the port finished, and has since changed in these ways:

- A turn's event logs and interspecies transactions are emptied by `fh close turn`, which replaces the gamemaster's `fhclean` script.
- The turn-0 report is headed "START OF SETUP", and turn T's event log is headed "EVENT LOG FOR TURN T".
- A post-arrival `TRANSFER` to a planet the species does not populate is refused, as the manual says (Far-Horizons#28).
- A JSON species configuration reads `tech-ls` into Life Support and `x-mi-base` into the mining base (Far-Horizons#21, #27).
- A species with a Life Support tech level of 0 is refused (Far-Horizons#29).
- `fh scan` stops on an invalid species number (Far-Horizons#26), and `fh scan` and `fh scan-near` stop on a coordinate or range outside the galaxy (#120, Far-Horizons#24).
- A refused `PRODUCTION` order leaves no planet in production: the orders after it are refused until a valid `PRODUCTION` order, and `END` no longer ends production a second time (#113, Far-Horizons#17).
- `BUILD`, `CONTINUE` and `ICONTINUE` check and price a ship that already exists by its own size, whatever class the order writes or leaves out (#114, Far-Horizons#18).
- A ship forced to jump in combat waits for the jump phase in deep space at the battle (orbit 0), not at orbit -1 (#115, Far-Horizons#19).
- Forced jump and forced misjump units send a ship to a sector inside the galaxy (#116, Far-Horizons#20).
- A species whose orders have no jump section has its withdrawals and forced jumps logged under "Withdrawals and forced jumps during combat:", as a species with no orders has (#117, Far-Horizons#16).
- `fh scan-near` lists every ship in range, where the C engine left out the odd-numbered ships that had a destination (#118, Far-Horizons#22).
- `fh scan-near --systems` lists each system's own planets, where the C engine showed them one orbit late (#119, Far-Horizons#23).
- `fh list galaxy` gives a system's planets an LSN column when the system itself has an ideal home planet or colony, in any orbit (#121, Far-Horizons#25).

The `Far-Horizons#` numbers are the reports of the C engine's bugs in [playbymail/Far-Horizons](https://github.com/playbymail/Far-Horizons/issues).
`fh` has no known bug copied from the C engine.

## Acknowledgements

This project was inspired by and references the original *Far Horizons* source code maintained at [github.com/playbymail/Far-Horizons](https://github.com/playbymail/Far-Horizons), created by Rick Morneau and the PBEM community.
All credit for the original design, rules, and world concepts belongs to them.

The engine was ported phase by phase with byte-identical reports against a faithful Go translation of the C engine (`fhc`), which was retired once the port was complete; it is preserved at the `fhc-final` tag.
A player web front end, `fh serve`, was started and then removed.

## Version Information

This project uses [github.com/maloquacious/semver](https://github.com/maloquacious/semver) for version metadata.
The version is the `semver.Version` literal in `version.go`; `fh version` prints it.

## License

This Go version is licensed under the [MIT License](LICENSE).
The original *Far Horizons* C source remains under its original license or public domain status as applicable.
