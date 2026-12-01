package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"deployhelper/agent/internal/layout"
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
