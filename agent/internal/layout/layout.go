// Package layout defines where deployhelper keeps things on disk, and creates
// those folders with the right permissions.
//
//	<data>/                      0700  agent state (DEPLOYHELPER_DATA_DIR)
//	  deployhelper.db                  apps, settings, deploy history
//	  logs/<job>.log                   output of every install and deploy
//	  keys/<app-id>/id_ed25519         per-app deploy key (0600) and .pub
//	  ssh/known_hosts                  pinned git host keys
//	  bin/git-askpass                  helper that hands a token to git
//	  env/<app>.env                    the app's environment for systemd (0600)
//	  backups/Caddyfile-<time>         previous Caddyfiles, newest ten
//	  tmp/                             scratch space for validating configs
//	<apps>/                      0755  app checkouts (DEPLOYHELPER_APPS_DIR)
//	  <app-name>/repo/                 the git checkout; commands run here
//
// Secrets (keys, tokens) live under <data>, never under <apps>, so an app's own
// process can't read another app's deploy key.
package layout

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

type Paths struct {
	Data string
	Apps string
}

// New resolves both roots to absolute paths, because deploy scripts run from a
// different working directory.
func New(dataDir, appsDir string) (Paths, error) {
	data, err := filepath.Abs(dataDir)
	if err != nil {
		return Paths{}, err
	}
	apps, err := filepath.Abs(appsDir)
	if err != nil {
		return Paths{}, err
	}
	return Paths{Data: data, Apps: apps}, nil
}

// DefaultAppsDir is /srv/deployhelper/apps on a server (where the agent runs
// as root) and a folder inside the data dir for local development.
func DefaultAppsDir(dataDir string, root bool) string {
	if root {
		return "/srv/deployhelper/apps"
	}
	return filepath.Join(dataDir, "apps")
}

func (p Paths) Logs() string               { return filepath.Join(p.Data, "logs") }
func (p Paths) Keys() string               { return filepath.Join(p.Data, "keys") }
func (p Paths) SSH() string                { return filepath.Join(p.Data, "ssh") }
func (p Paths) Bin() string                { return filepath.Join(p.Data, "bin") }
func (p Paths) Backups() string            { return filepath.Join(p.Data, "backups") }
func (p Paths) Tmp() string                { return filepath.Join(p.Data, "tmp") }
func (p Paths) Env() string                { return filepath.Join(p.Data, "env") }
func (p Paths) EnvFile(name string) string { return filepath.Join(p.Env(), name+".env") }
func (p Paths) KnownHosts() string         { return filepath.Join(p.SSH(), "known_hosts") }
func (p Paths) AskPass() string            { return filepath.Join(p.Bin(), "git-askpass") }

func (p Paths) KeyDir(appID string) string  { return filepath.Join(p.Keys(), appID) }
func (p Paths) KeyPath(appID string) string { return filepath.Join(p.KeyDir(appID), "id_ed25519") }

func (p Paths) AppDir(name string) string  { return filepath.Join(p.Apps, name) }
func (p Paths) RepoDir(name string) string { return filepath.Join(p.AppDir(name), "repo") }

// Ensure creates the fixed folders. Everything holding secrets is 0700.
func (p Paths) Ensure() error {
	for _, d := range []struct {
		path string
		mode os.FileMode
	}{
		{p.Data, 0o700}, {p.Logs(), 0o700}, {p.Keys(), 0o700}, {p.SSH(), 0o700}, {p.Bin(), 0o700},
		{p.Backups(), 0o700}, {p.Tmp(), 0o700}, {p.Env(), 0o700},
		{p.Apps, 0o755},
	} {
		if err := os.MkdirAll(d.path, d.mode); err != nil {
			return fmt.Errorf("create %s: %w", d.path, err)
		}
		// MkdirAll leaves an existing folder's mode alone, so tighten it.
		if d.mode == 0o700 {
			if err := os.Chmod(d.path, d.mode); err != nil {
				return fmt.Errorf("secure %s: %w", d.path, err)
			}
		}
	}
	return nil
}

// AppNameRe is what an app name may look like. Names become folder, systemd and
// Caddy file names, so they must never contain path separators or dots.
var AppNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
