package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"deployhelper/agent/internal/pgadmin"
	"deployhelper/agent/internal/privileged"
)

const pgAdminSetting = "pg_admin_url"

var errNotConnected = errors.New("postgres is not connected")

// pgURL returns the superuser connection URL: POSTGRES_ADMIN_URL if set (dev
// or a hand-configured server), otherwise the one Bootstrap saved.
func (s *Server) pgURL() (url, source string) {
	if v := os.Getenv("POSTGRES_ADMIN_URL"); v != "" {
		return v, "env"
	}
	if v, err := s.DB.GetSetting(pgAdminSetting); err == nil && v != "" {
		return v, "bootstrap"
	}
	return "", ""
}

func (s *Server) pgManager() (*pgadmin.Manager, error) {
	url, _ := s.pgURL()
	if url == "" {
		return nil, errNotConnected
	}
	return pgadmin.New(url, s.Cfg.ProtectedDatabases, s.Cfg.ProtectedRoles)
}

func (s *Server) audit(r *http.Request, action string) {
	who := "unknown"
	if u := userFrom(r.Context()); u != nil {
		who = u.Email
	}
	log.Printf("audit: %s by %s", action, who)
}

func writePgErr(w http.ResponseWriter, err error) {
	var ie *pgadmin.InputError
	var pe *pgconn.PgError
	switch {
	case errors.Is(err, errNotConnected):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "not_connected"})
	case errors.As(err, &ie):
		writeErr(w, http.StatusBadRequest, ie)
	case errors.As(err, &pe):
		writeErr(w, http.StatusBadRequest, errors.New(pgadmin.Message(err)))
	default:
		writeErr(w, http.StatusBadGateway, errors.New("could not reach PostgreSQL: "+pgadmin.Message(err)))
	}
}

// withPG resolves the manager once and reports a not-connected error itself.
func (s *Server) withPG(h func(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		m, err := s.pgManager()
		if err != nil {
			writePgErr(w, err)
			return
		}
		h(w, r, m)
	}
}

func pgInstalled() bool {
	for _, bin := range []string{"psql", "postgres", "pg_ctl"} {
		if _, err := exec.LookPath(bin); err == nil {
			return true
		}
	}
	matches, _ := filepath.Glob("/usr/lib/postgresql/*/bin/postgres")
	return len(matches) > 0
}

func (s *Server) pgStatusPayload(ctx context.Context) map[string]any {
	installed := pgInstalled()
	out := map[string]any{
		"connected":     false,
		"installed":     installed,
		"root":          isRoot(),
		"needsPassword": !isRoot(),
		"canBootstrap":  installed,
	}
	url, source := s.pgURL()
	if url == "" {
		return out
	}
	out["source"] = source
	m, err := pgadmin.New(url, nil, nil)
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := m.Status(ctx)
	if err != nil {
		out["error"] = pgadmin.Message(err)
		return out
	}
	out["connected"] = true
	out["version"], out["host"], out["port"] = st.Version, st.Host, st.Port
	return out
}

func (s *Server) handlePGStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.pgStatusPayload(r.Context()))
}

func (s *Server) handlePGConnect(w http.ResponseWriter, r *http.Request) {
	sudoPassword, ok := s.sudoFor(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	url, err := pgadmin.Bootstrap(ctx, pgadmin.BootstrapOptions{SudoPassword: sudoPassword})
	switch {
	case errors.Is(err, privileged.ErrBadPassword):
		writeErr(w, http.StatusForbidden, err)
		return
	case err != nil:
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.DB.SetSetting(pgAdminSetting, url); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(r, "connected PostgreSQL (created "+pgadmin.AdminRole+")")
	writeJSON(w, http.StatusOK, s.pgStatusPayload(r.Context()))
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("invalid request body"))
		return false
	}
	return true
}

