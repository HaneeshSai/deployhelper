// Package ownerauth is the lightweight login: one owner password, hashed in the
// agent's own SQLite database, with browser sessions next to it. It needs no
// Postgres, which is what makes it the default for a single-server install.
package ownerauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	// Only for passwords chosen from now on; a shorter one set earlier still signs in.
	MinPassword = 12
	// bcrypt only reads the first 72 bytes, so longer ones are refused rather
	// than silently truncated.
	MaxPassword = 72

	SessionTTL = 30 * 24 * time.Hour
)

var (
	ErrWeak       = fmt.Errorf("the password must be %d to %d characters", MinPassword, MaxPassword)
	ErrNotSet     = errors.New("no password has been set yet")
	ErrBadLogin   = errors.New("incorrect password")
	ErrBadToken   = errors.New("that setup code is wrong")
	ErrAlreadySet = errors.New("a password is already set; sign in instead")
)

type Store struct {
	db   *sql.DB
	dir  string // where the one-time setup code lives
	dumb []byte // compared against when nothing is set, so timing doesn't leak that
}

// Open prepares the tables in the agent's SQLite database. dataDir is where the
// one-time setup code file is kept.
func Open(db *sql.DB, dataDir string) (*Store, error) {
	_, err := db.Exec(`
	CREATE TABLE IF NOT EXISTS owner (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		password_hash TEXT NOT NULL,
		updated_at TEXT NOT NULL DEFAULT (datetime('now'))
	);
	CREATE TABLE IF NOT EXISTS owner_sessions (
		token_hash BLOB PRIMARY KEY,
		expires_at TEXT NOT NULL
	);`)
	if err != nil {
		return nil, err
	}
	d, err := bcrypt.GenerateFromPassword([]byte("deployhelper-dummy"), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, dir: dataDir, dumb: d}, nil
}

// ValidPassword reports whether pw is acceptable as the owner password.
func ValidPassword(pw string) error {
	if len(pw) < MinPassword || len(pw) > MaxPassword {
		return ErrWeak
	}
	return nil
}

// Configured reports whether an owner password exists.
func (s *Store) Configured(ctx context.Context) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM owner`).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// Set stores (or replaces) the password and signs every browser out, so a reset
// also kicks out anyone who had the old one.
func (s *Store) Set(ctx context.Context, pw string) error {
	if err := ValidPassword(pw); err != nil {
		return err
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO owner (id, password_hash) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET password_hash = excluded.password_hash, updated_at = datetime('now')`, string(h)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM owner_sessions`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.ClearSetupCode()
	return nil
}

// SetIfUnset stores the password only when none exists, atomically, so two
// simultaneous first-time setups can't both succeed (the second one would
// otherwise silently replace the first's password). It returns ErrAlreadySet if
// someone got there first.
func (s *Store) SetIfUnset(ctx context.Context, pw string) error {
	if err := ValidPassword(pw); err != nil {
		return err
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO owner (id, password_hash) VALUES (1, ?)`, string(h))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAlreadySet
	}
	s.ClearSetupCode()
	return nil
}

// Check verifies a password without starting a session.
func (s *Store) Check(ctx context.Context, pw string) error {
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM owner WHERE id = 1`).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword(s.dumb, []byte(pw))
		return ErrNotSet
	}
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) != nil {
		return ErrBadLogin
	}
	return nil
}

func hashToken(t string) []byte {
	sum := sha256.Sum256([]byte(t))
	return sum[:]
}

// NewSession returns a fresh session token (to be put in a cookie) and its expiry.
func (s *Store) NewSession(ctx context.Context) (string, time.Time, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().Add(SessionTTL)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO owner_sessions (token_hash, expires_at) VALUES (?, ?)`,
		hashToken(token), expires.UTC().Format(time.RFC3339)); err != nil {
		return "", time.Time{}, err
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM owner_sessions WHERE expires_at <= ?`, time.Now().UTC().Format(time.RFC3339))
	return token, expires, nil
}

// ValidSession reports whether token is a live session.
func (s *Store) ValidSession(ctx context.Context, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM owner_sessions WHERE token_hash = ? AND expires_at > ?`,
		hashToken(token), time.Now().UTC().Format(time.RFC3339)).Scan(&n)
	return n > 0, err
}

func (s *Store) EndSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM owner_sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

// ---- the one-time setup code ----
//
// While no password exists and the panel is reachable from other machines,
// whoever opens the page first could claim it. So that case needs a code that
// is only written to the agent's log and to a 0600 file in the data folder.

func (s *Store) codePath() string { return filepath.Join(s.dir, "setup-code") }

// SetupCode returns the current code, creating it if needed. Empty once a
// password exists.
func (s *Store) SetupCode(ctx context.Context) (string, error) {
	if ok, err := s.Configured(ctx); err != nil || ok {
		return "", err
	}
	if b, err := os.ReadFile(s.codePath()); err == nil && len(b) >= 16 {
		return string(b), nil
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	code := base64.RawURLEncoding.EncodeToString(raw)
	if err := os.WriteFile(s.codePath(), []byte(code), 0o600); err != nil {
		return "", err
	}
	return code, nil
}

// CheckSetupCode compares in constant time.
func (s *Store) CheckSetupCode(ctx context.Context, given string) error {
	want, err := s.SetupCode(ctx)
	if err != nil {
		return err
	}
	if want == "" || subtle.ConstantTimeCompare([]byte(want), []byte(given)) != 1 {
		return ErrBadToken
	}
	return nil
}

func (s *Store) ClearSetupCode() { _ = os.Remove(s.codePath()) }
