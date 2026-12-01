package store

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/playbymail/fh/internal/cerrs"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitemigration"
	"zombiezen.com/go/sqlite/sqlitex"
)

// The fh serve database (#79) is one SQLite database for the whole server.
// A persistent one is the file DatabaseName in a directory the caller names:
// CreateServerStore makes it and OpenServerStore opens it. The directory must
// already exist and be writable; nothing here creates a directory, and
// opening never creates a file, so a mistyped path cannot leave a database or
// a folder behind. A transient one lives in memory (OpenMemoryStore). Every
// open applies pending migrations.

// DatabaseName is the file name of the fh serve database in its directory.
const DatabaseName = "farhorizons.db"

// ApplicationID is the SQLite application_id that marks an fh serve
// database: "FHDB" in ASCII. A game directory's game.db has none.
const ApplicationID = 0x46484442

// serverSchema is the fh serve database's schema: the store's migrations,
// with the database marked by ApplicationID.
var serverSchema = sqlitemigration.Schema{
	AppID:      ApplicationID,
	Migrations: appSchema.Migrations,
}

// memoryName is what a shared in-memory database's name may contain.
var memoryName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// databaseDir returns an error unless dir is an existing directory the
// process can create files in.
func databaseDir(dir string) error {
	if dir == "" {
		return errors.New("a database directory is required")
	}
	switch info, err := os.Stat(dir); {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("directory %s does not exist; fh does not create directories", dir)
	case err != nil:
		return err
	case !info.IsDir():
		return fmt.Errorf("%s is not a directory", dir)
	}
	if err := writable(dir); err != nil {
		return fmt.Errorf("directory %s is not writable: %w", dir, err)
	}
	return nil
}

// CreateServerStore creates and initializes a new persistent fh serve
// database, DatabaseName in dir. dir must exist and be writable, and must not
// already hold a database.
func CreateServerStore(dir string) (*SQLiteStore, error) {
	if err := databaseDir(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, DatabaseName)
	if _, err := os.Lstat(path); err == nil {
		return nil, fmt.Errorf("%s: %w", path, cerrs.ErrExists)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	pool, err := openPool(path, serverSchema, sqlite.OpenReadWrite|sqlite.OpenCreate|sqlite.OpenWAL)
	if err != nil {
		return nil, errors.Join(cerrs.ErrSchemaSetupFailed, err)
	}
	return &SQLiteStore{pool: pool}, nil
}

// OpenServerStore opens the fh serve database in dir, which CreateServerStore
// made, and applies pending migrations. dir must exist and be writable, since
// SQLite keeps its write-ahead log beside the database. It never creates a
// file.
func OpenServerStore(dir string) (*SQLiteStore, error) {
	if err := databaseDir(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, DatabaseName)
	switch info, err := os.Stat(path); {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("%s: %w; create it with fh create database", path, cerrs.ErrNotExist)
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a file", path)
	}
	// sqlitemigration stamps its application ID on any database without
	// tables, an empty file included, and migrates it. Check the ID first,
	// without writing, so only a database CreateServerStore made is opened.
	id, err := applicationID(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if id != ApplicationID {
		return nil, fmt.Errorf("%s is not an fh database (application_id %#x, want %#x)", path, id, ApplicationID)
	}
	pool, err := openPool(path, serverSchema, sqlite.OpenReadWrite|sqlite.OpenWAL)
	if err != nil {
		return nil, errors.Join(cerrs.ErrSchemaUpgradeFailed, err)
	}
	return &SQLiteStore{pool: pool}, nil
}

// OpenMemoryStore opens a transient fh serve database that lives only in
// memory. With an empty name it is a new private database no other store can
// reach, so tests can each have their own and run in parallel. With a name it
// is the database of that name shared by every store in the process that
// opens it, created by the first; it is gone once the last of them closes.
func OpenMemoryStore(name string) (*SQLiteStore, error) {
	if name == "" {
		// A plain ":memory:" would give every pooled connection its own
		// empty database, so a private database is a shared one with a
		// random name.
		name = "private-" + rand.Text()
	} else if !memoryName.MatchString(name) {
		return nil, fmt.Errorf("in-memory database name %q: use letters, digits, '.', '_' and '-'", name)
	}
	uri := "file:fh-memory-" + name + "?mode=memory&cache=shared"
	pool, err := openPool(uri, serverSchema, sqlite.OpenReadWrite|sqlite.OpenCreate|sqlite.OpenURI)
	if err != nil {
		return nil, errors.Join(cerrs.ErrSchemaSetupFailed, err)
	}
	return &SQLiteStore{pool: pool, memory: true}, nil
}

// InMemory reports whether the store is transient, so nothing in it
// outlives the process.
func (s *SQLiteStore) InMemory() bool {
	return s.memory
}

// applicationID reads the application_id of the database file at path
// without changing the file.
func applicationID(path string) (int32, error) {
	conn, err := sqlite.OpenConn(path, sqlite.OpenReadOnly)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	var id int32
	err = sqlitex.ExecuteTransient(conn, "PRAGMA application_id;", &sqlitex.ExecOptions{
		ResultFunc: func(stmt *sqlite.Stmt) error { id = stmt.ColumnInt32(0); return nil },
	})
	return id, err
}