func (s *Server) handlePGListDatabases(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	v, err := m.ListDatabases(r.Context())
	if err != nil {
		writePgErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handlePGCreateDatabase(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	var req struct{ Name, Owner string }
	if !decode(w, r, &req) {
		return
	}
	if err := m.CreateDatabase(r.Context(), req.Name, req.Owner); err != nil {
		writePgErr(w, err)
		return
	}
	s.audit(r, "created database "+req.Name)
	writeJSON(w, http.StatusCreated, map[string]string{"name": req.Name})
}

func (s *Server) handlePGDropDatabase(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	name := r.PathValue("db")
	if err := m.DropDatabase(r.Context(), name); err != nil {
		writePgErr(w, err)
		return
	}
	s.audit(r, "dropped database "+name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePGListRoles(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	v, err := m.ListRoles(r.Context())
	if err != nil {
		writePgErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handlePGCreateRole(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	var req struct{ Name, Password string }
	if !decode(w, r, &req) {
		return
	}
	pw, err := m.CreateRole(r.Context(), req.Name, req.Password)
	if err != nil {
		writePgErr(w, err)
		return
	}
	s.audit(r, "created role "+req.Name)
	writeJSON(w, http.StatusCreated, map[string]string{"name": req.Name, "password": pw})
}

func (s *Server) handlePGResetPassword(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	var req struct{ Password string }
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req)
	name := r.PathValue("role")
	pw, err := m.ResetPassword(r.Context(), name, req.Password)
	if err != nil {
		writePgErr(w, err)
		return
	}
	s.audit(r, "reset password for role "+name)
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "password": pw})
}

func (s *Server) handlePGDropRole(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	name := r.PathValue("role")
	if err := m.DropRole(r.Context(), name); err != nil {
		writePgErr(w, err)
		return
	}
	s.audit(r, "dropped role "+name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePGProvision(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	var req struct{ Name string }
	if !decode(w, r, &req) {
		return
	}
	creds, err := m.Provision(r.Context(), req.Name)
	if err != nil {
		writePgErr(w, err)
		return
	}
	s.audit(r, "provisioned database and role "+req.Name)
	writeJSON(w, http.StatusCreated, creds)
}

func (s *Server) handlePGListTables(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	v, err := m.ListTables(r.Context(), r.PathValue("db"))
	if err != nil {
		writePgErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handlePGTableInfo(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	v, err := m.TableInfo(r.Context(), r.PathValue("db"), r.PathValue("schema"), r.PathValue("table"))
	if err != nil {
		writePgErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handlePGRows(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	v, err := m.Rows(r.Context(), r.PathValue("db"), r.PathValue("schema"), r.PathValue("table"),
		pgadmin.RowsOptions{Limit: limit, Offset: offset, Sort: q.Get("sort"), Desc: q.Get("dir") == "desc"})
	if err != nil {
		writePgErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handlePGCreateTable(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	var req struct {
		Schema  string              `json:"schema"`
		Name    string              `json:"name"`
		Columns []pgadmin.ColumnDef `json:"columns"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Schema == "" {
		req.Schema = "public"
	}
	db := r.PathValue("db")
	sql, err := m.CreateTable(r.Context(), db, req.Schema, req.Name, req.Columns)
	if err != nil {
		writePgErr(w, err)
		return
	}
	s.audit(r, "created table "+db+"."+req.Schema+"."+req.Name)
	writeJSON(w, http.StatusCreated, map[string]string{"sql": sql})
}

func (s *Server) handlePGDropTable(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	db, schema, table := r.PathValue("db"), r.PathValue("schema"), r.PathValue("table")
	if err := m.DropTable(r.Context(), db, schema, table); err != nil {
		writePgErr(w, err)
		return
	}
	s.audit(r, "dropped table "+db+"."+schema+"."+table)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePGQuery(w http.ResponseWriter, r *http.Request, m *pgadmin.Manager) {
	var req struct{ SQL string }
	if !decode(w, r, &req) {
		return
	}
	db := r.PathValue("db")
	res, err := m.Query(r.Context(), db, req.SQL, 0)
	if err != nil {
		writePgErr(w, err)
		return
	}
	s.audit(r, "ran "+strconv.Itoa(len(res))+" statement(s) on "+db)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) pgRoutes() {
	s.Mux.HandleFunc("GET /api/pg/status", s.handlePGStatus)
	s.Mux.HandleFunc("POST /api/pg/connect", s.handlePGConnect)

	s.Mux.HandleFunc("GET /api/pg/databases", s.withPG(s.handlePGListDatabases))
	s.Mux.HandleFunc("POST /api/pg/databases", s.withPG(s.handlePGCreateDatabase))
	s.Mux.HandleFunc("DELETE /api/pg/databases/{db}", s.withPG(s.handlePGDropDatabase))

	s.Mux.HandleFunc("GET /api/pg/roles", s.withPG(s.handlePGListRoles))
	s.Mux.HandleFunc("POST /api/pg/roles", s.withPG(s.handlePGCreateRole))
	s.Mux.HandleFunc("POST /api/pg/roles/{role}/password", s.withPG(s.handlePGResetPassword))
	s.Mux.HandleFunc("DELETE /api/pg/roles/{role}", s.withPG(s.handlePGDropRole))

	s.Mux.HandleFunc("POST /api/pg/provision", s.withPG(s.handlePGProvision))

	s.Mux.HandleFunc("GET /api/pg/databases/{db}/tables", s.withPG(s.handlePGListTables))
	s.Mux.HandleFunc("POST /api/pg/databases/{db}/tables", s.withPG(s.handlePGCreateTable))
	s.Mux.HandleFunc("GET /api/pg/databases/{db}/tables/{schema}/{table}", s.withPG(s.handlePGTableInfo))
	s.Mux.HandleFunc("DELETE /api/pg/databases/{db}/tables/{schema}/{table}", s.withPG(s.handlePGDropTable))
	s.Mux.HandleFunc("GET /api/pg/databases/{db}/tables/{schema}/{table}/rows", s.withPG(s.handlePGRows))
	s.Mux.HandleFunc("POST /api/pg/databases/{db}/query", s.withPG(s.handlePGQuery))
}
