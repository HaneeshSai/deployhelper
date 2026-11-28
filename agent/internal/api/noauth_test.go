package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/runner"
	"deployhelper/agent/internal/wsstream"
)

func noAuthServer(t *testing.T, cfg Config) *Server {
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
	cfg.Paths = paths
	cfg.AuthDisabled = true
	s, err := New(database, nil, wsstream.NewHub(), runner.New(wsstream.NewHub(), paths.Logs()), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func get(s *Server, method, path, host, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Host = host
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	s.Handler.ServeHTTP(rec, req)
	return rec
}

func TestLoginOffTreatsLocalRequestsAsTheOwner(t *testing.T) {
	s := noAuthServer(t, Config{Version: "9.9.9"})

	for _, host := range []string{"localhost:8099", "127.0.0.1:8099", "[::1]:8099", "localhost"} {
		if rec := get(s, "GET", "/api/apps", host, ""); rec.Code != http.StatusOK {
			t.Errorf("Host %s: got %d, want 200", host, rec.Code)
		}
	}
	rec := get(s, "GET", "/api/auth/me", "localhost:8099", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"email":"local"`) {
		t.Errorf("me: %d %s", rec.Code, rec.Body.String())
	}
	rec = get(s, "GET", "/api/system/info", "localhost:8099", "")
	if !strings.Contains(rec.Body.String(), `"auth":false`) || !strings.Contains(rec.Body.String(), `"version":"9.9.9"`) {
		t.Errorf("system info must tell the console the login is off: %s", rec.Body.String())
	}
	for _, path := range []string{"/api/auth/login", "/api/auth/register"} {
		if rec := get(s, "POST", path, "localhost:8099", ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s should not exist without accounts, got %d", path, rec.Code)
		}
	}
}

// With no login, the Host header is what separates a real local visit from a
// web page using DNS rebinding to reach 127.0.0.1.
func TestLoginOffRejectsDNSRebindingHosts(t *testing.T) {
	s := noAuthServer(t, Config{})
	for _, host := range []string{"evil.example.com:8099", "192.168.1.20:8099", "203.0.113.5", "localhost.evil.com:8099"} {
		rec := get(s, "GET", "/api/apps", host, "http://"+host)
		if rec.Code != http.StatusForbidden {
			t.Errorf("Host %s reached the API (status %d)", host, rec.Code)
		}
		// The terminal is a root shell; it must be behind the same rule.
		if rec := get(s, "GET", "/api/terminal", host, "http://"+host); rec.Code != http.StatusForbidden {
			t.Errorf("Host %s reached the terminal (status %d)", host, rec.Code)
		}
	}
	// A cross-site page on localhost is still refused by the origin rule.
	if rec := get(s, "POST", "/api/apps", "localhost:8099", "https://evil.example.com"); rec.Code != http.StatusForbidden {
		t.Errorf("a foreign Origin must not be able to write: %d", rec.Code)
	}
}

func TestLoginOffWebhooksAndExplicitOptIns(t *testing.T) {
	s := noAuthServer(t, Config{})
	// GitHub reaches webhooks under the server's own name; they carry a signature.
	if rec := get(s, "POST", "/webhooks/nope", "panel.example.com", ""); rec.Code == http.StatusForbidden {
		t.Error("webhooks must not be blocked by the loopback Host rule")
	}
	// Extra names can be allowed explicitly.
	s2 := noAuthServer(t, Config{AllowedHosts: []string{"panel.example.com"}})
	if rec := get(s2, "GET", "/api/apps", "panel.example.com", ""); rec.Code != http.StatusOK {
		t.Errorf("an explicitly allowed host: got %d", rec.Code)
	}
	// Public mode drops the Host rule entirely; that is the operator's choice.
	s3 := noAuthServer(t, Config{AllowPublicNoAuth: true})
	if rec := get(s3, "GET", "/api/apps", "203.0.113.5:8099", ""); rec.Code != http.StatusOK {
		t.Errorf("public opt-in: got %d", rec.Code)
	}
}
