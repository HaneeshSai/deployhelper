package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/sysunit"
)

// Where apps live on disk. Each app gets <apps folder>/<name>/repo by default,
// or any absolute folder you choose for that one app. The default apps folder
// can itself be changed here (it is kept in the agent's database).

const appsDirSetting = "apps_dir"

// appsRoot is the folder new apps are checked out under: the one you chose in
// the console, or the install default.
func (s *Server) appsRoot() string {
	if v, err := s.DB.GetSetting(appsDirSetting); err == nil && filepath.IsAbs(v) {
		return filepath.Clean(v)
	}
	return s.Paths.Apps
}

func (s *Server) repoDirFor(name string) string {
	return filepath.Join(s.appsRoot(), name, "repo")
}

// systemDirs are folders an app should never be put in or under.
var systemDirs = []string{"/etc", "/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/boot", "/dev", "/proc", "/sys", "/run"}

// folderRe is what an app folder may look like. The path ends up in a systemd
// unit, a shell script and a Caddyfile, so quotes, spaces, line breaks, `%`, `$`
// and the like are refused outright rather than escaped in three places.
var folderRe = regexp.MustCompile(`^/[A-Za-z0-9._@+:/-]+$`)

// checkFolder refuses folders that would be dangerous or pointless as an app
// location: relative paths, odd characters, the filesystem root, system folders,
// and the agent's own data folder (which holds deploy keys and settings). It
// looks through symbolic links too, so a link can't smuggle one of those in.
func (s *Server) checkFolder(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", errors.New("enter a folder")
	}
	if !filepath.IsAbs(p) {
		return "", errors.New("the folder must be an absolute path such as /srv/my-app")
	}
	p = filepath.Clean(p)
	if p == "/" {
		return "", errors.New("the root folder can't be used")
	}
	if !folderRe.MatchString(p) || strings.Contains(p, "..") {
		return "", errors.New("a folder path uses only letters, digits and . _ - @ + : / (no spaces or other symbols)")
	}
	for _, cand := range folderCandidates(p) {
		if cand == s.Paths.Data || strings.HasPrefix(cand, s.Paths.Data+string(filepath.Separator)) {
			return "", errors.New("that folder is reserved for deployhelper's own data (keys and settings)")
		}
		for _, d := range systemDirs {
			if cand == d || strings.HasPrefix(cand, d+"/") {
				return "", errors.New(d + " is a system folder; choose somewhere else, such as /srv or your home folder")
			}
		}
	}
	return p, nil
}

// folderCandidates is p plus where it really points once symbolic links are
// followed. The nearest part that exists is resolved, so a folder that isn't
// created yet under a symlinked parent is still caught.
func folderCandidates(p string) []string {
	out := []string{p}
	rest := ""
	for cur := p; cur != "/" && cur != "."; cur = filepath.Dir(cur) {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			if real != cur {
				out = append(out, filepath.Join(real, rest))
			}
			break
		}
		rest = filepath.Join(filepath.Base(cur), rest)
	}
	return out
}

// managedFolder returns the <apps>/<name> folder deployhelper created for an
// app, or "" when the app lives in a folder you chose yourself. Only a managed
// folder is ever deleted.
func (s *Server) managedFolder(name, workdir string) string {
	if !layout.AppNameRe.MatchString(name) {
		return ""
	}
	for _, root := range uniqueStrings([]string{s.Paths.Apps, s.appsRoot()}) {
		if workdir == filepath.Join(root, name, "repo") {
			return filepath.Join(root, name)
		}
	}
	return ""
}

type appsDirInfo struct {
	Path    string `json:"path"`
	Default string `json:"default"`
	Custom  bool   `json:"custom"`
}

func (s *Server) appsDirInfo() appsDirInfo {
	return appsDirInfo{Path: s.appsRoot(), Default: s.Paths.Apps, Custom: s.appsRoot() != s.Paths.Apps}
}

func (s *Server) handleGetAppsDir(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.appsDirInfo())
}

// handleSetAppsDir changes where new apps go. An empty path goes back to the
// install default. Apps that already exist keep their folders.
func (s *Server) handleSetAppsDir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if !decode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		if err := s.DB.SetSetting(appsDirSetting, ""); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		s.audit(r, "reset the apps folder to "+s.Paths.Apps)
		writeJSON(w, http.StatusOK, s.appsDirInfo())
		return
	}
	p, err := s.checkFolder(req.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("couldn't create or use that folder: "+friendlyFSError(err)))
		return
	}
	if err := s.DB.SetSetting(appsDirSetting, p); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(r, "set the apps folder to "+p)
	writeJSON(w, http.StatusOK, s.appsDirInfo())
}

func friendlyFSError(err error) string {
	switch {
	case os.IsPermission(err):
		return "permission denied (the agent isn't allowed to write there)"
	case os.IsExist(err):
		return "a file with that name already exists"
	}
	return err.Error()
}

type dirEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type dirListing struct {
	Path     string     `json:"path"`
	Parent   string     `json:"parent"` // "" at the top
	Dirs     []dirEntry `json:"dirs"`
	Writable bool       `json:"writable"`
	Hidden   bool       `json:"hidden"` // whether dot-folders are included
}

