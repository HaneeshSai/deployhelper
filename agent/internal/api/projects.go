package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"deployhelper/agent/internal/caddycfg"
	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/privileged"
	"deployhelper/agent/internal/projscan"
	"deployhelper/agent/internal/runner"
	"deployhelper/agent/internal/sysunit"
)

// A project is one repository checkout with several parts (see db.Project). One deploy pulls
// the code once, installs once at the root, builds every part in its own folder and then
// (re)starts the backends, so a monorepo with a backend and three frontends needs one clone,
// one webhook and one button.

func (s *Server) projectRoutes() {
	s.Mux.HandleFunc("GET /api/projects", s.handleListProjects)
	s.Mux.HandleFunc("POST /api/projects", s.handleCreateProject)
	s.Mux.HandleFunc("POST /api/projects/key", s.handleProjectKey)
	s.Mux.HandleFunc("POST /api/projects/scan", s.handleProjectScan)
	s.Mux.HandleFunc("GET /api/projects/{id}", s.handleGetProject)
	s.Mux.HandleFunc("PUT /api/projects/{id}", s.handleUpdateProject)
	s.Mux.HandleFunc("DELETE /api/projects/{id}", s.handleDeleteProject)
	s.Mux.HandleFunc("POST /api/projects/{id}/deploy", s.handleDeployProject)
	s.Mux.HandleFunc("GET /api/projects/{id}/logs", s.handleProjectLogs)
	s.Mux.HandleFunc("GET /api/projects/{id}/webhook-log", s.handleProjectWebhookLog)
	s.Mux.HandleFunc("POST /api/projects/{id}/parts", s.handleAddParts)
	s.Mux.HandleFunc("GET /api/projects/{id}/scan", s.handleRescanProject)
}

// ---- repository access before the project exists ----

var keyIDRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// handleProjectKey makes a deploy key for a project that doesn't exist yet, so the key can be
// added on GitHub and the repository scanned before anything is created. The key's id becomes
// the project's id.
func (s *Server) handleProjectKey(w http.ResponseWriter, r *http.Request) {
	id := uuid.NewString()
	k, err := gitauth.GenerateKey(s.Paths, id, "deployhelper:new-project")
	if err != nil {
		log.Printf("project deploy key: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("could not create a deploy key"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keyId": id, "publicKey": k.PublicKey, "fingerprint": k.Fingerprint})
}

type repoAccessReq struct {
	RepoURL      string `json:"repoUrl"`
	Branch       string `json:"branch"`
	AccessMethod string `json:"accessMethod"`
	AccessToken  string `json:"accessToken"`
	AccessUser   string `json:"accessUser"`
	KeyID        string `json:"keyId"`
}

// resolve checks the access fields and returns the method, the repository address in the form
// that method needs, and the id the git credentials are kept under.
func (req *repoAccessReq) resolve(s *Server) (gitauth.Method, string, string, error) {
	method := gitauth.Method(req.AccessMethod)
	if method == "" {
		method = gitauth.System
	}
	if !method.Valid() {
		return "", "", "", errors.New("choose how the server reads the repository")
	}
	repo, err := gitauth.NormalizeRepoURL(method, req.RepoURL)
	if err != nil {
		return "", "", "", err
	}
	credID := ""
	switch method {
	case gitauth.SSH:
		if !keyIDRe.MatchString(req.KeyID) {
			return "", "", "", errors.New("create a deploy key first")
		}
		if _, err := os.Stat(s.Paths.KeyPath(req.KeyID)); err != nil {
			return "", "", "", errors.New("that deploy key no longer exists; create a new one")
		}
		credID = req.KeyID
	case gitauth.Token:
		if strings.TrimSpace(req.AccessToken) == "" {
			return "", "", "", errors.New("enter an access token")
		}
	}
	return method, repo, credID, nil
}

// handleProjectScan clones the repository (only the latest commit) into a temporary folder and
// suggests the project's parts.
func (s *Server) handleProjectScan(w http.ResponseWriter, r *http.Request) {
	var req repoAccessReq
	if !decode(w, r, &req) {
		return
	}
	req.Branch = strings.TrimSpace(req.Branch)
	if req.Branch == "" {
		req.Branch = "main"
	}
	if err := checkSettings("static", "", req.Branch, 0); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	method, repo, credID, err := req.resolve(s)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	if method == gitauth.System {
		res, used := gitauth.TestSystemAccess(ctx, s.Paths, repo, req.Branch)
		if !res.OK {
			writeErr(w, http.StatusBadRequest, errors.New(res.Message))
			return
		}
		repo = used
	}
	if err := os.MkdirAll(s.Paths.Tmp(), 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	tmp, err := os.MkdirTemp(s.Paths.Tmp(), "scan-")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	defer os.RemoveAll(tmp)
	dest := filepath.Join(tmp, "repo")
	if out, err := s.gitClone(ctx, method, credID, req.AccessUser, strings.TrimSpace(req.AccessToken), repo, req.Branch, dest, true); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("couldn't read the repository: %s", out))
		return
	}
	result := projscan.Scan(dest)
	for i := range result.Folders {
		f := &result.Folders[i]
		if f.Kind == db.KindBackend {
			f.Env = backendEnvDefaults(f.Env)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"repoUrl": repo, "branch": req.Branch, "scan": result})
}

