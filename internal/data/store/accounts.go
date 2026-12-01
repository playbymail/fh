package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
	"golang.org/x/crypto/bcrypt"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// Errors returned by the account and session methods.
const (
	// ErrBadCredentials is the one answer to a failed sign-in, whether the
	// username is unknown, the password is wrong or the account is disabled.
	ErrBadCredentials = cerrs.Error("unknown username or wrong password")
	// ErrPasswordTooLong is returned for a password bcrypt cannot hash.
	ErrPasswordTooLong = cerrs.Error("a password can be at most 72 bytes")
	// ErrPasswordEmpty is returned for an empty password.
	ErrPasswordEmpty = cerrs.Error("a password is required")
	// ErrBadUsername is returned for an empty username or one with spaces.
	ErrBadUsername = cerrs.Error("a username is required and cannot contain spaces")
)

// MaxPasswordBytes is the longest password bcrypt accepts.
const MaxPasswordBytes = 72

// Account is a user of fh serve (#79). Every account is an account holder;
// Administrator and Gamemaster are the additive server-wide roles.
type Account struct {
	ID            int64
	Username      string
	DisplayName   string
	Email         string // optional
	Administrator bool
	Gamemaster    bool
	Disabled      bool
	CreatedAt     time.Time
}

// dbTime formats t the way the account and session tables store times.
func dbTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// HashPassword returns the bcrypt hash of password at bcrypt.MinCost, the
// cost the project chose (#79), or an error if bcrypt cannot hash it.
func HashPassword(password string) (string, error) {
	if password == "" {
		return "", ErrPasswordEmpty
	}
	if len(password) > MaxPasswordBytes {
		return "", ErrPasswordTooLong
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

// dummyHash is compared against when a username is unknown, so a sign-in
// for an unknown username costs as much as one for a known username.
var dummyHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("no such account"), bcrypt.MinCost)
	return h
})

