package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
	"golang.org/x/crypto/bcrypt"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// TestAccountPasswords checks the stored hash is bcrypt at MinCost, the
// 72-byte limit, and that usernames are unique and matched without case.
func TestAccountPasswords(t *testing.T) {
	ctx := context.Background()
	st, err := OpenServerStore(filepath.Join(t.TempDir(), "fh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.CreateAccount(ctx, Account{Username: "long"}, strings.Repeat("x", 73)); !errors.Is(err, ErrPasswordTooLong) {
		t.Errorf("73-byte password: %v, want ErrPasswordTooLong", err)
	}
	pw := strings.Repeat("é", 36) // 72 bytes
	id, err := st.CreateAccount(ctx, Account{Username: "Orion"}, pw)
	if err != nil {
		t.Fatalf("72-byte password: %v", err)
	}
	if _, err := st.CreateAccount(ctx, Account{Username: "ORION"}, "pw"); !errors.Is(err, cerrs.ErrExists) {
		t.Errorf("same username in other case: %v, want ErrExists", err)
	}

	conn, err := st.pool.Take(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var hash string
	err = sqlitex.Execute(conn, `SELECT password_hash FROM account WHERE id = ?`, &sqlitex.ExecOptions{
		Args:       []any{id},
		ResultFunc: func(stmt *sqlite.Stmt) error { hash = stmt.ColumnText(0); return nil },
	})
	st.pool.Put(conn)
	if err != nil {
		t.Fatal(err)
	}
	if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost != bcrypt.MinCost {
		t.Errorf("stored hash cost %d (%v), want bcrypt.MinCost", cost, err)
	}
	if strings.Contains(hash, pw) {
		t.Error("password stored in clear")
	}

	if a, err := st.Authenticate(ctx, "orion", pw); err != nil || a.ID != id || a.DisplayName != "Orion" {
		t.Errorf("authenticate: %+v, %v", a, err)
	}
	if _, err := st.Authenticate(ctx, "orion", pw[:70]); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("wrong password: %v, want ErrBadCredentials", err)
	}
}

// TestMemoryDB checks an in-memory server store is one database for every
// pooled connection, takes concurrent writes, and is not shared with another
// in-memory store.
func TestMemoryDB(t *testing.T) {
	ctx := context.Background()
	st, err := OpenServerStore(MemoryDB)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, err := st.CreateAccount(ctx, Account{Username: "orion"}, "pw")
	if err != nil {
		t.Fatal(err)
	}

	// More goroutines than one connection: each must see the account and
	// write its own session.
	var wg sync.WaitGroup
	tokens := make([]string, 16)
	errs := make([]error, 16)
	for i := range tokens {
		wg.Go(func() {
			if _, err := st.Authenticate(ctx, "orion", "pw"); err != nil {
				errs[i] = err
				return
			}
			tokens[i], errs[i] = st.CreateSession(ctx, id, "agent", time.Now(), time.Hour)
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
		if _, err := st.SessionAccount(ctx, tokens[i], time.Now()); err != nil {
			t.Errorf("session %d: %v", i, err)
		}
	}

	other, err := OpenServerStore(MemoryDB)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Authenticate(ctx, "orion", "pw"); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("second in-memory store sees the first's account: %v", err)
	}
}

// TestSessionTokenNotStored checks only the token's hash is kept.
func TestSessionTokenNotStored(t *testing.T) {
	ctx := context.Background()
	st, err := OpenServerStore(filepath.Join(t.TempDir(), "fh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, err := st.CreateAccount(ctx, Account{Username: "orion"}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	token, err := st.CreateSession(ctx, id, "agent", time.Now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	conn, err := st.pool.Take(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer st.pool.Put(conn)
	rows := 0
	err = sqlitex.Execute(conn, `SELECT * FROM session`, &sqlitex.ExecOptions{
		ResultFunc: func(stmt *sqlite.Stmt) error {
			rows++
			for i := range stmt.ColumnCount() {
				if strings.Contains(stmt.ColumnText(i), token) {
					t.Errorf("column %s holds the token", stmt.ColumnName(i))
				}
			}
			want := sha256.Sum256([]byte(token))
			got := make([]byte, stmt.ColumnLen(0))
			stmt.ColumnBytes(0, got)
			if string(got) != string(want[:]) {
				t.Error("token_hash is not the token's SHA-256")
			}
			return nil
		},
	})
	if err != nil || rows != 1 {
		t.Fatalf("sessions: %d rows, %v", rows, err)
	}
}
