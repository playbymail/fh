package serverdb

import (
	"context"
	"fmt"
	"strconv"

	"github.com/playbymail/fh/internal/cerrs"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitemigration"
	"zombiezen.com/go/sqlite/sqlitex"
)

// DB is the fh serve database (#79). Every method takes a connection from
// the pool and puts it back before it returns.
type DB struct {
	pool   *sqlitemigration.Pool
	memory bool // opened by OpenMemory
}

// schema is the server database's own schema. It is not the CLI store's
// (internal/data/store): a migration here changes only farhorizons.db, never
// a game directory's game.db. Migrations are only ever appended, never edited
// or reordered once released; PRAGMA user_version records how many have run.
var schema = sqlitemigration.Schema{
	AppID: ApplicationID,
	Migrations: []string{
		`
-- accounts and their sign-in sessions (#79). Times are UTC RFC 3339 text,
-- which sorts in time order.
CREATE TABLE account (
  id            INTEGER PRIMARY KEY,
  username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
  display_name  TEXT NOT NULL,
  email         TEXT NOT NULL,
  password_hash TEXT NOT NULL,
  administrator INTEGER NOT NULL,
  gamemaster    INTEGER NOT NULL,
  disabled      INTEGER NOT NULL,
  created_at    TEXT NOT NULL
);

-- token_hash is the SHA-256 of the session token; the token is never stored.
CREATE TABLE session (
  token_hash   BLOB PRIMARY KEY,
  account_id   INTEGER NOT NULL,
  user_agent   TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  last_seen_at TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  FOREIGN KEY (account_id) REFERENCES account(id) ON DELETE CASCADE
);
CREATE INDEX idx_session_account ON session(account_id);
`,
		accountIDsMigration,
		gamesMigration,
		auditMigration,
		galaxyConfigMigration,
		jobsMigration,
	},
	// One entry per migration. Rebuilding account drops the table session
	// refers to, which with foreign keys on would delete every session.
	MigrationOptions: []*sqlitemigration.MigrationOptions{
		nil,
		{DisableForeignKeys: true},
		nil,
		nil,
		nil,
		nil,
	},
}

// prepareConn refuses a database newer than this binary and applies the
// per-connection pragmas.
//
// sqlitemigration opens a database whose user_version is past its last
// migration as if it were current, so an older fh would write into a schema
// it does not know. It prepares every connection before it migrates or
// writes, so the check here fails the open first.
func prepareConn(conn *sqlite.Conn) error {
	version, err := userVersion(conn)
	if err != nil {
		return err
	}
	if version > len(schema.Migrations) {
		return fmt.Errorf("database schema version %d is newer than this fh's %d: %w",
			version, len(schema.Migrations), cerrs.ErrSchemaTooNew)
	}
	for _, pragma := range []string{
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA synchronous = NORMAL;",
	} {
		if err := sqlitex.ExecuteTransient(conn, pragma, nil); err != nil {
			return err
		}
	}
	return nil
}

// userVersion returns the number of migrations applied to conn's database.
func userVersion(conn *sqlite.Conn) (int, error) {
	version := 0
	err := sqlitex.ExecuteTransient(conn, "PRAGMA user_version;", &sqlitex.ExecOptions{
		ResultFunc: func(stmt *sqlite.Stmt) error { version = stmt.ColumnInt(0); return nil },
	})
	return version, err
}

// openPool opens a migration-managed pool on uri and waits until every
// pending migration has been applied, returning any error.
func openPool(uri string, flags sqlite.OpenFlags) (*sqlitemigration.Pool, error) {
	// When the database cannot be opened, sqlitemigration reports it to
	// OnError and retries for as long as Take waits, so a failed open would
	// hang. The first error ends the wait instead.
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	pool := sqlitemigration.NewPool(uri, schema, sqlitemigration.Options{
		Flags:       flags,
		PrepareConn: prepareConn,
		OnError:     func(err error) { cancel(err) },
	})
	conn, err := pool.Take(ctx)
	if err != nil {
		pool.Close()
		if cause := context.Cause(ctx); cause != nil {
			return nil, cause
		}
		return nil, err
	}
	pool.Put(conn)
	return pool, nil
}

// SchemaVersion returns the number of migrations applied to the database.
func (s *DB) SchemaVersion(ctx context.Context) (string, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return "", err
	}
	defer s.pool.Put(conn)
	v, err := userVersion(conn)
	return strconv.Itoa(v), err
}

// Close closes the database. A private in-memory database is gone after it.
func (s *DB) Close() error {
	return s.pool.Close()
}
