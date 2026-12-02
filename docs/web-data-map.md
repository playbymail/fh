# Web front end: data map (#62)

What engine data each page of the web front end needs, where it comes from, and what has to be added.
Pages are the mockups in `docs/mockups/*.html`, served at `/<name>` (`index.html` → `/`), listed in `sitemap.html` order.
Paths are relative to the repository root.
Checked against the code at `35fed62`.

The server keeps a game's state in the dated `world_*` tables of `farhorizons.db` (migration 3, `internal/data/serverdb/schema_games.go`), read as of a turn as `docs/temporal-data.md` describes.
Where a page below names a table, that is where its data lives; where it names a `model` field, that is the field the table holds, or an engine value with no column yet.
As of `35fed62` the tables exist and are tested at the SQL level, but no Go code reads or writes them.

## Decisions since this map was made (2026-12-01)

These decisions on #62 change where the missing pieces go; `docs/web-vision.md` is the vision they come from.

- **One store.** `fh serve` keeps everything in one SQLite database, `farhorizons.db`: accounts, games, and every turn of every game with its state, orders, reports and processing runs.
  A game on the server is rows, not a directory.
  "How the command line holds game state" below is what the server replaces.
- **Effective dating, not copies.** A game's world at every turn is the `world_*` tables.
  A fact that can change is a row dated with the turn it took effect (`turn_no`), and the state as of turn T is, for each key, the row with the greatest `turn_no` that is not after T.
  A turn writes only what changed in it.
  Nothing keeps a copy of the world per turn, so a released turn's state, the previous turn's values and a player's history are all the same query with a different T.
  The design and its settled decision record are in `docs/temporal-data.md`.
