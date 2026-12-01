package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/playbymail/fh/internal/cerrs"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// TestCreateServerStore checks a persistent database is created only in an
// existing, writable directory, and never over an existing file.
func TestCreateServerStore(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	missing := filepath.Join(dir, "no", "such", "dir")
	if _, err := CreateServerStore(filepath.Join(missing, "fh.db")); err == nil {
		t.Error("created a database in a missing directory")
	}
	if _, err := os.Stat(filepath.Join(dir, "no")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a directory was created: %v", err)
	}

	if os.Geteuid() != 0 { // root may write anywhere
		ro := filepath.Join(dir, "ro")
		if err := os.Mkdir(ro, 0o500); err != nil {
			t.Fatal(err)
		}
		if _, err := CreateServerStore(filepath.Join(ro, "fh.db")); err == nil {
			t.Error("created a database in a read-only directory")
		}
	}

	if _, err := CreateServerStore(MemoryDB); err == nil {
		t.Error("CreateServerStore accepted an in-memory database")
	}

	path := filepath.Join(dir, "fh.db")
	st, err := CreateServerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := CreateServerStore(path); !errors.Is(err, cerrs.ErrExists) {
		t.Errorf("create over an existing database: %v, want ErrExists", err)
	}
}

// TestOpenPoolFails checks a database SQLite cannot open is an error, not a
// wait: sqlitemigration retries a failed open for as long as Take waits.
func TestOpenPoolFails(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "missing", "fh.db")
	if _, err := openPool(path, sqlite.OpenReadWrite|sqlite.OpenCreate); err == nil {
		t.Error("opened a database in a missing directory")
	}
}

// TestOpenServerStore checks opening never creates a file, refuses a file
// that is not an fh database, and migrates an older one.
func TestOpenServerStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()

	missing := filepath.Join(dir, "missing.db")
	if _, err := OpenServerStore(missing); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("open a missing database: %v, want ErrNotExist", err)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Error("opening a missing database created it")
	}

	// An empty file is a valid, empty SQLite database, but not an fh one.
	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenServerStore(empty); err == nil {
		t.Error("opened a database no migration has run on")
	}
	if info, _ := os.Stat(empty); info.Size() != 0 {
		t.Error("the refused database was written to")
	}

	// A database one migration behind is brought up to date on open.
	path := filepath.Join(dir, "fh.db")
	st, err := CreateServerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	conn, err := sqlite.OpenConn(path, sqlite.OpenReadWrite)
	if err != nil {
		t.Fatal(err)
	}
	err = sqlitex.ExecuteScript(conn, `DROP TABLE session; DROP TABLE account; PRAGMA user_version = `+
		strconv.Itoa(len(appSchema.Migrations)-1)+`;`, nil)
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	st, err = OpenServerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if v, _ := st.GetSchemaVersion(ctx); v != strconv.Itoa(len(appSchema.Migrations)) {
		t.Errorf("schema version %s after open, want %d", v, len(appSchema.Migrations))
	}
	if _, err := st.CreateAccount(ctx, Account{Username: "orion"}, "pw"); err != nil {
		t.Errorf("account table after migration: %v", err)
	}
}

// TestSharedMemoryStore checks stores opening one name share its database
// until the last closes, and that names are checked.
func TestSharedMemoryStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	name := "shared-" + t.Name()
	a, err := OpenServerStore(MemoryDB + name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateAccount(ctx, Account{Username: "orion"}, "pw"); err != nil {
		t.Fatal(err)
	}
	b, err := OpenMemoryStore(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Authenticate(ctx, "orion", "pw"); err != nil {
		t.Errorf("second store on the shared name: %v", err)
	}
	a.Close()
	b.Close()

	c, err := OpenMemoryStore(name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Authenticate(ctx, "orion", "pw"); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("shared database outlived its stores: %v", err)
	}

	if _, err := OpenMemoryStore("a?mode=rwc"); err == nil {
		t.Error("accepted a name with URI syntax")
	}
}