// CreateAccount adds an account with the given password and returns its ID.
// The username must be unique compared without case; a taken username gives
// cerrs.ErrExists. DisplayName defaults to the username.
func (s *SQLiteStore) CreateAccount(ctx context.Context, a Account, password string) (int64, error) {
	a.Username = strings.TrimSpace(a.Username)
	if a.Username == "" || strings.ContainsFunc(a.Username, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }) {
		return 0, ErrBadUsername
	}
	if a.DisplayName == "" {
		a.DisplayName = a.Username
	}
	hash, err := HashPassword(password)
	if err != nil {
		return 0, err
	}

	conn, err := s.pool.Take(ctx)
	if err != nil {
		return 0, err
	}
	defer s.pool.Put(conn)

	err = sqlitex.Execute(conn, `
		INSERT INTO account (username, display_name, email, password_hash, administrator, gamemaster, disabled, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, &sqlitex.ExecOptions{Args: []any{
		a.Username, a.DisplayName, a.Email, hash, a.Administrator, a.Gamemaster, a.Disabled, dbTime(time.Now()),
	}})
	if sqlite.ErrCode(err) == sqlite.ResultConstraintUnique {
		return 0, fmt.Errorf("username %q: %w", a.Username, cerrs.ErrExists)
	}
	if err != nil {
		return 0, err
	}
	return conn.LastInsertRowID(), nil
}

// SetAccountDisabled disables or re-enables an account. A disabled account
// cannot sign in, and its sessions are refused.
func (s *SQLiteStore) SetAccountDisabled(ctx context.Context, id int64, disabled bool) error {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	return sqlitex.Execute(conn, `UPDATE account SET disabled = ? WHERE id = ?`,
		&sqlitex.ExecOptions{Args: []any{disabled, id}})
}

// accountColumns are the columns scanAccount reads, in order, from table a.
const accountColumns = `a.id, a.username, a.display_name, a.email, a.administrator, a.gamemaster, a.disabled, a.created_at`

// scanAccount reads the accountColumns of a result row.
func scanAccount(stmt *sqlite.Stmt) *Account {
	created, _ := time.Parse(time.RFC3339, stmt.ColumnText(7))
	return &Account{
		ID:            stmt.ColumnInt64(0),
		Username:      stmt.ColumnText(1),
		DisplayName:   stmt.ColumnText(2),
		Email:         stmt.ColumnText(3),
		Administrator: stmt.ColumnBool(4),
		Gamemaster:    stmt.ColumnBool(5),
		Disabled:      stmt.ColumnBool(6),
		CreatedAt:     created,
	}
}

// FindAccount returns the account whose email is login, if login contains
// "@", or whose username is login otherwise, both compared without case. No
// such account gives cerrs.ErrNotExist.
func (s *SQLiteStore) FindAccount(ctx context.Context, login string) (*Account, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)

	where := `a.username = ?`
	if strings.Contains(login, "@") {
		where = `a.email = ? COLLATE NOCASE`
	}
	var acct *Account
	err = sqlitex.Execute(conn, `SELECT `+accountColumns+` FROM account a WHERE `+where+` ORDER BY a.id LIMIT 1`,
		&sqlitex.ExecOptions{
			Args:       []any{strings.TrimSpace(login)},
			ResultFunc: func(stmt *sqlite.Stmt) error { acct = scanAccount(stmt); return nil },
		})
	if err != nil {
		return nil, err
	}
	if acct == nil {
		return nil, cerrs.ErrNotExist
	}
	return acct, nil
}

// Authenticate returns the account with the username, compared without case,
// if the password is its password and it is not disabled. Every failure is
// ErrBadCredentials.
func (s *SQLiteStore) Authenticate(ctx context.Context, username, password string) (*Account, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)

	var acct *Account
	var hash []byte
	err = sqlitex.Execute(conn, `SELECT `+accountColumns+`, a.password_hash FROM account a WHERE a.username = ?`,
		&sqlitex.ExecOptions{
			Args: []any{strings.TrimSpace(username)},
			ResultFunc: func(stmt *sqlite.Stmt) error {
				acct = scanAccount(stmt)
				hash = []byte(stmt.ColumnText(8))
				return nil
			},
		})
	if err != nil {
		return nil, err
	}
	if acct == nil {
		hash = dummyHash()
	}
	if len(password) > MaxPasswordBytes {
		return nil, ErrBadCredentials
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || acct == nil || acct.Disabled {
		return nil, ErrBadCredentials
	}
	return acct, nil
}

// hashToken returns what the session table stores for a session token.
func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// CreateSession starts a session for the account, created at now and
// expiring after ttl, and returns its token. Only the token's hash is stored.
// It also deletes sessions that have expired.
func (s *SQLiteStore) CreateSession(ctx context.Context, accountID int64, userAgent string, now time.Time, ttl time.Duration) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)

	conn, err := s.pool.Take(ctx)
	if err != nil {
		return "", err
	}
	defer s.pool.Put(conn)

	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return "", err
	}
	defer endFn(&err)
	if err = sqlitex.Execute(conn, `DELETE FROM session WHERE expires_at <= ?`,
		&sqlitex.ExecOptions{Args: []any{dbTime(now)}}); err != nil {
		return "", err
	}
	err = sqlitex.Execute(conn, `
		INSERT INTO session (token_hash, account_id, user_agent, created_at, last_seen_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`, &sqlitex.ExecOptions{Args: []any{
		hashToken(token), accountID, userAgent, dbTime(now), dbTime(now), dbTime(now.Add(ttl)),
	}})
	if err != nil {
		return "", err
	}
	return token, nil
}

// SessionAccount returns the account signed in with the session token, and
// records now as the session's last-seen time. An unknown, revoked or expired
// token, or one whose account is disabled, gives cerrs.ErrNotExist.
func (s *SQLiteStore) SessionAccount(ctx context.Context, token string, now time.Time) (*Account, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)

	var acct *Account
	err = sqlitex.Execute(conn, `
		SELECT `+accountColumns+` FROM session s JOIN account a ON a.id = s.account_id
		WHERE s.token_hash = ? AND s.expires_at > ? AND a.disabled = 0
	`, &sqlitex.ExecOptions{
		Args:       []any{hashToken(token), dbTime(now)},
		ResultFunc: func(stmt *sqlite.Stmt) error { acct = scanAccount(stmt); return nil },
	})
	if err != nil {
		return nil, err
	}
	if acct == nil {
		return nil, cerrs.ErrNotExist
	}
	// Record the last-seen time at most once a minute, not on every request.
	err = sqlitex.Execute(conn, `UPDATE session SET last_seen_at = ? WHERE token_hash = ? AND last_seen_at < ?`,
		&sqlitex.ExecOptions{Args: []any{dbTime(now), hashToken(token), dbTime(now.Add(-time.Minute))}})
	if err != nil {
		return nil, err
	}
	return acct, nil
}

// DeleteSession ends the session with the token. Ending one that does not
// exist is not an error.
func (s *SQLiteStore) DeleteSession(ctx context.Context, token string) error {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	return sqlitex.Execute(conn, `DELETE FROM session WHERE token_hash = ?`,
		&sqlitex.ExecOptions{Args: []any{hashToken(token)}})
}
