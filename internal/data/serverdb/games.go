package serverdb

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/playbymail/fh/internal/cerrs"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// Errors returned by the game methods.
const (
	// ErrBadGameName is returned for an empty game name or one that is too
	// long.
	ErrBadGameName = cerrs.Error("a game needs a name of at most 80 characters")
	// ErrGameTextTooLong is returned for a description, turn frequency or
	// house rules longer than MaxGameText.
	ErrGameTextTooLong = cerrs.Error("a game's description, turn frequency and house rules can each be at most 4000 characters")
	// ErrGameStateChange is returned for a change of state the table of
	// changes does not allow.
	ErrGameStateChange = cerrs.Error("the game cannot change to that state")
	// ErrGameNotDeleted is returned when removing the rows of a game that is
	// not deleted.
	ErrGameNotDeleted = cerrs.Error("only a deleted game can be removed")
	// ErrLastGameManager is returned when taking the right to run a game
	// from its only manager.
	ErrLastGameManager = cerrs.Error("a game needs at least one gamemaster")
	// ErrGameManagerPlays is returned when giving the right to run a game to
	// an account that plays in it.
	ErrGameManagerPlays = cerrs.Error("an account that plays in a game cannot be its gamemaster")
	// ErrNotAdministrator is returned when an account that is not an enabled
	// administrator takes a game as one.
	ErrNotAdministrator = cerrs.Error("only an administrator can take over a game")
	// ErrNoOrdersTurn is returned when setting an orders deadline for a game
	// that is not collecting orders.
	ErrNoOrdersTurn = cerrs.Error("the game is not collecting orders")
)

// The limits on a game's text, in characters.
const (
	MaxGameName = 80
	MaxGameText = 4000
)

// GameState is where a hosted game is in its life (#84). The states are one
// state machine: gameStateChanges is the table of the changes allowed, and
// DB.SetGameState is the only thing that changes a game's state.
type GameState string

const (
	GameSetup      GameState = "setup"      // turn 0, being configured
	GameRecruiting GameState = "recruiting" // turn 0, and accounts can accept game invitations
	GameActive     GameState = "active"     // launched and running turns
	GamePaused     GameState = "paused"     // players can read but not submit orders
	GameEnded      GameState = "ended"      // no further turns; read-only
	GameArchived   GameState = "archived"   // kept for reading, hidden from players' game lists
	GameDeleted    GameState = "deleted"    // no one can open it; its rows wait to be removed
)

// gameStates are the states in the order of a game's life.
var gameStates = []GameState{GameSetup, GameRecruiting, GameActive, GamePaused, GameEnded, GameArchived, GameDeleted}

// gameStateChanges is the table of the changes of state a game allows: from
// each state, the states it can change to. A change that is not here is
// refused.
//
// Recruiting opens and closes during turn 0. Launch (#87) is recruiting to
// active. A running game is paused and resumed, and ends once. Only a game
// that has not launched or has ended can be deleted, so a running game must
// be ended first. Nothing leaves deleted.
var gameStateChanges = map[GameState][]GameState{
	GameSetup:      {GameRecruiting, GameDeleted},
	GameRecruiting: {GameSetup, GameActive, GameDeleted},
	GameActive:     {GamePaused, GameEnded},
	GamePaused:     {GameActive, GameEnded},
	GameEnded:      {GameArchived, GameDeleted},
	GameArchived:   {GameDeleted},
}

// GameStates returns every state, in the order of a game's life.
func GameStates() []GameState {
	return slices.Clone(gameStates)
}

// CanBecome reports whether a game in state s can change to state to.
func (s GameState) CanBecome(to GameState) bool {
	return slices.Contains(gameStateChanges[s], to)
}

// Label returns the state as the pages show it.
func (s GameState) Label() string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(string(s[:1])) + string(s[1:])
}

