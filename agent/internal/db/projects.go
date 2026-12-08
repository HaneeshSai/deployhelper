package db

import (
	"database/sql"
	"errors"
)

// Project is one repository checkout that holds several deployable parts: a monorepo with a
// backend and frontends in folders of their own. It owns what the parts share (the git
// checkout, access to the repository, the install step and the webhook); each part is an App
// with ProjectID set, built and run in its own folder inside the checkout.
type Project struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	RepoURL       string `json:"repoUrl"`
	Branch        string `json:"branch"`
	Workdir       string `json:"workdir"`
	InstallCmd    string `json:"installCmd"`
	AccessMethod  string `json:"accessMethod"`
	AccessUser    string `json:"accessUser"`
	AccessToken   string `json:"-"`
	HasToken      bool   `json:"hasToken"`
	WebhookSecret string `json:"webhookSecret,omitempty"`
	// OwnsFolder is true when deployhelper made the checkout folder (it didn't exist or was
	// empty), so deleting the project deletes the folder. A folder that was already there stays.
	OwnsFolder bool   `json:"ownsFolder"`
	CreatedAt  string `json:"createdAt"`
}

// Part kinds.
const (
	KindBackend  = "backend"  // runs as a service on a port
	KindFrontend = "frontend" // built files served by Caddy
	KindBuild    = "build"    // only built (a shared library the others need), never served
)

