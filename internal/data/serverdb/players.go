package serverdb

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// Errors returned by the player and game invitation methods (#85).
const (
	// ErrPlayerStateChange is returned for a player state transition the state
	// machine does not allow.
	ErrPlayerStateChange = cerrs.Error("the player cannot change to that state")
	// ErrNotRecruiting is returned when inviting or accepting an invitation
	// for a game that is not recruiting in turn 0.
	ErrNotRecruiting = cerrs.Error("the game is not recruiting players")
	// ErrAlreadyInGame is returned when an account already has an open
	// invitation or controls a species in the game.
	ErrAlreadyInGame = cerrs.Error("that account already has an invitation or species in this game")
	// ErrNotInvited is returned when accepting, declining or revoking an
	// invitation that does not exist or is no longer open for that account.
	ErrNotInvited = cerrs.Error("no open invitation exists for that account in this game")
	// ErrAccountDisabled is returned when inviting or transferring a species
	// to a disabled account.
	ErrAccountDisabled = cerrs.Error("a disabled account cannot join a game")
)

// PlayerState is where a player's participation in a game is (#85).
// playerStateChanges is the single table of allowed transitions.
type PlayerState string

const (
	PlayerInvited     PlayerState = "invited"
	PlayerAccepted    PlayerState = "accepted"
	PlayerConfiguring PlayerState = "configuring"
	PlayerReady       PlayerState = "ready"
	PlayerActive      PlayerState = "active"
	PlayerInactive    PlayerState = "inactive"
	PlayerWithdrawn   PlayerState = "withdrawn"
	PlayerDeclined    PlayerState = "declined"
	PlayerRevoked     PlayerState = "revoked"
)

var playerStates = []PlayerState{
	PlayerInvited, PlayerAccepted, PlayerConfiguring, PlayerReady,
	PlayerActive, PlayerInactive, PlayerWithdrawn, PlayerDeclined, PlayerRevoked,
}

// playerStateChanges is the table of allowed player state transitions (#85).
var playerStateChanges = map[PlayerState][]PlayerState{
	PlayerInvited:     {PlayerAccepted, PlayerDeclined, PlayerRevoked},
	PlayerAccepted:    {PlayerConfiguring, PlayerReady, PlayerWithdrawn},
	PlayerConfiguring: {PlayerReady, PlayerWithdrawn},
	PlayerReady:       {PlayerConfiguring, PlayerActive, PlayerWithdrawn},
	PlayerActive:      {PlayerInactive},
	PlayerInactive:    {PlayerActive},
}

// PlayerStates returns every player state.
func PlayerStates() []PlayerState {
	return slices.Clone(playerStates)
}

// CanBecome reports whether a player in state s can transition to state to.
func (s PlayerState) CanBecome(to PlayerState) bool {
	return slices.Contains(playerStateChanges[s], to)
}

// HoldsSlot reports whether state s means the account holds an open
// invitation or controls the species (is_active = 1 in species_player).
func (s PlayerState) HoldsSlot() bool {
	switch s {
	case PlayerInvited, PlayerAccepted, PlayerConfiguring, PlayerReady, PlayerActive, PlayerInactive:
		return true
	default:
		return false
	}
}

// CanAccessPlayerPages reports whether a player in state s may open the
// game's Player pages (#85).
func (s PlayerState) CanAccessPlayerPages() bool {
	switch s {
	case PlayerAccepted, PlayerConfiguring, PlayerReady, PlayerActive, PlayerInactive:
		return true
	default:
		return false
	}
}

// Label returns the state as the pages show it.
func (s PlayerState) Label() string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(string(s[:1])) + string(s[1:])
}

// GamePlayer is one species slot and its current controlling account in a
// game (#85).
type GamePlayer struct {
	GameID      int64
	SpeciesID   int64
	SpeciesNo   int  // engine species number, 0 until created (#87)
	HasSpecies  bool // true once SpeciesNo is assigned
	SpeciesName string
	AccountID   int64
	Username    string
	DisplayName string
	State       PlayerState
	TurnNo      int
	Active      bool
}

// GameInvitation is an open invitation for an account to join a game (#85).
type GameInvitation struct {
	Game      *Game
	SpeciesID int64
	State     PlayerState
}

// PlayedGame is a game an account is playing in (past the invited state),
// paired with their player record (#85).
type PlayedGame struct {
	Game   *Game
	Player *GamePlayer
}