// Game is a hosted game as the registry knows it (#84): the game table, its
// managers and its turns. None of it is game state: the world is read
// through the world tables.
type Game struct {
	ID            int64
	Name          string
	Description   string
	TurnFrequency string
	HouseRules    string // free text; the engine gives it no meaning
	State         GameState
	Seed          uint64
	CreatedAt     time.Time

	// Managers are the accounts that run the game, in the order they were
	// given the right. The pages call them gamemasters.
	Managers []*Account

	// OpenTurn is the game's open turn, when HasOpenTurn: turn 0 during
	// setup, later the turn whose orders are being collected. OrdersDueAt is
	// its orders deadline, zero when none is set.
	OpenTurn    int
	HasOpenTurn bool
	OrdersDueAt time.Time
	// ReleasedTurn is the last released turn, when HasReleasedTurn: the turn
	// players read.
	ReleasedTurn    int
	HasReleasedTurn bool

	// HasGalaxy reports whether the game's stars have been made, and Species
	// is how many of its species the engine has created (#86, #87).
	HasGalaxy bool
	Species   int
}

// ManagedBy reports whether the account is one of the game's managers.
func (g *Game) ManagedBy(accountID int64) bool {
	return slices.ContainsFunc(g.Managers, func(a *Account) bool { return a.ID == accountID })
}

// CollectsOrders reports whether the game has a turn whose orders have a
// deadline: it has launched, has not ended, and a turn after turn 0 is open.
func (g *Game) CollectsOrders() bool {
	return g.HasOpenTurn && g.OpenTurn >= 1 && (g.State == GameActive || g.State == GamePaused)
}

// checkGameName returns the name without surrounding space, or
// ErrBadGameName.
func checkGameName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxGameName {
		return "", ErrBadGameName
	}
	return name, nil
}

// newSeed returns a random engine seed, a uint64 in decimal.
func newSeed() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return strconv.FormatUint(binary.BigEndian.Uint64(b[:]), 10), nil
}

// CreateGame adds a game with g's name, description, turn frequency and
// house rules, and returns its ID. The game starts in setup with turn 0
// open, and the account that creates it is its first manager. Its seed is
// random until the galaxy is generated with one (#86). Nothing is written
// outside the database.
func (s *DB) CreateGame(ctx context.Context, g Game, createdBy int64, now time.Time) (id int64, err error) {
	name, err := checkGameName(g.Name)
	if err != nil {
		return 0, err
	}
	for _, text := range []string{g.Description, g.TurnFrequency, g.HouseRules} {
		if utf8.RuneCountInString(text) > MaxGameText {
			return 0, ErrGameTextTooLong
		}
	}
	seed, err := newSeed()
	if err != nil {
		return 0, err
	}

	conn, err := s.pool.Take(ctx)
	if err != nil {
		return 0, err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return 0, err
	}
	defer endFn(&err)

	err = sqlitex.Execute(conn, `
		INSERT INTO game (name, description, turn_frequency, house_rules, state, seed, is_active, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)
	`, &sqlitex.ExecOptions{Args: []any{
		name, strings.TrimSpace(g.Description), strings.TrimSpace(g.TurnFrequency), strings.TrimSpace(g.HouseRules),
		string(GameSetup), seed, createdBy, dbTime(now),
	}})
	if err != nil {
		return 0, err
	}
	id = conn.LastInsertRowID()
	err = sqlitex.Execute(conn, `INSERT INTO game_manager (game_id, account_id, is_active, created_at) VALUES (?, ?, 1, ?)`,
		&sqlitex.ExecOptions{Args: []any{id, createdBy, dbTime(now)}})
	if err != nil {
		return 0, err
	}
	err = sqlitex.Execute(conn, `INSERT INTO turn (game_id, turn_no) VALUES (?, 0)`,
		&sqlitex.ExecOptions{Args: []any{id}})
	if err != nil {
		return 0, err
	}
	if err = recordAudit(conn, AuditEvent{At: now, Action: AuditGameCreated, ActorID: createdBy, GameID: id, Detail: name}); err != nil {
		return 0, err
	}
	return id, nil
}

// The conditions readGames selects games by: one game, the games an account
// manages, and every game.
const (
	gameByID        = `g.id = ?`
	gamesManagedBy  = `g.id IN (SELECT game_id FROM game_manager WHERE account_id = ? AND is_active = 1)`
	gamesOfTheStore = `1 = 1`
)

