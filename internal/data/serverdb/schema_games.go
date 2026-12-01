package serverdb

// accountIDsMigration is migration 2: it rebuilds account so its IDs are
// never given out twice, the rule for every ID in this database. SQLite
// cannot add AUTOINCREMENT to a table, so the table is made again and its
// rows copied. It must run with foreign keys off (see schema's
// MigrationOptions): with them on, dropping the old table would delete every
// session.
const accountIDsMigration = `
CREATE TABLE account_new (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
  display_name  TEXT NOT NULL,
  email         TEXT NOT NULL,
  password_hash TEXT NOT NULL,
  administrator INTEGER NOT NULL,
  gamemaster    INTEGER NOT NULL,
  disabled      INTEGER NOT NULL,
  created_at    TEXT NOT NULL
);
INSERT INTO account_new
  (id, username, display_name, email, password_hash, administrator, gamemaster, disabled, created_at)
SELECT id, username, display_name, email, password_hash, administrator, gamemaster, disabled, created_at
FROM account;
DROP TABLE account;
ALTER TABLE account_new RENAME TO account;
`

// gamesMigration is migration 3: games, the accounts that run them, the
// species that play in them, their turns, and the state of every game at
// every turn (#62).
//
// A species is an account playing in a game: the bridge between account and
// game that other games call players. It is dated like the world, so control
// of a species can pass to another account: species is the species itself,
// which orders and world rows refer to, and species_player is the account
// playing it from a turn on.
//
// The world_* tables hold a game's model.World. There is no copy of the world
// per turn. A fact that can change is a row dated with the turn it took
// effect (turn_no), and the row in effect at turn T is the one with the
// greatest turn_no that is not after T:
//
//	SELECT * FROM world_ship s
//	WHERE s.game_id = :game AND s.turn_no =
//	  (SELECT MAX(turn_no) FROM world_ship
//	   WHERE game_id = s.game_id AND species_id = s.species_id AND idx = s.idx
//	     AND turn_no <= :turn)
//
// So a turn's rows are only what changed in it, and a row is never updated
// to end it: a later row supersedes it. A world table is one of four kinds:
//
//   - fixed: made during turn 0 and the same at every turn (the stars, the
//     home system templates). No turn_no.
//   - dated: a row per change, read as above (planets, species, colonies,
//     ships, and their gases, technologies and items).
//   - dated relation: the same, with is_active saying whether the relation
//     holds from that turn (visits, contacts, allies, enemies). The turn a
//     relation first held is its least turn_no with is_active = 1.
//   - of one turn: rows that belong to their turn alone and are not carried
//     into the next (event logs, transactions, locations, reports).
//
// A turn is open until it is released, and a game has one open turn. The
// open turn's rows are working data: what setup builds during turn 0, and
// later the candidate of a turn run. Discarding a candidate deletes the
// turn's rows from the world tables, which leaves the state as it was
// released; releasing it sets turn.released_at. Nothing writes to the rows of
// a released turn, and players read as of the last released turn.
//
// The rules of the schema:
//
//   - No JSON. A vector of the model is a table with a row per element, and a
//     bitfield is a table with a row per related pair.
//   - The database holds keys, uniqueness and references. It does not check
//     values: which states exist, and which numbers are in range, is the
//     engine's and the server's business. There is no CHECK constraint.
//   - A row that stops applying is kept and marked is_active = 0, not
//     deleted.
//   - An id is AUTOINCREMENT, so it is never given to a second row.
const gamesMigration = `
-- Naming: a *_no column counts within its parent: turn_no within a game,
-- run_no within a turn, species_no within a game (the engine's species
-- number), revision_no within a species' orders for a turn. A flag is 0 or 1.
-- Times are UTC RFC 3339 text. A reference to an account has no ON DELETE
-- action: an account that a game's records name cannot be deleted, only
-- disabled.

-- A hosted game (#84). state is the server's; it holds the table of allowed
-- changes. is_active = 0 is a deleted game, which no one can open; removing
-- its rows is a second step. seed is the engine's seed, a uint64 in decimal
-- (#86). The current turn and the orders deadline are in turn, not here.
CREATE TABLE game (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  name           TEXT NOT NULL,
  description    TEXT NOT NULL,
  turn_frequency TEXT NOT NULL,
  house_rules    TEXT NOT NULL,
  state          TEXT NOT NULL,
  seed           TEXT NOT NULL,
  is_active      INTEGER NOT NULL,
  created_by     INTEGER NOT NULL,
  created_at     TEXT NOT NULL,
  FOREIGN KEY (created_by) REFERENCES account(id)
);

-- The accounts that run a game: its game managers, which the pages call
-- gamemasters (#84). is_active = 0 is a right that was taken away.
CREATE TABLE game_manager (
  game_id    INTEGER NOT NULL,
  account_id INTEGER NOT NULL,
  is_active  INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (game_id, account_id),
  FOREIGN KEY (game_id) REFERENCES game(id) ON DELETE CASCADE,
  FOREIGN KEY (account_id) REFERENCES account(id)
) WITHOUT ROWID;
CREATE INDEX idx_game_manager_account ON game_manager(account_id);

-- A turn of a game. Turn 0 is setup; orders are collected from turn 1. A
-- turn is open until released_at is set, and a game has at most one open
-- turn. orders_locked_at is the gamemaster's lock on the turn's orders (#93).
-- released_by is set with released_at (#96).
CREATE TABLE turn (
  game_id          INTEGER NOT NULL,
  turn_no          INTEGER NOT NULL,
  orders_due_at    TEXT,
  orders_locked_at TEXT,
  released_by      INTEGER,
  released_at      TEXT,
  PRIMARY KEY (game_id, turn_no),
  FOREIGN KEY (game_id) REFERENCES game(id) ON DELETE CASCADE,
  FOREIGN KEY (released_by) REFERENCES account(id)
) WITHOUT ROWID;
CREATE UNIQUE INDEX idx_turn_open ON turn(game_id) WHERE released_at IS NULL;

-- A species of a game: what its orders and its world rows belong to. It is
-- made when a gamemaster invites an account to play (#85), before the engine
-- has a species for it. species_no is the engine's number for the species,
-- NULL until the species is created and fixed from then on.
CREATE TABLE species (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  game_id    INTEGER NOT NULL,
  species_no INTEGER,
  created_at TEXT NOT NULL,
  UNIQUE (game_id, id),
  UNIQUE (game_id, species_no),
  FOREIGN KEY (game_id) REFERENCES game(id) ON DELETE CASCADE
);

-- Dated: the account playing a species from a turn on, read like the dated
-- world tables. state is the player's state in the game, which the server
-- keeps. Passing the species to another account is a row for the open turn
-- with that account; the species keeps its id, its orders and its world rows,
-- and the rows of earlier turns still say who played it then. is_active = 0
-- means no account plays the species from that turn: a declined or revoked
-- invitation, or control taken away. A change within a turn replaces the
-- turn's row. These rows are not a run's candidate: discarding a run leaves
-- them. That an account plays one species of a game at a time is the server's
-- rule; no key can hold it across turns.
CREATE TABLE species_player (
  game_id    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  account_id INTEGER NOT NULL,
  state      TEXT NOT NULL,
  is_active  INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE,
  FOREIGN KEY (account_id) REFERENCES account(id)
) WITHOUT ROWID;
CREATE INDEX idx_species_player_account ON species_player(account_id);

-- What a player asks for during turn 0: the fields of config.SpeciesConfig
-- (#87). note is the gamemaster's when the request is sent back. Approval is
-- the player's state, not a column here.
CREATE TABLE species_request (
  species_id INTEGER NOT NULL PRIMARY KEY,
  name       TEXT NOT NULL,
  homeworld  TEXT NOT NULL,
  govt_name  TEXT NOT NULL,
  govt_type  TEXT NOT NULL,
  ml         INTEGER NOT NULL,
  gv         INTEGER NOT NULL,
  ls         INTEGER NOT NULL,
  bi         INTEGER NOT NULL,
  note       TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  FOREIGN KEY (species_id) REFERENCES species(id) ON DELETE CASCADE
) WITHOUT ROWID;

-- A species' unsubmitted orders for a turn (#93).
CREATE TABLE orders_draft (
  game_id    INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  body       BLOB NOT NULL,
  saved_at   TEXT NOT NULL,
  PRIMARY KEY (game_id, turn_no, species_id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE,
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id)
) WITHOUT ROWID;

-- Each submit makes a revision, and a revision never changes (#93). The
-- orders in force for a species are its highest revision, unless that one was
-- withdrawn. body is byte for byte what a turn run gives the engine.
-- by_gamemaster marks a revision a gamemaster submitted for the player.
CREATE TABLE orders_revision (
  game_id       INTEGER NOT NULL,
  turn_no       INTEGER NOT NULL,
  species_id    INTEGER NOT NULL,
  revision_no   INTEGER NOT NULL,
  body          BLOB NOT NULL,
  by_gamemaster INTEGER NOT NULL,
  submitted_by  INTEGER NOT NULL,
  submitted_at  TEXT NOT NULL,
  withdrawn_at  TEXT,
  PRIMARY KEY (game_id, turn_no, species_id, revision_no),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE,
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (submitted_by) REFERENCES account(id)
) WITHOUT ROWID;

-- A processing run of a turn (#95). It is running until ended_at is set, and
-- a game has at most one running at a time. How it went is not a column: a
-- run failed if one of its steps did. is_active = 1 while the run's candidate
-- is the turn's rows in the world tables; discarding the candidate sets it to
-- 0 and keeps the record. A turn has at most one active run, and the run a
-- turn was released from is its active one.
CREATE TABLE turn_run (
  game_id        INTEGER NOT NULL,
  turn_no        INTEGER NOT NULL,
  run_no         INTEGER NOT NULL,
  seed           TEXT NOT NULL,
  engine_version TEXT NOT NULL,
  is_active      INTEGER NOT NULL,
  started_by     INTEGER NOT NULL,
  started_at     TEXT NOT NULL,
  ended_at       TEXT,
  PRIMARY KEY (game_id, turn_no, run_no),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE,
  FOREIGN KEY (started_by) REFERENCES account(id)
) WITHOUT ROWID;
CREATE UNIQUE INDEX idx_turn_run_running ON turn_run(game_id) WHERE ended_at IS NULL;
CREATE UNIQUE INDEX idx_turn_run_active ON turn_run(game_id, turn_no) WHERE is_active = 1;

-- The orders a run gave the engine for a species: a submitted revision
-- (revision_no), or the default orders the run made for a species with none
-- (default_body). One of the two is set.
CREATE TABLE turn_run_orders (
  game_id      INTEGER NOT NULL,
  turn_no      INTEGER NOT NULL,
  run_no       INTEGER NOT NULL,
  species_id   INTEGER NOT NULL,
  revision_no  INTEGER,
  default_body BLOB,
  PRIMARY KEY (game_id, turn_no, run_no, species_id),
  FOREIGN KEY (game_id, turn_no, run_no) REFERENCES turn_run(game_id, turn_no, run_no) ON DELETE CASCADE,
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no, species_id, revision_no)
    REFERENCES orders_revision(game_id, turn_no, species_id, revision_no)
) WITHOUT ROWID;

-- The steps of a run in order: the working copy, each engine phase by name,
-- the reports. output and error are what the step wrote. A step is running
-- until ended_at is set, and it failed if error is not empty; a step that was
-- cut short, as by a server restart, is ended with an error that says so.
CREATE TABLE turn_run_step (
  game_id    INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  run_no     INTEGER NOT NULL,
  seq        INTEGER NOT NULL,
  name       TEXT NOT NULL,
  output     BLOB NOT NULL,
  error      TEXT NOT NULL,
  started_at TEXT NOT NULL,
  ended_at   TEXT,
  PRIMARY KEY (game_id, turn_no, run_no, seq),
  FOREIGN KEY (game_id, turn_no, run_no) REFERENCES turn_run(game_id, turn_no, run_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- The world_* tables are a game's model.World at every turn. A species in
-- them is a species row (species_id); the engine's number for it is
-- species.species_no. Every row with a turn_no belongs to that turn of the
-- game and goes when the turn's rows are discarded.
--
-- A vector of the model is a dated table with a row per element. An element
-- with no row in effect is zero, and an element that becomes zero gets a row
-- that says so. slot is the element's position where the engine goes by
-- position (it puts a new gas in a planet's first empty slot, and picks a
-- species' neutral gas by a random position).
--
-- A bitfield of the model is a dated relation between two species, or a
-- species and a system. The engine's ENEMY order with no species sets the
-- bit of every species number, used or not; a bit for a number with no
-- species has no row, and no rule reads one.

-- Fixed: a star system. Setup makes the stars, and no turn changes one.
CREATE TABLE world_system (
  game_id     INTEGER NOT NULL,
  x           INTEGER NOT NULL,
  y           INTEGER NOT NULL,
  z           INTEGER NOT NULL,
  star_type   INTEGER NOT NULL,
  color       INTEGER NOT NULL,
  size        INTEGER NOT NULL,
  home_system INTEGER NOT NULL,
  worm_here   INTEGER NOT NULL,
  worm_x      INTEGER NOT NULL,
  worm_y      INTEGER NOT NULL,
  worm_z      INTEGER NOT NULL,
  message     INTEGER NOT NULL,
  PRIMARY KEY (game_id, x, y, z),
  FOREIGN KEY (game_id) REFERENCES game(id) ON DELETE CASCADE
) WITHOUT ROWID;

-- Fixed: World.HomeSystemTemplates, keyed by their number of planets. Setup
-- uses them; turns do not.
CREATE TABLE world_template_planet (
  game_id           INTEGER NOT NULL,
  num_planets       INTEGER NOT NULL,
  orbit             INTEGER NOT NULL,
  temperature_class INTEGER NOT NULL,
  pressure_class    INTEGER NOT NULL,
  special           INTEGER NOT NULL,
  diameter          INTEGER NOT NULL,
  gravity           INTEGER NOT NULL,
  mining_difficulty INTEGER NOT NULL,
  md_increase       INTEGER NOT NULL,
  econ_efficiency   INTEGER NOT NULL,
  message           INTEGER NOT NULL,
  PRIMARY KEY (game_id, num_planets, orbit),
  FOREIGN KEY (game_id) REFERENCES game(id) ON DELETE CASCADE
) WITHOUT ROWID;

-- Fixed: a gas in a template planet's atmosphere.
CREATE TABLE world_template_planet_gas (
  game_id     INTEGER NOT NULL,
  num_planets INTEGER NOT NULL,
  orbit       INTEGER NOT NULL,
  slot        INTEGER NOT NULL,
  gas         INTEGER NOT NULL,
  percent     INTEGER NOT NULL,
  PRIMARY KEY (game_id, num_planets, orbit, slot),
  FOREIGN KEY (game_id, num_planets, orbit)
    REFERENCES world_template_planet(game_id, num_planets, orbit) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: model.Galaxy. turn_number is the engine's counter, which the finish
-- phase advances, so every processed turn has a row.
CREATE TABLE world_galaxy (
  game_id       INTEGER NOT NULL,
  turn_no       INTEGER NOT NULL,
  turn_number   INTEGER NOT NULL,
  num_species   INTEGER NOT NULL,
  d_num_species INTEGER NOT NULL,
  radius        INTEGER NOT NULL,
  PRIMARY KEY (game_id, turn_no),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: a planet. Mining and colonies change it; most planets have only
-- their turn 0 row.
CREATE TABLE world_planet (
  game_id           INTEGER NOT NULL,
  x                 INTEGER NOT NULL,
  y                 INTEGER NOT NULL,
  z                 INTEGER NOT NULL,
  orbit             INTEGER NOT NULL,
  turn_no           INTEGER NOT NULL,
  temperature_class INTEGER NOT NULL,
  pressure_class    INTEGER NOT NULL,
  special           INTEGER NOT NULL,
  diameter          INTEGER NOT NULL,
  gravity           INTEGER NOT NULL,
  mining_difficulty INTEGER NOT NULL,
  md_increase       INTEGER NOT NULL,
  econ_efficiency   INTEGER NOT NULL,
  message           INTEGER NOT NULL,
  PRIMARY KEY (game_id, x, y, z, orbit, turn_no),
  FOREIGN KEY (game_id, x, y, z) REFERENCES world_system(game_id, x, y, z) ON DELETE CASCADE,
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: a gas in a planet's atmosphere (Planet.Gas and Planet.GasPercent).
-- An emptied slot is a row with gas 0 and percent 0.
CREATE TABLE world_planet_gas (
  game_id INTEGER NOT NULL,
  x       INTEGER NOT NULL,
  y       INTEGER NOT NULL,
  z       INTEGER NOT NULL,
  orbit   INTEGER NOT NULL,
  slot    INTEGER NOT NULL,
  turn_no INTEGER NOT NULL,
  gas     INTEGER NOT NULL,
  percent INTEGER NOT NULL,
  PRIMARY KEY (game_id, x, y, z, orbit, slot, turn_no),
  FOREIGN KEY (game_id, x, y, z) REFERENCES world_system(game_id, x, y, z) ON DELETE CASCADE,
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: the scalars of a model.Species. Its economic units change most
-- turns, so a species has a row for most turns.
CREATE TABLE world_species (
  game_id            INTEGER NOT NULL,
  species_id         INTEGER NOT NULL,
  turn_no            INTEGER NOT NULL,
  name               TEXT NOT NULL,
  govt_name          TEXT NOT NULL,
  govt_type          TEXT NOT NULL,
  x                  INTEGER NOT NULL,
  y                  INTEGER NOT NULL,
  z                  INTEGER NOT NULL,
  pn                 INTEGER NOT NULL,
  required_gas       INTEGER NOT NULL,
  required_gas_min   INTEGER NOT NULL,
  required_gas_max   INTEGER NOT NULL,
  auto_orders        INTEGER NOT NULL,
  hp_original_base   INTEGER NOT NULL,
  econ_units         INTEGER NOT NULL,
  fleet_cost         INTEGER NOT NULL,
  fleet_percent_cost INTEGER NOT NULL,
  num_namplas        INTEGER NOT NULL,
  num_ships          INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: a gas that does a species no harm (Species.NeutralGas).
CREATE TABLE world_species_neutral_gas (
  game_id    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  slot       INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  gas        INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, slot, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: a gas that poisons a species (Species.PoisonGas).
CREATE TABLE world_species_poison_gas (
  game_id    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  slot       INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  gas        INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, slot, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: a species' standing in one technology. tech is the index (model.MI
-- to model.BI) into Species.TechLevel, InitTechLevel, TechKnowledge and
-- TechEps.
CREATE TABLE world_species_tech (
  game_id    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  tech       INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  level      INTEGER NOT NULL,
  init_level INTEGER NOT NULL,
  knowledge  INTEGER NOT NULL,
  eps        INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, tech, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated relation: a species has visited a system (a bit of
-- System.VisitedBy), which shows it the system's planets.
CREATE TABLE world_system_visit (
  game_id    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  x          INTEGER NOT NULL,
  y          INTEGER NOT NULL,
  z          INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  is_active  INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, x, y, z, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, x, y, z) REFERENCES world_system(game_id, x, y, z) ON DELETE CASCADE,
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated relation: species species_id has met species contact_id (a bit of
-- Species.Contact).
CREATE TABLE world_species_contact (
  game_id    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  contact_id INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  is_active  INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, contact_id, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, contact_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated relation: species species_id has declared species ally_id an ally (a
-- bit of Species.Ally).
CREATE TABLE world_species_ally (
  game_id    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  ally_id    INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  is_active  INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, ally_id, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, ally_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated relation: species species_id has declared species enemy_id an enemy
-- (a bit of Species.Enemy).
CREATE TABLE world_species_enemy (
  game_id    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  enemy_id   INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  is_active  INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, enemy_id, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, enemy_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: a named planet of a species. idx is its position in
-- Species.Namplas; 0 is the home planet. The engine only adds positions, and
-- marks one it no longer uses with pn 99.
CREATE TABLE world_nampla (
  game_id        INTEGER NOT NULL,
  species_id     INTEGER NOT NULL,
  idx            INTEGER NOT NULL,
  turn_no        INTEGER NOT NULL,
  name           TEXT NOT NULL,
  x              INTEGER NOT NULL,
  y              INTEGER NOT NULL,
  z              INTEGER NOT NULL,
  pn             INTEGER NOT NULL,
  status         INTEGER NOT NULL,
  hiding         INTEGER NOT NULL,
  hidden         INTEGER NOT NULL,
  siege_eff      INTEGER NOT NULL,
  shipyards      INTEGER NOT NULL,
  ius_needed     INTEGER NOT NULL,
  aus_needed     INTEGER NOT NULL,
  auto_ius       INTEGER NOT NULL,
  auto_aus       INTEGER NOT NULL,
  ius_to_install INTEGER NOT NULL,
  aus_to_install INTEGER NOT NULL,
  mi_base        INTEGER NOT NULL,
  ma_base        INTEGER NOT NULL,
  pop_units      INTEGER NOT NULL,
  use_on_ambush  INTEGER NOT NULL,
  message        INTEGER NOT NULL,
  special        INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, idx, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: an item a nampla holds. item is the index into
-- Nampla.ItemQuantity.
CREATE TABLE world_nampla_item (
  game_id    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  idx        INTEGER NOT NULL,
  item       INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  quantity   INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, idx, item, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: a ship of a species. idx is its position in Species.Ships. The
-- engine only adds positions, and marks one it no longer uses with pn 99.
CREATE TABLE world_ship (
  game_id              INTEGER NOT NULL,
  species_id           INTEGER NOT NULL,
  idx                  INTEGER NOT NULL,
  turn_no              INTEGER NOT NULL,
  name                 TEXT NOT NULL,
  x                    INTEGER NOT NULL,
  y                    INTEGER NOT NULL,
  z                    INTEGER NOT NULL,
  pn                   INTEGER NOT NULL,
  status               INTEGER NOT NULL,
  ship_type            INTEGER NOT NULL,
  dest_x               INTEGER NOT NULL,
  dest_y               INTEGER NOT NULL,
  dest_z               INTEGER NOT NULL,
  just_jumped          INTEGER NOT NULL,
  arrived_via_wormhole INTEGER NOT NULL,
  class                INTEGER NOT NULL,
  tonnage              INTEGER NOT NULL,
  age                  INTEGER NOT NULL,
  remaining_cost       INTEGER NOT NULL,
  loading_point        INTEGER NOT NULL,
  unloading_point      INTEGER NOT NULL,
  special              INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, idx, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: an item a ship carries. item is the index into Ship.ItemQuantity.
CREATE TABLE world_ship_item (
  game_id    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  idx        INTEGER NOT NULL,
  item       INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  quantity   INTEGER NOT NULL,
  PRIMARY KEY (game_id, species_id, idx, item, turn_no),
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Dated: World.Messages, the text of a message a species sent, by number.
-- turn_no is the turn it was sent in. A message is never changed and its
-- number is never used again, so a number has one row.
CREATE TABLE world_message (
  game_id INTEGER NOT NULL,
  number  INTEGER NOT NULL,
  turn_no INTEGER NOT NULL,
  text    TEXT NOT NULL,
  PRIMARY KEY (game_id, number),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Of one turn: a species' event log for the turn (Species.Log). The next
-- turn starts with none (#78).
CREATE TABLE world_species_log (
  game_id    INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  body       BLOB NOT NULL,
  PRIMARY KEY (game_id, turn_no, species_id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE,
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id)
) WITHOUT ROWID;

-- Of one turn: World.Transactions in order, the interspecies transactions
-- of the turn. The next turn starts with none (#78). donor, recipient and
-- the numbers are the engine's species numbers.
CREATE TABLE world_transaction (
  game_id   INTEGER NOT NULL,
  turn_no   INTEGER NOT NULL,
  seq       INTEGER NOT NULL,
  type      INTEGER NOT NULL,
  donor     INTEGER NOT NULL,
  recipient INTEGER NOT NULL,
  value     INTEGER NOT NULL,
  x         INTEGER NOT NULL,
  y         INTEGER NOT NULL,
  z         INTEGER NOT NULL,
  pn        INTEGER NOT NULL,
  number1   INTEGER NOT NULL,
  name1     TEXT NOT NULL,
  number2   INTEGER NOT NULL,
  name2     TEXT NOT NULL,
  number3   INTEGER NOT NULL,
  name3     TEXT NOT NULL,
  PRIMARY KEY (game_id, turn_no, seq),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE
) WITHOUT ROWID;

-- Of one turn: World.Locations in order, where each species has something.
-- The finish phase makes the whole list again every turn.
CREATE TABLE world_location (
  game_id    INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  seq        INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  x          INTEGER NOT NULL,
  y          INTEGER NOT NULL,
  z          INTEGER NOT NULL,
  PRIMARY KEY (game_id, turn_no, seq),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE,
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id)
) WITHOUT ROWID;

-- Of one turn: a species' original report, rendered from the turn's state
-- and kept with it (#78, #96). It is not part of model.World. An open turn's
-- reports are the gamemaster's previews; once the turn is released they are
-- what the players read.
CREATE TABLE world_report (
  game_id    INTEGER NOT NULL,
  turn_no    INTEGER NOT NULL,
  species_id INTEGER NOT NULL,
  body       BLOB NOT NULL,
  PRIMARY KEY (game_id, turn_no, species_id),
  FOREIGN KEY (game_id, turn_no) REFERENCES turn(game_id, turn_no) ON DELETE CASCADE,
  FOREIGN KEY (game_id, species_id) REFERENCES species(game_id, id)
) WITHOUT ROWID;
`