// openTurnNo returns the game's open turn number, or an error if none is open.
func openTurnNo(conn *sqlite.Conn, gameID int64) (int, bool, error) {
	turnNo, found := 0, false
	err := sqlitex.Execute(conn, `SELECT turn_no FROM turn WHERE game_id = ? AND released_at IS NULL`, &sqlitex.ExecOptions{
		Args:       []any{gameID},
		ResultFunc: func(stmt *sqlite.Stmt) error { turnNo, found = stmt.ColumnInt(0), true; return nil },
	})
	return turnNo, found, err
}

// isGameManager reports whether accountID is an active manager of gameID.
func isGameManager(conn *sqlite.Conn, gameID, accountID int64) (bool, error) {
	manages := false
	err := sqlitex.Execute(conn, `SELECT 1 FROM game_manager WHERE game_id = ? AND account_id = ? AND is_active = 1 LIMIT 1`, &sqlitex.ExecOptions{
		Args:       []any{gameID, accountID},
		ResultFunc: func(stmt *sqlite.Stmt) error { manages = true; return nil },
	})
	return manages, err
}

// InvitePlayer invites accountID to join gameID while the game is recruiting
// in turn 0 (#85). It creates a species row (with NULL species_no) and a
// turn-0 species_player row in state "invited", and records an audit event.
func (s *DB) InvitePlayer(ctx context.Context, by, gameID, accountID int64, now time.Time) (speciesID int64, err error) {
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

	// Verify game exists, is active, is recruiting, and is in turn 0.
	var state GameState
	var active bool
	err = sqlitex.Execute(conn, `SELECT state, is_active FROM game WHERE id = ?`, &sqlitex.ExecOptions{
		Args: []any{gameID},
		ResultFunc: func(stmt *sqlite.Stmt) error {
			state, active = GameState(stmt.ColumnText(0)), stmt.ColumnBool(1)
			return nil
		},
	})
	if err != nil {
		return 0, err
	}
	if state == "" || !active {
		return 0, fmt.Errorf("game %d: %w", gameID, cerrs.ErrNotExist)
	}
	turnNo, hasOpen, err := openTurnNo(conn, gameID)
	if err != nil {
		return 0, err
	}
	if state != GameRecruiting || !hasOpen || turnNo != 0 {
		return 0, ErrNotRecruiting
	}

	// Verify account exists and is enabled.
	var disabled bool
	acctFound := false
	err = sqlitex.Execute(conn, `SELECT disabled FROM account WHERE id = ?`, &sqlitex.ExecOptions{
		Args:       []any{accountID},
		ResultFunc: func(stmt *sqlite.Stmt) error { disabled, acctFound = stmt.ColumnBool(0), true; return nil },
	})
	if err != nil {
		return 0, err
	}
	if !acctFound {
		return 0, fmt.Errorf("account %d: %w", accountID, cerrs.ErrNotExist)
	}
	if disabled {
		return 0, ErrAccountDisabled
	}

	// A game manager cannot be a player in their own game (#84, #85).
	manages, err := isGameManager(conn, gameID, accountID)
	if err != nil {
		return 0, err
	}
	if manages {
		return 0, ErrGameManagerPlays
	}

	// One open invitation or species per account per game (#85).
	already, err := isGamePlayer(conn, gameID, accountID)
	if err != nil {
		return 0, err
	}
	if already {
		return 0, ErrAlreadyInGame
	}

	err = sqlitex.Execute(conn, `INSERT INTO species (game_id, species_no, created_at) VALUES (?, NULL, ?)`,
		&sqlitex.ExecOptions{Args: []any{gameID, dbTime(now)}})
	if err != nil {
		return 0, err
	}
	speciesID = conn.LastInsertRowID()

	err = sqlitex.Execute(conn, `
		INSERT INTO species_player (game_id, species_id, turn_no, account_id, state, is_active)
		VALUES (?, ?, 0, ?, ?, 1)
	`, &sqlitex.ExecOptions{Args: []any{gameID, speciesID, accountID, string(PlayerInvited)}})
	if err != nil {
		return 0, err
	}
	if err = recordAudit(conn, AuditEvent{
		At:        now,
		Action:    AuditPlayerInvited,
		ActorID:   by,
		AccountID: accountID,
		GameID:    gameID,
	}); err != nil {
		return 0, err
	}
	return speciesID, nil
}