// backendEnvDefaults adjusts a backend's sample environment for a server: deployhelper sets
// PORT itself (so the port Caddy points at is the one the app listens on), and a sample's
// NODE_ENV=development becomes production.
func backendEnvDefaults(env []projscan.EnvVar) []projscan.EnvVar {
	out := make([]projscan.EnvVar, 0, len(env))
	for _, e := range env {
		switch e.Key {
		case "PORT":
			continue
		case "NODE_ENV":
			if e.Value == "development" || e.Value == "" {
				e.Value = "production"
			}
		}
		out = append(out, e)
	}
	return out
}

// gitClone clones repo into dest with the given access. shallow fetches only the latest commit.
func (s *Server) gitClone(ctx context.Context, method gitauth.Method, credID, user, token, repo, branch, dest string, shallow bool) (string, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return "git isn't installed on this server; install it from the System page", err
	}
	_ = os.MkdirAll(s.Paths.SSH(), 0o700)
	if err := gitauth.EnsureAskPass(s.Paths); err != nil {
		return err.Error(), err
	}
	args := []string{}
	if method != gitauth.System {
		args = append(args, "-c", "credential.helper=")
	}
	args = append(args, "clone", "--branch", branch, "--single-branch")
	if shallow {
		args = append(args, "--depth", "1")
	}
	args = append(args, "--", repo, dest)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(runner.BaseEnv(), gitauth.Env(s.Paths, credID, method, user, token)...)
	cmd.Dir = "/"
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if len(text) > 600 {
		text = text[len(text)-600:]
	}
	if ctx.Err() != nil {
		return "timed out reaching the repository", ctx.Err()
	}
	return text, err
}

// ---- creating ----

type partReq struct {
	Path      string            `json:"path"`
	Kind      string            `json:"kind"`
	Name      string            `json:"name"`
	BuildCmd  string            `json:"buildCmd"`
	StartCmd  string            `json:"startCmd"`
	OutputDir string            `json:"outputDir"`
	Port      int               `json:"port"`
	Domain    string            `json:"domain"`
	WWW       bool              `json:"www"`
	Env       map[string]string `json:"env"`
}

type createProjectReq struct {
	repoAccessReq
	Name         string    `json:"name"`
	Workdir      string    `json:"workdir"`
	InstallCmd   string    `json:"installCmd"`
	Parts        []partReq `json:"parts"`
	SudoPassword string    `json:"sudoPassword"`
}

var subdirRe = regexp.MustCompile(`^[A-Za-z0-9._@+-]+(/[A-Za-z0-9._@+-]+)*$`)

func cleanSubdir(p string) (string, error) {
	p = strings.Trim(strings.TrimSpace(p), "/")
	if p == "" || p == "." {
		return ".", nil
	}
	p = filepath.ToSlash(filepath.Clean(p))
	if !subdirRe.MatchString(p) || strings.Contains(p, "..") {
		return "", fmt.Errorf("%q isn't a folder inside the repository", p)
	}
	return p, nil
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = strings.TrimPrefix(strings.ToLower(s), "@")
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		s = s[i+1:]
	}
	return strings.Trim(slugRe.ReplaceAllString(s, "-"), "-")
}

// partName is the app name for a part: the project's name and the folder's, as short as the
// 40-character limit needs.
func partName(project, folder string) string {
	f := slug(folder)
	if f == "" || f == "." {
		f = "app"
	}
	n := project + "-" + f
	if len(n) > 40 {
		n = strings.TrimRight(n[:40], "-")
	}
	return n
}