// readGames returns the games a condition on game g selects, deleted games
// included, in the order they were created. It reads the registry only: of
// the world tables it asks no more than whether the game has stars.
func readGames(conn *sqlite.Conn, where string, args ...any) (games []*Game, err error) {
	endFn := sqlitex.Transaction(conn)
	defer endFn(&err)

	byID := map[int64]*Game{}
	err = sqlitex.Execute(conn, `
		SELECT g.id, g.name, g.description, g.turn_frequency, g.house_rules, g.state, g.is_active, g.created_at,
		       o.turn_no, o.orders_due_at,
		       (SELECT MAX(t.turn_no) FROM turn t WHERE t.game_id = g.id AND t.released_at IS NOT NULL),
		       (SELECT COUNT(*) FROM species s WHERE s.game_id = g.id AND s.species_no IS NOT NULL),
		       EXISTS (SELECT 1 FROM world_system w WHERE w.game_id = g.id),
		       g.seed
		FROM game g LEFT JOIN turn o ON o.game_id = g.id AND o.released_at IS NULL
		WHERE `+where+`
		ORDER BY g.id
	`, &sqlitex.ExecOptions{
		Args: args,
		ResultFunc: func(stmt *sqlite.Stmt) error {
			g := &Game{
				ID:              stmt.ColumnInt64(0),
				Name:            stmt.ColumnText(1),
				Description:     stmt.ColumnText(2),
				TurnFrequency:   stmt.ColumnText(3),
				HouseRules:      stmt.ColumnText(4),
				State:           GameState(stmt.ColumnText(5)),
				OpenTurn:        stmt.ColumnInt(8),
				HasOpenTurn:     !stmt.ColumnIsNull(8),
				ReleasedTurn:    stmt.ColumnInt(10),
				HasReleasedTurn: !stmt.ColumnIsNull(10),
				Species:         stmt.ColumnInt(11),
				HasGalaxy:       stmt.ColumnBool(12),
			}
			if !stmt.ColumnBool(6) {
				g.State = GameDeleted
			}
			g.CreatedAt, _ = time.Parse(time.RFC3339, stmt.ColumnText(7))
			if !stmt.ColumnIsNull(9) {
				g.OrdersDueAt, _ = time.Parse(time.RFC3339, stmt.ColumnText(9))
			}
			g.Seed, _ = strconv.ParseUint(stmt.ColumnText(13), 10, 64)
			games = append(games, g)
			byID[g.ID] = g
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	err = sqlitex.Execute(conn, `
		SELECT `+accountColumns+`, m.game_id
		FROM game_manager m JOIN account a ON a.id = m.account_id
		WHERE m.is_active = 1 AND m.game_id IN (SELECT g.id FROM game g WHERE `+where+`)
		ORDER BY m.created_at, a.id
	`, &sqlitex.ExecOptions{
		Args: args,
		ResultFunc: func(stmt *sqlite.Stmt) error {
			if g := byID[stmt.ColumnInt64(8)]; g != nil {
				g.Managers = append(g.Managers, scanAccount(stmt))
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	return games, nil
}

// Game returns the game with the ID, which may be a deleted one (its State
// is GameDeleted). No such game gives cerrs.ErrNotExist.
func (s *DB) Game(ctx context.Context, id int64) (*Game, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)
	games, err := readGames(conn, gameByID, id)
	if err != nil {
		return nil, err
	}
	if len(games) == 0 {
		return nil, fmt.Errorf("game %d: %w", id, cerrs.ErrNotExist)
	}
	return games[0], nil
}

// ManagedGames returns the games the account manages, deleted games
// included, in the order they were created.
func (s *DB) ManagedGames(ctx context.Context, accountID int64) ([]*Game, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)
	return readGames(conn, gamesManagedBy, accountID)
}

// Games returns every game of the server, deleted games included, in the
// order they were created.
func (s *DB) Games(ctx context.Context) ([]*Game, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)
	return readGames(conn, gamesOfTheStore)
}

// RenameGame gives the game another name. by is the account that does it, as
// for every change to a game below: the audit log records the change with
// it. A name the game already has changes and records nothing. No such game
// gives cerrs.ErrNotExist.
func (s *DB) RenameGame(ctx context.Context, by, id int64, name string) (err error) {
	name, err = checkGameName(name)
	if err != nil {
		return err
	}
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return err
	}
	defer endFn(&err)

	old, found := "", false
	err = sqlitex.Execute(conn, `SELECT name FROM game WHERE id = ?`, &sqlitex.ExecOptions{
		Args:       []any{id},
		ResultFunc: func(stmt *sqlite.Stmt) error { old, found = stmt.ColumnText(0), true; return nil },
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("game %d: %w", id, cerrs.ErrNotExist)
	}
	if old == name {
		return nil
	}
	err = sqlitex.Execute(conn, `UPDATE game SET name = ? WHERE id = ?`,
		&sqlitex.ExecOptions{Args: []any{name, id}})
	if err != nil {
		return err
	}
	return recordAudit(conn, AuditEvent{Action: AuditGameRenamed, ActorID: by, GameID: id, Detail: fmt.Sprintf("%q to %q", old, name)})
}

// UpdateGameDetails updates a game's name, description, turn frequency and
// house rules in one transaction, recording an audit event when anything
// changes. Unchanged values write and record nothing. No such game gives
// cerrs.ErrNotExist.
func (s *DB) UpdateGameDetails(ctx context.Context, by, id int64, name, description, turnFrequency, houseRules string) (err error) {
	name, err = checkGameName(name)
	if err != nil {
		return err
	}
	description = strings.TrimSpace(description)
	turnFrequency = strings.TrimSpace(turnFrequency)
	houseRules = strings.TrimSpace(houseRules)
	for _, text := range []string{description, turnFrequency, houseRules} {
		if utf8.RuneCountInString(text) > MaxGameText {
			return ErrGameTextTooLong
		}
	}
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return err
	}
	defer endFn(&err)

	var oldName, oldDesc, oldFreq, oldRules string
	found := false
	err = sqlitex.Execute(conn, `SELECT name, description, turn_frequency, house_rules FROM game WHERE id = ?`, &sqlitex.ExecOptions{
		Args: []any{id},
		ResultFunc: func(stmt *sqlite.Stmt) error {
			oldName, oldDesc, oldFreq, oldRules = stmt.ColumnText(0), stmt.ColumnText(1), stmt.ColumnText(2), stmt.ColumnText(3)
			found = true
			return nil
		},
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("game %d: %w", id, cerrs.ErrNotExist)
	}
	if oldName == name && oldDesc == description && oldFreq == turnFrequency && oldRules == houseRules {
		return nil
	}
	err = sqlitex.Execute(conn, `UPDATE game SET name = ?, description = ?, turn_frequency = ?, house_rules = ? WHERE id = ?`,
		&sqlitex.ExecOptions{Args: []any{name, description, turnFrequency, houseRules, id}})
	if err != nil {
		return err
	}
	return recordAudit(conn, AuditEvent{Action: AuditGameDetails, ActorID: by, GameID: id, Detail: name})
}

// SetGameSeed updates a game's master seed in game.seed, recording an audit
// event when it changes. An unchanged seed writes and records nothing. No
// such game gives cerrs.ErrNotExist.
func (s *DB) SetGameSeed(ctx context.Context, by, id int64, seed uint64) (err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return err
	}
	defer endFn(&err)

	old, found := "", false
	err = sqlitex.Execute(conn, `SELECT seed FROM game WHERE id = ?`, &sqlitex.ExecOptions{
		Args:       []any{id},
		ResultFunc: func(stmt *sqlite.Stmt) error { old, found = stmt.ColumnText(0), true; return nil },
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("game %d: %w", id, cerrs.ErrNotExist)
	}
	text := strconv.FormatUint(seed, 10)
	if old == text {
		return nil
	}
	err = sqlitex.Execute(conn, `UPDATE game SET seed = ? WHERE id = ?`,
		&sqlitex.ExecOptions{Args: []any{text, id}})
	if err != nil {
		return err
	}
	return recordAudit(conn, AuditEvent{Action: AuditGameSeed, ActorID: by, GameID: id, Detail: text})
}

// SetOrdersDue sets the deadline for the orders of the game's open turn, or
// clears it when due is zero. A deadline the turn already has changes and
// records nothing. A game that is not collecting orders
// (Game.CollectsOrders) gives ErrNoOrdersTurn.
func (s *DB) SetOrdersDue(ctx context.Context, by, gameID int64, due time.Time) (err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return err
	}
	defer endFn(&err)

	turnNo, old := -1, ""
	err = sqlitex.Execute(conn, `
		SELECT t.turn_no, COALESCE(t.orders_due_at, '')
		FROM turn t JOIN game g ON g.id = t.game_id
		WHERE t.game_id = ? AND t.released_at IS NULL AND t.turn_no >= 1 AND g.is_active = 1 AND g.state IN (?, ?)
	`, &sqlitex.ExecOptions{
		Args:       []any{gameID, string(GameActive), string(GamePaused)},
		ResultFunc: func(stmt *sqlite.Stmt) error { turnNo, old = stmt.ColumnInt(0), stmt.ColumnText(1); return nil },
	})
	if err != nil {
		return err
	}
	if turnNo < 0 {
		return ErrNoOrdersTurn
	}
	var value any
	text, detail := "", "cleared"
	if !due.IsZero() {
		text = dbTime(due)
		value, detail = text, text
	}
	if text == old {
		return nil
	}
	err = sqlitex.Execute(conn, `UPDATE turn SET orders_due_at = ? WHERE game_id = ? AND turn_no = ?`,
		&sqlitex.ExecOptions{Args: []any{value, gameID, turnNo}})
	if err != nil {
		return err
	}
	return recordAudit(conn, AuditEvent{Action: AuditGameOrdersDue, ActorID: by, GameID: gameID, Detail: fmt.Sprintf("turn %d: %s", turnNo, detail)})
}

// SetGameState changes the game's state to to, if the table of changes
// allows it from the state the game is in; otherwise it changes nothing and
// returns ErrGameStateChange. Deleting keeps the game's rows and the state it
// was deleted from (game.is_active = 0); RemoveGame removes the rows. No such
// game gives cerrs.ErrNotExist.
func (s *DB) SetGameState(ctx context.Context, by, id int64, to GameState) (err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return err
	}
	defer endFn(&err)

	var from GameState
	err = sqlitex.Execute(conn, `SELECT state, is_active FROM game WHERE id = ?`, &sqlitex.ExecOptions{
		Args: []any{id},
		ResultFunc: func(stmt *sqlite.Stmt) error {
			from = GameState(stmt.ColumnText(0))
			if !stmt.ColumnBool(1) {
				from = GameDeleted
			}
			return nil
		},
	})
	if err != nil {
		return err
	}
	if from == "" {
		return fmt.Errorf("game %d: %w", id, cerrs.ErrNotExist)
	}
	if !from.CanBecome(to) {
		return fmt.Errorf("game %d from %s to %s: %w", id, from, to, ErrGameStateChange)
	}
	if to == GameDeleted {
		err = sqlitex.Execute(conn, `UPDATE game SET is_active = 0 WHERE id = ?`,
			&sqlitex.ExecOptions{Args: []any{id}})
		if err != nil {
			return err
		}
		return recordAudit(conn, AuditEvent{Action: AuditGameDeleted, ActorID: by, GameID: id, Detail: "from " + string(from)})
	}
	err = sqlitex.Execute(conn, `UPDATE game SET state = ? WHERE id = ?`,
		&sqlitex.ExecOptions{Args: []any{string(to), id}})
	if err != nil {
		return err
	}
	return recordAudit(conn, AuditEvent{Action: AuditGameState, ActorID: by, GameID: id, Detail: string(from) + " to " + string(to)})
}

// RemoveGame removes every row of a deleted game: the game, its managers,
// species, turns, orders, runs and world. It is the second step of deleting
// a game and cannot be undone. The audit log keeps its events, and the
// record of the removal has the game's name. A game that is not deleted, or
// does not exist, gives ErrGameNotDeleted.
func (s *DB) RemoveGame(ctx context.Context, by, id int64) (err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return err
	}
	defer endFn(&err)

	name, found := "", false
	err = sqlitex.Execute(conn, `SELECT name FROM game WHERE id = ? AND is_active = 0`, &sqlitex.ExecOptions{
		Args:       []any{id},
		ResultFunc: func(stmt *sqlite.Stmt) error { name, found = stmt.ColumnText(0), true; return nil },
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("game %d: %w", id, ErrGameNotDeleted)
	}
	err = sqlitex.Execute(conn, `DELETE FROM game WHERE id = ?`, &sqlitex.ExecOptions{Args: []any{id}})
	if err != nil {
		return err
	}
	return recordAudit(conn, AuditEvent{Action: AuditGameRemoved, ActorID: by, GameID: id, Detail: name})
}

// addGameManager gives the account the right to run the game and reports
// whether that changed anything: an account that has the right keeps its
// row. An account that plays in the game gives ErrGameManagerPlays.
func addGameManager(conn *sqlite.Conn, gameID, accountID int64, now time.Time) (added bool, err error) {
	plays, err := isGamePlayer(conn, gameID, accountID)
	if err != nil {
		return false, err
	}
	if plays {
		return false, ErrGameManagerPlays
	}
	err = sqlitex.Execute(conn, `
		INSERT INTO game_manager (game_id, account_id, is_active, created_at) VALUES (?, ?, 1, ?)
		ON CONFLICT (game_id, account_id) DO UPDATE SET is_active = 1, created_at = excluded.created_at
		WHERE is_active = 0
	`, &sqlitex.ExecOptions{Args: []any{gameID, accountID, dbTime(now)}})
	return err == nil && conn.Changes() > 0, err
}

// AddGameManager gives the account the right to run the game. Giving it to
// an account that has it changes and records nothing. An account that plays
// in the game gives ErrGameManagerPlays.
func (s *DB) AddGameManager(ctx context.Context, by, gameID, accountID int64, now time.Time) (err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return err
	}
	defer endFn(&err)

	added, err := addGameManager(conn, gameID, accountID, now)
	if err != nil || !added {
		return err
	}
	return recordAudit(conn, AuditEvent{At: now, Action: AuditGamemasterAdded, ActorID: by, AccountID: accountID, GameID: gameID})
}

// JoinGameAsAdministrator makes an administrator a manager of a game they
// do not manage: the one way the administrator role leads into a game, and
// the audit log records it as that. An account that already manages the game
// changes and records nothing. A game that does not exist or is deleted
// gives cerrs.ErrNotExist, an account that is not an enabled administrator
// ErrNotAdministrator, and one that plays in the game ErrGameManagerPlays.
func (s *DB) JoinGameAsAdministrator(ctx context.Context, adminID, gameID int64, now time.Time) (err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return err
	}
	defer endFn(&err)

	isAdmin, hasGame := false, false
	err = sqlitex.Execute(conn, `
		SELECT EXISTS (SELECT 1 FROM account WHERE id = ? AND administrator = 1 AND disabled = 0),
		       EXISTS (SELECT 1 FROM game WHERE id = ? AND is_active = 1)
	`, &sqlitex.ExecOptions{
		Args:       []any{adminID, gameID},
		ResultFunc: func(stmt *sqlite.Stmt) error { isAdmin, hasGame = stmt.ColumnBool(0), stmt.ColumnBool(1); return nil },
	})
	if err != nil {
		return err
	}
	if !isAdmin {
		return ErrNotAdministrator
	}
	if !hasGame {
		return fmt.Errorf("game %d: %w", gameID, cerrs.ErrNotExist)
	}
	added, err := addGameManager(conn, gameID, adminID, now)
	if err != nil || !added {
		return err
	}
	return recordAudit(conn, AuditEvent{At: now, Action: AuditAdministratorJoined, ActorID: adminID, AccountID: adminID, GameID: gameID})
}

