# CLAUDE.md

Guidance for Claude Code (and other agents) working in this repository.

## What this project is

**Far Horizons**, the classic play-by-mail game, rewritten in idiomatic Go as one engine: **`fh`** (`cmd/fh`, `internal/...`).
It keeps game state in a pluggable store (SQLite via ZombieZen, JSON, or the classic binary `.dat` files) and plays very closely to the original C engine.

The original C source is cloned at **`../Far-Horizons/`** (package `github.com/playbymail/Far-Horizons`) on tag **`v7.5.17`**, the release `fh` was ported from (`FH_C_TAG` in `.agents/setup`).
It is the reference for what the original game does.
It is read, not built or run by any test.

## History: the port and the cutover

`fh` was ported from a byte-faithful Go translation of the C engine, `fhc` (`internal/game`, `cmd/fhc`).
During the port `fh`'s `sp0X.rpt.tN` reports had to be byte-identical to `fhc`'s for the same seed and orders, and `fhc` was held byte-identical to the C engine.
When every phase matched (#29), the behavior suite (#60) became the gate and `fhc` was retired (#61).
The last commit with `fhc`, the C-reference generator (`testdata/cref/generate.sh`), the parity tests, the scenario tools and the `fhc script` host is tagged **`fhc-final`**.

Byte parity is no longer a contract: `fh` is free to change, and customers will change its rules.
`docs/phase2-plan.md` and #1 record the plan.
A player web front end, `fh serve` (#62), was started and then removed: `fh` is a game engine driven from the command line.
Scripting (#36) is not carried over.

## Where `fh` differs from the C engine

`fh` has left byte parity in these places, each a deliberate change recorded in its issue:

- `fh close turn` empties a turn's event logs and interspecies transactions (#78); the C engine left that to the gamemaster's `fhclean` script.
- The turn-0 report says "START OF SETUP" (#108), and turn T's event log is headed "EVENT LOG FOR TURN T" (#109).
- A post-arrival `TRANSFER` to a planet the species does not populate is refused (#111, Far-Horizons#28).
- A JSON species configuration reads `tech-ls` into LS and `x-mi-base` into the mining base (#110, Far-Horizons#21 and #27).
- A Life Support tech level of 0 is refused (#112, Far-Horizons#29).
- `fh scan` stops on an invalid species number (Far-Horizons#26), and `fh scan` and `fh scan-near` stop on a coordinate or range outside the galaxy (#120, Far-Horizons#24).
- A refused `PRODUCTION` order leaves no planet open: the orders after it are refused with "Missing PRODUCTION order!", and `END` ends production only on a planet that is open (#113, Far-Horizons#17).
- `BUILD`, `CONTINUE` and `ICONTINUE` check and price a ship that already exists by its own tonnage, not by the last ship class read (#114, Far-Horizons#18).
- A ship forced to jump in combat waits for the jump phase at orbit 0, in deep space at the battle, not at orbit -1 (#115, Far-Horizons#19).
- A forced misjump draws each coordinate inside the galaxy (0 to twice the radius less one), and a forced jump stops at the galaxy's far edge as well as at 0 (#116, Far-Horizons#20).
- The jump phase logs the combat jumps of a species whose orders have no jump section under "Withdrawals and forced jumps during combat:" (#117, Far-Horizons#16).
- `fh scan-near` lists every ship in range; the C engine left out the odd-numbered ships that had a destination (#118, Far-Horizons#22).
- `fh scan-near --systems` lists each system's own planets; the C engine read each planet one record early (#119, Far-Horizons#23).
- `fh list galaxy` finds a system's ideal home planet or colony among that system's own planets, in any orbit (#121, Far-Horizons#25).

`fh` copies no known bug of the C engine: the ones it was ported with (#113 to #121, each copied from a report in `playbymail/Far-Horizons`) are fixed.
When you find another, WORKFLOW.md says what to do; fixing one that changes game state is a rule change.

Far-Horizons#14 (unbounded copies into a transaction's 40-byte names) does not apply: Go strings cannot overflow.

## Layout

```
cmd/
  fh/              # the fh CLI (ff/v4)
internal/
  engine/          # the Engine struct and every turn phase, setup, reports
  engine/orders/   # the order parser: one section of orders -> typed entries
  engine/rng/      # deterministic PRNG + golden vectors
  engine/behaviour # the behaviour suite (#60), the gate for the game's rules, and the games it plays
  data/store/      # the Store interface: SQLite (game.db), JSON and binary backends
  data/fhjson/     # the JSON state layout (galaxy.json, species.NNN.json, ...)
  model/           # the domain model (World, Species, ...)
  config/          # species configuration (.cfg text or JSON)
  cerrs/           # error helpers
testdata/
  scenarios/       # hand-written-order scenarios the behaviour suite plays
  behaviour/       # species.cfg every behaviour game is set up from
```

`internal/engine/orders`: `Parse` reads one section of a species' orders into typed entries using that section's `Grammar`, and a `Dispatcher` runs them by verb.
Parsing is stateless: matching ship, planet and species names against the game is left to the phase.

## The engine

- **No package-level mutable globals.**
  Game state hangs off the `Engine` struct (`internal/engine`) and is threaded explicitly.
- Many comments say which C function (or `fhc` function) a piece of `fh` came from.
  Those names point into `../Far-Horizons/` and the `fhc-final` tag.
- A phase run loads the `World` from the store, mutates it, and persists it.
  Every phase draws its random numbers from the game's seed.
- A turn's event logs and interspecies transactions belong to that turn (#78).
  `Engine.CloseTurn` empties them, after a turn's reports and after setup.
  On the command line that is `fh close turn`, which writes the reports first.

## Tests

- **Behaviour suite (#60)** — `internal/engine/behaviour` defines "plays very closely to the original" on game state, not report bytes.
  It plays four turns of `fh`'s default orders and every scenario in `testdata/scenarios`, set up with `fh`'s `create galaxy`/`home-system-templates`/`species` from `testdata/behaviour/species.cfg`, applying a scenario's `setup.txt` through `fh update species`.
  It closes the turn (`Engine.CloseTurn`) after setup and between turns.
  It checks game invariants after every phase, exact dice-free rules from the table in `expect_test.go` (every order command and phase needs one), and outcome rates of random rules over many seeds against the C engine's rates measured before cutover.
  **A deliberate rule change means editing that table.**
  A new scenario joins the suite by itself; give it rules for anything new it covers.
  Run it with `make test-behaviour`.
- `cmd/fh/run_test.go` plays the default-orders game through the CLI, closing every turn with `fh close turn`, and checks `fh run` against `fh replay`.
- Scenarios: `testdata/scenarios/README.md` says how to add one.

## The store (`internal/data/store`)

Behind the `Store` interface.
The rules below are for its SQLite backend (`game.db`, one per game directory).

- **Driver**:
  `zombiezen.com/go/sqlite` (CGo-free; builds with `CGO_ENABLED=0`).
  Do **not** use `database/sql`.
  `modernc.org/sqlite` is only an indirect dep.
- **Connections**:
  go through a `*sqlitemigration.Pool`.
  Every method does `conn, err := s.pool.Take(ctx)` then `defer s.pool.Put(conn)`.
  A leaked connection deadlocks the pool.
- **Queries**:
  `sqlitex.Execute` / `sqlitex.ExecuteScript` with `ExecOptions.Args` to bind and `ResultFunc` to scan.
  Wrap multi-statement writes in `sqlitex.Transaction(conn)`.
- **Pragmas**:
  `foreign_keys`, `busy_timeout`, `synchronous` set per connection in the pool's `PrepareConn` hook; WAL via the `sqlite.OpenWAL` flag.
- **Migrations**:
  `sqlitemigration` over an append-only `appSchema.Migrations []string`; version tracked by `PRAGMA user_version`.
  Never edit or reorder a released migration — only append.
  See `internal/data/store/MIGRATIONS.md`.

## Commands

```sh
go run ./cmd/fh <command> ...          # the engine
go build -o dist/local/fh ./cmd/fh     # or: make build
go test ./...                          # all tests
make test-behaviour                    # the behaviour suite, verbose
go fmt ./...                           # format
```

**Environment variables.**
Every flag can be set from an environment variable named for it with the `FH` prefix: `FH_PATH` for `--path`, `FH_STORE_TYPE` for `--store-type`.
A flag on the command line wins over the environment.
`fh` first loads `.env` files from the working directory with `github.com/maloquacious/dotenv`, for the environment `FH_ENV` names (`development`, `test`, `production` or `agent`; `development` when unset).
The process environment wins over the files.
Commit `.env` and `.env.{env}` without secrets; `.env.local` and `.env.*.local` are git-ignored and may hold them.

## Tooling

- @WORKFLOW.md — priorities, checks, versioning, and the commit-to-`main` Git workflow (no branches or pull requests).
- @TOOLING.md — when to build a tool instead of running shell commands, and how a tool should behave.
  Put reusable tools under `tools/`.

## Code style

- `gofmt`; imports stdlib first, then external packages.
- Return errors to the caller; `log.Fatal` only in `main`.
- `// FunctionName does X` comments; camelCase variables; standard Go naming.

## Markdown style

- Put every sentence on its own line, in every Markdown file you write or edit.
  It is easier to read and gives one-sentence diffs.
  A list item or a paragraph that runs past one sentence continues on the next line, indented to match.
- Do not rewrap existing Markdown files to this style unless asked; a file you edit follows it in the lines you change.
