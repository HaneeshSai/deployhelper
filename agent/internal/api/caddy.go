package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"deployhelper/agent/internal/caddycfg"
	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/privileged"
)

// The Caddy page reads the server's real Caddyfile, hand-written parts included,
// and lets you manage every site in it. Sites deployhelper writes for its own
// apps are shown too, but they are regenerated from each app's Publish settings,
// so they are read-only here.

type caddyReq struct {
	SudoPassword string `json:"sudoPassword"`
	Original     string `json:"original"`
	Text         string `json:"text"`
	Base         string `json:"base"` // save whole file: the text it was loaded as
	Name         string `json:"name"` // restore: the backup's name
}

func readCaddyReq(w http.ResponseWriter, r *http.Request) (caddyReq, bool) {
	var req caddyReq
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("invalid request body"))
			return req, false
		}
	}
	return req, true
}

type caddySite struct {
	caddycfg.Entry
	// App is the deployhelper app this site belongs to or looks like (its
	// upstream port is the app's port, or its folder is inside the app's).
	App   string `json:"app,omitempty"`
	AppID string `json:"appId,omitempty"`
	Index int    `json:"index"`
}

type caddyScan struct {
	Installed bool        `json:"installed"`
	Running   bool        `json:"running"`
	Path      string      `json:"path"`
	Exists    bool        `json:"exists"`
	Content   string      `json:"content"`
	Sites     []caddySite `json:"sites"`
	Managed   bool        `json:"hasManagedSection"`
	Valid     *bool       `json:"valid,omitempty"`
	Problem   string      `json:"problem,omitempty"`
}

func serviceActive(ctx context.Context, unit string) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "systemctl", "is-active", unit).Output()
	return strings.TrimSpace(string(out)) == "active"
}

// appHint matches a Caddy site to a registered app by port or folder.
func appHint(e caddycfg.Entry, apps []db.App) (string, string) {
	if e.Managed {
		for _, l := range strings.Split(e.Raw, "\n") {
			if name, ok := strings.CutPrefix(strings.TrimSpace(l), "# app: "); ok {
				for _, a := range apps {
					if a.Name == name {
						return a.Name, a.ID
					}
				}
			}
		}
	}
	for _, a := range apps {
		for _, u := range e.Upstreams {
			if a.Port > 0 && portOf(u) == a.Port {
				return a.Name, a.ID
			}
		}
		for _, root := range e.Roots {
			if a.Workdir != "" && (root == a.Workdir || strings.HasPrefix(root, strings.TrimRight(a.Workdir, "/")+"/")) {
				return a.Name, a.ID
			}
		}
	}
	return "", ""
}

// portOf extracts the port from "localhost:3000", ":3000" or "127.0.0.1:3000".
func portOf(upstream string) int {
	u := strings.TrimPrefix(strings.TrimPrefix(upstream, "http://"), "https://")
	if i := strings.IndexAny(u, "/"); i >= 0 {
		u = u[:i]
	}
	i := strings.LastIndex(u, ":")
	if i < 0 {
		return 0
	}
	p, err := strconv.Atoi(u[i+1:])
	if err != nil {
		return 0
	}
	return p
}

func (s *Server) caddyOptions(pw string) caddycfg.Options {
	return caddycfg.Options{Path: s.Cfg.CaddyfilePath, BackupDir: s.Paths.Backups(), TempDir: s.Paths.Tmp(), SudoPassword: pw}
}

// scanCaddy reads and parses the Caddyfile.
func (s *Server) scanCaddy(ctx context.Context, pw string) (*caddyScan, error) {
	content, err := caddycfg.Read(ctx, s.Cfg.CaddyfilePath, pw)
	if err != nil {
		return nil, err
	}
	apps, _ := s.DB.ListApps()
	out := &caddyScan{
		Installed: caddycfg.Installed(), Path: s.Cfg.CaddyfilePath, Content: content,
		Exists: content != "", Sites: []caddySite{},
	}
	out.Running = out.Installed && serviceActive(ctx, "caddy")
	for i, e := range caddycfg.Parse(content) {
		site := caddySite{Entry: e, Index: i}
		site.App, site.AppID = appHint(e, apps)
		out.Managed = out.Managed || e.Managed
		out.Sites = append(out.Sites, site)
	}
	if out.Installed && content != "" {
		err := caddycfg.Validate(ctx, s.Paths.Tmp(), content)
		ok := err == nil
		out.Valid = &ok
		if err != nil {
			out.Problem = err.Error()
		}
	}
	return out, nil
}

func (s *Server) caddyErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, privileged.ErrBadPassword):
		writeErr(w, http.StatusForbidden, err)
	case errors.Is(err, privileged.ErrNeedsRoot):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the Caddyfile needs root to read; enter your sudo password to continue", "code": "needs_root"})
	default:
		writeErr(w, http.StatusBadRequest, err)
	}
}