// TransferGame passes the right to run a game from one of its managers to
// another account: the account gets the right, if it does not have it, and
// the manager loses it, in one step. The game's other managers keep theirs.
// A game that does not exist or is deleted, or an account that is not its
// manager, gives cerrs.ErrNotExist, and an account that plays in the game
// ErrGameManagerPlays. Transferring to the manager itself changes nothing.
func (s *DB) TransferGame(ctx context.Context, by, gameID, fromID, toID int64, now time.Time) (err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return err
	}
	defer endFn(&err)

	from, found := "", false
	err = sqlitex.Execute(conn, `
		SELECT a.username FROM game_manager m
		JOIN account a ON a.id = m.account_id JOIN game g ON g.id = m.game_id
		WHERE m.game_id = ? AND m.account_id = ? AND m.is_active = 1 AND g.is_active = 1
	`, &sqlitex.ExecOptions{
		Args:       []any{gameID, fromID},
		ResultFunc: func(stmt *sqlite.Stmt) error { from, found = stmt.ColumnText(0), true; return nil },
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("gamemaster %d of game %d: %w", fromID, gameID, cerrs.ErrNotExist)
	}
	if fromID == toID {
		return nil
	}
	if _, err = addGameManager(conn, gameID, toID, now); err != nil {
		return err
	}
	err = sqlitex.Execute(conn, `UPDATE game_manager SET is_active = 0 WHERE game_id = ? AND account_id = ?`,
		&sqlitex.ExecOptions{Args: []any{gameID, fromID}})
	if err != nil {
		return err
	}
	return recordAudit(conn, AuditEvent{At: now, Action: AuditGameTransferred, ActorID: by, AccountID: toID, GameID: gameID, Detail: "from " + from})
}

