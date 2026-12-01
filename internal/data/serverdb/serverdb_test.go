package serverdb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/playbymail/fh/internal/cerrs"
	"github.com/playbymail/fh/internal/data/store"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// TestCreate checks the database is created only in an existing,
// writable directory, carries fh's application ID, and is never created over
// an existing one.
func TestCreate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	missing := filepath.Join(dir, "no", "such", "dir")
	if _, err := Create(missing); err == nil {
		t.Error("created a database in a missing directory")
	}
	if _, err := os.Stat(filepath.Join(dir, "no")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a directory was created: %v", err)
	}
	notDir := filepath.Join(dir, "file")
	if err := os.WriteFile(notDir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(notDir); err == nil {
		t.Error("created a database under a file")
	}
	if _, err := Create(""); err == nil {
		t.Error("created a database with no directory")
	}
	if os.Geteuid() != 0 { // root may write anywhere
		ro := filepath.Join(dir, "ro")
		if err := os.Mkdir(ro, 0o500); err != nil {
			t.Fatal(err)
		}
		if _, err := Create(ro); err == nil {
			t.Error("created a database in a read-only directory")
		}
	}

	st, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if id, err := applicationID(filepath.Join(dir, DatabaseName)); err != nil || id != 0x46484442 {
		t.Errorf("application_id %#x (%v), want 0x46484442 (\"FHDB\")", id, err)
	}
	if _, err := Create(dir); !errors.Is(err, cerrs.ErrExists) {
		t.Errorf("create over an existing database: %v, want ErrExists", err)
	}
}

// TestOpenPoolFails checks a database SQLite cannot open is an error, not a
// wait: sqlitemigration retries a failed open for as long as Take waits.
func TestOpenPoolFails(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "missing", DatabaseName)
	if _, err := openPool(path, sqlite.OpenReadWrite|sqlite.OpenCreate); err == nil {
		t.Error("opened a database in a missing directory")
	}
}

// TestOpen checks opening needs a writable directory, never
// creates a file, opens only fh databases, and migrates an older one.
func TestOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	empty := t.TempDir()
	if _, err := Open(empty); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("open with no database: %v, want ErrNotExist", err)
	}
	if _, err := os.Stat(filepath.Join(empty, DatabaseName)); !errors.Is(err, os.ErrNotExist) {
		t.Error("opening a missing database created it")
	}
	if _, err := Open(filepath.Join(empty, "missing")); err == nil {
		t.Error("opened a database in a missing directory")
	}

	// An empty file would be stamped and migrated by sqlitemigration.
	dir := t.TempDir()
	path := filepath.Join(dir, DatabaseName)
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Error("opened an empty file")
	}
	if info, _ := os.Stat(path); info.Size() != 0 {
		t.Error("the refused file was written to")
	}

	// A SQLite database another program made is refused.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	conn, err := sqlite.OpenConn(path, sqlite.OpenReadWrite|sqlite.OpenCreate)
	if err != nil {
		t.Fatal(err)
	}
	err = sqlitex.ExecuteScript(conn, `CREATE TABLE other (x); PRAGMA user_version = 1;`, nil)
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Error("opened a database without fh's application ID")
	}

	// A database one migration behind is brought up to date on open.
	dir = t.TempDir()
	path = filepath.Join(dir, DatabaseName)
	st, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	conn, err = sqlite.OpenConn(path, sqlite.OpenReadWrite)
	if err != nil {
		t.Fatal(err)
	}
	err = sqlitex.ExecuteScript(conn, `DROP TABLE session; DROP TABLE account; PRAGMA user_version = `+
		strconv.Itoa(len(schema.Migrations)-1)+`;`, nil)
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := st.SchemaVersion(ctx); v != strconv.Itoa(len(schema.Migrations)) {
		t.Errorf("schema version %s after open, want %d", v, len(schema.Migrations))
	}
	if _, err := st.CreateAccount(ctx, Account{Username: "orion"}, "pw"); err != nil {
		t.Errorf("account table after migration: %v", err)
	}
	st.Close()

	// The directory must stay writable: SQLite keeps its log beside the file.
	if os.Geteuid() != 0 {
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o700)
		if _, err := Open(dir); err == nil {
			t.Error("opened a database in a read-only directory")
		}
	}
}

// TestSharedMemoryStore checks stores opening one name share its database
// until the last closes, and that names are checked.
func TestSharedMemoryStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	name := "shared-" + t.Name()
	a, err := OpenMemory(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateAccount(ctx, Account{Username: "orion"}, "pw"); err != nil {
		t.Fatal(err)
	}
	b, err := OpenMemory(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Authenticate(ctx, "orion", "pw"); err != nil {
		t.Errorf("second store on the shared name: %v", err)
	}
	a.Close()
	b.Close()

	c, err := OpenMemory(name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Authenticate(ctx, "orion", "pw"); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("shared database outlived its stores: %v", err)
	}

	if _, err := OpenMemory("a?mode=rwc"); err == nil {
		t.Error("accepted a name with URI syntax")
	}
}

// TestNewerDatabaseRefused checks a database migrated by a newer fh fails to
// open and is not written to.
func TestNewerDatabaseRefused(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	path := filepath.Join(dir, DatabaseName)
	conn, err := sqlite.OpenConn(path, sqlite.OpenReadWrite)
	if err != nil {
		t.Fatal(err)
	}
	err = sqlitex.ExecuteTransient(conn, "PRAGMA user_version = "+strconv.Itoa(len(schema.Migrations)+1)+";", nil)
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); !errors.Is(err, cerrs.ErrSchemaTooNew) {
		t.Errorf("Open: %v, want ErrSchemaTooNew", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the refused database was written to")
	}
}

// TestCLIStoreKeptApart checks the CLI's game.db keeps its own schema and no
// application ID, and that neither store opens the other's file.
func TestCLIStoreKeptApart(t *testing.T) {
	t.Parallel()
	serverDir, otherDir := t.TempDir(), t.TempDir()
	st, err := Create(serverDir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	gameDB := filepath.Join(otherDir, "game.db")
	game, err := store.NewSQLiteStore(gameDB, false)
	if err != nil {
		t.Fatal(err)
	}
	game.Close()

	if id, err := applicationID(gameDB); err != nil || id != 0 {
		t.Errorf("game.db application_id %#x (%v), want 0", id, err)
	}
	conn, err := sqlite.OpenConn(gameDB, sqlite.OpenReadOnly)
	if err != nil {
		t.Fatal(err)
	}
	hasAccount := false
	err = sqlitex.ExecuteTransient(conn, "SELECT 1 FROM sqlite_master WHERE name = 'account';", &sqlitex.ExecOptions{
		ResultFunc: func(*sqlite.Stmt) error { hasAccount = true; return nil },
	})
	conn.Close()
	if err != nil || hasAccount {
		t.Errorf("game.db has the server's account table (%v)", err)
	}

	if _, err := store.OpenSQLiteStore(filepath.Join(serverDir, DatabaseName)); err == nil {
		t.Error("the CLI store opened farhorizons.db")
	}
	if err := os.Rename(gameDB, filepath.Join(otherDir, DatabaseName)); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(otherDir); err == nil {
		t.Error("the server opened a game.db named farhorizons.db")
	}
}