- **Two ways to read the world.**
  - The **engine** reads and writes through a temporal-store adapter (#95): a `store.Store` bound to a game and its open turn.
    `LoadWorld` builds the whole `model.World` as of the open turn; `IngestWorld` rewrites the open turn's rows as the difference from the turn before.
    `Engine.RunPhase`, `CreateOrders` and `RenderReport` run on it unchanged.
    Turn runs and report rendering use it.
  - **Pages** do not load a whole `World` per request.
    They query the tables as of a turn: players as of the last released turn, a gamemaster as of the last released turn or, for a candidate, the open turn.
    A turn selector (#103) is the same query with an earlier turn.
- **No command line for running a game.** Games are created, run and played through the server.
  Where a page section names a CLI command, it shows which engine function does the work.
  Retiring those commands and the JSON and binary stores is #102, after the server is accepted.
- **No import or export of command-line games** (decided 2026-12-02).
  A game that was run from the command line is never brought onto the server, and a server game is never exported to one.
  The server does not read or write the command line's JSON layout (`internal/data/fhjson`, `Engine.IngestDir`); #99 has what `/gm-data` keeps.
- **Close the turn.** The engine gets a step that stores the turn's reports and empties `Species.Log` and `World.Transactions` (#78).
  Launch uses it for turn 0 and release for every later turn.
  On the server the log and the transactions are tables "of one turn" (`world_species_log`, `world_transaction`), so they do not carry into the next turn by construction; #78 lands in the same change as the adapter (#95) so both stores agree.
  Keeping the turn's state needs no step: the released turn's rows are its state.
- **Roles are additive** and partly scoped to a game: administrator and gamemaster server-wide, game manager and player per game.
  An administrator has no access to game state.
- **Passwords** are hashed with bcrypt (`golang.org/x/crypto/bcrypt`) at `bcrypt.MinCost`.
  The project understands the risk of the lowest cost and accepts it.

### Missing pieces and their issues

The tables are in `farhorizons.db`: `account` and `session` in `internal/data/serverdb/schema.go`, the rest in migration 3 (`schema_games.go`).
"None" means no table exists yet.

| Missing piece | Tables | Issue |
|---|---|---|
| Accounts, Sessions | `account`, `session` (Go code exists: `accounts.go`) | #79; the account's own pages #80; admin pages #82 |
| Account invitations, Password resets | none | #81 |
| Audit log | `audit_event` (migration 4) | #83 |
| Server settings, Email | none | #100 |
| Rules content | none | #101 |
| Game registry | `game`, `game_manager`; current turn from `turn` | #84 |
| Deadlines | `turn.orders_due_at` | #84 |
| Game settings | `game.description`, `turn_frequency`, `house_rules`, `seed`; galaxy parameters before generation none | #84, #86 (the seed), #106 (galaxy parameters) |
| Memberships, Game invitations | `species`, `species_player` (dated: account, state, `is_active`) | #85 |
| Galaxy preview | none (engine work) | #86 |
| Species requests | `species_request` | #87 |
| Order submissions | `orders_draft`, `orders_revision`; lock `turn.orders_locked_at` | #93 |
| Order checking | none (engine work) | #94 |
| Turn runs | `turn_run`, `turn_run_step`, `turn_run_orders`; the candidate is the open turn's `world_*` rows | #95 |
| Turn releases | `turn.released_at`, `released_by`; the run is the turn's active `turn_run` | #96 |
| Report archive | `world_report` | #78 (the engine step), #96 (the pages) |
| Turn history | the `world_*` tables as of a turn | #95 (the adapter), #96, #103 |
| Jobs | `turn_run` for turn runs; none for other jobs | #98 |
| Backups, Game export | none | #99 |
| View helpers | none (engine work) | #88 |
| Knowledge history | partly: first visit and first contact from the dated relations | #97 |
| Turn events | partly: `world_species_log` text, `world_message` and `world_transaction` per turn | #97 |

## How the server holds game state

- **Games and turns.** A game is a `game` row.
  Its turns are `turn (game_id, turn_no)` rows: turn 0 is setup, orders are collected from turn 1, and a game has at most one open turn (`released_at IS NULL`, `idx_turn_open`).
  The game's current turn is its open turn; the released state is its greatest released `turn_no`.
  Neither is a column of `game`.
- **Species.** A `species` row is the anchor that orders and world rows refer to (`species_id`).
  It is made when a gamemaster invites an account (#85), before the engine has a species; `species_no` is the engine's species number, `NULL` until `Engine.CreateSpecies` assigns it.
  The account playing it is `species_player`, dated like the world, so control can pass to another account from a turn on.
- **The world.** `model.World` maps to the `world_*` tables.
  The four kinds are in `docs/temporal-data.md`.

  | `model` | Table | Kind |
  |---|---|---|
  | `System` (position, star, wormhole) | `world_system` | fixed |
  | `World.HomeSystemTemplates` | `world_template_planet`, `world_template_planet_gas` | fixed |
  | `Galaxy` | `world_galaxy` | dated |
  | `System.Planets` | `world_planet`, `world_planet_gas` (slot) | dated |
  | `Species` scalars | `world_species` | dated |
  | `Species.NeutralGas`, `PoisonGas` | `world_species_neutral_gas`, `world_species_poison_gas` | dated |
  | `Species.TechLevel`, `InitTechLevel`, `TechKnowledge`, `TechEps` | `world_species_tech` | dated |
  | `Species.Namplas` (by position `idx`; 0 is home) | `world_nampla`, `world_nampla_item` | dated |
  | `Species.Ships` (by position `idx`) | `world_ship`, `world_ship_item` | dated |
  | `System.VisitedBy` | `world_system_visit` | dated relation |
  | `Species.Contact`, `Ally`, `Enemy` | `world_species_contact`, `world_species_ally`, `world_species_enemy` | dated relation |
  | `World.Messages` | `world_message` (by number, with the turn it was sent) | written once |
  | `Species.Log` | `world_species_log` | of one turn |
  | `World.Transactions` | `world_transaction` | of one turn |
  | `World.Locations` | `world_location` | of one turn |
  | the original report (not in `World`) | `world_report` | of one turn |

- **Reading as of turn T.** For a dated table, the row in effect is the one with the greatest `turn_no ≤ T` for its key, through one shared helper built from the table's key (as `asOf` in `schema_games_test.go` does), not a query written per table.
  A vector element (gas, tech, item) with no row in effect is zero.
  A relation holds when its row in effect has `is_active = 1`.
  A ship or colony slot with `pn 99` in effect is unused, as in the engine.
  Tables of one turn are read for T alone; messages known at T are those with `turn_no ≤ T`.
- **What a turn wrote.** A turn's rows are exactly what changed in it, so "what changed this turn" is the rows with `turn_no = T`, and "the value last turn" is the as-of query at T − 1.
  The turn a relation first held is its least `turn_no` with `is_active = 1` among released turns (`TestKnowledgeByTurn`).
- **The candidate.** A turn run writes its result as the open turn's rows.
  Discarding it deletes them, and the as-of state at that turn falls back to the released state.
  Releasing sets `turn.released_at`; nothing writes to a released turn's rows again.
- **Turn numbering.** Pages label turns by `turn_no`: the mockup's "released turn 8 · orders for turn 9" is turn 8 released and turn 9 open, with turn 9's orders in `orders_revision` under `turn_no` 9.
  The engine's own counter, `Galaxy.TurnNumber`, is `world_galaxy.turn_number`, and it equals `turn_no`: setup leaves it 0 and turn T's finish phase makes it T.
  So turn T's stored report says "START OF TURN T", the same number the pages show (open question 8).
- **The seed** is `game.seed` (#86), and each run records the seed it used (`turn_run.seed`).
- **Player identity** is `species_player.account_id`.
  `config.SpeciesConfig.Email` is not used; `model.Species` still has no owner field.

### How the command line holds game state (being replaced)

What the server replaces, kept for the engine entry points it names.
It is retired with the game-running commands (#102).

- **One game = one directory** with `far-horizons.json` (`store.GameConfig`, `internal/data/store/config.go`), opened with `store.Open(ctx, dir)` (`internal/data/store/factory.go`).
  There is no list of games.
- **The `Store` interface is three methods** (`internal/data/store/store.go`): `IngestWorld(ctx, gameID, *model.World)`, `LoadWorld(ctx, gameID) (*model.World, error)`, `Close()`.
  Every phase (`Engine.RunPhase`, `internal/engine/phase.go`) loads the whole `World` and replaces it, so there is only ever the current state.
  The server's adapter implements the same interface over the dated tables (#95), which is how the engine runs on the server unchanged.
- **The SQLite store's history tables** (`game`, `turn`, `entity`, `orders`, `report` in `game.db`, with `SaveSnapshot`, `SaveOrders`, `SaveReport` and others, `internal/data/store/sqlitestore.go`) are unused, and the server does not build on them: `farhorizons.db` has its own schema.
- **Turn numbering.** Setup leaves `Galaxy.TurnNumber = 0`; `runFinish` (`internal/engine/finish.go`) does `w.Galaxy.TurnNumber++`; `writeReports` (`cmd/fh/report.go`) names reports `spNN.rpt.tN` after it.
- **The seed** is not stored: every command takes `--seed`.
  **Player identity** is not stored either.

### What a species knows (player visibility)

What the engine records, and where the server keeps it:

| Knowledge | Engine | Table | Set by |
|---|---|---|---|
| Systems visited | `System.VisitedBy`, bit = species number − 1; `model.ContactBit(s.VisitedBy, sp.ID-1)` | `world_system_visit` | home system at setup (`createSpecies`, `internal/engine/setup.go:703`); arriving by jump (`jumpPhase.visitStar`, `internal/engine/jump.go:118`); NAME (`internal/engine/predeparture.go:901`). Also set as a side effect of rendering the order section (`closestUnvisitedStarReport`, `internal/engine/report.go:788`) and of `closestUnvisitedStar` in `DefaultOrders` (`internal/engine/defaultorders.go:346`) |
| Planets of a visited system | no separate record: a visit reveals all its planets (`ListScanned`, `internal/engine/gmviews.go:155`; `scanReport`, `internal/engine/predeparture.go:1128`) | `world_planet`, `world_planet_gas` of visited systems | — |
| Species met | `Species.Contact` | `world_species_contact` | `finishPhase.updateContacts` + `alienIsVisible` (`internal/engine/finish.go:569,590`) |
| Allies / enemies | `Species.Ally`, `Species.Enemy`; *neutral* = neither | `world_species_ally`, `world_species_enemy` | ALLY/ENEMY/NEUTRAL orders (`orders.Declaration`, `internal/engine/orders/declare.go`), combat `declareEnmities` |
| Aliens present now | not stored; computed from `World.Locations` (`reportAliens`, `internal/engine/report.go:592`), hiding (`Nampla.Hidden`) and field distortion (`Ship.ItemQuantity[model.FD] == Tonnage`, `shipName`, `internal/engine/logwrap.go:95`) | `world_location` of the turn, with other species' `world_nampla` and `world_ship` | `buildLocations` (`internal/engine/locations.go:74`) |
| Events and messages received | `Species.Log []byte`, free text prepended to the report | `world_species_log` of the turn; messages in `world_message` and `world_transaction` | every phase via `orderPhase.direct`/`log`, `Species.Logf`; messages via `finishPhase.deliverMessages` from `World.Messages` + `Transaction{Type: model.MessageToSpecies}` |
| Own assets | `Species`, `Species.Namplas`, `Species.Ships` | `world_species*`, `world_nampla*`, `world_ship*` | — |

**What the dates give, and what they do not.** Because the relations are dated, the turn a species first visited a system and the turn it made contact are the least released `turn_no` with `is_active = 1`, and any page can show the species' knowledge as of an earlier turn.
Still not recorded: the turn a system was *last* visited or observed (a second visit does not change the bit, so it writes no row), alien sightings over time (`world_location` is the locations of each turn, not what each species saw), and which events a turn produced other than as log text.
Those are **Knowledge history** and **Turn events** (#97).

**Visibility rule for the server:** a player sees their own species (its `world_species*`, `world_nampla*`, `world_ship*` rows and its log), every star in `world_system` (decided, open question 2), the planets of systems with an active `world_system_visit` row, the names of species with an active `world_species_contact` row, aliens only as `reportAliens` would show them, and their own released reports in `world_report`.
All of it is read as of the last released turn, or an earlier released turn, never the open turn.
A GM sees every row.
The rule lives in the engine (#88); page queries must not write their own version of it.

**The event log and transactions.** On the command line nothing truncates `Species.Log` or `World.Transactions`, so reports repeat earlier turns' events (#78; open question 1).
On the server they are tables of one turn, so turn T's log is only turn T's events once #78 and the adapter land together.

### Engine entry points the server will use

| Need | Function (file) |
|---|---|
| Load / save state for the engine | the temporal-store adapter (#95): a `store.Store` bound to (game, open turn); `engine.New(st, gameID)`, `Engine.LoadWorld` (`internal/engine/engine.go`). Pages query the tables instead. |
| Player report text | `engine.RenderReport(w, sp, ReportOptions{SkipLog, TestMode})` / `Engine.RenderReport(ctx, n, opts)` (`internal/engine/report.go`, `engine.go`). Rendered once per species when a run makes its candidate, from a fresh `LoadWorld` (it mutates the `World`: `VisitedBy`, `Ship.Special`), and stored in `world_report` for the turn. Pages read the stored report. |
| Parse orders | `orders.Parse(src, orders.GrammarFor(section))` → `orders.Orders{Section, Found, Entries []Entry{Command, Order, Err}}`; `orders.Sections()`; rejected lines carry `*orders.IgnoredError{Line, Reason}` (`internal/engine/orders/parse.go`, `section.go`). Syntax only: ship/planet/species names are resolved by the phases (`findShip`, `internal/engine/names.go`, unexported). |
| Default orders | `engine.DefaultOrders(w, sp) []byte`, `Engine.CreateOrders(ctx, message, want)` (`internal/engine/defaultorders.go`) |
| Run a turn | `engine.PhaseNames()` (locations, combat, pre-departure, jump, production, post-arrival, strike-locations, strike, finish), `Engine.RunPhase(ctx, name, engine.Orders)` (`internal/engine/phase.go`) on the adapter |
| Create a game | `engine.SuggestGalaxy`, `Engine.CreateGalaxy(ctx, GalaxyOptions{Species, Stars, Radius, LessCrowded})`, `Engine.CreateHomeSystemTemplates`, `Engine.CreateSpecies(ctx, []*config.SpeciesConfig, radius)` (`internal/engine/setup.go`) on the adapter during turn 0, so they write turn 0's rows and the fixed tables |
| GM edits | `engine.UpdateSpecies(w, args)` / `Engine.UpdateSpecies` (`internal/engine/update.go`): `mi ma ml gv ls bi eu hp govt-type`; on the adapter, an edit is a row in the open turn, never a change to a released one |
| GM text views | `ListGalaxy`, `ListScanned`, `Scan`, `ScanNear`, `ScanNearSystems`, `ShowValue`, `ShowGalaxyASCII`, `ShowGalaxyMap` (`internal/engine/gmviews.go`); `engine.Stats(w) string` (`internal/engine/stats.go`) |
| Display tables | `model.TechName`, `model.ItemName`, `model.ItemAbbr`, `model.ShipAbbr`, `model.ShipTonnage`, `model.GasString`, status/class constants (`internal/model/const.go`); star letters `starTypeChars`/`starColorChars`/`starSizeChars` (`internal/engine/predeparture.go:1120`, unexported) |

Several useful computations are unexported or return only text: `lifeSupportNeeded` (LSN, `report.go:748`), `stellarType` (`gmviews.go:54`), `shipName`, production/defence numbers inside `Stats`, per-colony production inside `doPlanetReport`.
These are grouped below as **View helpers**.
They take `model` values, so a page builds the few `model` values a helper needs from its as-of rows (a species with its tech, its home planet, the planet in question), not a whole `World`.

### Missing pieces — names used on every page

| Name | What | In `farhorizons.db` |
|---|---|---|
| **Accounts** | username, display name, optional email, password hash, server roles (admin, GM), disabled flag | `account` |
| **Sessions** | login sessions per account, device/last-seen, revoke | `session` |
| **Account invitations** | single-use tokens for new accounts: suggested username, email, expiry, GM grant, status | none |
| **Password resets** | single-use reset tokens | none |
| **Game registry** | server-wide list of games: ID, name, description, its gamemasters, lifecycle state (setup, recruiting, active, paused, ended, archived, deleted), current turn | `game` (`state`, `is_active = 0` when deleted), `game_manager`; current and released turn from `turn` |
| **Game settings** | per-game settings fh does not keep: description, turn schedule, house rules, seed, species capacity before generation | `game`; galaxy parameters before generation have no column (#106) |
| **Memberships** | account ↔ game ↔ species, and the player's state in the game (invited … active, inactive, withdrawn) | `species` + `species_player` (dated) |
| **Game invitations** | GM's invitation of an existing account to a turn-0 game, status | a `species` row with no `species_no` and a `species_player` row whose `state` is the invitation's |
| **Species requests** | a player's species configuration (`config.SpeciesConfig` fields) awaiting GM approval | `species_request` |
| **Order submissions** | per species per turn: draft text, revisions, submitted/withdrawn, parse result, lock | `orders_draft`, `orders_revision`, `turn.orders_locked_at`; the parse result is not stored |
| **Order checking** | order validation against game state (names, ownership), beyond `orders.Parse` syntax | none (engine) |
| **Deadlines** | orders-due date per turn | `turn.orders_due_at` |
| **Turn runs** | candidate runs of a turn: run number, steps, logs, warnings, discard/rerun | `turn_run`, `turn_run_step`, `turn_run_orders`; the candidate is the open turn's world rows |
| **Turn releases** | the published turn: release time, who released, which run | `turn.released_at`, `released_by`; the turn's active `turn_run` |
| **Report archive** | the original report per species per turn | `world_report` |
| **Turn history** | the world as of any turn, for deltas, history and comparisons | the `world_*` tables read as of a turn; nothing to add |
| **Knowledge history** | per-species dated observations: system first/last visited, alien sightings, contact made | first visit and first contact from `world_system_visit` and `world_species_contact`; the rest none |
| **Turn events** | a turn's events as structured data (colony named, ship built, survey, alien seen) instead of log text | log text in `world_species_log`; messages in `world_message` + `world_transaction`; structured events none |
| **View helpers** | exported read-only helpers/view models over `model` values (LSN, stellar type, ship display name, production, planet description, stats rows) and the visibility rule | none (engine) |
| **Galaxy preview** | generate a galaxy without persisting it | none (engine) |
| **Game export** | downloads of a game's orders archive and processing log; restore. No export or import of game state | none (#99) |
| **Jobs** | record of engine runs (galaxy generation, turn runs): status, duration, log | turn runs: `turn_run`, `turn_run_step`; other jobs none |
| **Backups** | server and per-game backup snapshots, verification, manifest | none |
| **Audit log** | admin, GM and security actions | `audit_event`: time, actor, action, the account or game it was done to, a short detail; written by `recordAudit` in the transaction of the change |
| **Server settings** | Mailgun configuration (secrets hidden); where the store is, shown but not edited | none |
| **Email** | outbound mail (Mailgun) for invitations and resets | none |
| **Rules content** | the game manual as pages | none |

---

## Account

### `/` — index.html
Landing page: game blurb, links to sign in, rules and the three workspaces.
- Static.
  Workspace links shown per role: **Accounts** (roles), **Sessions** (signed in or not).
- Visibility: public.

### `/dashboard` — dashboard.html (My games)
The signed-in account's games with turn/deadline state, pending invitations, admin link.
- The account's games ← its active `species_player` rows as of each game's open turn (player) and `game_manager` rows (gamemaster).
- Per game: name, state ← `game`; species name ← `world_species.name` as of the last released turn; "Released turn 8" ← the game's greatest released `turn_no`; "Orders due Dec 13" ← the open turn's `orders_due_at`; "Recruiting" ← `game.state`; role ← **Memberships**, `game_manager`.
- Pending invitations count ← **Game invitations**.
  Admin card ← **Accounts** role.
- Visibility: only the account's own memberships.

### `/game-invitations` — game-invitations.html
Accept or decline invitations to turn-0 games.
- Game name, state ← `game`; GM name ← `game_manager`, **Accounts**; turn-0 check ← the game's open turn is turn 0.
- Accept → the invitation's `species_player` row (its `state`), then `/player-setup`.
  Decline → a `species_player` row with `is_active = 0`.
  Both → **Audit log**.
- Visibility: the invited account only.

### `/account` — account.html
Edit username, display name, optional email; change password.
- All fields ← **Accounts**.
  Nothing from the engine.

### `/security` — security.html
List and revoke sessions.
- ← **Sessions**.
  Revoke → **Audit log**.

### `/rules` — rules.html
Game manual placeholder.
- ← **Rules content**.
  Order syntax could be generated from `orders.Section.Verbs()` / `orders.Verb.String()` (`internal/engine/orders/section.go`, `verb.go`).

### `/about` — about.html
Static project text.
Version could come from `version.go` (root package).
No data needs.

---

## Administration

All pages: admin role from **Accounts**; every mutating action → **Audit log**.
Per its own text, the admin workspace shows operational metadata, not game state.

### `/admin` — admin.html (Overview)
Counts: accounts (+ pending invitations), games (+ active), failed jobs; links.
- ← **Accounts**, **Account invitations**, `game` (`state`, `is_active`), **Jobs**.

### `/admin-accounts` — admin-accounts.html
Filterable account table: username, role, status, number of games.
- ← **Accounts**; number of games ← **Memberships** and `game_manager`.

### `/admin-invite` — admin-invite.html
Create an account invitation: suggested username, optional email, expiry days, GM grant; copy link or send by Mailgun.
- → **Account invitations**; "Send via Mailgun" → **Email** using **Server settings**.

### `/admin-account` — admin-account.html
One account: identity fields, start a password reset, disable; game memberships.
- ← **Accounts**; memberships table (game, role incl. "Invited") ← `species_player` (current row per species, with `state`), `game_manager`, game names ← `game`.
- "Initiate password reset" → `/admin-reset`.

### `/admin-reset` — admin-reset.html
Generate a single-use reset link for an account without email.
- → **Password resets**; "has email?" ← **Accounts**; optional **Email**.

### `/admin-invitations` — admin-invitations.html
Account invitations: recipient, expiry, status, revoke.
- ← **Account invitations**.

### `/admin-games` — admin-games.html
Hosted games: name, GM, state, turn.
- Name, state ← `game`; GM ← `game_manager`; turn ← `turn` (the open turn and the last released one).
  No world rows are read, which keeps the page within "no game state".
- Become gamemaster → `DB.JoinGameAsAdministrator`, after a confirmation: a `game_manager` row for the administrator and a `game.administrator-joined` event in the **Audit log**, in one transaction.
  It is the one way the administrator role leads into a game (#84).

### `/admin-gms` — admin-gms.html
Grant/revoke GM privilege, count of managed games, transfer game ownership.
- ← **Accounts** (role), `game_manager` (a transfer is a new row and `is_active = 0` on the old one).
- "Games managed" ← `DB.Gamemasters`: each account's active `game_manager` rows of games that are not deleted (#84).
- Transfer → `DB.TransferGame`, from one of a game's gamemasters to another account with the gamemaster role, with a `game.transferred` event in the **Audit log** (#84).
  Granting and revoking the role is #82's.

### `/admin-jobs` — admin-jobs.html
Recent engine jobs: job, game, status, duration.
- Turn runs ← `turn_run` (`started_at`, `ended_at`) and `turn_run_step` (failed if a step's `error` is set).
  Other jobs, such as galaxy generation, have no record → **Jobs**.

### `/admin-backups` — admin-backups.html
Backup snapshots (server metadata, per-game turn), status, create, download manifest.
- ← **Backups**.
  A backup is a consistent copy of the one SQLite database; nothing does this today.
  Per-turn state is already in it as dated rows, so a backup needs no per-turn copies.

### `/admin-audit` — admin-audit.html
Audit events: time, actor, action.
- ← **Audit log**.
  Example "Released Gamma turn 8" is written by **Turn releases**.

### `/admin-settings` — admin-settings.html
Mailgun domain, sender, game storage root, engine binary.
- ← **Server settings**.
  The engine runs in-process, so the page shows the engine version in place of "Engine binary", and where `farhorizons.db` is in place of an editable storage root (open question 7).

---

## Gamemaster

All pages: the account must be an active `game_manager` of the game.
A game's pages are served below the game (#84): the dashboard at `/games/{game}/gm` and each other page at `/games/{game}/gm/{page}`, as in `/games/7/gm/settings`.
Managed games (`/gm-games`) and Create game (`/gm-create`) belong to no game and keep their addresses.
The headings below keep the mockups' page names.
A GM sees every row of the game's world, as of the last released turn, an earlier released turn, or the open turn (setup during turn 0, a run's candidate later).

### `/gm-games` — gm-games.html (Managed games)
The GM's games: name, state, turn, species count.
- ← `game_manager`, `game`; turn ← `turn`; species count ← `world_galaxy.num_species` as of the last released turn (or the count of `species` rows with a `species_no`).

### `/gm-create` — gm-create.html
Create a game: name, description, turn frequency, house rules.
- → a `game` row, a `game_manager` row for the creator and an open `turn` row for turn 0, in one transaction.
- Description, turn frequency, house rules → `game` columns.
  "House rules" has no engine meaning today (rules are code).

### `/gm` — gm.html (Game dashboard)
Turn status: active species, orders received n/N, validation errors, per-species readiness.
- Turn ← the open `turn`; species list ← `species` with `world_species.name` as of the last released turn.
- "Active / inactive" species ← `species_player.state` (fh has no notion of an inactive species; `Species.AutoOrders` is the closest engine field — open question 5).
- Orders received / missing ← `orders_revision` for the open turn (a species' highest revision, unless withdrawn); error counts ← `orders.Parse` per `orders.Sections()` on that revision's `body`, counting `Entry.Err`, plus **Order checking**.
  Parse results are not stored, so they are recomputed or cached.
- "Lock and process" → `turn.orders_locked_at`, then a `turn_run`.

### `/gm-config` — gm-config.html
Turn-0 parameters: name, species capacity, galaxy radius, number of stars, schedule.
- Before generation these are inputs → **Game settings**; they map to `engine.GalaxyOptions{Species, Stars, Radius, LessCrowded}` (`internal/engine/setup.go:53`); defaults from `engine.SuggestGalaxy`; bounds `MinGalaxySpecies..MaxGalaxySpecies` (1–100), `MinGalaxyStars..MaxGalaxyStars` (12–1000), `MinGalaxyRadius..MaxGalaxyRadius` (6–50).
  `game` has no columns for them yet (#106).
- After generation: capacity ← `world_galaxy.d_num_species`, radius ← `world_galaxy.radius` (turn 0's row), stars ← count of `world_system` rows.
- Name ← `game.name`.
  Schedule ← `game.turn_frequency` and `turn.orders_due_at`.

### `/gm-generate` — gm-generate.html
Generate galaxy: seed, radius, stars, capacity; preview map; commit.
- Generation ← `Engine.CreateGalaxy` with `Engine.WithSeed(seed)`, then `Engine.CreateHomeSystemTemplates`, on the adapter during turn 0: they write `world_system`, `world_template_planet*` (fixed) and turn 0's `world_galaxy` and `world_planet*` rows.
- `CreateGalaxy` saves immediately; the generator (`generateGalaxy`) is unexported → **Galaxy preview**.
  Seed → `game.seed`.
- Map points: `world_system` (`x, y, z, star_type, color, size, home_system`), planet count from `world_planet`.
  "Owned/home" and "other colonies" ← `world_nampla` (none before species exist; `home_system` marks potential homes).
- Projection/rendering is front-end work.

### `/gm-galaxy` — gm-galaxy.html
Full atlas with XY/XZ/YZ projections, distance tool, layers (home systems, colonies, ships, wormholes), inspector.
- Systems ← `world_system` (`x, y, z, star_type, color, size, home_system, worm_here, worm_x/y/z`); planets ← `world_planet` as of the turn.
- Home systems/colonies ← every species' `world_nampla` as of the turn (`x, y, z, pn, status` bits `model.HomePlanet`, `Colony`, `Populated`, …; skip `pn 99`).
- Ships ← every species' `world_ship` as of the turn (`x, y, z, status`; skip `pn 99`).
- Text equivalents exist: `ListGalaxy(w, planets, wormholes)`, `ShowGalaxyMap`, `ShowGalaxyASCII` (`internal/engine/gmviews.go`).

### `/gm-system` — gm-system.html
One system's complete record: planets with type and occupant; all ships present with species and status.
- Planets ← `world_planet` and `world_planet_gas` at the system's `x, y, z`, as of the turn (`orbit, diameter, gravity, temperature_class, pressure_class, mining_difficulty, econ_efficiency, special`; gases by slot).
- "Type" (Rocky, Temperate, Gas giant, Ice) has no engine field → **View helpers** (classification from temperature/pressure/ diameter; open question 3).
- Occupant ← any species' `world_nampla` with matching `x, y, z, pn`, and its `world_species.name`.
- Ships ← any species' `world_ship` at `x, y, z` (`name, class, tonnage, status, pn`); "Ready/Damaged" ← see `/player-ships`.
- Text: `engine.ScanNear` / `engine.Scan` (`gmviews.go`).

### `/gm-players` — gm-players.html
Roster: species, account, status, deactivate/reactivate; invite (turn 0).
- Species ← `species` and `world_species.name`; account, status ← `species_player` as of the open turn, **Accounts**.
- Deactivate/reactivate → a `species_player` row for the open turn with the new `state`.

### `/gm-invite` — gm-invite.html
Invite an existing account to a turn-0 game.
- → a `species` row (no `species_no` yet) and a turn-0 `species_player` row with the invited state; turn-0 check ← the open turn is turn 0; account lookup ← **Accounts**.

### `/gm-species` — gm-species.html
One species, GM view: colonies, ships, EUs; account; deactivate, transfer control, preview report.
- Colonies ← `world_nampla` as of the turn with `status & model.Populated` and `pn != 99`; ships ← `world_ship` with `pn != 99`; EUs ← `world_species.econ_units`.
- Account ← `species_player`; transfer → a `species_player` row for the open turn with the new account (earlier turns still name the earlier account), **Audit log**.
- Full record (tech, gases, fleet cost): `world_species`, `world_species_tech`, `world_species_*_gas`; edits ← `engine.UpdateSpecies` on the adapter, which writes open-turn rows.
- "Preview player report" → `/gm-report`.

### `/gm-launch` — gm-launch.html
Turn-0 checklist (galaxy committed, species initialized, reports reviewed), close recruitment, open turn 1.
- Galaxy committed ← `world_system` rows exist; species initialized ← every ready player's `species` row has a `species_no` and turn-0 `world_species` rows (against `species_player` and `species_request`).
- Species creation ← `Engine.CreateSpecies(ctx, cfgs, radius)` from approved `species_request` rows, on the adapter: it writes turn 0's species, colony, ship and visit rows, and the server sets each `species.species_no`.
- Initial reports ← `engine.RenderReport` from a fresh load as of turn 0, stored in turn 0's `world_report` (the setup scan is in turn 0's `world_species_log`, written by `createSpecies`).
- Launching → close turn 0 (#78), set `turn.released_at` for turn 0, `game.state`, a new open turn 1 with `orders_due_at`, **Audit log**.

### `/gm-orders` — gm-orders.html
Submission register for the turn: species, revision, status (valid/errors/missing), inspect, download, lock.
- Species ← `species`, `world_species.name`; revision/status ← `orders_revision` for the open turn (`revision_no`, `withdrawn_at`, `by_gamemaster`); valid/errors ← `orders.Parse` on its `body` (`Entry.Err` is `*orders.IgnoredError{Line, Reason}`) plus **Order checking**.
  Lock → `turn.orders_locked_at`.
- Missing species: the run gives them `engine.DefaultOrders` and records the text in `turn_run_orders.default_body`.

### `/gm-process` — gm-process.html
A candidate run with per-step status and log; the released turn stays visible.
- Steps ← `turn_run_step` in `seq` order: the working copy, each phase of `engine.PhaseNames()` by name, the reports.
  The mockup lists Checkpoint, Lock orders, Combat, Pre-departure, Jump, Production, Post-arrival, Finish, Reports, Web projections; #95 settles the list (open question 4).
- Run ← `Engine.RunPhase` per phase on the adapter, with `engine.Orders` from `orders_revision` (recorded in `turn_run_orders`); default orders for missing species ← `Engine.CreateOrders`.
- Isolation is the temporal store itself: the run writes only the open turn's rows, and players read as of the last released turn, so they never see it.
  No checkpoint copy is needed; discarding the candidate deletes the open turn's world rows and sets `turn_run.is_active = 0`.
  Seed and engine version ← `turn_run.seed`, `engine_version`; step output and errors ← `turn_run_step.output`, `error`.

### `/gm-review` — gm-review.html
Candidate summary: warnings, reports generated n/N, links to report preview, candidate galaxy, statistics; discard, reopen orders.
- ← `turn_run`, `turn_run_step`.
  Reports generated ← the open turn's `world_report` rows.
- Species, ship and colony changes ← the open turn's world rows, which are exactly what the candidate changed; compare each with the row in effect at the last released turn.
- "Warnings" has no engine source: candidates are `!!!
  Order ignored` lines in the open turn's `world_species_log` (open question 1 is decided, so the log holds only this turn).

### `/gm-report` — gm-report.html
One species' candidate report, GM only.
- ← the open turn's `world_report` row for the species, rendered by the run from a fresh load.

### `/gm-release` — gm-release.html
Checklist and next deadline; publish all reports and advance.
- → `turn.released_at`, `released_by` for the open turn (the run is its active `turn_run`), a new open `turn` row with `orders_due_at`, **Audit log**, optional **Email**.
  The candidate's rows are already the turn's state and its `world_report` rows are already the reports, so nothing is copied; from now on nothing writes to the turn's rows.
- The log and transactions start empty in the next turn because they are tables of one turn (#78).

### `/gm-history` — gm-history.html
Released turns with release date and run; inspect.
- ← `turn` (`released_at`, `released_by`), `turn_run` (including discarded runs, `is_active = 0`), `world_report`.
  Inspecting a past turn is the as-of query at that turn.

### `/gm-stats` — gm-stats.html
Species comparison: colonies, ships, EUs.
- ← `world_species`, `world_nampla`, `world_ship` as of the turn.
  `engine.Stats(w)` (`internal/engine/stats.go`) computes tech, production, planets, ships, shipyards, offensive/defensive power and EUs but returns formatted text → **View helpers** (stats rows).
  Trends over turns (#103) are the same rows across turns.

### `/gm-data` — gm-data.html
Export released state, orders archive, processing log, galaxy JSON; checkpoints; import; restore.
- The mockup's released-state and galaxy JSON exports and its import are left out (#99): they were the JSON store layout (`internal/data/fhjson`, `jsonstore.go`; `fh import json`, `Engine.IngestDir`), which is the command line's.
  The page keeps the orders archive, the processing log, checkpoints and restore.
- Orders archive ← `orders_revision`, `turn_run_orders`; processing log ← `turn_run_step`.
  Every released turn is already a checkpoint; how a restore to an earlier turn treats the later turns' rows is #99's to decide.

### `/gm-settings` — gm-settings.html
Rename game, set deadline; pause, end, archive, delete.
- Name, lifecycle ← `game` (`name`, `state`); deadline ← the open turn's `orders_due_at`; delete → `game.is_active = 0`, and removing its rows is a second step; all → **Audit log**.

---

## Player

All pages: account → game → species via its active `species_player` row.
A game's Player pages are served at `/games/{game}/player` and `/games/{game}/player/{page}` (#84); until #85 gives a game its players they need only an account.
The headings below keep the mockups' page names.
Every page reads the tables **as of the last released turn** (a turn selector, #103, passes an earlier released turn), never the open turn, and shows only what the visibility rule allows (see above; #88).
Pages query the rows they need rather than loading a whole `World`.

### `/player` — player.html (Overview)
Species name, game, released turn, deadline; counts with "+N this turn"; turn highlights.
- Species name ← `world_species.name`; game ← `game`; turn ← the last released `turn_no`; deadline ← the open turn's `orders_due_at`.
- Colonies ← own populated `world_nampla` rows; ships ← own `world_ship` rows (excluding `pn 99`); EUs ← `world_species.econ_units`; known systems ← count of own active `world_system_visit` rows.
- "+N this turn" ← the same counts as of the turn before.
  No snapshot is needed.
- Highlights ← **Turn events**; until then, the released turn's `world_species_log` text.

### `/player-report` — player-report.html
The released report: event summary and the original ASCII report; download.
- ASCII ← `world_report` for the released turn and the species, never rendered on demand.
- Event summary ← **Turn events** (or the turn's `world_species_log`).

### `/player-galaxy` — player-galaxy.html
Known galaxy map; inspector.
- Every star ← `world_system` (`x, y, z, star_type, color, size`): players see all star positions (open question 2).
  Planets only for systems with an active own `world_system_visit` row.
  Own colonies/home ← own `world_nampla`.
- Wormholes: `world_system.worm_here` of visited systems (the scan report mentions only the terminus).

### `/player-systems` — player-systems.html
Catalog of known systems: coordinates, star, last observed turn, known planets.
- Coordinates, star (stellar type ← **View helpers**), planet count ← `world_system`, `world_planet` of visited systems.
- First visited ← least released `turn_no` of the own `world_system_visit` row with `is_active = 1`.
  **"Last observed" → Knowledge history**: a later visit writes no row.
- "Known planets" < total is impossible in fh: a visit reveals every planet.

### `/player-system` — player-system.html
One known system: planets with survey status and notes; known activity (own ships, alien sightings).
- Planets ← `world_planet`, `world_planet_gas` if visited; "Unknown" status per planet does not exist in fh (all-or-nothing per system).
- Own colony on a planet ← own `world_nampla` at `x, y, z, pn`; own ships ← own `world_ship` at `x, y, z`.
- Aliens now ← the `reportAliens` logic (`internal/engine/report.go:592`) over the turn's `world_location` and other species' `world_nampla` (hiding) and `world_ship` (field distortion) → **View helpers**, so the page does not decide what an alien may see.
  "Alien ship observed turn 6" → **Knowledge history**.
- Text equivalent: `engine.Scan(w, sp, x, y, z)`.

### `/player-planets` — player-planets.html
Known planets: location, orbit, LSN, knowledge (owned/surveyed).
- All planets of visited systems; LSN ← `lifeSupportNeeded(sp, sp.HomePlanet(), planet)` (`report.go:748`, unexported → **View helpers**), from the species' `world_species_tech`, its home planet (`world_nampla` `idx` 0) and the planet's row; same data as `ListScanned` (`gmviews.go:155`).
  Owned ← own `world_nampla`.

### `/player-planet` — player-planet.html
One planet: diameter, gravity, atmosphere, LSN, colony.
- `world_planet` (`diameter` in thousands of km, `gravity` ×100, `temperature_class`, `pressure_class`, `mining_difficulty` ×100); atmosphere ← `world_planet_gas` with `model.GasString`; LSN ← **View helpers**.
- Colony ← own `world_nampla` there.
  "Survey data as of turn 8": fh shows the planet as it is at the turn being read, not as it was at the visit; showing it as of the visit would be a new rule.

### `/player-colonies` — player-colonies.html
Owned colonies: name, coordinates, economic base, population.
- Own `world_nampla` rows with `pn != 99`: `name, x, y, z, pn`; economic base ← `(mi_base + ma_base)/10` (bases are tenths); population ← `pop_units`.

### `/player-colony` — player-colony.html
One colony: population, mining base, manufacturing base, inventory.
- `world_nampla`: `pop_units`, `mi_base`, `ma_base` (tenths), `status` (home/mining/resort/colony bits), `shipyards`, `hiding`, `hidden`, `siege_eff`, `ius_to_install`, `aus_to_install`; inventory ← `world_nampla_item` with `quantity > 0`, named with `model.ItemName`/`ItemAbbr`.
- Production, LSN penalty, economic efficiency (`world_planet.econ_efficiency`) as the report shows them ← `doPlanetReport` (`report.go:309`) → **View helpers**.

### `/player-ships` — player-ships.html
Fleet: name, class, location, status.
- Own `world_ship` rows with `pn != 99`: `name`, class ← `model.ShipAbbr[class]` + `tonnage` (+ `ship_type`: FTL/sub-light/starbase), location ← `x, y, z, pn`.
- Status ← `status` (`UnderConstruction, OnSurface, InOrbit, InDeepSpace, JumpedInCombat, ForcedJump`; jumped ships show "?? ?? ??").
  **"Scout/Transport/Warship" and "Ready/Damaged" are not engine notions**: combat damage is added to `Age` (`internal/engine/combat_battle.go:511,1073`); there is no damage field (open question 3).

### `/player-ship` — player-ship.html
One ship: location, age, status, cargo.
- `world_ship`: `x, y, z, pn`, `age`, `status`, `dest_x/y/z`, `remaining_cost` (under construction); cargo ← `world_ship_item`, capacity per `printShip` (`report.go:533`); display name ← `shipName` → **View helpers**.
- Its history ("built turn 3", where it was each turn) is its rows across turns (#103).

### `/player-tech` — player-tech.html
Tech levels and EUs.
- `world_species_tech` (`level`, `knowledge` shown as "level/knowledge" when higher, `eps`), names ← `model.TechName`; `world_species.econ_units`, `fleet_cost`, `fleet_percent_cost`.

### `/player-inventory` — player-inventory.html
Items across colonies and ships.
- Own `world_nampla_item` and `world_ship_item` with `quantity > 0` (skip slots with `pn 99`), names ← `model.ItemName`.

### `/player-intel` — player-intel.html
Dated alien sightings; known species with contact turn.
- Current aliens ← `reportAliens` logic → **View helpers**.
- Known species ← own active `world_species_contact` rows, names only (`world_species.name`).
  "Contact established turn 5" ← the least released `turn_no` of that relation with `is_active = 1`.
- **Sighting history → Knowledge history.**

### `/player-diplomacy` — player-diplomacy.html
Relations (status, last contact) and received messages.
- Status ← own active `world_species_ally` / `world_species_enemy` rows (neutral = neither), only for species with an active contact row (as `printContactList` does, `report.go:279`).
  "Unknown" = no contact.
  "Last contact turn" → **Knowledge history**.
- Messages ← each released turn's `world_transaction` rows with `type = model.MessageToSpecies` and this species as recipient (`number2`; sender in `name1`), and the text in `world_message` by number (`value`).
  The turn is the row's `turn_no`, so messages with turn and sender need no new table.
- Sending is via MESSAGE/ALLY/ENEMY/NEUTRAL orders (`/player-orders`).

### `/player-orders` — player-orders.html
Order editor: draft, upload, validate, submit, withdraw; submission history.
- Template ← the order section of the released report in `world_report` (`reporter.orderSection`, `report_orders.go:10`), proposed in #107.
  It has all six sections of `orders.Sections()` and the report's economic-unit and production comments, and it needs no `World` load.
  `engine.DefaultOrders(w, sp)`, which #93 names, has four sections (no COMBAT or STRIKES), needs a whole `World` and changes it (`closestUnvisitedStar`); it stays what a run gives a species with no submission.
  The mockup's template lacks `START POST-ARRIVAL` and `START STRIKES`.
- Validate ← `orders.Parse(text, orders.GrammarFor(s))` for each `orders.Sections()`: `Found`, `Entries[].Err` (`*IgnoredError.Reason`, `.Line`); names/ownership → **Order checking**.
- Draft → `orders_draft`; submit → a new `orders_revision`; withdraw → its `withdrawn_at`; history ← its revisions.
  All for the open turn, refused once `turn.orders_locked_at` is set.
  Deadline ← `turn.orders_due_at`.

### `/player-history` — player-history.html
Released turns with dates; read each report.
- ← `turn` rows with `released_at`, and the species' `world_report` for each.

### `/player-setup` — player-setup.html
Turn-0 species configuration for GM review.
- → `species_request`, later `Engine.CreateSpecies`.
  The engine needs `config.SpeciesConfig{Name, Homeworld, GovtName, GovtType, ML, GV, LS, BI}` (`internal/config/species.go`): names 5–31 characters (`checkName`, `setup.go:534`), species name unique, `ML+GV+LS+BI ≤ 15` (`createSpecies`, `setup.go:547`), each 1–15 in the `.cfg` reader.
  The mockup asks only for species, government name and type — **homeworld name and the four tech points are missing** (open question 6); `species_request` has columns for all of them.
- Duplicate-name check ← the game's other `species_request.name` values; capacity ← `world_galaxy.d_num_species`.

---

## Authentication

### `/login` — login.html
Username/password sign-in; link to recovery.
- ← **Accounts**, → **Sessions**; failures → **Audit log**.

### `/accept-invite` — accept-invite.html
Redeem an account invitation: username, display name, optional email, password.
- ← **Account invitations** (token, expiry, GM grant) → **Accounts**, **Sessions**.

### `/reset` — reset.html
Redeem a reset link, set new password.
- ← **Password resets** → **Accounts**; revoke **Sessions**.

---

## Consolidated missing pieces

| Missing piece | Pages |
|---|---|
| **Accounts** | `/`, dashboard, account, admin, admin-accounts, admin-account, admin-reset, admin-gms, game-invitations, gm-invite, gm-players, login, accept-invite, reset |
| **Sessions** | every signed-in page; security, login, accept-invite, reset |
| **Account invitations** | admin, admin-invite, admin-invitations, accept-invite |
| **Password resets** | admin-reset, reset |
| **Game registry** | dashboard, game-invitations, admin, admin-games, admin-gms, admin-account, gm-games, gm-create, gm-config, gm-launch, gm-settings, player |
| **Game settings** | gm-create, gm-config, gm-generate |
| **Memberships** | dashboard, game-invitations, admin-accounts, admin-account, gm, gm-players, gm-species, gm-launch, all player pages |
| **Game invitations** | dashboard, game-invitations, admin-account, gm-invite |
| **Species requests** | gm-launch, player-setup |
| **Order submissions** | gm, gm-orders, gm-process, gm-data, player-orders |
| **Order checking** | gm, gm-orders, player-orders |
| **Deadlines** | dashboard, gm-config, gm-launch, gm-release, gm-settings, player, player-orders |
| **Turn runs** | gm, gm-process, gm-review, gm-report, gm-release, gm-history, gm-data |
| **Turn releases** | dashboard, gm-launch, gm-release, gm-history, player-history, all player pages (released state) |
| **Report archive** | gm-launch, gm-review, gm-report, gm-release, gm-history, player-report, player-history, player-orders |
| **Turn history** | gm-history, gm-stats, gm-review, player (deltas), player-ship, every page with a turn selector (#103) |
| **Knowledge history** | player-systems, player-system, player-intel, player-diplomacy |
| **Turn events** | player, player-report (and gm-review warnings) |
| **View helpers** | gm-generate, gm-system, gm-stats, player-system, player-systems, player-planets, player-planet, player-colony, player-ships, player-ship, player-intel |
| **Galaxy preview** | gm-generate |
| **Game export** | gm-data |
| **Jobs** | admin, admin-jobs, gm-process |
| **Backups** | admin, admin-backups |
| **Audit log** | admin-audit, every admin/GM mutating action, game-invitations, security, login |
| **Server settings** | admin-settings, admin-invite, gm-create |
| **Email** | admin-invite, admin-reset, admin-settings, gm-release (optional) |
| **Rules content** | rules |

Engine and store work the list implies: the temporal-store adapter, so the engine runs on the dated tables (#95); the close-the-turn step, which stores the reports in `world_report` and empties the log and transactions, landing with the adapter (#78); an as-of query helper built from each table's key, shared by the adapter and the pages; galaxy parameters before generation (#106); the editor's order template from the stored report (#107); the read helpers, the visibility rule and a structured species view (#88); typed turn events and the knowledge the dated relations do not cover (#97).

## Open questions (mockup vs engine)

1. **Event log and transactions accumulate across turns.** fh never clears `Species.Log` or `World.Transactions` (C's `fhclean` deleted them).
   Reports therefore repeat earlier turns' events under "EVENT LOG FOR TURN N-1", and the finish phase re-reads old transactions.
   Filed as #78.
   **Decided: a bug.
   The engine gets a close-the-turn step** that empties both after the turn's reports are stored.
   On the server they are tables of one turn, so the adapter empties them by construction; #78 lands with it (#95), and the behaviour suite's expected values change with it.
2. **Do players see all star positions?** The C game sent players the full star list and map (`doc/gm_sequence`, `tools/create_map.py`); fh's visibility data (`VisitedBy`) covers only visited systems.
   The mockup's player map shows a subset of stars.
   **Decided: players see all stars** (positions and star data from `world_system`; planets still need a visit).
3. **Display words the engine lacks:** planet "type" (Rocky/Temperate/Gas giant/Ice), ship "class" as role (Scout/ Transport/Warship) rather than `ShipAbbr` codes, ship "Damaged" (fh has only `Age`, which combat raises).
   Derive (which rules?) or show engine values?
4. **Process phases:** the mockup's list leaves out locations, strike-locations and strike, and adds Checkpoint, Lock, Reports, Web projections, which are server steps.
   With the temporal store a checkpoint is not needed: the released turn's rows are untouched by a run.
   #95 proposes the vision's list: the working copy, every engine phase by name, reports, statistics, and the structured views.
5. **Inactive species:** the engine has no inactive state.
   Should deactivation mean default orders each turn (`DefaultOrders`), setting `Species.AutoOrders`, or something else?
   The server records it as `species_player.state`.
6. **Species setup fields:** the engine needs homeworld name and ML/GV/LS/BI points (sum ≤ 15).
   The mockup notes "exact fields must be checked" and leaves out both; `species_request` has them.
   Starting MI/MA are fixed at 10.
7. **Engine binary / game storage settings.** **Decided: `fh serve` keeps every game and turn in one SQLite database, `farhorizons.db`; there is no game directory or storage root.** "Engine binary" is not needed: the engine runs in-process.
8. **Turn labels.** **Decided: label turns the way the mockup does** ("released turn 8 · orders for turn 9"); #96 states it as "the released turn is `Galaxy.TurnNumber − 1`".
   On the server the label is `turn_no`, and **`Galaxy.TurnNumber` equals `turn_no`**, so no −1 applies.
   Checked at `35fed62` by playing setup and one default-orders turn with the CLI: setup's report says "START OF TURN 0" (`TurnNumber` 0), and after turn 1's finish phase `turn_number` is 1 and the report says "START OF TURN 1".
   Released turn 8 is "START OF TURN 8", and its players write turn 9's orders.
   The −1 rule would label turn 0 as turn −1; it came from reading `TurnNumber` as the turn whose orders are due, and #96 no longer uses it.
   Two report headings are left for after the epic: turn 0's report will say "START OF SETUP" (#108), and turn T's event log, now headed "EVENT LOG FOR TURN T−1" although it holds the events of the orders the server collected as turn T's, will say turn T (#109).
9. **"Known planets" and "Unknown" per planet:** in fh a visit reveals every planet in the system.
   Partial knowledge of a system would be a new rule.