// RemoveGameManager takes the right to run the game from the account. The
// row is kept, marked inactive. An account without the right gives
// cerrs.ErrNotExist, and the game's only manager gives ErrLastGameManager.
func (s *DB) RemoveGameManager(ctx context.Context, by, gameID, accountID int64) (err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return err
	}
	defer endFn(&err)

	managers, isManager := 0, false
	err = sqlitex.Execute(conn, `SELECT account_id FROM game_manager WHERE game_id = ? AND is_active = 1`,
		&sqlitex.ExecOptions{
			Args: []any{gameID},
			ResultFunc: func(stmt *sqlite.Stmt) error {
				managers++
				isManager = isManager || stmt.ColumnInt64(0) == accountID
				return nil
			},
		})
	if err != nil {
		return err
	}
	if !isManager {
		return fmt.Errorf("gamemaster %d of game %d: %w", accountID, gameID, cerrs.ErrNotExist)
	}
	if managers == 1 {
		return ErrLastGameManager
	}
	err = sqlitex.Execute(conn, `UPDATE game_manager SET is_active = 0 WHERE game_id = ? AND account_id = ?`,
		&sqlitex.ExecOptions{Args: []any{gameID, accountID}})
	if err != nil {
		return err
	}
	return recordAudit(conn, AuditEvent{Action: AuditGamemasterRemoved, ActorID: by, AccountID: accountID, GameID: gameID})
}

