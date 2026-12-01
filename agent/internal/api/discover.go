package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"deployhelper/agent/internal/dbscan"
)

type sqliteFound struct {
	dbscan.SQLiteFile
	App   string `json:"app,omitempty"`
	AppID string `json:"appId,omitempty"`
}

// handleDatabasesDiscover reports the database servers on this machine and the
// SQLite files in app folders. ?path=/some/folder (repeatable) adds folders to
// look in.
func (s *Server) handleDatabasesDiscover(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	engines := dbscan.Engines(ctx)
	if connected, _ := s.pgStatusPayload(ctx)["connected"].(bool); connected {
		for i := range engines {
			if engines[i].ID == "postgres" {
				engines[i].Managed = true
			}
		}
	}

	apps, _ := s.DB.ListApps()
	roots := []string{s.appsRoot()}
	for _, a := range apps {
		roots = append(roots, a.Workdir)
	}
	for _, p := range r.URL.Query()["path"] {
		p = filepath.Clean(p)
		if !filepath.IsAbs(p) || p == "/" || p == s.Paths.Data || strings.HasPrefix(p, s.Paths.Data+string(filepath.Separator)) {
			continue // the agent's own data (keys, its database) is never listed
		}
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			roots = append(roots, p)
		}
	}
	roots = uniqueStrings(roots)

	files := dbscan.FindSQLite(ctx, roots)
	out := make([]sqliteFound, 0, len(files))
	for _, f := range files {
		row := sqliteFound{SQLiteFile: f}
		for _, a := range apps {
			wd := strings.TrimRight(a.Workdir, "/")
			if wd != "" && (f.Path == wd || strings.HasPrefix(f.Path, wd+"/")) {
				row.App, row.AppID = a.Name, a.ID
				break
			}
		}
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"engines": engines, "sqlite": out, "scanned": roots})
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range in {
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