func (d *DB) migrateProjects() error {
	if _, err := d.Exec(`
	CREATE TABLE IF NOT EXISTS projects (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL UNIQUE,
		repo_url TEXT NOT NULL,
		branch TEXT NOT NULL DEFAULT 'main',
		workdir TEXT NOT NULL,
		install_cmd TEXT NOT NULL DEFAULT '',
		access_method TEXT NOT NULL DEFAULT 'none',
		access_user TEXT NOT NULL DEFAULT '',
		access_token TEXT NOT NULL DEFAULT '',
		webhook_secret TEXT NOT NULL,
		owns_folder INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`); err != nil {
		return err
	}
	for _, c := range []struct{ column, decl string }{
		{"project_id", "TEXT NOT NULL DEFAULT ''"},
		{"subdir", "TEXT NOT NULL DEFAULT ''"},
		{"kind", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := d.addColumnIfMissing("apps", c.column, c.decl); err != nil {
			return err
		}
	}
	return nil
}

const projectColumns = `id, name, repo_url, branch, workdir, install_cmd, access_method, access_user, access_token, webhook_secret, owns_folder, created_at`

func scanProject(row rowScanner) (*Project, error) {
	var p Project
	var owns int
	if err := row.Scan(&p.ID, &p.Name, &p.RepoURL, &p.Branch, &p.Workdir, &p.InstallCmd, &p.AccessMethod,
		&p.AccessUser, &p.AccessToken, &p.WebhookSecret, &owns, &p.CreatedAt); err != nil {
		return nil, err
	}
	p.OwnsFolder = owns != 0
	p.HasToken = p.AccessToken != ""
	return &p, nil
}

func (d *DB) CreateProject(p *Project) error {
	if p.AccessMethod == "" {
		p.AccessMethod = "none"
	}
	owns := 0
	if p.OwnsFolder {
		owns = 1
	}
	_, err := d.Exec(`INSERT INTO projects (`+projectColumns[:len(projectColumns)-len(", created_at")]+`) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.Name, p.RepoURL, p.Branch, p.Workdir, p.InstallCmd, p.AccessMethod, p.AccessUser, p.AccessToken, p.WebhookSecret, owns)
	p.HasToken = p.AccessToken != ""
	return err
}

func (d *DB) GetProject(id string) (*Project, error) {
	return scanProject(d.QueryRow(`SELECT `+projectColumns+` FROM projects WHERE id = ?`, id))
}

func (d *DB) GetProjectByName(name string) (*Project, error) {
	return scanProject(d.QueryRow(`SELECT `+projectColumns+` FROM projects WHERE name = ?`, name))
}

func (d *DB) ListProjects() ([]Project, error) {
	rows, err := d.Query(`SELECT ` + projectColumns + ` FROM projects ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// UpdateProject saves what can be edited after creation.
func (d *DB) UpdateProject(id, branch, installCmd string) error {
	_, err := d.Exec(`UPDATE projects SET branch = ?, install_cmd = ? WHERE id = ?`, branch, installCmd, id)
	if err == nil {
		_, err = d.Exec(`UPDATE apps SET branch = ? WHERE project_id = ?`, branch, id)
	}
	return err
}

// SetProjectAccess changes how the project's repository is read. A nil token keeps the stored one.
func (d *DB) SetProjectAccess(id, repoURL, method, user string, token *string) error {
	var err error
	if token == nil {
		_, err = d.Exec(`UPDATE projects SET repo_url = ?, access_method = ?, access_user = ? WHERE id = ?`, repoURL, method, user, id)
	} else {
		_, err = d.Exec(`UPDATE projects SET repo_url = ?, access_method = ?, access_user = ?, access_token = ? WHERE id = ?`, repoURL, method, user, *token, id)
	}
	if err == nil {
		_, err = d.Exec(`UPDATE apps SET repo_url = ?, access_method = ? WHERE project_id = ?`, repoURL, method, id)
	}
	return err
}

// ListParts returns a project's parts: shared libraries first (the others build on them),
// then backends, then frontends, each in the order they were added.
func (d *DB) ListParts(projectID string) ([]App, error) {
	rows, err := d.Query(`SELECT `+appColumns+` FROM apps WHERE project_id = ?
		ORDER BY CASE kind WHEN 'build' THEN 0 WHEN 'backend' THEN 1 ELSE 2 END, created_at, rowid`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []App{}
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// DeleteProject removes the project, its parts, and their deploy and webhook records, and
// returns the deploy log files that belonged to them so the caller can remove those too.
func (d *DB) DeleteProject(id string) ([]string, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	owners := `(SELECT id FROM apps WHERE project_id = ?) OR app_id = ?`
	logs, err := logPaths(tx, `SELECT log_path FROM deploy_logs WHERE app_id IN `+owners, id, id)
	if err != nil {
		return nil, err
	}
	for _, q := range []string{
		`DELETE FROM deploy_logs WHERE app_id IN ` + owners,
		`DELETE FROM webhook_deliveries WHERE app_id IN ` + owners,
	} {
		if _, err := tx.Exec(q, id, id); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`DELETE FROM apps WHERE project_id = ?`, id); err != nil {
		return nil, err
	}
	res, err := tx.Exec(`DELETE FROM projects WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, sql.ErrNoRows
	}
	return logs, tx.Commit()
}

// DeleteAppRecords removes an app's deploy history and webhook deliveries and returns its
// deploy log files.
func (d *DB) DeleteAppRecords(appID string) ([]string, error) {
	logs, err := logPaths(d, `SELECT log_path FROM deploy_logs WHERE app_id = ?`, appID)
	if err != nil {
		return nil, err
	}
	if _, err := d.Exec(`DELETE FROM deploy_logs WHERE app_id = ?`, appID); err != nil {
		return nil, err
	}
	_, err = d.Exec(`DELETE FROM webhook_deliveries WHERE app_id = ?`, appID)
	return logs, err
}

type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func logPaths(q querier, query string, args ...any) ([]string, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		if p != "" {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

// ErrNameTaken is returned when a project or app name is already in use.
var ErrNameTaken = errors.New("that name is already used by another project or app")

// NameTaken reports whether name is used by a project or an app.
func (d *DB) NameTaken(name string) (bool, error) {
	var n int
	err := d.QueryRow(`SELECT (SELECT COUNT(*) FROM projects WHERE name = ?) + (SELECT COUNT(*) FROM apps WHERE name = ?)`, name, name).Scan(&n)
	return n > 0, err
}