// Gamemaster is an account with the gamemaster role and how many games it
// manages, deleted games left out.
type Gamemaster struct {
	Account *Account
	Games   int
}

// Gamemasters returns the accounts with the gamemaster role, by username,
// each with the number of games it manages.
func (s *DB) Gamemasters(ctx context.Context) ([]Gamemaster, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)

	var out []Gamemaster
	err = sqlitex.Execute(conn, `
		SELECT `+accountColumns+`,
		       (SELECT COUNT(*) FROM game_manager m JOIN game g ON g.id = m.game_id
		        WHERE m.account_id = a.id AND m.is_active = 1 AND g.is_active = 1)
		FROM account a WHERE a.gamemaster = 1
		ORDER BY a.username
	`, &sqlitex.ExecOptions{
		ResultFunc: func(stmt *sqlite.Stmt) error {
			out = append(out, Gamemaster{Account: scanAccount(stmt), Games: stmt.ColumnInt(8)})
			return nil
		},
	})
	return out, err
}

// isGamePlayer reports whether the account plays a species of the game: the
// species' latest species_player row names the account and is active. Which
// player states count as playing is #85's to narrow.
func isGamePlayer(conn *sqlite.Conn, gameID, accountID int64) (bool, error) {
	plays := false
	err := sqlitex.Execute(conn, `
		SELECT 1 FROM species_player p
		WHERE p.game_id = ? AND p.account_id = ? AND p.is_active = 1
		  AND p.turn_no = (SELECT MAX(turn_no) FROM species_player
		                   WHERE game_id = p.game_id AND species_id = p.species_id)
		LIMIT 1
	`, &sqlitex.ExecOptions{
		Args:       []any{gameID, accountID},
		ResultFunc: func(stmt *sqlite.Stmt) error { plays = true; return nil },
	})
	return plays, err
}
