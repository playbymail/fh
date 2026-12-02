package serverdb

import (
	"context"
	"slices"
	"time"

	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// auditMigration is migration 4: the audit log (#83).
const auditMigration = `
-- A record of administrative, gamemaster and security actions (#83). A row is
-- written once, in the transaction of the change it records, and is never
-- changed. actor_id is the account that did it, NULL for no account: a
-- visitor, or the command line. account_id and game_id are what it was done
-- to. game_id is not a reference: the record of a game outlives the game's
-- rows, and a game's ID is never given to another game. detail is a short
-- note, and never holds a password, a token or a link.
CREATE TABLE audit_event (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  occurred_at TEXT NOT NULL,
  actor_id    INTEGER,
  action      TEXT NOT NULL,
  account_id  INTEGER,
  game_id     INTEGER,
  detail      TEXT NOT NULL,
  FOREIGN KEY (actor_id) REFERENCES account(id),
  FOREIGN KEY (account_id) REFERENCES account(id)
);
`

// NoAccount is the actor of something no account did: a visitor's failed
// sign-in, or a change made from the command line.
const NoAccount int64 = 0

// AuditAction names what an audit event records.
type AuditAction string

// The actions the audit log records. An issue that adds an administrator or
// gamemaster action that changes something adds its action here and to
// auditActions.
const (
	AuditSignInFailed       AuditAction = "sign-in.failed"
	AuditAccountCreated     AuditAction = "account.created"
	AuditAccountDisabled    AuditAction = "account.disabled"
	AuditAccountReactivated AuditAction = "account.reactivated"

	// The actions of games (#84). The detail of a removal is the game's
	// name, which nothing else keeps once its rows are gone.
	AuditGameCreated         AuditAction = "game.created"
	AuditGameRenamed         AuditAction = "game.renamed"
	AuditGameDetails         AuditAction = "game.details-updated"
	AuditGameSeed            AuditAction = "game.seed-changed"
	AuditGameGalaxyConfig    AuditAction = "game.galaxy-configured"
	AuditGameOrdersDue       AuditAction = "game.orders-due"
	AuditGameState           AuditAction = "game.state-changed"
	AuditGameDeleted         AuditAction = "game.deleted"
	AuditGameRemoved         AuditAction = "game.removed"
	AuditGamemasterAdded     AuditAction = "game.gamemaster-added"
	AuditGamemasterRemoved   AuditAction = "game.gamemaster-removed"
	AuditGameTransferred     AuditAction = "game.transferred"
	AuditAdministratorJoined AuditAction = "game.administrator-joined"

	// The actions of players and game invitations (#85).
	AuditPlayerInvited           AuditAction = "game.player-invited"
	AuditPlayerInvitationRevoked AuditAction = "game.invitation-revoked"
	AuditPlayerState             AuditAction = "game.player-state-changed"
	AuditSpeciesTransferred      AuditAction = "game.species-transferred"
)

// auditActions are the actions, in the order above.
var auditActions = []AuditAction{
	AuditSignInFailed, AuditAccountCreated, AuditAccountDisabled, AuditAccountReactivated,
	AuditGameCreated, AuditGameRenamed, AuditGameDetails, AuditGameSeed, AuditGameGalaxyConfig, AuditGameOrdersDue, AuditGameState, AuditGameDeleted, AuditGameRemoved,
	AuditGamemasterAdded, AuditGamemasterRemoved, AuditGameTransferred, AuditAdministratorJoined,
	AuditPlayerInvited, AuditPlayerInvitationRevoked, AuditPlayerState, AuditSpeciesTransferred,
}

// AuditActions returns every action the audit log records.
func AuditActions() []AuditAction {
	return slices.Clone(auditActions)
}

// AuditEvent is one record of the audit log (#83): who did what, to which
// account or game.
type AuditEvent struct {
	ID        int64
	At        time.Time
	Action    AuditAction
	ActorID   int64  // the account that did it, or NoAccount
	AccountID int64  // the account it was done to, or NoAccount
	GameID    int64  // the game it was done to, or 0
	Detail    string // a short note; never a password, a token or a link

	// What AuditEvents reads with an event, for showing it: the display
	// names of the two accounts and the game's name now, each empty when
	// there is none. The game's name is also empty once its rows are removed.
	Actor   string
	Account string
	Game    string
}

// recordAudit writes an event to the audit log, at the time it is called
// unless the event has one. It is the one place the log is written. Every
// change that is recorded calls it on the connection, and in the
// transaction, that makes the change, so a failure to record fails the
// change.
func recordAudit(conn *sqlite.Conn, ev AuditEvent) error {
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	id := func(v int64) any {
		if v == 0 {
			return nil
		}
		return v
	}
	return sqlitex.Execute(conn, `
		INSERT INTO audit_event (occurred_at, actor_id, action, account_id, game_id, detail)
		VALUES (?, ?, ?, ?, ?, ?)
	`, &sqlitex.ExecOptions{Args: []any{
		dbTime(ev.At), id(ev.ActorID), string(ev.Action), id(ev.AccountID), id(ev.GameID), ev.Detail,
	}})
}

// AuditEvents returns up to limit events of the audit log, newest first:
// those before the event with the ID before, or the newest when before is 0.
// A page of the log ends at an event, so events recorded while someone reads
// do not move the pages.
func (s *DB) AuditEvents(ctx context.Context, before int64, limit int) ([]*AuditEvent, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)

	var events []*AuditEvent
	err = sqlitex.Execute(conn, `
		SELECT e.id, e.occurred_at, e.action, e.detail,
		       COALESCE(e.actor_id, 0), COALESCE(actor.display_name, ''),
		       COALESCE(e.account_id, 0), COALESCE(subject.display_name, ''),
		       COALESCE(e.game_id, 0), COALESCE(g.name, '')
		FROM audit_event e
		LEFT JOIN account actor ON actor.id = e.actor_id
		LEFT JOIN account subject ON subject.id = e.account_id
		LEFT JOIN game g ON g.id = e.game_id
		WHERE ?1 = 0 OR e.id < ?1
		ORDER BY e.id DESC
		LIMIT ?2
	`, &sqlitex.ExecOptions{
		Args: []any{before, limit},
		ResultFunc: func(stmt *sqlite.Stmt) error {
			ev := &AuditEvent{
				ID:        stmt.ColumnInt64(0),
				Action:    AuditAction(stmt.ColumnText(2)),
				Detail:    stmt.ColumnText(3),
				ActorID:   stmt.ColumnInt64(4),
				Actor:     stmt.ColumnText(5),
				AccountID: stmt.ColumnInt64(6),
				Account:   stmt.ColumnText(7),
				GameID:    stmt.ColumnInt64(8),
				Game:      stmt.ColumnText(9),
			}
			ev.At, _ = time.Parse(time.RFC3339, stmt.ColumnText(1))
			events = append(events, ev)
			return nil
		},
	})
	return events, err
}