// latestSpeciesPlayer reads the latest species_player row for (gameID, speciesID).
func latestSpeciesPlayer(conn *sqlite.Conn, gameID, speciesID int64) (accountID int64, state PlayerState, active bool, found bool, err error) {
	err = sqlitex.Execute(conn, `
		SELECT account_id, state, is_active
		FROM species_player
		WHERE game_id = ? AND species_id = ?
		ORDER BY turn_no DESC
		LIMIT 1
	`, &sqlitex.ExecOptions{
		Args: []any{gameID, speciesID},
		ResultFunc: func(stmt *sqlite.Stmt) error {
			accountID = stmt.ColumnInt64(0)
			state = PlayerState(stmt.ColumnText(1))
			active = stmt.ColumnBool(2)
			found = true
			return nil
		},
	})
	return accountID, state, active, found, err
}

// upsertSpeciesPlayer writes the species_player row for the game's open turn.
func upsertSpeciesPlayer(conn *sqlite.Conn, gameID, speciesID int64, turnNo int, accountID int64, state PlayerState) error {
	isActive := 0
	if state.HoldsSlot() {
		isActive = 1
	}
	return sqlitex.Execute(conn, `
		INSERT INTO species_player (game_id, species_id, turn_no, account_id, state, is_active)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (game_id, species_id, turn_no) DO UPDATE SET
			account_id = excluded.account_id,
			state      = excluded.state,
			is_active  = excluded.is_active
	`, &sqlitex.ExecOptions{Args: []any{gameID, speciesID, turnNo, accountID, string(state), isActive}})
}

// AcceptInvitation accepts an open game invitation for accountID, transitioning
// invited -> accepted. Accepting is refused unless the game is recruiting in
// turn 0 and the invitation belongs to accountID (#85).
func (s *DB) AcceptInvitation(ctx context.Context, accountID, gameID, speciesID int64) (err error) {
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

	var gameState GameState
	var gameActive bool
	err = sqlitex.Execute(conn, `SELECT state, is_active FROM game WHERE id = ?`, &sqlitex.ExecOptions{
		Args: []any{gameID},
		ResultFunc: func(stmt *sqlite.Stmt) error {
			gameState, gameActive = GameState(stmt.ColumnText(0)), stmt.ColumnBool(1)
			return nil
		},
	})
	if err != nil {
		return err
	}
	if gameState == "" || !gameActive {
		return ErrNotInvited
	}

	curAcct, curState, curActive, found, err := latestSpeciesPlayer(conn, gameID, speciesID)
	if err != nil {
		return err
	}
	if !found || !curActive || curAcct != accountID || curState != PlayerInvited {
		return ErrNotInvited
	}

	turnNo, hasOpen, err := openTurnNo(conn, gameID)
	if err != nil {
		return err
	}
	if gameState != GameRecruiting || !hasOpen || turnNo != 0 {
		return ErrNotRecruiting
	}
	manages, err := isGameManager(conn, gameID, accountID)
	if err != nil {
		return err
	}
	if manages {
		return ErrGameManagerPlays
	}

	if err := upsertSpeciesPlayer(conn, gameID, speciesID, turnNo, accountID, PlayerAccepted); err != nil {
		return err
	}
	return recordAudit(conn, AuditEvent{
		Action:    AuditPlayerState,
		ActorID:   accountID,
		AccountID: accountID,
		GameID:    gameID,
		Detail:    string(PlayerInvited) + " to " + string(PlayerAccepted),
	})
}

// DeclineInvitation declines an open game invitation for accountID,
// transitioning invited -> declined (#85).
func (s *DB) DeclineInvitation(ctx context.Context, accountID, gameID, speciesID int64) (err error) {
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

	curAcct, curState, curActive, found, err := latestSpeciesPlayer(conn, gameID, speciesID)
	if err != nil {
		return err
	}
	if !found || !curActive || curAcct != accountID || curState != PlayerInvited {
		return ErrNotInvited
	}
	turnNo, hasOpen, err := openTurnNo(conn, gameID)
	if err != nil {
		return err
	}
	if !hasOpen {
		return ErrPlayerStateChange
	}
	if err := upsertSpeciesPlayer(conn, gameID, speciesID, turnNo, accountID, PlayerDeclined); err != nil {
		return err
	}
	return recordAudit(conn, AuditEvent{
		Action:    AuditPlayerState,
		ActorID:   accountID,
		AccountID: accountID,
		GameID:    gameID,
		Detail:    string(PlayerInvited) + " to " + string(PlayerDeclined),
	})
}

