package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

// post sends a request the way a browser on the same machine would.
func post(s *Server, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return postAs(s, "localhost:8099", nil, path, body, cookies...)
}

// postAs sends one with a chosen Host header and extra headers.
func postAs(s *Server, host string, headers map[string]string, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Host = host
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.Handler.ServeHTTP(rec, req)
	return rec
}

// The panel only listens on 127.0.0.1, but that must not let just anyone choose
// its first password: a web page can make a browser send requests to a name that
// resolves to 127.0.0.1 (DNS rebinding), and a reverse proxy on this machine makes
// outside visitors look local. Both need the setup code.
func TestFirstPasswordOnLoopbackStillRefusesRebindingAndProxies(t *testing.T) {
	s, owner := ownerServer(t, true)
	body := `{"password":"correct horse battery"}`

	if rec := postAs(s, "evil.example.com:8099", nil, "/api/auth/setup", body); rec.Code != http.StatusForbidden {
		t.Errorf("setup via a rebound host name: got %d, want 403", rec.Code)
	}
	for _, h := range []string{"X-Forwarded-For", "X-Real-Ip", "X-Forwarded-Host", "Forwarded"} {
		if rec := postAs(s, "localhost:8099", map[string]string{h: "203.0.113.9"}, "/api/auth/setup", body); rec.Code != http.StatusForbidden {
			t.Errorf("setup through a proxy (%s): got %d, want 403", h, rec.Code)
		}
	}
	req := httptest.NewRequest("GET", "/api/auth/status", nil)
	req.Host = "evil.example.com"
	rec := httptest.NewRecorder()
	s.Handler.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"needsSetupCode":true`) {
		t.Errorf("the sign-in screen should ask for the code here: %s", rec.Body.String())
	}

	// With the code it works, and a genuine local visit still needs none.
	code, _ := owner.SetupCode(t.Context())
	if rec := postAs(s, "evil.example.com:8099", nil, "/api/auth/setup", `{"password":"correct horse battery","code":"`+code+`"}`); rec.Code != http.StatusOK {
		t.Errorf("setup with the code: got %d %s", rec.Code, rec.Body.String())
	}
}

func TestLocalVisitNeedsNoSetupCode(t *testing.T) {
	s, _ := ownerServer(t, true)
	for _, host := range []string{"localhost:8099", "127.0.0.1:8099", "[::1]:8099"} {
		s2, _ := ownerServer(t, true)
		if rec := postAs(s2, host, nil, "/api/auth/setup", `{"password":"correct horse battery"}`); rec.Code != http.StatusOK {
			t.Errorf("host %s: got %d %s", host, rec.Code, rec.Body.String())
		}
	}
	_ = s
}

// A wrong password can't be guessed forever: after a few failures from one
// address even the right password is refused for a while.
func TestRepeatedWrongPasswordsLockGuessingOut(t *testing.T) {
	s, owner := ownerServer(t, true)
	if err := owner.Set(t.Context(), "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	s.limiter = newRateLimiter(1000, time.Minute) // isolate the failure limit from the request limit
	for i := 0; i < 8; i++ {
		if rec := post(s, "/api/auth/login", `{"password":"wrong guess `+strconv.Itoa(i)+`"}`); rec.Code != http.StatusUnauthorized {
			t.Fatalf("guess %d: got %d, want 401", i, rec.Code)
		}
	}
	if rec := post(s, "/api/auth/login", `{"password":"correct horse battery"}`); rec.Code != http.StatusTooManyRequests {
		t.Errorf("after 8 wrong guesses even the right password is refused: got %d, want 429", rec.Code)
	}
	// A different address isn't locked by someone else's guesses.
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"password":"correct horse battery"}`))
	req.Host, req.RemoteAddr = "localhost:8099", "198.51.100.7:4444"
	rec := httptest.NewRecorder()
	s.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("another address: got %d, want 200", rec.Code)
	}
}

// Two people choosing the first password at the same moment must not both
// succeed: the second would silently replace the first's.
func TestFirstPasswordCanOnlyBeSetOnce(t *testing.T) {
	_, owner := ownerServer(t, true)
	var wg sync.WaitGroup
	var won int32
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if owner.SetIfUnset(t.Context(), "password number "+strconv.Itoa(i)) == nil {
				atomic.AddInt32(&won, 1)
			}
		}(i)
	}
	wg.Wait()
	if won != 1 {
		t.Errorf("%d simultaneous setups succeeded, want exactly 1", won)
	}
}

func TestResponsesCarryFramingAndSniffingProtection(t *testing.T) {
	s, _ := ownerServer(t, true)
	rec := postAs(s, "localhost:8099", nil, "/api/auth/logout", `{}`)
	h := rec.Header()
	if h.Get("X-Frame-Options") != "DENY" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("headers = %v", h)
	}
	if h.Get("Cache-Control") != "no-store" {
		t.Errorf("API answers must not be cached: %q", h.Get("Cache-Control"))
	}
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