func (s *Server) handleCaddyScan(w http.ResponseWriter, r *http.Request) {
	req, ok := readCaddyReq(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res, err := s.scanCaddy(ctx, req.SudoPassword)
	if err != nil {
		s.caddyErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// mutateCaddy runs one edit: it re-reads the file, builds the new text with
// edit, and applies it with validation, a backup and rollback.
func (s *Server) mutateCaddy(w http.ResponseWriter, r *http.Request, what string, edit func(cur string, req caddyReq) (string, error)) {
	req, ok := readCaddyReq(w, r)
	if !ok {
		return
	}
	pw, ok := s.sudoCheck(w, r, req.SudoPassword)
	if !ok {
		return
	}
	// One change to the Caddyfile at a time (also taken by publishing an app's site).
	s.caddyMu.Lock()
	defer s.caddyMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	cur, err := caddycfg.Read(ctx, s.Cfg.CaddyfilePath, pw)
	if err != nil {
		s.caddyErr(w, err)
		return
	}
	next, err := edit(cur, req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res, err := caddycfg.ApplyContent(ctx, s.caddyOptions(pw), cur, next)
	if err != nil {
		s.caddyErr(w, err)
		return
	}
	s.audit(r, "caddy: "+what)
	scan, err := s.scanCaddy(ctx, pw)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"applied": res})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"applied": res, "scan": scan})
}

func (s *Server) handleCaddyAddBlock(w http.ResponseWriter, r *http.Request) {
	s.mutateCaddy(w, r, "added a site", func(cur string, req caddyReq) (string, error) {
		if err := caddycfg.CheckSingleBlock(req.Text); err != nil {
			return "", err
		}
		return caddycfg.AppendBlock(cur, req.Text), nil
	})
}

func (s *Server) handleCaddyEditBlock(w http.ResponseWriter, r *http.Request) {
	s.mutateCaddy(w, r, "edited a site", func(cur string, req caddyReq) (string, error) {
		if err := caddycfg.CheckSingleBlock(req.Text); err != nil {
			return "", err
		}
		return caddycfg.ReplaceBlock(cur, req.Original, req.Text)
	})
}

func (s *Server) handleCaddyDeleteBlock(w http.ResponseWriter, r *http.Request) {
	s.mutateCaddy(w, r, "removed a site", func(cur string, req caddyReq) (string, error) {
		return caddycfg.RemoveBlock(cur, req.Original)
	})
}

// handleCaddySaveFile replaces the whole file. Base is the text the editor
// loaded; if the file changed since, nothing is written.
func (s *Server) handleCaddySaveFile(w http.ResponseWriter, r *http.Request) {
	s.mutateCaddy(w, r, "saved the Caddyfile", func(cur string, req caddyReq) (string, error) {
		if req.Base != cur {
			return "", errors.New("the Caddyfile changed since you opened it; reload the page and make your change again")
		}
		// Keep deployhelper's own section exactly as it is: it is regenerated from the apps.
		if _, err := caddycfg.Splice(req.Text, ""); err != nil {
			return "", err
		}
		return req.Text, nil
	})
}

func (s *Server) handleCaddyValidate(w http.ResponseWriter, r *http.Request) {
	req, ok := readCaddyReq(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	content := req.Text
	if content == "" {
		var err error
		if content, err = caddycfg.Read(ctx, s.Cfg.CaddyfilePath, req.SudoPassword); err != nil {
			s.caddyErr(w, err)
			return
		}
	}
	if err := caddycfg.Validate(ctx, s.Paths.Tmp(), content); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"valid": false, "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"valid": true})
}

func (s *Server) handleCaddyReload(w http.ResponseWriter, r *http.Request) {
	pw, ok := s.sudoFor(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	cmd, err := privileged.Command(ctx, privileged.Options{Password: pw}, nil, "systemctl", "reload", "caddy")
	if err != nil {
		s.caddyErr(w, err)
		return
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if privileged.IsBadPassword(msg) {
			writeErr(w, http.StatusForbidden, privileged.ErrBadPassword)
			return
		}
		writeErr(w, http.StatusBadRequest, errors.New("Caddy didn't reload: "+msg))
		return
	}
	s.audit(r, "caddy: reloaded")
	writeJSON(w, http.StatusOK, map[string]string{"status": "reloaded"})
}

func (s *Server) handleCaddyBackups(w http.ResponseWriter, r *http.Request) {
	list := caddycfg.Backups(s.Paths.Backups())
	if list == nil {
		list = []caddycfg.Backup{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCaddyRestore(w http.ResponseWriter, r *http.Request) {
	s.mutateCaddy(w, r, "restored an earlier Caddyfile", func(cur string, req caddyReq) (string, error) {
		return caddycfg.ReadBackup(s.Paths.Backups(), req.Name)
	})
}
