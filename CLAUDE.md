# CLAUDE.md

Guidance for Claude Code (and other agents) working in this repository.

## What this project is

A port of the classic play-by-mail game **Far Horizons** from C to Go.

The authoritative C source is cloned at **`../Far-Horizons/`** (package
`github.com/playbymail/Far-Horizons`). Consult it whenever working on either
engine. The C-faithful `fhc` engine matches it exactly and is now the finished,
trusted reference; the idiomatic `fh` engine is validated against `fhc`'s output
(see Strategy below).

**Target version: Far Horizons `v7.5.17`.** The golden reference data
(`testdata/cref/`) and every parity test are generated from that tag, so keep
the `../Far-Horizons/` clone on `v7.5.17`. This release saves the species data
of a species whose ships withdrew from combat or were forced to jump when its
orders file has no `START JUMPS` section: `jumpCommand` in `jump.c` now sets
`data_modified` after each such jump in its main loop, and its fallback loop
only sets the flag instead of assigning `log_file_open` (#76). Before, those
jumps were logged but the ships stayed at the battle. The printed version
string is `7.5.17`. v7.5.16 ends the copy of an
order line that `skip_junk` keeps for messages (`input_line`/`original_line`)
with a newline when the line has none — the last line of a file, or one cut at
255 bytes, where the newline replaces the last byte — so the message after a
quoted order starts on its own line (#74); the parse buffer and `MESSAGE`
bodies are unchanged. v7.5.15 stopped `combat()` writing the "Enmity has been
automatically declared" warning to the `summary_file` that `do_battle` had
closed (it cleared `log_summary` first), which doubled the warning in C (#72);
`fhc` already wrote it once. All three are mirrored in the Go port. v7.5.14 stopped four order-line
scans in `command.c` (`get_name`, `get_command`, and both loops in
`fix_separator`) on NUL, so a line with no trailing newline — the last line of
an orders file, or one longer than `readln`'s buffer — is no longer read past
its end (#71); the Go port always stopped there. v7.5.13
fixed `do_TRANSFER_command`'s scan for a second argument in `do.c`, which stopped
only on `;` or `\n` and so read past `readln`'s line buffer when the source was
left out and the name ended the line (#70); it now stops on NUL too. v7.5.12 fixed the
`version`/`import` dispatcher argument offset in `fh.c` (the branches used
`argv + 1` instead of the surrounding `argv + i`, so a preceding global flag
like `fh -v version` misparsed the command token), fixed `versionCommand`'s
unknown-option message passing a NULL `val` to `%s`, and changed
`versionCommand`'s success path to `return 0` (was `return 2`) and its printed
string — all mirrored in the Go port. It builds on v7.5.11's
deterministic `max_tech_level` fix in `finish.c` (v7.5.10) plus a set of
read-before-init fixes (`stats.c` `totalBankedEconUnits`, `do.c`
`do_BUILD_command`'s `new_ship`, `command.c`/`combat.c` `best_species_index`
guards, and removal of the `do_UNLOAD` `current_pop` dead store). If the
maintainer adopts a newer upstream release, bump this version note and
`FH_C_TAG` in `.agents/setup`, and regenerate the goldens (`make golden-ref`)
in the same change.

## Strategy: two phases

1. **Byte-faithful C port (`internal/game`, run by `cmd/fhc`) — done.**
   A direct, auditable translation of the C engine that reproduces the original
   binary `.dat` files, s-expression `.txt` exports, logs, and reports
   **byte-for-byte**. This is the **finished, trusted reference implementation**:
   the setup phase, the full turn pipeline (locations → combat → pre-departure →
   jump → production → post-arrival → locations → combat --strike → finish →
   report), and every CLI command are
   ported and validated against the C engine (`make test-golden`) on every path
   the tests exercise. Every order command that can run is covered by a
   C-reference scenario (#59; `testdata/scenarios/README.md` has the figures and
   the gaps); combat is covered far less (#67). Keep it on `v7.5.17` and keep it byte-faithful — it is
   the oracle the Go port is measured against. Where it differs from C it is
   fixed to match C; otherwise it changes only by mirroring an upstream
   release, never Go-only. A bug in the C engine is reported upstream, not
   fixed here (see WORKFLOW.md). **`fhc` is temporary:** it is retired at cutover (#61).

2. **Idiomatic Go port (`cmd/fh` + clean `internal/...` packages) — active work.**
   A clean rewrite that stores game state in a **SQLite datastore (ZombieZen)**
   instead of the original binary `.dat` files (JSON for config input and
   snapshots). The on-disk `.dat`/s-expression formats are **not** part of `fh`'s
   contract — SQLite replaces them — so `fh` is **not** validated on `.dat` bytes.
   Instead, `fh` is validated against `fhc` **on the player-facing turn reports**:
   for the same seed and the same orders, `fh`'s `sp0X.rpt.tN` reports must be
   **byte-identical** to `fhc`'s. Reports are storage-format-independent, so they
   are the parity surface between the two engines. Port and validate one subsystem
   at a time; only move a subsystem to `fh` once its report output matches `fhc`.

**Where this ends (decided 2026-11-29; see `docs/phase2-plan.md` and #1).**
Customers want a game that plays very closely to the original and an engine they
can change, not exact v7.5.12 compatibility. So `fh` becomes the **one** Far
Horizons engine, and this is meant to be the last rewrite. The byte-parity above
is **scaffolding for the port**, not a product requirement: it makes "any
difference is an `fh` bug" true while porting. Once every phase matches (#29),
behaviour tests replace the parity gates (#60), `fhc` is tagged and deleted
(#61), and `fh` is free to diverge. The C engine in `../Far-Horizons/` is the
reference for what the original does. A player web front end with `fh serve`,
laid out like `../oline`, is built alongside (#62).

Keep the two cleanly separated until cutover.

## Layout

```
cmd/
  fhc/        # byte-faithful C-port runner -> internal/game CommandRunner
  fh/         # idiomatic Go runner -> ff/v4 CLI + internal/data/store (SQLite)
internal/
  game/       # the byte-faithful C port (phase 1) — the bulk of the work
  data/store/ # idiomatic SQLite store (ZombieZen) for phase 2
  config/     # JSON config parsing (species, etc.)
  engine/rng/ # deterministic PRNG + golden vectors (used by golden-rng tool)
  cerrs/      # error helpers
testdata/cref/ # C-engine reference output for parity tests (see generate.sh)
```

> `internal/engine/orders` is `fh`'s order parser (#10): `Parse` reads one
> section of a species' orders into typed entries using that section's
> `Grammar`, and a `Dispatcher` runs them by verb. Its tokenizer matches
> `fhc`'s `command.go` exactly (checked by
> `internal/game/orders_tokenizer_diff_test.go`). Each phase issue adds its
> verbs' parsers to `parserFor`. Parsing is stateless: matching ship, planet
> and species names against the game is left to the phase.

## Phase 1: the byte-faithful port (`internal/game`)

- Translates the C file-for-file. Examples: `combat.c` → `combat1.go` +
  `combat2.go`; `do.c` + `do_*.c` → `do1.go`/`do2.go`/`do3.go`; the C `*vars.c`
  global-variable files collapse into `vars.go`; the CLI dispatcher `fh.c` →
  `fh.go` (`CommandRunner`).
- **Preserve the C names.** Struct and field identifiers stay verbatim
  (`species_data_t`, `nampla_base`, `num_stars`, …) so the Go can be diffed
  against the C. This is the one place we deviate from idiomatic Go naming.
- **On-disk formats are part of the contract.** Binary `.dat` records go through
  `marshal.go`/`unmarshal.go` and the `*io.go` codecs; s-expression text exports
  go through the `*DataAsSExpr` writers. The C engine writes `galaxy.hs.txt`,
  `stars.hs.txt`, `planets.hs.txt`, and `species%03d.txt`, so the port must too —
  **do not remove the `*AsSExpr` writers.**
- **Globals + tests.** The port relies on package-level globals (mirroring the C).
  Tests must **not** run in parallel and should call `ResetState()` first when
  they touch globals.
- **`sexpr` is not ported.** The C `sexpr.c` is a Lisp/s-expression *interpreter*
  used only for debugging; it is redundant given direct `.dat`/JSON comparison
  and has been intentionally dropped (including its CLI dispatch).

### Validating against the C engine

`testdata/cref/generate.sh` builds the C engine
(`../Far-Horizons/build/fh`), runs it under a fixed `FH_SEED`, and writes
reference `.dat`/`.txt`/`.log` outputs (plus the player reports) under
`testdata/cref/<stage>/`. The `fhc` engine must produce byte-identical results.
Regenerate with `make golden-ref`; run the parity tests with `make test-golden`.
The reference data is git-ignored.

- Setup phase — `galaxy_create_test.go`, `species_create_test.go`,
  `templates_create_test.go` — plus record sizes and round-trips
  (`io_roundtrip_test.go`).
- The full turn pipeline over four accumulating turns —
  `turn_pipeline_test.go` (default `create orders`).
- Hand-written-order scenarios that drive paths default orders never reach —
  `scenario_test.go` (build, jump, transfer, combat, and the `orders-*`
  order-command coverage scenarios of #59), with committed order
  fixtures under `testdata/scenarios/<name>/` and a matching `run_scenario` /
  `run_scenario_multi` block in `generate.sh`. Each scenario diffs every turn
  artifact — including the `sp0X.rpt.tN` reports — byte-for-byte against the C
  reference. When you add a scenario: commit the order fixtures, extend
  `generate.sh`, and add a golden test (see the existing ones as the template).
  Run the new scenario through `generate.sh`'s `phase` helper too, so it gets
  per-phase snapshots.
  Also add it to `scenarios` in `internal/engine/phase_snapshots_test.go` so
  `fh`'s report gates run it, and to `testdata/scenarios/README.md`. Write and
  tune a scenario with `tools/try-scenario.sh <name>`, which runs it through
  the C engine and `fhc`, diffs them, and prints per-command coverage;
  `tools/order-coverage.sh` prints the coverage table for the whole test
  suite. A scenario may have a `setup.txt` of `fh update` commands, applied
  before turn 1, to reach orders that need more than the post-setup state
  offers (high tech levels, for example).
- Per-phase snapshots for the `fh` parity harness — `generate.sh` saves the
  state before and after every phase of every default-orders turn and scenario
  turn under `testdata/cref/phases/<run>/{pre,post}-<phase>/`, each with an
  `export json` of it. The strike part of a turn is two phases there:
  `strike-locations` (the second `locations`) and `strike` (`combat --strike`). `internal/engine/phase_snapshots_test.go` checks that
  they load, chain from phase to phase, and render to `fhc`'s reports.

## Phase 2: the idiomatic SQLite store (`internal/data/store`)

**`fh` is a clean rewrite, not a port.** It does not mirror the C code's
structure, file layout, or naming — that verbatim-C discipline applies only to
`internal/game`. Write idiomatic Go whose report *output* matches `fhc`.
Crucially, **no package-level mutable globals**: `internal/game` mirrors the C
engine's globals (and needs `ResetState()` to clear them between commands), but
`fh` must not. Hang game state off an **`Engine` struct** (`internal/engine`,
where a `type Engine struct` already exists) and thread it explicitly. Prefer
building `fh`'s logic under `internal/engine` and new sibling packages —
`internal/engine` is currently unused scaffolding (`fhc` imports none of it; the
C-port engine is self-contained in `internal/game`, including its own PRNG in
`prng.go`), so it is yours to restructure or replace. The one hard limit: never
change how `fhc` works — don't touch `internal/game`/`cmd/fhc` behavior, and any
RNG `fh` uses to *generate* state must reproduce `fhc`'s exact sequence (match
it, don't alter it). These limits hold until cutover (#61), after which `fhc` is
gone and `fh` is free to change.

Behind the `Store` interface.

- **Behaviour suite (#60)** — `internal/engine/behaviour` defines "plays very
  closely to the original" on game state, not report bytes, so it survives
  deliberate rule changes and replaces the parity gates at cutover. It plays
  four turns of `fh`'s default orders and every scenario in
  `testdata/scenarios` through `fh` alone: it sets each game up with `fh`'s
  `create galaxy`/`home-system-templates`/`species` from
  `testdata/behaviour/species.cfg` and applies a scenario's `setup.txt`
  through `fh update species` (#77), so it needs neither the C engine nor
  `testdata/cref`. It checks game invariants after
  every phase, exact dice-free rules from the table in `expect_test.go`
  (every order command and phase needs one), and outcome rates of random rules
  over many seeds against the C engine's. A deliberate rule change means
  editing that table. A new scenario joins the suite by itself; give it rules
  for anything new it covers. Run it with `make test-behaviour`.
- **Validation = report parity with `fhc`.** Drive `fh` and `fhc` from the same
  seed and orders and compare their `sp0X.rpt.tN` reports byte-for-byte; they
  must match. This is the contract, not the on-disk format — `fh` keeps state in
  SQLite (+ JSON snapshots), so there are no `.dat`/s-expression bytes to diff.
  Build subsystem by subsystem and keep each one's report output matching `fhc`
  before moving on.
- **Driver**: `zombiezen.com/go/sqlite` (CGo-free; builds with `CGO_ENABLED=0`).
  Do **not** use `database/sql`. `modernc.org/sqlite` is only an indirect dep.
- **Connections**: go through a `*sqlitemigration.Pool`. Every method does
  `conn, err := s.pool.Take(ctx)` then `defer s.pool.Put(conn)`. A leaked
  connection deadlocks the pool.
- **Queries**: `sqlitex.Execute` / `sqlitex.ExecuteScript` with
  `ExecOptions.Args` to bind and `ResultFunc` to scan. Wrap multi-statement
  writes in `sqlitex.Transaction(conn)`.
- **Pragmas**: `foreign_keys`, `busy_timeout`, `synchronous` set per connection in
  the pool's `PrepareConn` hook; WAL via the `sqlite.OpenWAL` flag.
- **Migrations**: `sqlitemigration` over an append-only
  `appSchema.Migrations []string`; version tracked by `PRAGMA user_version`.
  Never edit or reorder a released migration — only append. See
  `internal/data/store/MIGRATIONS.md`.

## Commands

```sh
go build -o dist/local/fhc ./cmd/fhc   # byte-faithful C-port runner
go build -o dist/local/fh  ./cmd/fh    # idiomatic Go runner
go test ./...                          # all tests
go fmt ./...                           # format
make golden-ref                        # regenerate C reference data (needs the C engine)
make test-golden                       # run the C-parity golden tests
```

## Tooling

- @WORKFLOW.md — priorities, checks, versioning, and the commit-to-`main` Git
  workflow (no branches or pull requests).
- @TOOLING.md — when to build a tool instead of running shell commands, and how
  a tool should behave. Put reusable tools under `tools/`.

## Code style

- `gofmt`; imports stdlib first, then external packages.
- Return errors to the caller; `log.Fatal` only in `main`.
- `// FunctionName does X` comments; camelCase variables.
- Standard Go type naming **except** inside `internal/game`, which keeps the C
  identifiers verbatim (see above).