// freePort picks a port for a backend: from 3001 up, one no app has and nothing listens on.
func freePort(used map[int]bool) int {
	for p := 3001; p < 3999; p++ {
		if used[p] {
			continue
		}
		l, err := net.Listen("tcp", fmt.Sprintf(":%d", p))
		if err != nil {
			continue
		}
		l.Close()
		used[p] = true
		return p
	}
	return 0
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var req createProjectReq
	if !decode(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !layout.AppNameRe.MatchString(req.Name) || len(req.Name) > 30 {
		writeErr(w, http.StatusBadRequest, errors.New("the project name is lowercase letters, digits and hyphens, up to 30 characters"))
		return
	}
	if taken, err := s.DB.NameTaken(req.Name); err != nil || taken {
		writeErr(w, http.StatusConflict, db.ErrNameTaken)
		return
	}
	req.Branch = strings.TrimSpace(req.Branch)
	if req.Branch == "" {
		req.Branch = "main"
	}
	if err := checkSettings("static", "", req.Branch, 0); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	method, repo, credID, err := req.resolve(s)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(req.Parts) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("pick at least one folder to deploy"))
		return
	}

	// The checkout folder: the default <apps>/<name>/repo, or one chosen that is empty, new or
	// already a checkout. deployhelper owns it (and deletes it with the project) unless it
	// already held something.
	workdir := s.repoDirFor(req.Name)
	if strings.TrimSpace(req.Workdir) != "" {
		if workdir, err = s.checkFolder(req.Workdir); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := cloneTargetOK(workdir, req.Name); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	owns := folderEmptyOrMissing(workdir)

	p := &db.Project{
		ID: uuid.NewString(), Name: req.Name, RepoURL: repo, Branch: req.Branch, Workdir: workdir,
		InstallCmd: strings.TrimSpace(req.InstallCmd), AccessMethod: string(method), WebhookSecret: uuid.NewString(),
		OwnsFolder: owns,
	}
	if method == gitauth.SSH {
		p.ID = credID // the key was made for this project
	}
	if method == gitauth.Token {
		p.AccessToken, p.AccessUser = strings.TrimSpace(req.AccessToken), strings.TrimSpace(req.AccessUser)
	}

	all, err := s.DB.ListApps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	parts, err := s.buildParts(p, req.Parts, all)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	published := false
	for _, a := range parts {
		if a.Site.Mode != "" {
			published = true
		}
	}
	pw := ""
	if published {
		var ok bool
		if pw, ok = s.sudoCheck(w, r, req.SudoPassword); !ok {
			return
		}
	}

	if err := s.DB.CreateProject(p); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	undo := func() {
		_, _ = s.DB.DeleteProject(p.ID)
	}
	for i := range parts {
		if err := s.DB.CreateApp(&parts[i]); err != nil {
			undo()
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if published {
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		if _, err := s.applyCaddy(ctx, pw, ""); err != nil {
			undo()
			writeErr(w, http.StatusBadRequest, fmt.Errorf("Caddy refused the domains, so nothing was created: %w", err))
			return
		}
	}
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		log.Printf("create project folder %s: %v", workdir, err)
	}
	s.audit(r, "created project "+p.Name+" with "+fmt.Sprint(len(parts))+" parts")
	writeJSON(w, http.StatusCreated, s.projectView(r.Context(), p))
}

func folderEmptyOrMissing(dir string) bool {
	entries, err := os.ReadDir(dir)
	return errors.Is(err, os.ErrNotExist) || (err == nil && len(entries) == 0)
}

// buildParts turns the requested parts into apps (not saved yet), checking every field.
func (s *Server) buildParts(p *db.Project, reqs []partReq, all []db.App) ([]db.App, error) {
	used := map[int]bool{}
	names := map[string]bool{}
	for _, a := range all {
		if a.Port > 0 {
			used[a.Port] = true
		}
	}
	var parts []db.App
	seenDir := map[string]bool{}
	for _, pr := range reqs {
		if pr.Kind == "" || pr.Kind == "skip" {
			continue
		}
		if pr.Kind != db.KindBackend && pr.Kind != db.KindFrontend && pr.Kind != db.KindBuild {
			return nil, fmt.Errorf("%s: choose frontend, backend or build only", pr.Path)
		}
		sub, err := cleanSubdir(pr.Path)
		if err != nil {
			return nil, err
		}
		if seenDir[sub] {
			return nil, fmt.Errorf("the folder %s is listed twice", sub)
		}
		seenDir[sub] = true
		name := strings.TrimSpace(pr.Name)
		if name == "" {
			name = partName(p.Name, sub)
			if sub == "." {
				name = partName(p.Name, pr.Kind)
			}
		}
		if !layout.AppNameRe.MatchString(name) {
			return nil, fmt.Errorf("%q can't be used as a name: lowercase letters, digits and hyphens", name)
		}
		if names[name] {
			return nil, fmt.Errorf("two parts would both be called %s; give one another name", name)
		}
		if taken, err := s.DB.NameTaken(name); err != nil || taken {
			return nil, fmt.Errorf("%s: %w", name, db.ErrNameTaken)
		}
		names[name] = true

		a := db.App{
			ID: uuid.NewString(), Name: name, RepoURL: p.RepoURL, Branch: p.Branch,
			Workdir: filepath.Join(p.Workdir, sub), BuildCmd: strings.TrimSpace(pr.BuildCmd),
			Env: map[string]string{}, WebhookSecret: uuid.NewString(), AccessMethod: p.AccessMethod,
			ProjectID: p.ID, Subdir: sub, Kind: pr.Kind, Runtime: "static",
			Site: db.SiteConfig{Domains: []string{}},
		}
		for k, v := range pr.Env {
			k = strings.TrimSpace(k)
			if k == "" || k == "PORT" && pr.Kind == db.KindBackend {
				continue
			}
			a.Env[k] = v
		}
		if err := validateEnv(a.Env); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		switch pr.Kind {
		case db.KindBackend:
			a.Runtime = "node"
			a.StartCmd = strings.TrimSpace(pr.StartCmd)
			a.Port = pr.Port
			if a.Port == 0 {
				a.Port = freePort(used)
			}
			used[a.Port] = true
			if err := checkSettings(a.Runtime, a.StartCmd, p.Branch, a.Port); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		case db.KindFrontend:
			if strings.TrimSpace(pr.OutputDir) == "" {
				pr.OutputDir = "dist"
			}
		}
		if d := strings.TrimSpace(pr.Domain); d != "" && pr.Kind != db.KindBuild {
			in := db.SiteConfig{Mode: caddycfg.ModeProxy, Domains: []string{d}, WWW: pr.WWW}
			if pr.Kind == db.KindFrontend {
				in.Mode, in.SPA = caddycfg.ModeStatic, true
				in.StaticDir = strings.Trim(strings.TrimSpace(pr.OutputDir), "/")
				if in.StaticDir == "." || in.StaticDir == "" {
					in.StaticDir = "."
				}
			}
			site, err := normalizeSite(&a, in, append(all, parts...))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			if err := s.domainNotReserved(site); err != nil {
				return nil, err
			}
			a.Site = site
		}
		if pr.Kind == db.KindFrontend && a.Site.Mode == "" {
			// Not published yet: remember the build folder for when it is.
			a.Site.StaticDir = strings.Trim(strings.TrimSpace(pr.OutputDir), "/")
		}
		parts = append(parts, a)
	}
	if len(parts) == 0 {
		return nil, errors.New("pick at least one folder to deploy")
	}
	return parts, nil
}

func (s *Server) domainNotReserved(site db.SiteConfig) error {
	for key, what := range map[string]string{webhookDomainKey: "the webhook receiver", consoleDomainKey: "the console"} {
		reserved, err := s.DB.GetSetting(key)
		if err != nil || reserved == "" {
			continue
		}
		for _, d := range expandedDomains(site) {
			if d == reserved {
				return fmt.Errorf("%s is reserved for %s (System page)", d, what)
			}
		}
	}
	return nil
}

// handleAddParts adds folders to an existing project (another frontend, say). They are built
// from the next deploy on.
func (s *Server) handleAddParts(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var req struct {
		Parts        []partReq `json:"parts"`
		SudoPassword string    `json:"sudoPassword"`
	}
	if !decode(w, r, &req) {
		return
	}
	all, err := s.DB.ListApps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	existing, _ := s.DB.ListParts(p.ID)
	for _, pr := range req.Parts {
		sub, _ := cleanSubdir(pr.Path)
		for _, e := range existing {
			if e.Subdir == sub && pr.Kind != "" && pr.Kind != "skip" {
				writeErr(w, http.StatusConflict, fmt.Errorf("%s is already part of this project (%s)", sub, e.Name))
				return
			}
		}
	}
	parts, err := s.buildParts(p, req.Parts, all)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	published := false
	for _, a := range parts {
		published = published || a.Site.Mode != ""
	}
	pw := ""
	if published {
		if pw, ok = s.sudoCheck(w, r, req.SudoPassword); !ok {
			return
		}
	}
	for i := range parts {
		if err := s.DB.CreateApp(&parts[i]); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if published {
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		if _, err := s.applyCaddy(ctx, pw, ""); err != nil {
			for _, a := range parts {
				_ = s.DB.DeleteApp(a.ID)
			}
			writeErr(w, http.StatusBadRequest, fmt.Errorf("Caddy refused the domains, so nothing was added: %w", err))
			return
		}
	}
	s.audit(r, "added "+fmt.Sprint(len(parts))+" parts to project "+p.Name)
	writeJSON(w, http.StatusOK, s.projectView(r.Context(), p))
}

// handleRescanProject suggests parts from the project's own checkout (after its first deploy),
// marking the folders that are already parts.
func (s *Server) handleRescanProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	if _, err := os.Stat(filepath.Join(p.Workdir, ".git")); err != nil {
		writeErr(w, http.StatusConflict, errors.New("the code isn't on the server yet; deploy the project once first"))
		return
	}
	result := projscan.Scan(p.Workdir)
	parts, _ := s.DB.ListParts(p.ID)
	have := map[string]bool{}
	for _, a := range parts {
		have[a.Subdir] = true
	}
	folders := result.Folders[:0]
	for _, f := range result.Folders {
		if have[f.Path] {
			continue
		}
		if f.Kind == db.KindBackend {
			f.Env = backendEnvDefaults(f.Env)
		}
		folders = append(folders, f)
	}
	result.Folders = folders
	writeJSON(w, http.StatusOK, map[string]any{"repoUrl": p.RepoURL, "branch": p.Branch, "scan": result})
}

// ---- reading ----

type partView struct {
	db.App
	Status    string `json:"status"`    // a backend's service state: active, failed, ... or "" when none
	Installed bool   `json:"installed"` // a backend's service has been written
}

type projectView struct {
	db.Project
	Parts      []partView    `json:"parts"`
	LastDeploy *db.DeployLog `json:"lastDeploy"`
	Deploying  string        `json:"deploying"` // the running deploy's job id
}

func (s *Server) projectView(ctx context.Context, p *db.Project) projectView {
	v := projectView{Project: *p, Parts: []partView{}}
	parts, _ := s.DB.ListParts(p.ID)
	for _, a := range parts {
		pv := partView{App: a}
		if a.Kind == db.KindBackend {
			pv.Installed = sysunit.Exists(a.Name)
			if pv.Installed && s.Units != nil {
				pv.Status = s.Units.Read(ctx, a.ServiceUnit()).State
			}
		}
		pv.WebhookSecret = ""
		v.Parts = append(v.Parts, pv)
	}
	if logs, err := s.DB.ListDeployLogs(p.ID); err == nil && len(logs) > 0 {
		v.LastDeploy = &logs[0]
	}
	s.deployMu.Lock()
	v.Deploying = s.deploying[p.ID]
	s.deployMu.Unlock()
	return v
}

func (s *Server) project(w http.ResponseWriter, r *http.Request) (*db.Project, bool) {
	p, err := s.DB.GetProject(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("project not found"))
		return nil, false
	}
	return p, true
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.DB.ListProjects()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]projectView, 0, len(ps))
	for i := range ps {
		v := s.projectView(r.Context(), &ps[i])
		v.WebhookSecret = ""
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.projectView(r.Context(), p))
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var req struct {
		Branch     string `json:"branch"`
		InstallCmd string `json:"installCmd"`
	}
	if !decode(w, r, &req) {
		return
	}
	req.Branch = strings.TrimSpace(req.Branch)
	if err := checkSettings("static", "", req.Branch, 0); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.DB.UpdateProject(p.ID, req.Branch, strings.TrimSpace(req.InstallCmd)); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(r, "edited project "+p.Name)
	p, _ = s.DB.GetProject(p.ID)
	writeJSON(w, http.StatusOK, s.projectView(r.Context(), p))
}

