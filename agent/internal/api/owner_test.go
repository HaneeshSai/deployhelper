package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/ownerauth"
	"deployhelper/agent/internal/runner"
	"deployhelper/agent/internal/wsstream"
)

func ownerServer(t *testing.T, loopback bool) (*Server, *ownerauth.Store) {
	t.Helper()
	root := t.TempDir()
	paths, err := layout.New(filepath.Join(root, "data"), filepath.Join(root, "apps"))
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(filepath.Join(paths.Data, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	owner, err := ownerauth.Open(database.DB, paths.Data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(database, nil, wsstream.NewHub(), runner.New(wsstream.NewHub(), paths.Logs()),
		Config{Paths: paths, Owner: owner, LoopbackOnly: loopback})
	if err != nil {
		t.Fatal(err)
	}
	return s, owner
}

func post(s *Server, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Host = "panel.example.com"
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.Handler.ServeHTTP(rec, req)
	return rec
}

func sessionOf(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			return c
		}
	}
	t.Fatalf("no session cookie in response (%d): %s", rec.Code, rec.Body.String())
	return nil
}

func statusOf(t *testing.T, s *Server, cookies ...*http.Cookie) map[string]any {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/auth/status", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.Handler.ServeHTTP(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("status body %q: %v", rec.Body.String(), err)
	}
	return out
}

func TestOwnerPasswordGuardsTheAPI(t *testing.T) {
	s, owner := ownerServer(t, true)

	// Nothing is reachable before signing in, but the status endpoint is.
	if rec := get(s, "GET", "/api/apps", "localhost", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("apps without a session: got %d, want 401", rec.Code)
	}
	st := statusOf(t, s)
	if st["mode"] != "owner" || st["configured"] != false || st["signedIn"] != false {
		t.Fatalf("fresh status = %v", st)
	}
	// Signing in before a password exists is refused with a pointer to setup.
	if rec := post(s, "/api/auth/login", `{"password":"whatever123"}`); rec.Code != http.StatusConflict {
		t.Errorf("login before setup: got %d, want 409", rec.Code)
	}

	// Loopback: the first password needs no setup code. Short ones are refused.
	if rec := post(s, "/api/auth/setup", `{"password":"short"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("short password: got %d, want 400", rec.Code)
	}
	rec := post(s, "/api/auth/setup", `{"password":"correct horse battery"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("setup: got %d %s", rec.Code, rec.Body.String())
	}
	cookie := sessionOf(t, rec)

	// A second setup attempt can't take over an existing password.
	if rec := post(s, "/api/auth/setup", `{"password":"another password"}`); rec.Code != http.StatusConflict {
		t.Errorf("second setup: got %d, want 409", rec.Code)
	}

	req := httptest.NewRequest("GET", "/api/apps", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	s.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("apps with the session: got %d, want 200", rec.Code)
	}
	if st := statusOf(t, s, cookie); st["signedIn"] != true {
		t.Errorf("status with session = %v", st)
	}

	// Wrong password is refused; the right one signs in.
	if rec := post(s, "/api/auth/login", `{"password":"nope nope nope"}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: got %d, want 401", rec.Code)
	}
	if rec := post(s, "/api/auth/login", `{"password":"correct horse battery"}`); rec.Code != http.StatusOK {
		t.Errorf("right password: got %d, want 200", rec.Code)
	}

	// Changing the password needs the current one, and signs other browsers out.
	if rec := post(s, "/api/auth/password", `{"currentPassword":"bad","newPassword":"a brand new one"}`, cookie); rec.Code != http.StatusUnauthorized {
		t.Errorf("change with wrong current: got %d, want 401", rec.Code)
	}
	rec = post(s, "/api/auth/password", `{"currentPassword":"correct horse battery","newPassword":"a brand new one"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("change: got %d %s", rec.Code, rec.Body.String())
	}
	newCookie := sessionOf(t, rec)
	req = httptest.NewRequest("GET", "/api/apps", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	s.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("old session after a password change: got %d, want 401", rec.Code)
	}
	if st := statusOf(t, s, newCookie); st["signedIn"] != true {
		t.Errorf("new session status = %v", st)
	}

	// Logging out ends the session.
	post(s, "/api/auth/logout", `{}`, newCookie)
	if ok, _ := owner.ValidSession(t.Context(), newCookie.Value); ok {
		t.Error("session still valid after logout")
	}
}

func TestOwnerSetupFromAnotherMachineNeedsTheCode(t *testing.T) {
	s, owner := ownerServer(t, false)
	if st := statusOf(t, s); st["needsSetupCode"] != true {
		t.Fatalf("status = %v, want needsSetupCode", st)
	}
	if rec := post(s, "/api/auth/setup", `{"password":"correct horse battery"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("setup without a code: got %d, want 403", rec.Code)
	}
	if rec := post(s, "/api/auth/setup", `{"password":"correct horse battery","code":"guess"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("setup with a wrong code: got %d, want 403", rec.Code)
	}
	code, err := owner.SetupCode(t.Context())
	if err != nil || code == "" {
		t.Fatalf("setup code = %q, %v", code, err)
	}
	if rec := post(s, "/api/auth/setup", `{"password":"correct horse battery","code":"`+code+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("setup with the code: got %d %s", rec.Code, rec.Body.String())
	}
	// The code is single use.
	if c, _ := owner.SetupCode(t.Context()); c != "" {
		t.Errorf("setup code still offered after a password exists: %q", c)
	}
}
