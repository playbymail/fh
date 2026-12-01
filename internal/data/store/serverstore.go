package store

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/playbymail/fh/internal/cerrs"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// The fh serve database (#79) is one SQLite database for the whole server.
// A persistent one is a file made by CreateServerStore and opened by
// OpenServerStore; neither creates a directory, and opening never creates a
// file, so a mistyped path cannot leave a database or a folder behind. A
// transient one lives in memory and is opened by OpenMemoryStore. Every open
// applies pending migrations.

// MemoryDB, as a path, names a transient database: MemoryDB alone is a new
// private one, and MemoryDB followed by a name is the shared one with that
// name, as in ":memory:dev".
const MemoryDB = ":memory:"

// memoryName is what a shared in-memory database's name may contain.
var memoryName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// IsMemoryDB reports whether path names a transient database.
func IsMemoryDB(path string) bool {
	return strings.HasPrefix(path, MemoryDB)
}

// CreateServerStore creates and initializes a new persistent fh serve
// database at path. The directory that will hold it must already exist and
// be writable; path itself must not exist.
func CreateServerStore(path string) (*SQLiteStore, error) {
	if IsMemoryDB(path) {
		return nil, fmt.Errorf("%s: an in-memory database is not created ahead of time; open it with fh serve --db %s", path, path)
	}
	dir := filepath.Dir(path)
	switch info, err := os.Stat(dir); {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("directory %s does not exist; fh does not create directories", dir)
	case err != nil:
		return nil, err
	case !info.IsDir():
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	if err := writable(dir); err != nil {
		return nil, fmt.Errorf("directory %s is not writable: %w", dir, err)
	}
	if _, err := os.Lstat(path); err == nil {
		return nil, fmt.Errorf("%s: %w", path, cerrs.ErrExists)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	pool, err := openPool(path, sqlite.OpenReadWrite|sqlite.OpenCreate|sqlite.OpenWAL)
	if err != nil {
		return nil, errors.Join(cerrs.ErrSchemaSetupFailed, err)
	}
	return &SQLiteStore{pool: pool}, nil
}

// OpenServerStore opens the fh serve database at path and applies pending
// migrations. A path naming a transient database (see MemoryDB) opens it
// with OpenMemoryStore. Any other path must be a database CreateServerStore
// made: OpenServerStore never creates a file.
func OpenServerStore(path string) (*SQLiteStore, error) {
	if name, ok := strings.CutPrefix(path, MemoryDB); ok {
		return OpenMemoryStore(name)
	}
	switch info, err := os.Stat(path); {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("%s: %w; create it with fh create database", path, cerrs.ErrNotExist)
	case err != nil:
		return nil, err
	case info.IsDir():
		return nil, fmt.Errorf("%s is a directory", path)
	}
	version, err := userVersion(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if version == 0 {
		return nil, fmt.Errorf("%s is not an fh database; create one with fh create database", path)
	}
	pool, err := openPool(path, sqlite.OpenReadWrite|sqlite.OpenWAL)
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
	pool, err := openPool(uri, sqlite.OpenReadWrite|sqlite.OpenCreate|sqlite.OpenURI)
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

// userVersion reads the schema version of the database file at path without
// changing it: 0 for a file no migration has run on.
func userVersion(path string) (int, error) {
	conn, err := sqlite.OpenConn(path, sqlite.OpenReadOnly)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	version := 0
	err = sqlitex.ExecuteTransient(conn, "PRAGMA user_version;", &sqlitex.ExecOptions{
		ResultFunc: func(stmt *sqlite.Stmt) error { version = stmt.ColumnInt(0); return nil },
	})
	return version, err
}
