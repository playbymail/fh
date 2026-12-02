package serverdb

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

// roleNames returns the account's server roles as the audit log notes them.
func roleNames(a Account) string {
	var roles []string
	if a.Administrator {
		roles = append(roles, "administrator")
	}
	if a.Gamemaster {
		roles = append(roles, "gamemaster")
	}
	if len(roles) == 0 {
		return "account holder"
	}
	return strings.Join(roles, ", ")
}

// CreateAccount adds an account with the given password and returns its ID.
// The username must be unique compared without case; a taken username gives
// cerrs.ErrExists. DisplayName defaults to the username. by is the account
// that creates it, or NoAccount for the command line; the audit log records
// it.
func (s *DB) CreateAccount(ctx context.Context, by int64, a Account, password string) (id int64, err error) {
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
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return 0, err
	}
	defer endFn(&err)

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
	id = conn.LastInsertRowID()
	if err = recordAudit(conn, AuditEvent{Action: AuditAccountCreated, ActorID: by, AccountID: id, Detail: roleNames(a)}); err != nil {
		return 0, err
	}
	return id, nil
}

// SetAccountDisabled disables or re-enables an account. A disabled account
// cannot sign in, and its sessions are refused. by is the account that does
// it; the audit log records a change, and an account already in the state
// asked for is left as it is.
func (s *DB) SetAccountDisabled(ctx context.Context, by, id int64, disabled bool) (err error) {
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

	err = sqlitex.Execute(conn, `UPDATE account SET disabled = ?1 WHERE id = ?2 AND disabled <> ?1`,
		&sqlitex.ExecOptions{Args: []any{disabled, id}})
	if err != nil || conn.Changes() == 0 {
		return err
	}
	action := AuditAccountReactivated
	if disabled {
		action = AuditAccountDisabled
	}
	return recordAudit(conn, AuditEvent{Action: action, ActorID: by, AccountID: id})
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
func (s *DB) FindAccount(ctx context.Context, login string) (*Account, error) {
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
// ErrBadCredentials, and the audit log records it with its reason and, when
// the username is an account's, the account. The username a visitor typed is
// not recorded when no account has it: it is as likely to be a password.
func (s *DB) Authenticate(ctx context.Context, username, password string) (*Account, error) {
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
	failure := AuditEvent{Action: AuditSignInFailed}
	switch {
	case len(password) > MaxPasswordBytes || bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil:
		failure.Detail = "wrong password"
	case acct != nil && acct.Disabled:
		failure.Detail = "account disabled"
	}
	if acct == nil {
		failure.Detail = "unknown username"
	} else {
		failure.AccountID = acct.ID
	}
	if failure.Detail == "" {
		return acct, nil
	}
	if err := recordAudit(conn, failure); err != nil {
		return nil, err
	}
	return nil, ErrBadCredentials
}

// hashToken returns what the session table stores for a session token.
func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// CreateSession starts a session for the account, created at now and
// expiring after ttl, and returns its token. Only the token's hash is stored.
// It also deletes sessions that have expired.
func (s *DB) CreateSession(ctx context.Context, accountID int64, userAgent string, now time.Time, ttl time.Duration) (string, error) {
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
func (s *DB) SessionAccount(ctx context.Context, token string, now time.Time) (*Account, error) {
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
func (s *DB) DeleteSession(ctx context.Context, token string) error {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	return sqlitex.Execute(conn, `DELETE FROM session WHERE token_hash = ?`,
		&sqlitex.ExecOptions{Args: []any{hashToken(token)}})
}