// SetPlayerState transitions a species' player state according to
// playerStateChanges and records an audit event (#85).
func (s *DB) SetPlayerState(ctx context.Context, by, gameID, speciesID int64, to PlayerState) (err error) {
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

	curAcct, curState, _, found, err := latestSpeciesPlayer(conn, gameID, speciesID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("species %d of game %d: %w", speciesID, gameID, cerrs.ErrNotExist)
	}
	if !curState.CanBecome(to) {
		return fmt.Errorf("species %d from %s to %s: %w", speciesID, curState, to, ErrPlayerStateChange)
	}
	turnNo, hasOpen, err := openTurnNo(conn, gameID)
	if err != nil {
		return err
	}
	if !hasOpen {
		return ErrPlayerStateChange
	}
	if err := upsertSpeciesPlayer(conn, gameID, speciesID, turnNo, curAcct, to); err != nil {
		return err
	}
	action := AuditPlayerState
	detail := string(curState) + " to " + string(to)
	if to == PlayerRevoked {
		action = AuditPlayerInvitationRevoked
		detail = ""
	}
	return recordAudit(conn, AuditEvent{
		Action:    action,
		ActorID:   by,
		AccountID: curAcct,
		GameID:    gameID,
		Detail:    detail,
	})
}

// TransferSpecies transfers control of speciesID in gameID to toAccountID on
// the game's open turn, preserving the species' ID, species_no, orders and
// world rows (#85). It refuses disabled accounts, managers of the game, and
// accounts that already have an active slot in the game.
func (s *DB) TransferSpecies(ctx context.Context, by, gameID, speciesID, toAccountID int64) (err error) {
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

	curAcct, curState, curActive, found, err := latestSpeciesPlayer(conn, gameID, speciesID)
	if err != nil {
		return err
	}
	if !found || !curActive || curState == PlayerInvited {
		return fmt.Errorf("species %d of game %d: %w", speciesID, gameID, cerrs.ErrNotExist)
	}
	if curAcct == toAccountID {
		return nil
	}

	var disabled bool
	acctFound := false
	err = sqlitex.Execute(conn, `SELECT disabled FROM account WHERE id = ?`, &sqlitex.ExecOptions{
		Args:       []any{toAccountID},
		ResultFunc: func(stmt *sqlite.Stmt) error { disabled, acctFound = stmt.ColumnBool(0), true; return nil },
	})
	if err != nil {
		return err
	}
	if !acctFound {
		return fmt.Errorf("account %d: %w", toAccountID, cerrs.ErrNotExist)
	}
	if disabled {
		return ErrAccountDisabled
	}

	manages, err := isGameManager(conn, gameID, toAccountID)
	if err != nil {
		return err
	}
	if manages {
		return ErrGameManagerPlays
	}
	already, err := isGamePlayer(conn, gameID, toAccountID)
	if err != nil {
		return err
	}
	if already {
		return ErrAlreadyInGame
	}

	turnNo, hasOpen, err := openTurnNo(conn, gameID)
	if err != nil {
		return err
	}
	if !hasOpen {
		return ErrPlayerStateChange
	}

	nextState := curState
	if nextState == PlayerInactive {
		nextState = PlayerActive
	}
	if err := upsertSpeciesPlayer(conn, gameID, speciesID, turnNo, toAccountID, nextState); err != nil {
		return err
	}
	return recordAudit(conn, AuditEvent{
		Action:    AuditSpeciesTransferred,
		ActorID:   by,
		AccountID: toAccountID,
		GameID:    gameID,
		Detail:    fmt.Sprintf("species %d", speciesID),
	})
}

const gamePlayerSelect = `
	SELECT sp.game_id, sp.species_id, s.species_no,
	       COALESCE(
	         (SELECT ws.name FROM world_species ws
	          WHERE ws.game_id = sp.game_id AND ws.species_id = sp.species_id
	          ORDER BY ws.turn_no DESC LIMIT 1),
	         COALESCE(sr.name, '')
	       ),
	       sp.account_id, a.username, a.display_name, sp.state, sp.turn_no, sp.is_active
	FROM species_player sp
	JOIN species s ON s.game_id = sp.game_id AND s.id = sp.species_id
	JOIN account a ON a.id = sp.account_id
	LEFT JOIN species_request sr ON sr.species_id = sp.species_id
	WHERE sp.turn_no = (
	  SELECT MAX(p2.turn_no) FROM species_player p2
	  WHERE p2.game_id = sp.game_id AND p2.species_id = sp.species_id
	)
`

func scanGamePlayer(stmt *sqlite.Stmt) *GamePlayer {
	return &GamePlayer{
		GameID:      stmt.ColumnInt64(0),
		SpeciesID:   stmt.ColumnInt64(1),
		SpeciesNo:   stmt.ColumnInt(2),
		HasSpecies:  !stmt.ColumnIsNull(2),
		SpeciesName: stmt.ColumnText(3),
		AccountID:   stmt.ColumnInt64(4),
		Username:    stmt.ColumnText(5),
		DisplayName: stmt.ColumnText(6),
		State:       PlayerState(stmt.ColumnText(7)),
		TurnNo:      stmt.ColumnInt(8),
		Active:      stmt.ColumnBool(9),
	}
}

