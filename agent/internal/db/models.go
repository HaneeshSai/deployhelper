package db

import (
	"encoding/json"
	"time"
)

// SiteConfig is how an app is published through Caddy.
type SiteConfig struct {
	Mode      string   `json:"mode"`      // "" (not published), proxy, static or combined
	Domains   []string `json:"domains"`   // as entered, without the www. twins
	WWW       bool     `json:"www"`       // also serve www.<domain>
	StaticDir string   `json:"staticDir"` // folder of built files, relative to the checkout
	SPA       bool     `json:"spa"`       // send unknown paths to /index.html
	APIPrefix string   `json:"apiPrefix"` // combined: e.g. /api
	APIApp    string   `json:"apiApp"`    // combined: id of the backend app, if it's one of ours
	APIPort   int      `json:"apiPort"`   // combined: the backend's port when APIApp is empty
}

type App struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	RepoURL       string            `json:"repoUrl"`
	Branch        string            `json:"branch"`
	Runtime       string            `json:"runtime"`
	Workdir       string            `json:"workdir"`
	InstallCmd    string            `json:"installCmd"`
	BuildCmd      string            `json:"buildCmd"`
	StartCmd      string            `json:"startCmd"`
	Port          int               `json:"port"`
	Domain        string            `json:"domain"`
	Env           map[string]string `json:"env"`
	WebhookSecret string            `json:"webhookSecret,omitempty"`
	CreatedAt     string            `json:"createdAt"`

	// How the agent authenticates to the repository: none, ssh or token. The
	// token itself is never sent to the browser.
	Site SiteConfig `json:"site"`

	AccessMethod string `json:"accessMethod"`
	AccessUser   string `json:"accessUser"`
	AccessToken  string `json:"-"`
	HasToken     bool   `json:"hasToken"`
}

type DeployLog struct {
	ID         string  `json:"id"`
	AppID      string  `json:"appId"`
	JobID      string  `json:"jobId"`
	Trigger    string  `json:"trigger"`
	Status     string  `json:"status"`
	StartedAt  string  `json:"startedAt"`
	FinishedAt *string `json:"finishedAt"`
	LogPath    string  `json:"logPath"`
}

const appColumns = `id, name, repo_url, branch, runtime, workdir, install_cmd, build_cmd, start_cmd, port, domain, env_json, webhook_secret, created_at, access_method, access_user, access_token, site_json`

type rowScanner interface{ Scan(dest ...any) error }

func scanApp(row rowScanner) (*App, error) {
	var a App
	var envJSON, siteJSON string
	if err := row.Scan(&a.ID, &a.Name, &a.RepoURL, &a.Branch, &a.Runtime, &a.Workdir, &a.InstallCmd, &a.BuildCmd,
		&a.StartCmd, &a.Port, &a.Domain, &envJSON, &a.WebhookSecret, &a.CreatedAt,
		&a.AccessMethod, &a.AccessUser, &a.AccessToken, &siteJSON); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(envJSON), &a.Env)
	if a.Env == nil {
		a.Env = map[string]string{}
	}
	if siteJSON != "" {
		_ = json.Unmarshal([]byte(siteJSON), &a.Site)
	}
	if a.Site.Domains == nil {
		a.Site.Domains = []string{}
	}
	a.HasToken = a.AccessToken != ""
	return &a, nil
}

