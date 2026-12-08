package db

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

type DB struct {
	*sql.DB
}

func Open(path string) (*DB, error) {
	conn, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	d := &DB{conn}
	if err := d.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return d, nil
}

func (d *DB) migrate() error {
	schema := `
	CREATE TABLE IF NOT EXISTS apps (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL UNIQUE,
		repo_url TEXT NOT NULL,
		branch TEXT NOT NULL DEFAULT 'main',
		runtime TEXT NOT NULL,
		workdir TEXT NOT NULL,
		install_cmd TEXT NOT NULL DEFAULT '',
		build_cmd TEXT NOT NULL DEFAULT '',
		start_cmd TEXT NOT NULL,
		port INTEGER NOT NULL DEFAULT 0,
		domain TEXT NOT NULL DEFAULT '',
		env_json TEXT NOT NULL DEFAULT '{}',
		webhook_secret TEXT NOT NULL,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS settings (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS custom_tools (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL UNIQUE,
		check_cmd TEXT NOT NULL DEFAULT '',
		install_cmd TEXT NOT NULL,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS deploy_logs (
		id TEXT PRIMARY KEY,
		app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
		job_id TEXT NOT NULL,
		trigger TEXT NOT NULL DEFAULT 'manual',
		status TEXT NOT NULL DEFAULT 'running',
		started_at TEXT NOT NULL DEFAULT (datetime('now')),
		finished_at TEXT,
		log_path TEXT NOT NULL DEFAULT ''
	);
	`
	if _, err := d.Exec(schema); err != nil {
		return err
	}
	if err := d.migrateWebhooks(); err != nil {
		return err
	}
	if err := d.migrateProjects(); err != nil {
		return err
	}
	for _, c := range []struct{ table, column, decl string }{
		{"apps", "access_method", "TEXT NOT NULL DEFAULT 'none'"},
		{"apps", "access_user", "TEXT NOT NULL DEFAULT ''"},
		{"apps", "access_token", "TEXT NOT NULL DEFAULT ''"},
		{"apps", "site_json", "TEXT NOT NULL DEFAULT ''"},
		{"apps", "adopt_json", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := d.addColumnIfMissing(c.table, c.column, c.decl); err != nil {
			return err
		}
	}
	return nil
}

// addColumnIfMissing upgrades databases created before a column existed;
// SQLite has no ADD COLUMN IF NOT EXISTS.
func (d *DB) addColumnIfMissing(table, column, decl string) error {
	rows, err := d.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	_, err = d.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + decl)
	return err
}
