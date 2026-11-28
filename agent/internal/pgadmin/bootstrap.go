package pgadmin

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"deployhelper/agent/internal/privileged"
)

const hbaMarker = "# deployhelper (managed)"

// BootstrapOptions controls how the bootstrap reaches PostgreSQL. The zero
// value is right for a server install: as root, run psql as the "postgres" OS
// user over the local socket.
type BootstrapOptions struct {
	// OSUser is the account that owns the cluster. Defaults to "postgres".
	OSUser string
	// SudoPassword lets a non-root agent do the same through sudo.
	SudoPassword string
	// AsSelf runs everything as the current user instead, for clusters you
	// own yourself (development, tests).
	AsSelf bool
	// Env adds PGHOST/PGPORT/PGUSER/... for psql on non-default clusters.
	Env []string
	// Host is what apps should use to reach the server. Defaults to 127.0.0.1.
	Host string
}

// run executes a command with the privileges the options call for, feeding it
// stdin. Passwords for SQL travel on stdin so they never appear in `ps`.
func (o BootstrapOptions) run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	var cmd *exec.Cmd
	if o.AsSelf {
		cmd = exec.CommandContext(ctx, name, args...)
		cmd.Stdin = strings.NewReader(stdin)
	} else {
		asUser := o.OSUser
		if asUser == "" {
			asUser = "postgres"
		}
		var err error
		cmd, err = privileged.Command(ctx, privileged.Options{AsUser: asUser, Password: o.SudoPassword},
			strings.NewReader(stdin), name, args...)
		if err != nil {
			return "", err
		}
	}
	cmd.Dir = "/"
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(cmd.Env, o.Env...)

	out, err := cmd.CombinedOutput()
	if err != nil {
		if privileged.IsBadPassword(string(out)) {
			return "", privileged.ErrBadPassword
		}
		return "", fmt.Errorf("%s: %s", name, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func (o BootstrapOptions) psql(ctx context.Context, script string) (string, error) {
	return o.run(ctx, script, "psql", "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-d", "postgres")
}

// Bootstrap creates (or re-keys) the deployhelper_admin superuser and the
// dh_apps group role, makes pg_hba.conf accept their password logins over
// loopback, and returns the admin connection URL. It is safe to run again.
func Bootstrap(ctx context.Context, opt BootstrapOptions) (string, error) {
	host := opt.Host
	if host == "" {
		host = "127.0.0.1"
	}
	password, err := randomPassword()
	if err != nil {
		return "", err
	}

	info, err := opt.psql(ctx, "SELECT current_setting('hba_file') || '|' || current_setting('port');")
	if err != nil {
		return "", err
	}
	hbaPath, port, ok := strings.Cut(info, "|")
	if !ok {
		return "", fmt.Errorf("unexpected reply from postgres: %q", info)
	}

	script := `SET password_encryption = 'scram-sha-256';
DO $$ BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '` + AppsGroup + `') THEN
    CREATE ROLE ` + AppsGroup + ` NOLOGIN;
  END IF;
  IF EXISTS (SELECT FROM pg_roles WHERE rolname = '` + AdminRole + `') THEN
    ALTER ROLE ` + AdminRole + ` WITH LOGIN SUPERUSER PASSWORD ` + literal(password) + `;
  ELSE
    CREATE ROLE ` + AdminRole + ` LOGIN SUPERUSER PASSWORD ` + literal(password) + `;
  END IF;
END $$;`
	if _, err := opt.psql(ctx, script); err != nil {
		return "", err
	}

	if err := opt.ensureHBA(ctx, hbaPath); err != nil {
		return "", err
	}
	if _, err := opt.psql(ctx, "SELECT pg_reload_conf();"); err != nil {
		return "", err
	}

	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(AdminRole, password),
		Host:     net.JoinHostPort(host, port),
		Path:     "/postgres",
		RawQuery: "sslmode=disable",
	}
	// The reload is asynchronous, so give the new rules a moment to apply.
	var lastErr error
	for i := 0; i < 10; i++ {
		m, err := New(u.String(), nil, nil)
		if err != nil {
			return "", err
		}
		if _, lastErr = m.Status(ctx); lastErr == nil {
			return u.String(), nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	return "", fmt.Errorf("created the admin role but could not log in with it: %w", lastErr)
}

// ensureHBA prepends password rules for the admin and app roles. It edits the
// file as the cluster's own OS user and rewrites it in place, so it keeps that
// user's ownership and mode; a root-owned copy would stop PostgreSQL reading it.
func (o BootstrapOptions) ensureHBA(ctx context.Context, path string) error {
	current, err := o.run(ctx, "", "cat", path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if strings.Contains(current, hbaMarker) {
		return nil
	}
	if _, err := o.run(ctx, current+"\n", "tee", path+".deployhelper.bak"); err != nil {
		return fmt.Errorf("back up %s: %w", path, err)
	}
	block := hbaMarker + "\n" +
		"host all " + AdminRole + " 127.0.0.1/32 scram-sha-256\n" +
		"host all " + AdminRole + " ::1/128 scram-sha-256\n" +
		"host all +" + AppsGroup + " 127.0.0.1/32 scram-sha-256\n" +
		"host all +" + AppsGroup + " ::1/128 scram-sha-256\n" +
		"# end deployhelper\n"
	if _, err := o.run(ctx, block+current+"\n", "tee", path); err != nil {
		return fmt.Errorf("update %s: %w", path, err)
	}
	return nil
}