// GamePlayers returns every species slot of gameID with its latest player
// state, ordered by species ID (#85).
func (s *DB) GamePlayers(ctx context.Context, gameID int64) ([]*GamePlayer, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)

	var out []*GamePlayer
	err = sqlitex.Execute(conn, gamePlayerSelect+` AND sp.game_id = ? ORDER BY sp.species_id`, &sqlitex.ExecOptions{
		Args:       []any{gameID},
		ResultFunc: func(stmt *sqlite.Stmt) error { out = append(out, scanGamePlayer(stmt)); return nil },
	})
	return out, err
}

// PlayerInGame returns accountID's player record in gameID if accountID may
// open the game's Player pages (i.e. holds an active slot past the invited
// state), or cerrs.ErrNotExist otherwise (#85).
func (s *DB) PlayerInGame(ctx context.Context, gameID, accountID int64) (*GamePlayer, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)

	var got *GamePlayer
	err = sqlitex.Execute(conn, gamePlayerSelect+` AND sp.game_id = ? AND sp.account_id = ? AND sp.is_active = 1 LIMIT 1`, &sqlitex.ExecOptions{
		Args:       []any{gameID, accountID},
		ResultFunc: func(stmt *sqlite.Stmt) error { got = scanGamePlayer(stmt); return nil },
	})
	if err != nil {
		return nil, err
	}
	if got == nil || !got.State.CanAccessPlayerPages() {
		return nil, fmt.Errorf("player %d in game %d: %w", accountID, gameID, cerrs.ErrNotExist)
	}
	return got, nil
}

// AccountInvitations returns every open game invitation for accountID in
// non-deleted games (#85).
func (s *DB) AccountInvitations(ctx context.Context, accountID int64) (out []*GameInvitation, err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)

	type invRow struct {
		gameID    int64
		speciesID int64
		state     PlayerState
	}
	var rows []invRow
	err = sqlitex.Execute(conn, `
		SELECT sp.game_id, sp.species_id, sp.state
		FROM species_player sp
		JOIN game g ON g.id = sp.game_id
		WHERE sp.account_id = ? AND sp.is_active = 1 AND sp.state = ? AND g.is_active = 1
		  AND sp.turn_no = (
		    SELECT MAX(p2.turn_no) FROM species_player p2
		    WHERE p2.game_id = sp.game_id AND p2.species_id = sp.species_id
		  )
		ORDER BY sp.species_id DESC
	`, &sqlitex.ExecOptions{
		Args: []any{accountID, string(PlayerInvited)},
		ResultFunc: func(stmt *sqlite.Stmt) error {
			rows = append(rows, invRow{
				gameID:    stmt.ColumnInt64(0),
				speciesID: stmt.ColumnInt64(1),
				state:     PlayerState(stmt.ColumnText(2)),
			})
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		games, err := readGames(conn, gameByID, r.gameID)
		if err != nil {
			return nil, err
		}
		if len(games) == 1 && games[0].State != GameDeleted {
			out = append(out, &GameInvitation{Game: games[0], SpeciesID: r.speciesID, State: r.state})
		}
	}
	return out, nil
}

// PlayedGames returns the non-deleted games accountID plays in (past the
// invited state), ordered by game ID (#85).
func (s *DB) PlayedGames(ctx context.Context, accountID int64) (out []*PlayedGame, err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)

	var players []*GamePlayer
	err = sqlitex.Execute(conn, gamePlayerSelect+`
		AND sp.account_id = ? AND sp.is_active = 1 AND sp.state != ?
		ORDER BY sp.game_id
	`, &sqlitex.ExecOptions{
		Args:       []any{accountID, string(PlayerInvited)},
		ResultFunc: func(stmt *sqlite.Stmt) error { players = append(players, scanGamePlayer(stmt)); return nil },
	})
	if err != nil {
		return nil, err
	}
	for _, p := range players {
		if !p.State.CanAccessPlayerPages() {
			continue
		}
		games, err := readGames(conn, gameByID, p.GameID)
		if err != nil {
			return nil, err
		}
		if len(games) == 1 && games[0].State != GameDeleted {
			out = append(out, &PlayedGame{Game: games[0], Player: p})
		}
	}
	return out, nil
}