func (s *Server) handleProjectLogs(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	logs, err := s.DB.ListDeployLogs(p.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

func (s *Server) handleProjectWebhookLog(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	out, err := s.DB.ListWebhookDeliveries(p.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- deploying ----

func (s *Server) handleDeployProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	s.startProjectDeploy(w, p, "manual")
}

func (s *Server) startProjectDeploy(w http.ResponseWriter, p *db.Project, trigger string) {
	jobID, started := s.runProjectDeploy(p, trigger)
	status := "deploy started"
	if !started {
		status = "a deploy is already running; another will follow it"
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": status, "jobId": jobID, "projectId": p.ID})
}

// runProjectDeploy is runDeploy for a whole project: one deploy at a time per project, and a
// request that arrives mid-deploy queues exactly one more.
func (s *Server) runProjectDeploy(p *db.Project, trigger string) (string, bool) {
	s.deployMu.Lock()
	if s.deploying == nil {
		s.deploying, s.queued = map[string]string{}, map[string]bool{}
	}
	if running, ok := s.deploying[p.ID]; ok {
		s.queued[p.ID] = true
		s.deployMu.Unlock()
		return running, false
	}
	jobID := runner.NewJobID()
	s.deploying[p.ID] = jobID
	s.deployMu.Unlock()

	dl := &db.DeployLog{ID: uuid.NewString(), AppID: p.ID, JobID: jobID, Trigger: trigger, Status: "running", LogPath: s.Runner.LogPath(jobID)}
	if err := s.DB.CreateDeployLog(dl); err != nil {
		log.Printf("save deploy log: %v", err)
	}
	go func() {
		defer func() {
			s.deployMu.Lock()
			delete(s.deploying, p.ID)
			again := s.queued[p.ID]
			delete(s.queued, p.ID)
			s.deployMu.Unlock()
			if again {
				if fresh, err := s.DB.GetProject(p.ID); err == nil {
					s.runProjectDeploy(fresh, "queued")
				}
			}
		}()
		res := s.deployProject(jobID, p)
		status := "success"
		if res.Err != nil || res.Code != 0 {
			status = "failed"
		}
		if err := s.DB.FinishDeployLog(dl.ID, status); err != nil {
			log.Printf("finish deploy log: %v", err)
		}
	}()
	return jobID, true
}

// buildEnvPath is where a part's environment is kept for its build: the script sources it, so
// no value is ever on a command line.
func (s *Server) buildEnvPath(name string) string {
	return filepath.Join(s.Paths.Env(), name+".build.sh")
}

func (s *Server) deployProject(jobID string, p *db.Project) runner.Result {
	parts, err := s.DB.ListParts(p.ID)
	if err != nil {
		return s.refuseDeploy(jobID, err)
	}
	if len(parts) == 0 {
		return s.refuseDeploy(jobID, errors.New("this project has no parts to build; add a folder first"))
	}
	var envFiles []string
	defer func() {
		for _, f := range envFiles {
			_ = os.Remove(f)
		}
	}()
	for i := range parts {
		a := &parts[i]
		path := s.buildEnvPath(a.Name)
		if err := writeFile0600(path, []byte(buildEnvScript(partEnv(a)))); err != nil {
			return s.refuseDeploy(jobID, fmt.Errorf("could not write the build environment of %s: %w", a.Name, err))
		}
		envFiles = append(envFiles, path)
	}
	// The install step runs every package's install scripts (a backend's `prisma generate`
	// needs DATABASE_URL), so it sees all the parts' variables, a backend's winning a clash.
	installEnv := s.buildEnvPath("project-" + p.ID + ".install")
	merged := map[string]string{}
	for _, kind := range []string{db.KindFrontend, db.KindBuild, db.KindBackend} {
		for i := range parts {
			if parts[i].Kind == kind {
				for k, v := range partEnv(&parts[i]) {
					if k != "PORT" {
						merged[k] = v
					}
				}
			}
		}
	}
	if err := writeFile0600(installEnv, []byte(buildEnvScript(merged))); err != nil {
		return s.refuseDeploy(jobID, fmt.Errorf("could not write the install environment: %w", err))
	}
	envFiles = append(envFiles, installEnv)
	script := projectScript(p, parts, s.buildEnvPath, installEnv)
	env := append(runner.BaseEnv(), projectBaseEnv()...)
	env = append(env, gitauth.Env(s.Paths, p.ID, gitauth.Method(p.AccessMethod), p.AccessUser, p.AccessToken)...)
	_ = os.MkdirAll(s.Paths.SSH(), 0o700)
	_ = gitauth.EnsureAskPass(s.Paths)
	return s.Runner.RunScriptThen(context.Background(), jobID, script, "/", env, nil, s.afterProjectDeploy(parts))
}

// partEnv is what a part sees while it builds and runs: its own variables, PORT set to the
// port deployhelper gave it (so Caddy and the app agree), and a Node heap that fits the server.
func partEnv(a *db.App) map[string]string {
	env := map[string]string{}
	for k, v := range a.Env {
		env[k] = v
	}
	if a.Kind == db.KindBackend && a.Port > 0 {
		env["PORT"] = fmt.Sprint(a.Port)
	}
	for _, kv := range deployEnv(&db.App{Env: map[string]string{"NODE_OPTIONS": env["NODE_OPTIONS"]}}) {
		if k, v, ok := strings.Cut(kv, "="); ok && k == "NODE_OPTIONS" && v != "" {
			env[k] = v
		}
	}
	return env
}

// projectBaseEnv is the environment of the install step: just a Node heap that fits.
func projectBaseEnv() []string {
	return deployEnv(&db.App{Env: map[string]string{}})
}

// buildEnvScript renders variables as `export KEY='value'` lines for bash to source.
func buildEnvScript(env map[string]string) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sortStrings(keys)
	var b strings.Builder
	for _, k := range keys {
		if !envKeyOK(k) {
			continue
		}
		fmt.Fprintf(&b, "export %s=%s\n", k, shellQuote(env[k]))
	}
	return b.String()
}

var envKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func envKeyOK(k string) bool { return envKeyPattern.MatchString(k) }

// projectScript pulls the code once, installs once and builds each part in its folder. Shared
// libraries come first (ListParts orders them), each build runs in a subshell with only that
// part's variables, and set -e stops at the first failure.
func projectScript(p *db.Project, parts []db.App, envPath func(string) string, installEnv string) string {
	var b strings.Builder
	b.WriteString("set -e\n")
	b.WriteString("echo 500 > /proc/self/oom_score_adj 2>/dev/null || true\n")
	m := gitauth.Method(p.AccessMethod)
	if m == gitauth.SSH {
		b.WriteString(`command -v ssh >/dev/null 2>&1 || { echo "the ssh client isn't installed; install git from the System page (it adds ssh) and deploy again" >&2; exit 1; }` + "\n")
	}
	git := gitauth.GitPrefix(m)
	fmt.Fprintf(&b, "echo %s\n", shellQuote("==> getting "+p.Branch+" from "+p.RepoURL))
	fmt.Fprintf(&b, "mkdir -p %s\n", shellQuote(p.Workdir))
	fmt.Fprintf(&b, "cd %s\n", shellQuote(p.Workdir))
	b.WriteString("if [ -d .git ]; then\n")
	fmt.Fprintf(&b, "  %s remote set-url origin -- %s\n", git, shellQuote(p.RepoURL))
	fmt.Fprintf(&b, "  %s fetch origin %s\n", git, shellQuote(p.Branch))
	fmt.Fprintf(&b, "  %s reset --hard %s\n", git, shellQuote("origin/"+p.Branch))
	b.WriteString("else\n")
	fmt.Fprintf(&b, "  if [ -n \"$(ls -A)\" ]; then echo \"%s already has files in it but isn't a git checkout, so the repository can't be cloned there.\" >&2; exit 1; fi\n", shellEcho(p.Workdir))
	fmt.Fprintf(&b, "  %s clone --branch %s -- %s .\n", git, shellQuote(p.Branch), shellQuote(p.RepoURL))
	b.WriteString("fi\n")
	fmt.Fprintf(&b, "%s log -1 --format='==> at %%h %%s' || true\n", git)
	if p.InstallCmd != "" {
		b.WriteString("echo '==> installing dependencies'\n")
		fmt.Fprintf(&b, "(\n  set -a\n  . %s\n  set +a\n%s\n)\n", shellQuote(installEnv), indent(p.InstallCmd))
	}
	for _, a := range parts {
		if a.BuildCmd == "" {
			continue
		}
		fmt.Fprintf(&b, "echo %s\n", shellQuote(fmt.Sprintf("==> building %s (%s, %s)", a.Name, a.Subdir, a.Kind)))
		fmt.Fprintf(&b, "(\n  cd %s\n  set -a\n  . %s\n  set +a\n%s\n)\n", shellQuote(a.Workdir), shellQuote(envPath(a.Name)), indent(a.BuildCmd))
	}
	return b.String()
}

func indent(cmd string) string {
	lines := strings.Split(strings.TrimRight(cmd, "\n"), "\n")
	for i, l := range lines {
		lines[i] = "  " + l
	}
	return strings.Join(lines, "\n")
}

// afterProjectDeploy (re)starts the backends once everything built: each one's service is
// written fresh (so its folder, command and port always match the app) and restarted, and one
// that doesn't stay up fails the deploy with its log. Frontends are checked for an index.html.
func (s *Server) afterProjectDeploy(parts []db.App) runner.After {
	return func(emit func(stream, text string)) error {
		var failed []string
		for i := range parts {
			a := &parts[i]
			switch a.Kind {
			case db.KindFrontend:
				dir := a.Site.StaticDir
				if dir == "" {
					dir = "dist"
				}
				index := filepath.Join(a.Workdir, dir, "index.html")
				if _, err := os.Stat(index); err != nil {
					emit("stderr", fmt.Sprintf("warning: %s has no %s after the build; check its build folder", a.Name, filepath.Join(dir, "index.html")))
				} else {
					emit("stdout", fmt.Sprintf("==> %s is built (%s)", a.Name, filepath.Join(a.Subdir, dir)))
				}
			case db.KindBackend:
				if err := s.startPart(a, emit); err != nil {
					failed = append(failed, a.Name)
				}
			}
		}
		if len(failed) > 0 {
			return fmt.Errorf("%s didn't start", strings.Join(failed, ", "))
		}
		emit("stdout", "==> deployed")
		return nil
	}
}

func (s *Server) startPart(a *db.App, emit func(stream, text string)) error {
	unit := a.ServiceUnit()
	if !systemctlPresent() {
		emit("system", "systemd isn't available here, so "+a.Name+" wasn't started")
		return nil
	}
	if err := s.writeEnvFile(a); err != nil {
		emit("stderr", "could not write the environment of "+a.Name+": "+err.Error())
		return err
	}
	if _, err := sysunit.Write(a, s.Paths.EnvFile(a.Name)); err != nil {
		emit("stderr", "could not write the service of "+a.Name+": "+err.Error())
		return err
	}
	emit("system", "starting "+unit+" on port "+fmt.Sprint(a.Port))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if out, err := sysunit.EnableAndStart(ctx, a); err != nil {
		emit("stderr", strings.TrimSpace(out))
		return err
	}
	time.Sleep(serviceSettle)
	if exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", unit).Run() == nil {
		emit("stdout", fmt.Sprintf("==> %s is running on port %d", a.Name, a.Port))
		return nil
	}
	emit("stderr", a.Name+" did not start:")
	if out, _ := exec.CommandContext(ctx, "journalctl", "-u", unit, "-n", "30", "--no-pager").CombinedOutput(); len(out) > 0 {
		for _, l := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
			emit("stderr", l)
		}
	}
	return fmt.Errorf("%s did not start", unit)
}

func systemctlPresent() bool {
	_, err := exec.LookPath("systemctl")
	return err == nil
}

// ---- deleting ----

// handleDeleteProject removes every trace of a project: its sites from Caddy, its services,
// environment files, deploy key, deploy history and logs, webhook deliveries, the checkout
// folder when deployhelper made it, and (if asked) the database it used and that database's user.
func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var req struct {
		SudoPassword string `json:"sudoPassword"`
		Database     string `json:"database"` // drop this database and the role of the same name
	}
	_ = decodeOptional(r, &req)
	parts, err := s.DB.ListParts(p.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	published, units := false, false
	for _, a := range parts {
		published = published || a.Site.Mode != ""
		units = units || (a.Kind == db.KindBackend && sysunit.Exists(a.Name))
	}
	pw := ""
	if published || units {
		if pw, ok = s.sudoCheck(w, r, req.SudoPassword); !ok {
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	// Sites first: a domain must not keep pointing at something that is gone.
	if published {
		for _, a := range parts {
			if a.Site.Mode != "" {
				_ = s.DB.SetAppSite(a.ID, db.SiteConfig{})
			}
		}
		if _, err := s.applyCaddy(ctx, pw, ""); err != nil {
			for _, a := range parts {
				_ = s.DB.SetAppSite(a.ID, a.Site)
			}
			writeErr(w, http.StatusBadRequest, fmt.Errorf("could not take its sites out of Caddy, so nothing was deleted: %w", err))
			return
		}
	}
	var problems []string
	for _, a := range parts {
		if a.Kind == db.KindBackend && sysunit.Exists(a.Name) {
			if err := sysunit.Remove(ctx, a.Name, privileged.Options{Password: pw}); err != nil {
				problems = append(problems, "service "+a.ServiceUnit()+": "+err.Error())
			}
		}
		_ = os.Remove(s.Paths.EnvFile(a.Name))
		_ = os.Remove(s.buildEnvPath(a.Name))
		_ = gitauth.RemoveKey(s.Paths, a.ID)
	}
	_ = gitauth.RemoveKey(s.Paths, p.ID)
	logs, err := s.DB.DeleteProject(p.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	for _, l := range logs {
		_ = os.Remove(l)
	}
	removedFolder := ""
	if p.OwnsFolder {
		if dir := s.ownedProjectFolder(p); dir != "" {
			if err := os.RemoveAll(dir); err != nil {
				problems = append(problems, "folder "+dir+": "+err.Error())
			} else {
				removedFolder = dir
			}
		}
	}
	if name := strings.TrimSpace(req.Database); name != "" {
		if err := s.dropDatabaseAndRole(ctx, name); err != nil {
			problems = append(problems, "database "+name+": "+err.Error())
		}
	}
	s.audit(r, "deleted project "+p.Name)
	writeJSON(w, http.StatusOK, map[string]any{"removedFolder": removedFolder, "problems": problems})
}

// ownedProjectFolder is the folder to delete with a project: <apps>/<name> for the default
// place (the checkout and anything beside it), or the chosen folder itself, and never a folder
// that a check of the path would refuse.
func (s *Server) ownedProjectFolder(p *db.Project) string {
	if p.Workdir == s.repoDirFor(p.Name) {
		return filepath.Dir(p.Workdir)
	}
	dir, err := s.checkFolder(p.Workdir)
	if err != nil || dir == "/" || dir == filepath.Clean(s.appsRoot()) {
		return ""
	}
	if home, _ := os.UserHomeDir(); home != "" && dir == filepath.Clean(home) {
		return ""
	}
	if strings.Count(dir, "/") < 2 { // /srv, /home, /opt...
		return ""
	}
	return dir
}

func (s *Server) dropDatabaseAndRole(ctx context.Context, name string) error {
	m, err := s.pgManager()
	if err != nil {
		return err
	}
	if err := m.DropDatabase(ctx, name); err != nil {
		return err
	}
	roles, err := m.ListRoles(ctx)
	if err != nil {
		return nil
	}
	for _, role := range roles {
		if role.Name == name && !role.Protected && !role.Superuser {
			return m.DropRole(ctx, name)
		}
	}
	return nil
}

// decodeOptional reads a JSON body that may be missing.
func decodeOptional(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(v)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func sortStrings(s []string) { sort.Strings(s) }

// projectDeployedOnce reports whether a deploy of the project has ever succeeded.
func (s *Server) projectDeployedOnce(id string) bool {
	logs, err := s.DB.ListDeployLogs(id)
	if err != nil {
		return false
	}
	for _, l := range logs {
		if l.Status == "success" {
			return true
		}
	}
	return false
}
