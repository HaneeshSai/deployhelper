package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
)

// shellEcho makes a path safe to put inside a double-quoted echo.
func shellEcho(s string) string {
	return strings.NewReplacer(`\\`, "", `"`, "", "`", "", "$", "").Replace(s)
}

// adoptionFor checks that workdir really is an existing git checkout that nothing
// else manages, and records who owns it. The owner comes from the folder itself,
// never from the request. A checkout that already works with the remote it has is
// left on that remote (a token or key already set up in it keeps working) unless the
// user chose another access method.
func (s *Server) adoptionFor(workdir, asked, buildDir string, method gitauth.Method) (*db.Adoption, error) {
	if strings.TrimSpace(asked) == "" {
		return nil, errors.New("choose the project's folder to adopt it")
	}
	info, err := os.Stat(workdir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s doesn't exist on this server", workdir)
	}
	if fi, err := os.Stat(filepath.Join(workdir, ".git")); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("%s isn't a git checkout (no .git folder), so there is nothing to pull into", workdir)
	}
	apps, err := s.DB.ListApps()
	if err != nil {
		return nil, domainError{http.StatusInternalServerError, err}
	}
	for _, a := range apps {
		if a.Workdir == workdir {
			return nil, domainError{http.StatusConflict, fmt.Errorf("%s is already deployed by the app %q", workdir, a.Name)}
		}
	}
	ad := &db.Adoption{KeepRemote: method == gitauth.None}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		ad.OwnerUID, ad.OwnerGID = int(st.Uid), int(st.Gid)
	}
	if buildDir = strings.TrimSpace(buildDir); buildDir != "" {
		bd, err := s.checkFolder(buildDir)
		if err != nil {
			return nil, err
		}
		if rel, err := filepath.Rel(workdir, bd); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, errors.New("the build folder must be inside the project folder")
		}
		ad.BuildDir = bd
	}
	return ad, nil
}
