package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
)

var branchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)

func validBranch(b string) bool { return branchRe.MatchString(b) && !strings.Contains(b, "..") }

// shellQuote single-quotes s for bash. Go's %q uses double quotes, inside which
// bash still expands $(...) and backticks.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// resolveWorkdir returns where an app's checkout lives: <apps folder>/<name>/repo
// unless a custom absolute path was asked for.
func (s *Server) resolveWorkdir(name, custom string) (string, error) {
	if strings.TrimSpace(custom) == "" {
		return s.repoDirFor(name), nil
	}
	return s.checkFolder(custom)
}

func (s *Server) gitEnv(a *db.App) []string {
	return gitauth.Env(s.Paths, a.ID, gitauth.Method(a.AccessMethod), a.AccessUser, a.AccessToken)
}

// ---- system info ----

func (s *Server) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"appsDir":  s.appsRoot(),
		"dataDir":  s.Paths.Data,
		"root":     isRoot(),
		"auth":     !s.Cfg.AuthDisabled,
		"authMode": s.authMode(),
		"version":  s.Cfg.Version,
	})
}

// ---- repository access ----

type accessInfo struct {
	Method     string             `json:"method"`
	RepoURL    string             `json:"repoUrl"`
	AccessUser string             `json:"accessUser"`
	HasToken   bool               `json:"hasToken"`
	Key        *gitauth.DeployKey `json:"key"`
}

func (s *Server) accessInfoFor(a *db.App) (*accessInfo, error) {
	info := &accessInfo{Method: a.AccessMethod, RepoURL: a.RepoURL, AccessUser: a.AccessUser, HasToken: a.HasToken}
	if gitauth.Method(a.AccessMethod) == gitauth.SSH {
		k, err := gitauth.LoadKey(s.Paths, a.ID)
		if err != nil {
			return nil, err
		}
		info.Key = k
	}
	return info, nil
}

func (s *Server) handleGetAccess(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	info, err := s.accessInfoFor(a)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleSetAccess(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	var req struct {
		Method    string `json:"method"`
		RepoURL   string `json:"repoUrl"`
		Token     string `json:"token"`
		TokenUser string `json:"tokenUser"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	method := gitauth.Method(req.Method)
	if !method.Valid() {
		writeErr(w, http.StatusBadRequest, errors.New("choose public, SSH deploy key or access token"))
		return
	}
	repo := strings.TrimSpace(req.RepoURL)
	if repo == "" {
		repo = a.RepoURL
	}
	repo, err = gitauth.NormalizeRepoURL(method, repo)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	var token *string
	user := ""
	switch method {
	case gitauth.Token:
		user = strings.TrimSpace(req.TokenUser)
		if len(user) > 100 || strings.ContainsAny(user, " \t\r\n\x00") {
			writeErr(w, http.StatusBadRequest, errors.New("that token username isn't valid"))
			return
		}
		switch {
		case req.Token != "":
			t := strings.TrimSpace(req.Token)
			token = &t
		case a.AccessToken == "" || gitauth.Method(a.AccessMethod) != gitauth.Token:
			writeErr(w, http.StatusBadRequest, errors.New("enter an access token"))
			return
		}
	default:
		empty := ""
		token = &empty // leaving token mode forgets the stored token
	}

	if method == gitauth.SSH {
		if k, err := gitauth.LoadKey(s.Paths, a.ID); err != nil || k == nil {
			if _, err := gitauth.GenerateKey(s.Paths, a.ID, "deployhelper:"+a.Name); err != nil {
				log.Printf("generate deploy key: %v", err)
				writeErr(w, http.StatusInternalServerError, errors.New("could not create a deploy key"))
				return
			}
		}
	} else {
		_ = gitauth.RemoveKey(s.Paths, a.ID)
	}

	if err := s.DB.SetAppAccess(a.ID, repo, string(method), user, token); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(r, "changed repository access for "+a.Name+" to "+string(method))

	a, _ = s.DB.GetApp(a.ID)
	info, err := s.accessInfoFor(a)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleRegenerateKey(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	if gitauth.Method(a.AccessMethod) != gitauth.SSH {
		writeErr(w, http.StatusConflict, errors.New("this app doesn't use an SSH deploy key"))
		return
	}
	k, err := gitauth.GenerateKey(s.Paths, a.ID, "deployhelper:"+a.Name)
	if err != nil {
		log.Printf("regenerate deploy key: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("could not create a deploy key"))
		return
	}
	s.audit(r, "regenerated the deploy key for "+a.Name)
	writeJSON(w, http.StatusOK, k)
}

func (s *Server) handleTestAccess(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	if gitauth.Method(a.AccessMethod) == gitauth.System && a.Adoption == nil {
		// A new app on the server's own access may have been given the address its access
		// can't use (https for an SSH key): switch it to the one that works.
		res, used := gitauth.TestSystemAccess(r.Context(), s.Paths, a.RepoURL, a.Branch)
		if res.OK && used != a.RepoURL {
			if err := s.DB.SetAppAccess(a.ID, used, a.AccessMethod, "", nil); err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			s.audit(r, "changed the repository address of "+a.Name+" to "+used)
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	res := gitauth.TestAccess(r.Context(), s.Paths, a.ID, gitauth.Method(a.AccessMethod),
		a.RepoURL, a.Branch, a.AccessUser, a.AccessToken)
	writeJSON(w, http.StatusOK, res)
}

// handleProbeAccess checks a repository before any app exists, using the git access already
// on the server (the SSH keys and credentials of the user running the agent). The New app
// form calls it so a repo the server can already reach needs no deploy key or token.
func (s *Server) handleProbeAccess(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RepoURL string `json:"repoUrl"`
		Branch  string `json:"branch"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("invalid request"))
		return
	}
	repo, err := gitauth.NormalizeRepoURL(gitauth.System, req.RepoURL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res, used := gitauth.TestSystemAccess(r.Context(), s.Paths, repo, strings.TrimSpace(req.Branch))
	writeJSON(w, http.StatusOK, map[string]any{"ok": res.OK, "message": res.Message, "repoUrl": used})
}

// ---- deploy folders ----

func (s *Server) ensureAppFolders(a *db.App) error {
	return os.MkdirAll(a.Workdir, 0o755)
}