func (d *DB) CreateApp(a *App) error {
	envJSON, err := json.Marshal(a.Env)
	if err != nil {
		return err
	}
	if a.AccessMethod == "" {
		a.AccessMethod = "none"
	}
	_, err = d.Exec(`INSERT INTO apps (id, name, repo_url, branch, runtime, workdir, install_cmd, build_cmd, start_cmd, port, domain, env_json, webhook_secret, access_method, access_user, access_token)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Name, a.RepoURL, a.Branch, a.Runtime, a.Workdir, a.InstallCmd, a.BuildCmd, a.StartCmd, a.Port, a.Domain,
		string(envJSON), a.WebhookSecret, a.AccessMethod, a.AccessUser, a.AccessToken)
	a.HasToken = a.AccessToken != ""
	return err
}

func (d *DB) ListApps() ([]App, error) {
	rows, err := d.Query(`SELECT ` + appColumns + ` FROM apps ORDER BY created_at DESC`)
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

func (d *DB) GetApp(id string) (*App, error) {
	return scanApp(d.QueryRow(`SELECT `+appColumns+` FROM apps WHERE id = ?`, id))
}

func (d *DB) GetAppByName(name string) (*App, error) {
	return scanApp(d.QueryRow(`SELECT `+appColumns+` FROM apps WHERE name = ?`, name))
}

// SetAppSite stores how the app is published and keeps the app's display
// domain (shown on cards and lists) in step with it.
func (d *DB) SetAppSite(id string, site SiteConfig) error {
	b, err := json.Marshal(site)
	if err != nil {
		return err
	}
	display := ""
	if site.Mode != "" && len(site.Domains) > 0 {
		display = site.Domains[0]
	}
	_, err = d.Exec(`UPDATE apps SET site_json = ?, domain = ? WHERE id = ?`, string(b), display, id)
	return err
}

// AppSettings are the fields of an app that can be edited after creation.
type AppSettings struct {
	Branch, Runtime, InstallCmd, BuildCmd, StartCmd string
	Port                                            int
}

func (d *DB) UpdateAppSettings(id string, v AppSettings) error {
	_, err := d.Exec(`UPDATE apps SET branch = ?, runtime = ?, install_cmd = ?, build_cmd = ?, start_cmd = ?, port = ? WHERE id = ?`,
		v.Branch, v.Runtime, v.InstallCmd, v.BuildCmd, v.StartCmd, v.Port, id)
	return err
}

func (d *DB) SetAppEnv(id string, env map[string]string) error {
	b, err := json.Marshal(env)
	if err != nil {
		return err
	}
	_, err = d.Exec(`UPDATE apps SET env_json = ? WHERE id = ?`, string(b), id)
	return err
}

// SetAppAccess updates the repository URL and how the agent authenticates to
// it. A nil token keeps the stored one.
func (d *DB) SetAppAccess(id, repoURL, method, user string, token *string) error {
	if token == nil {
		_, err := d.Exec(`UPDATE apps SET repo_url = ?, access_method = ?, access_user = ? WHERE id = ?`, repoURL, method, user, id)
		return err
	}
	_, err := d.Exec(`UPDATE apps SET repo_url = ?, access_method = ?, access_user = ?, access_token = ? WHERE id = ?`,
		repoURL, method, user, *token, id)
	return err
}

func (d *DB) DeleteApp(id string) error {
	_, err := d.Exec(`DELETE FROM apps WHERE id = ?`, id)
	return err
}

func (d *DB) CreateDeployLog(l *DeployLog) error {
	_, err := d.Exec(`INSERT INTO deploy_logs (id, app_id, job_id, trigger, status, log_path) VALUES (?,?,?,?,?,?)`,
		l.ID, l.AppID, l.JobID, l.Trigger, l.Status, l.LogPath)
	return err
}

func (d *DB) FinishDeployLog(id, status string) error {
	_, err := d.Exec(`UPDATE deploy_logs SET status = ?, finished_at = ? WHERE id = ?`, status, time.Now().UTC().Format(time.RFC3339), id)
	return err
}

func (d *DB) ListDeployLogs(appID string) ([]DeployLog, error) {
	rows, err := d.Query(`SELECT id, app_id, job_id, trigger, status, started_at, finished_at, log_path FROM deploy_logs WHERE app_id = ? ORDER BY started_at DESC LIMIT 50`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DeployLog{}
	for rows.Next() {
		var l DeployLog
		if err := rows.Scan(&l.ID, &l.AppID, &l.JobID, &l.Trigger, &l.Status, &l.StartedAt, &l.FinishedAt, &l.LogPath); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