// handleFsDirs lists the sub-folders of a folder on the server, for the folder
// picker. Files are never listed, and the agent's own data folder is left out.
func (s *Server) handleFsDirs(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if p == "" {
		p = s.appsRoot()
	}
	if !filepath.IsAbs(p) {
		writeErr(w, http.StatusBadRequest, errors.New("the folder must be an absolute path"))
		return
	}
	p = filepath.Clean(p)
	// Walk up to the nearest folder that exists, so a typed path that isn't
	// created yet still opens its closest parent.
	for p != "/" {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			break
		}
		p = filepath.Dir(p)
	}
	if p == s.Paths.Data || strings.HasPrefix(p, s.Paths.Data+string(filepath.Separator)) {
		writeErr(w, http.StatusForbidden, errors.New("that folder is reserved for deployhelper's own data"))
		return
	}
	showHidden := r.URL.Query().Get("hidden") == "1"
	entries, err := os.ReadDir(p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("can't open that folder: "+friendlyFSError(err)))
		return
	}
	out := dirListing{Path: p, Dirs: []dirEntry{}, Hidden: showHidden, Writable: syscall.Access(p, 2) == nil}
	if p != "/" {
		out.Parent = filepath.Dir(p)
	}
	for _, e := range entries {
		full := filepath.Join(p, e.Name())
		isDir := e.IsDir()
		if !isDir && e.Type()&os.ModeSymlink != 0 { // a link to a folder
			if info, err := os.Stat(full); err == nil && info.IsDir() {
				isDir = true
			}
		}
		if !isDir || (!showHidden && strings.HasPrefix(e.Name(), ".")) || full == s.Paths.Data {
			continue
		}
		out.Dirs = append(out.Dirs, dirEntry{Name: e.Name(), Path: full})
		if len(out.Dirs) >= 1000 {
			break
		}
	}
	sort.Slice(out.Dirs, func(i, j int) bool { return strings.ToLower(out.Dirs[i].Name) < strings.ToLower(out.Dirs[j].Name) })
	writeJSON(w, http.StatusOK, out)
}

var folderNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// handleFsMkdir creates one new folder inside an existing one.
func (s *Server) handleFsMkdir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Parent string `json:"parent"`
		Name   string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !folderNameRe.MatchString(req.Name) || strings.Contains(req.Name, "..") {
		writeErr(w, http.StatusBadRequest, errors.New("a folder name uses letters, digits, dots, dashes and underscores"))
		return
	}
	parent, err := s.checkFolder(req.Parent)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		writeErr(w, http.StatusBadRequest, errors.New("the parent folder doesn't exist"))
		return
	}
	full := filepath.Join(parent, req.Name)
	if err := os.Mkdir(full, 0o755); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("couldn't create the folder: "+friendlyFSError(err)))
		return
	}
	s.audit(r, "created folder "+full)
	writeJSON(w, http.StatusCreated, map[string]string{"path": full})
}

// cloneTargetOK checks that a folder chosen for a new app can take a checkout: it doesn't
// exist yet (it is created), is empty, or is already a git checkout. git refuses to clone
// into a folder that has other files in it, so catch that when the app is created rather
// than on its first deploy.
func cloneTargetOK(dir, name string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s can't be read: %w", dir, err)
	}
	if len(entries) == 0 {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return nil
	}
	return fmt.Errorf("%s already has files in it and isn't a git checkout, so the repository can't be cloned there. Choose an empty folder or a new one, such as %s (it is created for you)",
		dir, filepath.Join(dir, name))
}

// handleMoveFolder points an app that has never been checked out at another folder. It
// exists for the first deploy into a chosen folder that turned out to have other files in
// it: the deploy log offers a new folder inside it (created here), and the deploy runs again.
func (s *Server) handleMoveFolder(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	var req struct {
		Workdir      string `json:"workdir"`
		SudoPassword string `json:"sudoPassword"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	if a.Adoption != nil {
		writeErr(w, http.StatusConflict, errors.New("an existing project deploys in its own folder; its folder can't be changed"))
		return
	}
	if _, err := os.Stat(filepath.Join(a.Workdir, ".git")); err == nil {
		writeErr(w, http.StatusConflict, errors.New("this app's code is already checked out in "+a.Workdir+"; its folder can't be changed"))
		return
	}
	dir, err := s.checkFolder(req.Workdir)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if dir == a.Workdir {
		writeErr(w, http.StatusBadRequest, errors.New("that is the folder the app already uses"))
		return
	}
	if err := cloneTargetOK(dir, a.Name); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	apps, err := s.DB.ListApps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	for _, o := range apps {
		if o.ID != a.ID && filepath.Clean(o.Workdir) == dir {
			writeErr(w, http.StatusConflict, fmt.Errorf("%s is already used by the app %s", dir, o.Name))
			return
		}
	}
	// A published frontend is served from a folder inside the checkout, so Caddy has to
	// follow the move.
	needsCaddy := a.Site.Mode == "static" || a.Site.Mode == "combined"
	password := ""
	if needsCaddy {
		var ok bool
		if password, ok = s.sudoCheck(w, r, req.SudoPassword); !ok {
			return
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("could not create %s: %w", dir, err))
		return
	}
	old := a.Workdir
	if err := s.DB.SetAppWorkdir(a.ID, dir); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if needsCaddy {
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		if _, err := s.applyCaddy(ctx, password, ""); err != nil {
			_ = s.DB.SetAppWorkdir(a.ID, old)
			writeErr(w, http.StatusBadRequest, fmt.Errorf("Caddy refused the new folder, so nothing was changed: %w", err))
			return
		}
	}
	s.audit(r, "moved app "+a.Name+" to "+dir)
	updated, err := s.DB.GetApp(a.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// A service written before the move still starts in the old folder (its start command
	// then fails, for example "cd: server: No such file or directory"): point it at the new
	// one. The deploy that follows restarts it.
	if updated.OwnsItsUnit() && sysunit.Exists(updated.Name) {
		if _, err := sysunit.Write(updated, s.Paths.EnvFile(updated.Name)); err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("moved to %s, but the service couldn't be updated (press Update service): %w", dir, err))
			return
		}
		if err := sysunit.Reload(r.Context()); err != nil {
			log.Printf("reload after moving %s: %v", updated.Name, err)
		}
	}
	writeJSON(w, http.StatusOK, updated)
}
