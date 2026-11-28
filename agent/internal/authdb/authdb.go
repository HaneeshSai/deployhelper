// Package authdb stores accounts and login sessions in Postgres. It is kept
// separate from the SQLite store, which holds per-server agent state.
package authdb

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrEmailTaken   = errors.New("email already registered")
	ErrSignupClosed = errors.New("sign-ups are closed")
)

// Profile is the optional detail collected at sign-up.
type Profile struct {
	FirstName      string `json:"firstName"`
	LastName       string `json:"lastName"`
	Phone          string `json:"phone"`
	Country        string `json:"country"`
	AccountType    string `json:"accountType"` // personal | company
	CompanyName    string `json:"companyName"`
	JobTitle       string `json:"jobTitle"`
	CompanySize    string `json:"companySize"`
	CompanyWebsite string `json:"companyWebsite"`
	UseCase        string `json:"useCase"`
	ReferralSource string `json:"referralSource"`
	MarketingOptIn bool   `json:"marketingOptIn"`
}

type User struct {
	ID           string `json:"id"`
	Email        string `json:"email"`
	PasswordHash string `json:"-"`
	Profile
}

type Store struct {
	pool *pgxpool.Pool
}

func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("connect postgres: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	s := &Store{pool: pool}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
	CREATE TABLE IF NOT EXISTS users (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		email text NOT NULL,
		password_hash text NOT NULL,
		created_at timestamptz NOT NULL DEFAULT now()
	);
	CREATE UNIQUE INDEX IF NOT EXISTS users_email_key ON users (email);

	ALTER TABLE users
		ADD COLUMN IF NOT EXISTS first_name text NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS last_name text NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS phone text NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS country text NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS account_type text NOT NULL DEFAULT 'personal',
		ADD COLUMN IF NOT EXISTS company_name text NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS job_title text NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS company_size text NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS company_website text NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS use_case text NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS referral_source text NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS marketing_opt_in boolean NOT NULL DEFAULT false;

	CREATE TABLE IF NOT EXISTS sessions (
		token_hash bytea PRIMARY KEY,
		user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		expires_at timestamptz NOT NULL,
		created_at timestamptz NOT NULL DEFAULT now()
	);
	CREATE INDEX IF NOT EXISTS sessions_expires_at_idx ON sessions (expires_at);
	`)
	return err
}

// signupLock serialises account creation so "first account only" can't be
// raced by two simultaneous requests.
const signupLock = 727001

// CreateUser inserts an account and fills in u.ID. Unless allowMore is set it
// only succeeds when no account exists yet. u.Email must already be normalised.
func (s *Store) CreateUser(ctx context.Context, u *User, allowMore bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, signupLock); err != nil {
		return err
	}
	if !allowMore {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrSignupClosed
		}
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO users (email, password_hash, first_name, last_name, phone, country,
			account_type, company_name, job_title, company_size, company_website,
			use_case, referral_source, marketing_opt_in)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING id`,
		u.Email, u.PasswordHash, u.FirstName, u.LastName, u.Phone, u.Country,
		u.AccountType, u.CompanyName, u.JobTitle, u.CompanySize, u.CompanyWebsite,
		u.UseCase, u.ReferralSource, u.MarketingOptIn).Scan(&u.ID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrEmailTaken
		}
		return err
	}
	return tx.Commit(ctx)
}

// userColumns lists the users columns in scanUser order, optionally qualified.
func userColumns(prefix string) string {
	cols := []string{"id", "email", "password_hash", "first_name", "last_name", "phone", "country",
		"account_type", "company_name", "job_title", "company_size", "company_website",
		"use_case", "referral_source", "marketing_opt_in"}
	for i, c := range cols {
		cols[i] = prefix + c
	}
	return strings.Join(cols, ", ")
}

func scanUser(row pgx.Row) (*User, error) {
	u := &User{}
	err := row.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.FirstName, &u.LastName, &u.Phone, &u.Country,
		&u.AccountType, &u.CompanyName, &u.JobTitle, &u.CompanySize, &u.CompanyWebsite,
		&u.UseCase, &u.ReferralSource, &u.MarketingOptIn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

// UserByEmail returns (nil, nil) when there is no such account.
func (s *Store) UserByEmail(ctx context.Context, email string) (*User, error) {
	return scanUser(s.pool.QueryRow(ctx,
		`SELECT `+userColumns("")+` FROM users WHERE email = $1`, email))
}

func (s *Store) CreateSession(ctx context.Context, userID string, tokenHash []byte, expires time.Time) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`,
		tokenHash, userID, expires)
	return err
}

// UserBySession returns (nil, nil) for unknown or expired sessions.
func (s *Store) UserBySession(ctx context.Context, tokenHash []byte) (*User, error) {
	return scanUser(s.pool.QueryRow(ctx,
		`SELECT `+userColumns("u.")+` FROM sessions s
		 JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = $1 AND s.expires_at > now()`, tokenHash))
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash)
	return err
}

func (s *Store) PurgeExpiredSessions(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`)
	return err
}
