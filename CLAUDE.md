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
A player web front end with `fh serve`, rendered on the server with `html/template` and htmx (no React app, front-end build step or JSON API), is the next epic (#62).
The server keeps every game and every turn in one SQLite store and replaces the command line for running a game; `docs/web-vision.md` is the vision.
The game-running commands and the JSON and binary stores stay until the server is accepted, then are retired (#102).
Scripting (#36) is not carried over unless the web server needs it.

## Layout

```
cmd/
  fh/              # the fh CLI (ff/v4)
internal/
  engine/          # the Engine struct and every turn phase, setup, reports
  engine/orders/   # the order parser: one section of orders -> typed entries
  engine/rng/      # deterministic PRNG + golden vectors
  engine/behaviour # the behaviour suite (#60), the gate for the game's rules, and the games it plays
  data/store/      # the CLI's Store interface: SQLite (game.db), JSON and binary backends
  data/serverdb/   # fh serve's database (farhorizons.db): its own schema, accounts, sessions, games, turns, each game's world
  data/fhjson/     # the JSON state layout (galaxy.json, species.NNN.json, ...)
  model/           # the domain model (World, Species, ...)
  config/          # species configuration (.cfg text or JSON)
  cerrs/           # error helpers
  web/             # fh serve's pages: html/template + htmx, one template per page
docs/
  mockups/         # the static web prototype (design reference; fh mockup serves it)
  web-vision.md    # what the web server is for: roles, pages, turn lifecycle, milestones (#62)
  web-data-map.md  # each web page -> the engine data it needs and what is missing
  temporal-data.md # effective-dated world tables, and why turn_no + MAX (settled)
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
  `Engine.CloseTurn` empties them for the command line's stores, after a turn's reports and after setup; the server's database keeps them with their turn, so its worlds need no such call.

## Tests

- **Behaviour suite (#60)** — `internal/engine/behaviour` defines "plays very closely to the original" on game state, not report bytes.
  It plays four turns of `fh`'s default orders and every scenario in `testdata/scenarios`, set up with `fh`'s `create galaxy`/`home-system-templates`/`species` from `testdata/behaviour/species.cfg`, applying a scenario's `setup.txt` through `fh update species`.
  It closes the turn (`Engine.CloseTurn`) after setup and between turns.
  It checks game invariants after every phase, exact dice-free rules from the table in `expect_test.go` (every order command and phase needs one), and outcome rates of random rules over many seeds against the C engine's rates measured before cutover.
  **A deliberate rule change means editing that table.**
  A new scenario joins the suite by itself; give it rules for anything new it covers.
  Run it with `make test-behaviour`.
- `cmd/fh/run_test.go` plays the default-orders game through the CLI and checks `fh run` against `fh replay`.
- Scenarios: `testdata/scenarios/README.md` says how to add one.

## The store (`internal/data/store`)

Behind the `Store` interface.
This is the CLI's game store.
The server's database is `internal/data/serverdb`, with its own schema; the driver rules below apply to both.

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
go run ./cmd/fh serve --memory         # the web server on an empty in-memory database
go run ./cmd/fh create database --db-path tmp  # tmp/farhorizons.db, a persistent server database
go run ./cmd/fh serve --db-path tmp    # the web server on it
go build -o dist/local/fh ./cmd/fh     # or: make build
go test ./...                          # all tests
make test-behaviour                    # the behaviour suite, verbose
go fmt ./...                           # format
```

**Environment variables.**
Every flag can be set from an environment variable named for it with the `FH` prefix: `FH_DB_PATH` for `--db-path`, `FH_PATH` for `--path`, `FH_STORE_TYPE` for `--store-type`.
A flag on the command line wins over the environment.
`fh` first loads `.env` files from the working directory with `github.com/maloquacious/dotenv`, for the environment `FH_ENV` names (`development`, `test`, `production` or `agent`; `development` when unset).
The process environment wins over the files.
Commit `.env` and `.env.{env}` without secrets; `.env.local` and `.env.*.local` are git-ignored and may hold them.

**Signing in during development.**
With `--memory`, `fh serve` adds `GET /__dev/log-me-in/<username or email>?returnTo=/path`.
It signs the browser in as that account, creating it if missing, with both server roles (or only those named, as in `?admin=1` or `?gm=1`).
Open it in the browser, not with `curl`: for example `/__dev/log-me-in/ada@example.com?returnTo=/admin`.
With any other database the route is 404.
In an orb, `.amp/services.yaml` runs this server and its portal link signs you in.

**The agent's server.**
On the user's machine, agents run the server with `FH_ENV=agent go run ./cmd/fh serve`, then open `https://htmx-app.localhost:8443`.
`.env.agent.local` (git-ignored) sets `FH_ADDR=localhost:18443`, where Caddy proxies that host, and `FH_DB_PATH=games/agent`.
Its comments list the test accounts in `games/agent/farhorizons.db` (an administrator, a gamemaster and players) to sign in with; do not repeat their passwords in chat.
Caddy is a machine-wide service; if the URL does not answer but `http://localhost:18443` does, ask the user to start it.
Stop the server when done.

**The pages.**
A page of the server is at `/<name>` (`/dashboard`, `/gm-games`, `/admin-games`).
A page of a game is below the game (#84): the template `gm-settings` at `/games/{game}/gm/settings`, `player-orders` at `/games/{game}/player/orders`, and the two dashboards at `/games/{game}/gm` and `/games/{game}/player`.
In a game's templates, `{{.GM}}` and `{{.Player}}` are where those pages start.
`authorize` in `internal/web/web.go` applies every access rule: a game's Gamemaster pages are for its managers (`game_manager`) alone, and the administrator role gives no access to a game.
An administrator who needs to run a game makes themselves its gamemaster from `/admin-games`, which the audit log records.
An action of a server page is a `POST` below the page (`/admin-games/{game}/manage`, `/admin-gms/transfer`) and needs what the page needs.
The pages that show real data load it through the `views` table in `internal/web/games.go`; the rest still hold their mockup's data.

**The server database.**
It is always `farhorizons.db` in the directory `--db-path` names, which must exist and be writable; nothing creates the directory.
`fh serve` never creates the database: make it with `fh create database` (in `tmp/`, never the repository root).
Opening it applies pending migrations, and refuses a file without fh's application ID (`FHDB`).
Tests use private in-memory databases (`serverdb.OpenMemory("")`) so they can run in parallel.

Its schema is the migration list in `internal/data/serverdb/schema.go`.
Migration 2 rebuilds `account` so its IDs are never reused; migration 3 (both in `schema_games.go`) holds games, the accounts that run them, species, turns, orders, turn runs and each game's world.
Migration 4 (`audit.go`) is the audit log (#83), the `audit_event` table.
A species is an account playing in a game: the bridge between `account` and `game`.
`species` is the species itself, which orders and world rows refer to; `species_player` is the account playing it from a turn on, dated like the world, so control can pass to another account.

The `world_*` tables hold a game's `model.World` at every turn, with no copy of the world per turn.
A fact that can change is a row dated with the turn it took effect (`turn_no`), and the row in effect at turn T is the one with the greatest `turn_no` that is not after T.
A turn's rows are only what changed in it, and a row is never updated to end it.
The comment on `gamesMigration` has the query and the four kinds of world table: fixed, dated, dated relation, and of one turn.
`docs/temporal-data.md` explains the design; its decision record (one `turn_no` read with `MAX(turn_no)`, not `from_turn`/`end_turn`) is settled, so do not reopen it.
A game has one open turn, whose rows are working data: setup during turn 0, later a turn run's candidate.
Discarding a candidate deletes the open turn's world rows; releasing it sets `turn.released_at`.
Nothing writes to the rows of a released turn, and players read as of the last released turn.

The game registry is `games.go` (#84): `DB.CreateGame`, `Game`, `ManagedGames`, `Games`, `Gamemasters`, and the changes to a game's name, deadline, managers and state.
Every change takes the account that makes it and records an audit event.
`DB.JoinGameAsAdministrator` is the one way the administrator role leads into a game, and `DB.TransferGame` passes a game from one manager to another account.
A game's state is one state machine: `gameStateChanges` is the table of the changes allowed, and `DB.SetGameState` is the only thing that changes a state.
Deleting a game marks it (`game.is_active = 0`); `DB.RemoveGame` removes its rows as a second step.
The registry reads `game`, `game_manager`, `turn` and `species`, never a game's world.

The audit log is `audit.go` (#83).
`recordAudit` is the one place it is written, and `AuditEvents` reads it for `/admin-audit`.
**A `DB` method that makes an administrator, gamemaster or security change takes the account that makes it (`by`, or `NoAccount` for the command line) and calls `recordAudit` on the same connection in the same transaction, so a change that cannot be recorded is not made.**
A new action is a constant in `audit.go`, an entry in `auditActions`, and a label in `auditLabels` (`internal/web/admin.go`).
An event's detail never holds a password, a token, a link, or text a visitor typed at sign-in.

The engine reaches a game's world through `DB.WorldStore(gameID, turnNo)` (`world.go`, #95), a `store.Store` bound to one game at one turn.
It loads the `World` as of the turn and saves it as the open turn's changes from the turn before; it refuses a released turn and does not make `species` rows.
Its tests play every behaviour game through it and through the command line's store and compare the worlds after every phase.

The rules every server migration follows:

- **No JSON columns.** A vector of the model is a table with a row per element, and a bitfield is a table with a row per related pair.
- **No `CHECK` constraints.** The database holds keys, uniqueness and references; which values are valid is the engine's and the server's business.
- **Soft deletion.** A row that stops applying is kept and marked `is_active = 0` (0 or 1), not deleted.
- **IDs are never reused.** A generated `id` is `INTEGER PRIMARY KEY AUTOINCREMENT`; `TestIDsAreNeverReused` fails a table that is not.
- **Effective dating, not copies.** State that changes over a game's turns is dated rows keyed by `turn_no`, never a snapshot per turn.

**Do not confuse `game.db` and `farhorizons.db`.**
`game.db` is the command line's database: one per game directory, made by `fh create game` with the SQLite store and opened through `store.Open`/`OpenSQLiteStore`.
It holds a single game and is retired with the game-running commands (#102).
`farhorizons.db` is the server's database: one per server, made by `fh create database` and opened through `serverdb.Open` (`internal/data/serverdb`).
It holds accounts, sessions and, as #62 lands, every game.
**They are different database models with separate schemas.**
A server schema change is a migration appended to `serverdb`'s own schema and never touches `internal/data/store` or its migrations; the CLI store stays as it is until #102.
Only `farhorizons.db` carries the application ID `FHDB`, and each store refuses the other's file.
Never point `fh serve --db-path` at a game directory, and never copy one file to the other's name.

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
