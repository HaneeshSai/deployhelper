package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// A database created before repository access existed must upgrade in place.
func TestOpenUpgradesAnOldAppsTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")

	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE apps (
		id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, repo_url TEXT NOT NULL,
		branch TEXT NOT NULL DEFAULT 'main', runtime TEXT NOT NULL, workdir TEXT NOT NULL,
		install_cmd TEXT NOT NULL DEFAULT '', build_cmd TEXT NOT NULL DEFAULT '', start_cmd TEXT NOT NULL,
		port INTEGER NOT NULL DEFAULT 0, domain TEXT NOT NULL DEFAULT '', env_json TEXT NOT NULL DEFAULT '{}',
		webhook_secret TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (datetime('now')));
		INSERT INTO apps (id, name, repo_url, runtime, workdir, start_cmd, webhook_secret)
		VALUES ('a1', 'legacy', 'https://github.com/a/b', 'node', '/srv/apps/legacy', 'npm start', 's')`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	d, err := Open(path)
	if err != nil {
		t.Fatalf("open old database: %v", err)
	}
	defer d.Close()
	a, err := d.GetApp("a1")
	if err != nil {
		t.Fatal(err)
	}
	if a.AccessMethod != "none" || a.HasToken || a.Workdir != "/srv/apps/legacy" {
		t.Errorf("legacy app after upgrade: %+v", a)
	}

	// Opening again is a no-op, and the token is stored but flagged, not exposed.
	d.Close()
	d, err = Open(path)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	tok := "secret"
	if err := d.SetAppAccess("a1", "https://github.com/a/b.git", "token", "bot", &tok); err != nil {
		t.Fatal(err)
	}
	if a, _ := d.GetApp("a1"); !a.HasToken || a.AccessToken != "secret" || a.AccessUser != "bot" {
		t.Errorf("after setting a token: %+v", a)
	}
	if err := d.SetAppAccess("a1", "x", "token", "bot", nil); err != nil {
		t.Fatal(err)
	}
	if a, _ := d.GetApp("a1"); a.AccessToken != "secret" {
		t.Error("a nil token must keep the stored one")
	}
}
