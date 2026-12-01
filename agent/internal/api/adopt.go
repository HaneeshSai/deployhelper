package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
	"deployhelper/agent/internal/services"
	"deployhelper/agent/internal/sysunit"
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
func (s *Server) adoptionFor(ctx context.Context, workdir, asked, buildDir, serviceUnit string, method gitauth.Method) (*db.Adoption, error) {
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
	ad := &db.Adoption{KeepRemote: method == gitauth.None || method == gitauth.System}
	if serviceUnit != "" {
		if !services.ValidUnit(serviceUnit) {
			return nil, fmt.Errorf("%q isn't a service name", serviceUnit)
		}
		if prot, why := services.Protected(serviceUnit); prot || strings.HasPrefix(serviceUnit, "deployhelper-") {
			if why == "" {
				why = "deployhelper manages those itself"
			}
			return nil, fmt.Errorf("%s can't be adopted: %s", serviceUnit, why)
		}
		if !sysunit.ExistsUnit(ctx, serviceUnit) {
			return nil, fmt.Errorf("there is no service called %s on this server", serviceUnit)
		}
		for _, a := range apps {
			if a.ServiceUnit() == serviceUnit {
				return nil, domainError{http.StatusConflict, fmt.Errorf("%s is already deployed by the app %q", serviceUnit, a.Name)}
			}
		}
		ad.ServiceUnit = serviceUnit
	}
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

type adoptManyReq struct {
	Items []createAppReq `json:"items"`
}

type adoptResult struct {
	Name  string  `json:"name"`
	OK    bool    `json:"ok"`
	Error string  `json:"error,omitempty"`
	App   *db.App `json:"app,omitempty"`
}

// handleAdoptMany turns several existing sites and services into apps in one go (the
// "set up auto-deploy" page). Each is created on its own: one that can't be (a name
// that's taken, a folder that isn't a git checkout) is reported and the others still
// go through. The answer includes each app's webhook secret, which is what has to be
// pasted into GitHub.
func (s *Server) handleAdoptMany(w http.ResponseWriter, r *http.Request) {
	var req adoptManyReq
	if !decode(w, r, &req) {
		return
	}
	if len(req.Items) == 0 || len(req.Items) > 60 {
		writeErr(w, http.StatusBadRequest, errors.New("choose between 1 and 60 projects"))
		return
	}
	out := make([]adoptResult, 0, len(req.Items))
	made := 0
	for _, item := range req.Items {
		item.Adopt = true
		a, _, err := s.createApp(r.Context(), item)
		if err != nil {
			out = append(out, adoptResult{Name: item.Name, Error: err.Error()})
			continue
		}
		made++
		out = append(out, adoptResult{Name: a.Name, OK: true, App: a})
	}
	s.audit(r, fmt.Sprintf("adopted %d existing project(s) for auto-deploy", made))
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}
