# Web front end: data map (#62)

What engine data each page of the web front end needs, where it comes from in
`fh` today, and what has to be added. Pages are the mockups in
`docs/mockups/*.html`, served at `/<name>` (`index.html` → `/`), listed in
`sitemap.html` order. Paths are relative to the repository root. Checked against the
code at `4e75bd5`.

## Decisions since this map was made (2026-12-01)

The map describes the code as it stood. These decisions on #62 change where the missing pieces go; `docs/web-vision.md`
is the vision they come from.

- **One store.** `fh serve` keeps everything in one SQLite database: accounts, games, and every turn of every game with
  its state, orders, reports and processing runs. A game on the server is rows, not a directory. "How fh holds game
  state today" below is what the server replaces.
- **No command line for running a game.** Games are created, run and played through the server. Where a page section
  names a CLI command, it shows which engine function does the work. Retiring those commands and the JSON and binary
  stores is #102, after the server is accepted.
- **No import or export of command-line games** (decided 2026-12-02). A game that was run from the command line is
  never brought onto the server, and a server game is never exported to one. The server does not read or write the
  command line's JSON layout (`internal/data/fhjson`, `Engine.IngestDir`); #99 has what `/gm-data` keeps.
- **Close the turn.** The engine gets a step that stores the turn's reports, keeps the turn's state, and empties
  `Species.Log` and `World.Transactions` (#78). Launch uses it for turn 0 and release for every later turn.
- **Roles are additive** and partly scoped to a game: administrator and gamemaster server-wide, game manager and player
  per game. An administrator has no access to game state.
- **Passwords** are hashed with bcrypt (`golang.org/x/crypto/bcrypt`) at `bcrypt.MinCost`. The project understands the
  risk of the lowest cost and accepts it.

### Missing pieces and their issues

| Missing piece | Issue |
|---|---|
| Accounts, Sessions | #79; the account's own pages #80; admin pages #82 |
| Account invitations, Password resets | #81 |
| Audit log | #83 |
| Server settings, Email | #100 |
| Rules content | #101 |
| Game registry, Deadlines | #84 |
| Game settings | #84, #86 (galaxy parameters and the seed) |
| Memberships, Game invitations | #85 |
| Galaxy preview | #86 |
| Species requests | #87 |
| Order submissions | #93 |
| Order checking | #94 |
| Turn runs | #95 |
| Turn releases | #96 |
| Report archive, Turn snapshots | #78 (the engine step), #96 (the pages) |
| Jobs | #98 |
| Backups, Game export | #99 |
| View helpers | #88 |
| Knowledge history, Turn events | #97 |

## How fh holds game state today

- **One game = one directory** with `far-horizons.json` (`store.GameConfig{Version, Game: GameMeta{ID, Name, CreatedAt}, Store: StoreSection{Type}}`,
  `internal/data/store/config.go`). `store.Open(ctx, dir)` / `store.Create(ctx, dir, CreateOptions{ID, Name, Type, Force})`
  (`internal/data/store/factory.go`); `openGame(ctx, dir)` in `cmd/fh/game.go` returns the store and game ID.
  There is no list of games anywhere.
- **The `Store` interface is three methods** (`internal/data/store/store.go`): `IngestWorld(ctx, gameID, *model.World)`,
  `LoadWorld(ctx, gameID) (*model.World, error)`, `Close()`. The whole `model.World` is loaded and replaced as a unit;
  every phase (`Engine.RunPhase`, `internal/engine/phase.go`) overwrites it. **There is only ever the current state.**
- **Unused SQLite-only history tables.** `SQLiteStore` (`internal/data/store/sqlitestore.go`) has tables `game`, `turn`,
  `entity`, `orders`, `report` and methods `CreateGame`, `GetGame`, `CreateTurn`, `GetCurrentTurn`, `SaveSnapshot`,
  `LoadSnapshot`, `SaveOrders`, `GetOrders`, `SaveReport`, `GetReport` (types `store.Game`, `store.Turn`, `store.Entity`,
  `store.Order`). Apart from `CreateGame` (called by `store.Create`), **nothing outside the store calls them**, the binary
  and JSON backends do not have them, and `GetGame`/`GetCurrentTurn` return `cerrs.ErrNotImplemented` for "not found".
  They are a starting point, not a working feature. `fh export snapshot` is a stub (`cmd/fh/main.go`, returns
  `cerrs.ErrNotImplemented`).
- **World** (`internal/model/types.go`): `Galaxy{TurnNumber, NumSpecies, DNumSpecies, Radius}`, `Systems []*System`,
  `Species []*Species`, `Locations []Location`, `Transactions []Transaction`, `Messages map[int]string`,
  `HomeSystemTemplates`. Lookups: `World.SpeciesByNumber(n)`, `Species.HomePlanet()`, `model.ContactBit(bits, idx0)`.
- **Turn numbering.** Setup leaves `Galaxy.TurnNumber = 0`; `runFinish` (`internal/engine/finish.go`) does
  `w.Galaxy.TurnNumber++`. After a turn is processed, `TurnNumber` is the turn whose orders are now due, and
  `RenderReport` prints "START OF TURN N" (and "EVENT LOG FOR TURN N-1"); `writeReports` (`cmd/fh/report.go`) names it
  `spNN.rpt.tN`. The mockup's "released turn 8 · orders for turn 9" is fh `TurnNumber == 9`, report `.t9`.
- **The seed is not stored.** Every command takes `--seed` (default `engine.DefaultSeed`, `internal/engine/engine.go`);
  `Engine.WithSeed`.
- **Player identity is not stored.** `config.SpeciesConfig.Email` (`internal/config/species.go`) is read at setup and
  dropped; `model.Species` has no owner or email field.

### What a species knows (player visibility)

fh has no per-species knowledge store with dates. What it records:

| Knowledge | Where | Set by |
|---|---|---|
| Systems visited | `System.VisitedBy [NumContactWords]uint32`, bit = species number − 1; test with `model.ContactBit(s.VisitedBy, sp.ID-1)` | home system at setup (`createSpecies`, `internal/engine/setup.go:703`); arriving by jump (`jumpPhase.visitStar`, `internal/engine/jump.go:118`); NAME (`internal/engine/predeparture.go:901`). Also set as a side effect of rendering the order section (`closestUnvisitedStarReport`, `internal/engine/report.go:788`) and of `closestUnvisitedStar` in `DefaultOrders` (`internal/engine/defaultorders.go:346`) |
| Planets of a visited system | no separate record: visiting a system reveals all its `Planet` data (`ListScanned`, `internal/engine/gmviews.go:155`; `scanReport`, `internal/engine/predeparture.go:1128`) | — |
| Species met | `Species.Contact` bitfield | `finishPhase.updateContacts` + `alienIsVisible` (`internal/engine/finish.go:569,590`) |
| Allies / enemies | `Species.Ally`, `Species.Enemy` bitfields; *neutral* = neither bit | ALLY/ENEMY/NEUTRAL orders (`orders.Declaration`, `internal/engine/orders/declare.go`), combat `declareEnmities` |
| Aliens present now | not stored; computed at render time from `World.Locations` (`reportAliens`, `internal/engine/report.go:592`), hiding (`Nampla.Hidden`) and field distortion (`Ship.ItemQuantity[model.FD] == Tonnage`, `shipName`, `internal/engine/logwrap.go:95`) | `buildLocations` (`internal/engine/locations.go:74`) |
| Events and messages received | `Species.Log []byte`: free text, prepended to the report | every phase via `orderPhase.direct`/`log`, `Species.Logf`; messages via `finishPhase.deliverMessages` from `World.Messages` + `Transaction{Type: model.MessageToSpecies}` |
| Own assets | `Species` (tech, EUs, gases), `Species.Namplas`, `Species.Ships` | — |

**Not recorded anywhere:** when a system was visited or last observed, when contact was made, alien sightings over time,
anything about a past turn. Visibility rule for the server: a player sees their own `Species` (and its `Namplas`,
`Ships`, `Log`), every `System` with their `VisitedBy` bit and its planets, the names of species whose `Contact` bit
they have, aliens only as `reportAliens` would show them, and their own released reports. A GM sees the whole `World`.

**Caveat — the event log and transactions are never cleared.** Nothing in fh truncates `Species.Log` or
`World.Transactions`; the C engine's `fhclean` (`../Far-Horizons/bash/fhclean`) deleted `*.log` and
`interspecies.dat` between turns. In a 3-turn default-orders game `sp01.log` grew 1582 → 2402 → 3223 bytes and still
held the setup scan on turn 3. Until a turn boundary resets them, "this turn's events" cannot be taken from
`Species.Log`. (Open question 1.)

### Engine entry points the server will use

| Need | Function (file) |
|---|---|
| Load / save state | `store.Open`, `Store.LoadWorld`, `Store.IngestWorld`; `engine.New(st, gameID)`, `Engine.LoadWorld` (`internal/engine/engine.go`) |
| Player report text | `engine.RenderReport(w, sp, ReportOptions{SkipLog, TestMode})` / `Engine.RenderReport(ctx, n, opts)` (`internal/engine/report.go`, `engine.go`). Renders the *current* state, and mutates the loaded World (VisitedBy, `Ship.Special`), so render from a throwaway load. |
| Parse orders | `orders.Parse(src, orders.GrammarFor(section))` → `orders.Orders{Section, Found, Entries []Entry{Command, Order, Err}}`; `orders.Sections()`; rejected lines carry `*orders.IgnoredError{Line, Reason}` (`internal/engine/orders/parse.go`, `section.go`). Syntax only: ship/planet/species names are resolved by the phases (`findShip`, `internal/engine/names.go`, unexported). |
| Default orders | `engine.DefaultOrders(w, sp) []byte`, `Engine.CreateOrders(ctx, message, want)` (`internal/engine/defaultorders.go`) |
| Run a turn | `engine.PhaseNames()` (locations, combat, pre-departure, jump, production, post-arrival, strike-locations, strike, finish), `Engine.RunPhase(ctx, name, engine.Orders)` (`internal/engine/phase.go`); whole turn in a scratch store: `replayTurn` (`cmd/fh/replay.go`) |
| Create a game | `store.Create`; `engine.SuggestGalaxy`, `Engine.CreateGalaxy(ctx, GalaxyOptions{Species, Stars, Radius, LessCrowded})`, `Engine.CreateHomeSystemTemplates`, `Engine.CreateSpecies(ctx, []*config.SpeciesConfig, radius)` (`internal/engine/setup.go`; CLI in `cmd/fh/setup.go`); `config.ReadSpecies` |
| GM edits | `engine.UpdateSpecies(w, args)` / `Engine.UpdateSpecies` (`internal/engine/update.go`): `mi ma ml gv ls bi eu hp govt-type` |
| GM text views | `ListGalaxy`, `ListScanned`, `Scan`, `ScanNear`, `ScanNearSystems`, `ShowValue`, `ShowGalaxyASCII`, `ShowGalaxyMap` (`internal/engine/gmviews.go`); `engine.Stats(w) string` (`internal/engine/stats.go`) |
| Display tables | `model.TechName`, `model.ItemName`, `model.ItemAbbr`, `model.ShipAbbr`, `model.ShipTonnage`, `model.GasString`, status/class constants (`internal/model/const.go`); star letters `starTypeChars`/`starColorChars`/`starSizeChars` (`internal/engine/predeparture.go:1120`, unexported) |

Several useful computations are unexported or return only text: `lifeSupportNeeded` (LSN, `report.go:748`), `stellarType`
(`gmviews.go:54`), `shipName`, production/defence numbers inside `Stats`, per-colony production inside `doPlanetReport`.
These are grouped below as **View helpers**.

### Missing pieces — names used on every page

| Name | What |
|---|---|
| **Accounts** | username, display name, optional email, password hash, server roles (admin, GM), disabled flag |
| **Sessions** | login sessions per account, device/last-seen, revoke |
| **Account invitations** | single-use tokens for new accounts: suggested username, email, expiry, GM grant, status |
| **Password resets** | single-use reset tokens |
| **Game registry** | server-wide list of games: ID, name, description, its gamemasters, lifecycle state (setup, recruiting, active, paused, ended, archived, deleted), current turn |
| **Game settings** | per-game settings fh does not keep: description, turn schedule, house rules, seed, species capacity before generation |
| **Memberships** | account ↔ game ↔ species number, and the player's state in the game (invited … active, inactive, withdrawn) |
| **Game invitations** | GM's invitation of an existing account to a turn-0 game, status |
| **Species requests** | a player's species configuration (`config.SpeciesConfig` fields) awaiting GM approval |
| **Order submissions** | per species per turn: draft text, revisions, submitted/withdrawn, parse result, lock |
| **Order checking** | order validation against game state (names, ownership), beyond `orders.Parse` syntax |
| **Deadlines** | orders-due date per turn |
| **Turn runs** | isolated candidate runs of a turn: run number, phase status, logs, warnings, discard/rerun |
| **Turn releases** | the published turn: release time, who released, which run |
| **Report archive** | rendered report bytes per species per released turn |
| **Turn snapshots** | the World as released at each turn (for deltas, history, restore) |
| **Knowledge history** | per-species dated observations: system first/last visited, alien sightings, contact made |
| **Turn events** | this turn's events as structured data (colony named, ship built, survey, alien seen) instead of `Species.Log` text |
| **View helpers** | exported read-only helpers/view models over `model.World` (LSN, stellar type, ship display name, production, planet description, stats rows) |
| **Galaxy preview** | generate a galaxy without persisting it |
| **Game export** | downloads of a game's orders archive and processing log; checkpoints and restore. No export or import of game state |
| **Jobs** | record of engine runs (galaxy generation, turn runs): status, duration, log |
| **Backups** | server and per-game backup snapshots, verification, manifest |
| **Audit log** | admin, GM and security actions |
| **Server settings** | Mailgun configuration (secrets hidden); where the store is, shown but not edited |
| **Email** | outbound mail (Mailgun) for invitations and resets |
| **Rules content** | the game manual as pages |

---

## Account

### `/` — index.html
Landing page: game blurb, links to sign in, rules and the three workspaces.
- Static. Workspace links shown per role: **Accounts** (roles), **Sessions** (signed in or not).
- Visibility: public.

### `/dashboard` — dashboard.html (My games)
The signed-in account's games with turn/deadline state, pending invitations, admin link.
- Per game: name ← **Game registry** (or `GameConfig.Game.Name`, `store.ReadConfig`); species name ← `model.Species.Name` for the
  species number in **Memberships**; "Released turn 8" ← `Galaxy.TurnNumber` − 1 (see turn numbering) or **Turn releases**;
  "Orders due Dec 13" ← **Deadlines**; "Recruiting" ← **Game registry** state; role ← **Memberships**.
- Pending invitations count ← **Game invitations**. Admin card ← **Accounts** role.
- Visibility: only the account's own memberships.

### `/game-invitations` — game-invitations.html
Accept or decline invitations to turn-0 games.
- Game name, turn, state, GM name ← **Game registry**, **Accounts**; `Galaxy.TurnNumber == 0` check ← `Store.LoadWorld`.
- Accept → **Memberships**, then `/player-setup`. Decline → **Game invitations** status. Both → **Audit log**.
- Visibility: the invited account only.

### `/account` — account.html
Edit username, display name, optional email; change password.
- All fields ← **Accounts**. Nothing from the engine.

### `/security` — security.html
List and revoke sessions.
- ← **Sessions**. Revoke → **Audit log**.

### `/rules` — rules.html
Game manual placeholder.
- ← **Rules content**. Order syntax could be generated from `orders.Section.Verbs()` / `orders.Verb.String()`
  (`internal/engine/orders/section.go`, `verb.go`).

### `/about` — about.html
Static project text. Version could come from `version.go` (root package). No data needs.

---

## Administration

All pages: admin role from **Accounts**; every mutating action → **Audit log**. Per its own text, the admin workspace shows
operational metadata, not game state.

### `/admin` — admin.html (Overview)
Counts: accounts (+ pending invitations), games (+ active), failed jobs; links.
- ← **Accounts**, **Account invitations**, **Game registry**, **Jobs**.

### `/admin-accounts` — admin-accounts.html
Filterable account table: username, role, status, number of games.
- ← **Accounts**, **Memberships** (count).

### `/admin-invite` — admin-invite.html
Create an account invitation: suggested username, optional email, expiry days, GM grant; copy link or send by Mailgun.
- → **Account invitations**; "Send via Mailgun" → **Email** using **Server settings**.

### `/admin-account` — admin-account.html
One account: identity fields, start a password reset, disable; game memberships.
- ← **Accounts**; memberships table (game, role incl. "Invited") ← **Memberships**, **Game invitations**, game names ← **Game registry**.
- "Initiate password reset" → `/admin-reset`.

### `/admin-reset` — admin-reset.html
Generate a single-use reset link for an account without email.
- → **Password resets**; "has email?" ← **Accounts**; optional **Email**.

### `/admin-invitations` — admin-invitations.html
Account invitations: recipient, expiry, status, revoke.
- ← **Account invitations**.

### `/admin-games` — admin-games.html
Hosted games: name, GM, state, turn.
- Name, GM, state ← **Game registry**; turn ← `Galaxy.TurnNumber` via `Store.LoadWorld` (or cached in **Game registry** so
  the admin page does not load every World). The SQLite `turn` table (`GetCurrentTurn`) is unused today.

### `/admin-gms` — admin-gms.html
Grant/revoke GM privilege, count of managed games, transfer game ownership.
- ← **Accounts** (role), **Game registry** (owner).

### `/admin-jobs` — admin-jobs.html
Recent engine jobs: job, game, status, duration.
- ← **Jobs**. Today runs are synchronous CLI calls (`Engine.RunPhase`, `Engine.CreateGalaxy`) with no record.

### `/admin-backups` — admin-backups.html
Backup snapshots (server metadata, per-game turn), status, create, download manifest.
- ← **Backups**. A backup is a consistent copy of the one SQLite store; nothing does this today. Per-turn state ←
  **Turn snapshots**.

### `/admin-audit` — admin-audit.html
Audit events: time, actor, action.
- ← **Audit log**. Example "Released Gamma turn 8" is written by **Turn releases**.

### `/admin-settings` — admin-settings.html
Mailgun domain, sender, game storage root, engine binary.
- ← **Server settings**. The engine runs in-process, so the page shows the engine version in place of "Engine binary",
  and where the store is in place of an editable storage root (open question 7).

---

## Gamemaster

All pages: GM must own the game (**Game registry**, **Memberships**). A GM sees the whole `model.World`.

### `/gm-games` — gm-games.html (Managed games)
The GM's games: name, state, turn, species count.
- Name/state ← **Game registry**; turn ← `Galaxy.TurnNumber`; species count ← `Galaxy.NumSpecies` (or `len(World.Species)`).

### `/gm-create` — gm-create.html
Create a game: name, description, turn frequency, house rules.
- → a row in the store's `game` table (**Game registry**), with a game ID chosen by the server. Today `store.Create(ctx,
  dir, …)` makes a game directory (`internal/data/store/factory.go`; CLI `fh create game`); the server does not.
- Description, turn frequency, house rules → **Game settings**. "House rules" has no engine meaning today (rules are code).

### `/gm` — gm.html (Game dashboard)
Turn status: active species, orders received n/N, validation errors, per-species readiness.
- Turn ← `Galaxy.TurnNumber`; species list ← `World.Species` (`ID`, `Name`).
- "Active / inactive" species ← **Memberships** (fh has no notion of an inactive species; `Species.AutoOrders` is the
  closest engine field — open question 5).
- Orders received / missing ← **Order submissions**; error counts ← `orders.Parse` per `orders.Sections()` on the submitted
  text, counting `Entry.Err`, plus **Order checking**.
- "Lock and process" → **Order submissions** lock, **Turn runs**.

### `/gm-config` — gm-config.html
Turn-0 parameters: name, species capacity, galaxy radius, number of stars, schedule.
- Before generation these are inputs → **Game settings**; they map to `engine.GalaxyOptions{Species, Stars, Radius, LessCrowded}`
  (`internal/engine/setup.go:53`); defaults from `engine.SuggestGalaxy`; bounds `MinGalaxySpecies..MaxGalaxySpecies` (1–100),
  `MinGalaxyStars..MaxGalaxyStars` (12–1000), `MinGalaxyRadius..MaxGalaxyRadius` (6–50).
- After generation: capacity ← `Galaxy.DNumSpecies`, radius ← `Galaxy.Radius`, stars ← `len(World.Systems)`.
- Name ← `GameConfig.Game.Name` (`WriteConfig` to change) / **Game registry**. Schedule ← **Deadlines**/**Game settings**.

### `/gm-generate` — gm-generate.html
Generate galaxy: seed, radius, stars, capacity; preview map; commit.
- Generation ← `Engine.CreateGalaxy` with `Engine.WithSeed(seed)`, then `Engine.CreateHomeSystemTemplates`
  (CLI `fh create galaxy`, `fh create home-system-templates`, `cmd/fh/setup.go`).
- `CreateGalaxy` ingests immediately; the generator (`generateGalaxy`) is unexported → **Galaxy preview**. Seed
  persisted → **Game settings**.
- Map points: `System.X/Y/Z`, `Type/Color/Size` (stellar type ← **View helpers**), `HomeSystem`, `len(Planets)`.
  "Owned/home" and "other colonies" ← `Species.Namplas` (none before species exist; `System.HomeSystem` marks potential homes).
- Projection/rendering is front-end work.

### `/gm-galaxy` — gm-galaxy.html
Full atlas with XY/XZ/YZ projections, distance tool, layers (home systems, colonies, ships, wormholes), inspector.
- Systems ← `World.Systems` (`X, Y, Z, Type, Color, Size, HomeSystem, WormHere, WormX/Y/Z, Planets`).
- Home systems/colonies ← every `Species.Namplas` (`X, Y, Z, PN, Status` bits `model.HomePlanet`, `Colony`, `Populated`, …).
- Ships ← every `Species.Ships` (`X, Y, Z, Status`).
- Text equivalents exist: `ListGalaxy(w, planets, wormholes)`, `ShowGalaxyMap`, `ShowGalaxyASCII` (`internal/engine/gmviews.go`).

### `/gm-system` — gm-system.html
One system's complete record: planets with type and occupant; all ships present with species and status.
- Planets ← `System.Planets` (`Orbit, Diameter, Gravity, TemperatureClass, PressureClass, Gas, GasPercent, MiningDifficulty,
  EconEfficiency, Special`).
- "Type" (Rocky, Temperate, Gas giant, Ice) has no engine field → **View helpers** (classification from temperature/pressure/
  diameter; open question 3).
- Occupant ← `Nampla` of any species with matching `X, Y, Z, PN`, `Species.Name`.
- Ships ← `Ship` of any species at `X, Y, Z` (`Name, Class, Tonnage, Status, PN`); "Ready/Damaged" ← see `/player-ships`.
- Text: `engine.ScanNear` / `engine.Scan` (`gmviews.go`).

### `/gm-players` — gm-players.html
Roster: species, account, status, deactivate/reactivate; invite (turn 0).
- Species ← `World.Species` (`ID`, `Name`); account, status ← **Memberships**, **Accounts**.

### `/gm-invite` — gm-invite.html
Invite an existing account to a turn-0 game.
- → **Game invitations**; turn-0 check ← `Galaxy.TurnNumber == 0`; account lookup ← **Accounts**.

### `/gm-species` — gm-species.html
One species, GM view: colonies, ships, EUs; account; deactivate, transfer control, preview report.
- Colonies ← count of `Species.Namplas[:NumNamplas]` with `Status&model.Populated` and `PN != 99` (99 = unused slot);
  ships ← `Species.Ships[:NumShips]` excluding `PN == 99`; EUs ← `Species.EconUnits`.
- Account ← **Memberships**; transfer → **Memberships**, **Audit log**.
- Full record (tech, gases, fleet cost): `Species` fields; edits ← `engine.UpdateSpecies`.
- "Preview player report" → `/gm-report`.

### `/gm-launch` — gm-launch.html
Turn-0 checklist (galaxy committed, species initialized, reports reviewed), close recruitment, open turn 1.
- Galaxy committed ← `len(World.Systems) > 0`; species initialized ← `World.Species` vs **Memberships**/**Species requests**.
- Species creation ← `Engine.CreateSpecies(ctx, cfgs, radius)` from approved **Species requests** (CLI `fh create species`).
- Initial reports ← `engine.RenderReport` (the setup scan is in `Species.Log`, written by `createSpecies`).
- Launching → **Game registry** state, **Deadlines**, **Turn releases** (turn 0).

### `/gm-orders` — gm-orders.html
Submission register for the turn: species, revision, status (valid/errors/missing), inspect, download, lock.
- Species ← `World.Species`; revision/status ← **Order submissions**; valid/errors ← `orders.Parse` (`Entry.Err` is
  `*orders.IgnoredError{Line, Reason}`) plus **Order checking**.
- The SQLite `orders` table (`SaveOrders`/`GetOrders`, `store.Order{Seq, Raw, Normalized, Status, Error}`) is one row per
  order line, unused, no revisions. Today orders are `spNN.ord` files read by `readOrders` (`cmd/fh/run.go`).
- Missing species: fh fills them with `engine.DefaultOrders` (`fh create orders`).

### `/gm-process` — gm-process.html
An isolated candidate run with per-phase status and log; released turn stays visible.
- Phases ← `engine.PhaseNames()`. Mockup lists Checkpoint, Lock orders, Combat, Pre-departure, Jump, Production,
  Post-arrival, Finish, Reports, Web projections; the engine also has locations, strike-locations and strike (open question 4).
- Run ← `Engine.RunPhase` per phase with `engine.Orders` from **Order submissions**; default orders for missing species ←
  `Engine.CreateOrders`.
- Isolation: `RunPhase` overwrites the live World → **Turn runs** (work on a copy of the released state, kept in the
  store under the game, turn and run number until release; `replayTurn` in `cmd/fh/replay.go` does the same with a
  scratch store). Checkpoint ← **Turn snapshots**. Input hashes, run log → **Turn runs**, **Jobs**.

### `/gm-review` — gm-review.html
Candidate summary: warnings, reports generated n/N, links to report preview, candidate galaxy, statistics; discard, reopen orders.
- ← **Turn runs** (candidate state, warnings); reports ← `engine.RenderReport` on the candidate World, stored in **Report archive** at release.
- "Warnings" has no engine source: candidates are `!!! Order ignored` lines in `Species.Log` (open question 1).

### `/gm-report` — gm-report.html
One species' candidate report, GM only.
- ← `engine.RenderReport(candidateWorld, sp, engine.ReportOptions{})` on a fresh load (render mutates the World).

### `/gm-release` — gm-release.html
Checklist and next deadline; publish all reports and advance.
- → **Turn releases** (time, actor, run), **Report archive** (every species' report), **Turn snapshots** (released World),
  candidate becomes live (`Store.IngestWorld`), **Deadlines** (next due date), **Audit log**, optional **Email**.
- Turn boundary must also reset `Species.Log` and `World.Transactions` (see caveat).

### `/gm-history` — gm-history.html
Released turns with release date and run; inspect.
- ← **Turn releases**, **Turn runs**, **Turn snapshots**. Nothing in fh keeps past turns.

### `/gm-stats` — gm-stats.html
Species comparison: colonies, ships, EUs.
- ← `World.Species` (`Namplas`, `Ships`, `EconUnits`). `engine.Stats(w)` (`internal/engine/stats.go`) computes tech, production,
  planets, ships, shipyards, offensive/defensive power and EUs but returns formatted text → **View helpers** (stats rows).

### `/gm-data` — gm-data.html
Export released state, orders archive, processing log, galaxy JSON; checkpoints; import; restore.
- The mockup's released-state and galaxy JSON exports and its import are left out (#99): they were the JSON store
  layout (`internal/data/fhjson`, `jsonstore.go`; `fh import json`, `Engine.IngestDir`), which is the command line's.
  The page keeps the orders archive, the processing log, checkpoints and restore.
- ← **Game export**, **Turn snapshots**, **Order submissions**, **Turn runs** (log).

### `/gm-settings` — gm-settings.html
Rename game, set deadline; pause, end, archive, delete.
- Name ← `GameConfig.Game.Name` / **Game registry**; deadline ← **Deadlines**; lifecycle ← **Game registry**; delete → marks the
  game deleted, and removing its rows from the store is a second step; all → **Audit log**.

---

## Player

All pages: account → game → species number via **Memberships**; only that species' knowledge (see visibility table). Data from
the released state, not a candidate (**Turn releases**/**Turn snapshots**; until those exist, the live World).

### `/player` — player.html (Overview)
Species name, game, released turn, deadline; counts with "+N this turn"; turn highlights.
- Species name ← `Species.Name`; game ← **Game registry**; turn ← `Galaxy.TurnNumber`; deadline ← **Deadlines**.
- Colonies ← own populated `Namplas`; ships ← own `Ships` (excluding `PN == 99`); EUs ← `Species.EconUnits`;
  known systems ← count of `System`s with `ContactBit(VisitedBy, sp.ID-1)`.
- **"+N this turn" needs the previous turn's values → Turn snapshots.** The store keeps none.
- Highlights ← **Turn events**; today only `Species.Log` text exists (and it is not per turn — caveat).

### `/player-report` — player-report.html
The released report: event summary and the original ASCII report; download.
- ASCII ← **Report archive** (stored at release). Rendering on demand with `engine.RenderReport` gives the *current* state and
  is only correct before anything changes it; the SQLite `report` table (`SaveReport`/`GetReport`) is unused.
- Event summary ← **Turn events** (or the event-log part of the report, `Species.Log`).

### `/player-galaxy` — player-galaxy.html
Known galaxy map: only systems the species knows; inspector.
- Systems with `ContactBit(System.VisitedBy, sp.ID-1)` (`X, Y, Z, Type, Color, Size, len(Planets)`); own colonies/home ←
  `Species.Namplas`. Unvisited systems: the C game gives players the full star list (`ListGalaxy -p`, `doc/gm_sequence`) —
  whether players see all star positions is open question 2.
- Wormholes: `System.WormHere` of visited systems (the scan report mentions only the terminus).

### `/player-systems` — player-systems.html
Catalog of known systems: coordinates, star, last observed turn, known planets.
- Coordinates, star (stellar type ← **View helpers**), planet count ← visited `System`s.
- **"Last observed" turn → Knowledge history.** `VisitedBy` is a bit with no date.
- "Known planets" < total is impossible in fh: a visit reveals every planet.

### `/player-system` — player-system.html
One known system: planets with survey status and notes; known activity (own ships, alien sightings).
- Planets ← `System.Planets` if visited; "Unknown" status per planet does not exist in fh (all-or-nothing per system).
- Own colony on a planet ← own `Nampla` at `X, Y, Z, PN`; own ships ← own `Ship` at `X, Y, Z`.
- Aliens now ← the `reportAliens` logic (`internal/engine/report.go:592`, needs `World.Locations`, hiding, field distortion)
  → **View helpers**. "Alien ship observed turn 6" → **Knowledge history**.
- Text equivalent: `engine.Scan(w, sp, x, y, z)`.

### `/player-planets` — player-planets.html
Known planets: location, orbit, LSN, knowledge (owned/surveyed).
- All planets of visited systems; LSN ← `lifeSupportNeeded(sp, sp.HomePlanet(), planet)` (`report.go:748`, unexported →
  **View helpers**); same data as `ListScanned` (`gmviews.go:155`). Owned ← own `Namplas`.

### `/player-planet` — player-planet.html
One planet: diameter, gravity, atmosphere, LSN, colony.
- `Planet.Diameter` (thousands of km), `Planet.Gravity` (×100), `Planet.TemperatureClass`, `PressureClass`,
  `MiningDifficulty` (×100), atmosphere ← `Gas[i]`/`GasPercent[i]` with `model.GasString`; LSN ← **View helpers**.
- Colony ← own `Nampla` there. "Survey data as of turn 8" → **Knowledge history** (fh shows the planet as it is now).

### `/player-colonies` — player-colonies.html
Owned colonies: name, coordinates, economic base, population.
- `Species.Namplas[:NumNamplas]` with `PN != 99`: `Name, X, Y, Z, PN`; economic base ← `(MiBase + MaBase)/10` (bases are
  tenths); population ← `PopUnits`.

### `/player-colony` — player-colony.html
One colony: population, mining base, manufacturing base, inventory.
- `Nampla.PopUnits`, `MiBase`, `MaBase` (tenths), `Status` (home/mining/resort/colony bits), `Shipyards`, `Hiding`, `Hidden`,
  `SiegeEff`, `IUsToInstall`, `AUsToInstall`; inventory ← `ItemQuantity[i] > 0` with `model.ItemName`/`ItemAbbr`.
- Production, LSN penalty, economic efficiency (`Planet.EconEfficiency`) as the report shows them ← `doPlanetReport`
  (`report.go:309`) → **View helpers**.

### `/player-ships` — player-ships.html
Fleet: name, class, location, status.
- `Ship.Name`, class ← `model.ShipAbbr[Class]` + `Tonnage` (+ `ShipType`: FTL/sub-light/starbase), location ← `X, Y, Z, PN`.
- Status ← `Ship.Status` (`UnderConstruction, OnSurface, InOrbit, InDeepSpace, JumpedInCombat, ForcedJump`; jumped ships show
  "?? ?? ??"). **"Scout/Transport/Warship" and "Ready/Damaged" are not engine notions**: combat damage is added to `Ship.Age`
  (`internal/engine/combat_battle.go:511,1073`); there is no damage field (open question 3).

### `/player-ship` — player-ship.html
One ship: location, age, status, cargo.
- `Ship.X/Y/Z/PN`, `Age`, `Status`, `DestX/Y/Z`, `RemainingCost` (under construction), cargo ← `ItemQuantity`, capacity per
  `printShip` (`report.go:533`); display name ← `shipName` → **View helpers**.

### `/player-tech` — player-tech.html
Tech levels and EUs.
- `Species.TechLevel[i]`, `TechKnowledge[i]` (shown as "level/knowledge" when higher), `TechEps[i]`, names ← `model.TechName`;
  `Species.EconUnits`; also `FleetCost`, `FleetPercentCost`.

### `/player-inventory` — player-inventory.html
Items across colonies and ships.
- Every own `Nampla.ItemQuantity` and `Ship.ItemQuantity` (skip `PN == 99`), names ← `model.ItemName`.

### `/player-intel` — player-intel.html
Dated alien sightings; known species with contact turn.
- Current aliens ← `reportAliens` logic → **View helpers**.
- **Sighting history and "contact established turn 5" → Knowledge history** (or derived from **Turn snapshots**/**Report archive**).
- Known species ← `World.Species` with `ContactBit(sp.Contact, other.ID-1)`, names only.

### `/player-diplomacy` — player-diplomacy.html
Relations (status, last contact) and received messages.
- Status ← `Species.Ally` / `Species.Enemy` bits (neutral = neither), only for species in `Species.Contact` (as
  `printContactList` does, `report.go:279`). "Unknown" = not in `Contact`. "Last contact turn" → **Knowledge history**.
- Messages: text delivered into `Species.Log` by `deliverMessages`; source `World.Messages[t.Value]` for
  `Transaction{Type: MessageToSpecies, Number2: recipient, Name1: sender}`. Neither keeps the turn, and both are a running
  accumulation → **Turn events** (messages with turn and sender).
- Sending is via MESSAGE/ALLY/ENEMY/NEUTRAL orders (`/player-orders`).

### `/player-orders` — player-orders.html
Order editor: draft, upload, validate, submit, withdraw; submission history.
- Template ← `engine.DefaultOrders(w, sp)` or the report's order section (`reporter.orderSection`, `report_orders.go:10`).
  The mockup's template lacks `START POST-ARRIVAL` and `START STRIKES`, which `orders.Sections()` has.
- Validate ← `orders.Parse(text, orders.GrammarFor(s))` for each `orders.Sections()`: `Found`, `Entries[].Err` (`*IgnoredError.Reason`,
  `.Line`); names/ownership → **Order checking**.
- Draft, submit, withdraw, revisions → **Order submissions**; deadline ← **Deadlines**.

### `/player-history` — player-history.html
Released turns with dates; read each report.
- ← **Turn releases**, **Report archive**.

### `/player-setup` — player-setup.html
Turn-0 species configuration for GM review.
- → **Species requests**, later `Engine.CreateSpecies`. The engine needs `config.SpeciesConfig{Name, Homeworld, GovtName,
  GovtType, ML, GV, LS, BI}` (`internal/config/species.go`): names 5–31 characters (`checkName`, `setup.go:534`), species name
  unique, `ML+GV+LS+BI ≤ 15` (`createSpecies`, `setup.go:547`), each 1–15 in the `.cfg` reader. The mockup asks only for
  species, government name and type — **homeworld name and the four tech points are missing** (open question 6).
- Duplicate-name check ← `World.Species[].Name`; capacity ← `Galaxy.DNumSpecies`.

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
| **Report archive** | gm-review, gm-release, player-report, player-history |
| **Turn snapshots** | admin-backups, gm-process, gm-release, gm-history, gm-data, player (deltas), player-intel |
| **Knowledge history** | player-systems, player-system, player-planet, player-intel, player-diplomacy |
| **Turn events** | player, player-report, player-diplomacy (and gm-review warnings) |
| **View helpers** | gm-generate, gm-system, gm-stats, player-system, player-systems, player-planets, player-planet, player-colony, player-ships, player-ship, player-intel |
| **Galaxy preview** | gm-generate |
| **Game export** | gm-data |
| **Jobs** | admin, admin-jobs, gm-process |
| **Backups** | admin, admin-backups |
| **Audit log** | admin-audit, every admin/GM mutating action, game-invitations, security, login |
| **Server settings** | admin-settings, admin-invite, gm-create |
| **Email** | admin-invite, admin-reset, admin-settings, gm-release (optional) |
| **Rules content** | rules |

Engine-side work the list implies: persist the seed (#86); a close-the-turn step that stores reports, keeps the turn and
resets `Species.Log` and `World.Transactions` (#78); a store that keeps many turns of a game, building on or replacing the
SQLite turn/snapshot/orders/report methods (#78, #93, #95); run turns against a copy (#95); export the read helpers
and a structured species view (#88).

## Open questions (mockup vs engine)

1. **Event log and transactions accumulate across turns.** fh never clears `Species.Log` or `World.Transactions` (C's
   `fhclean` deleted them). Reports therefore repeat earlier turns' events under "EVENT LOG FOR TURN N-1", and the
   finish phase re-reads old transactions. Bug or intended (with clearing left to a future server step)? If a bug,
   fixing it is a rule change for the behaviour suite. Filed as #78. **Decided: a bug. The engine gets a
   close-the-turn step** that empties both after the turn's reports are stored.
2. **Do players see all star positions?** The C game sent players the full star list and map (`doc/gm_sequence`,
   `tools/create_map.py`); fh's visibility data (`VisitedBy`) covers only visited systems. The mockup's player map
   shows a subset of stars. **Decided: players see all stars** (positions and star data; planets still need a
   visit).
3. **Display words the engine lacks:** planet "type" (Rocky/Temperate/Gas giant/Ice), ship "class" as role (Scout/
   Transport/Warship) rather than `ShipAbbr` codes, ship "Damaged" (fh has only `Age`, which combat raises). Derive
   (which rules?) or show engine values?
4. **Process phases:** the mockup's list leaves out locations, strike-locations and strike, and adds Checkpoint, Lock,
   Reports, Web projections, which are server steps. Is "Web projections" a precomputed read model? #95 proposes
   the vision's list: the working copy, every engine phase by name, reports, statistics, and the structured views.
5. **Inactive species:** the engine has no inactive state. Should deactivation mean default orders each turn
   (`DefaultOrders`), setting `Species.AutoOrders`, or something else?
6. **Species setup fields:** the engine needs homeworld name and ML/GV/LS/BI points (sum ≤ 15). The mockup notes "exact
   fields must be checked" and leaves out both. Starting MI/MA are fixed at 10.
7. **Engine binary / game storage settings:** with the engine in-process, "Engine binary" is not needed. Storage root
   plus game directory per game fits `store.Open(dir)`. Which backend should `fh serve` games use? The history tables
   exist only in SQLite. **Decided: `fh serve` uses one SQLite store for every game and turn; there is no game
   directory or storage root.**
8. **Turn labels:** fh's `TurnNumber` after processing is the *next* turn (report "START OF TURN 9" = mockup "released
   turn 8"). **Decided: label turns the way the mockup does**, so the UI shows `TurnNumber − 1` as the released
   turn and `TurnNumber` as the turn whose orders are due.
9. **"Known planets" and "Unknown" per planet:** in fh a visit reveals every planet in the system. Partial knowledge
   of a system would be a new rule.
