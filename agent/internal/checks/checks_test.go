package checks

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeResolver map[string]any // value: []string answers, or an error

func (f fakeResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	switch v := f[host].(type) {
	case []string:
		return v, nil
	case error:
		return nil, v
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func TestDNS(t *testing.T) {
	c := &Checker{Resolver: fakeResolver{
		"ok.example.com":     []string{"203.0.113.10", "2001:db8::1"},
		"wrong.example.com":  []string{"198.51.100.7"},
		"cf.example.com":     []string{"104.21.5.5", "172.67.1.1"},
		"flaky.example.com":  &net.DNSError{Err: "server misbehaving", Name: "flaky.example.com"},
		"v6only.example.com": []string{"2001:db8::5"},
	}}
	ctx := context.Background()
	mine := []string{"203.0.113.10"}

	cases := []struct {
		domain string
		ips    []string
		want   Status
		text   string
	}{
		{"ok.example.com", mine, OK, "Points to this server"},
		{"wrong.example.com", mine, Fail, "198.51.100.7"},
		{"missing.example.com", mine, Fail, "Add an A record"},
		{"cf.example.com", mine, Warn, "Cloudflare"},
		{"flaky.example.com", mine, Warn, "Check again"},
		{"v6only.example.com", mine, Fail, "No DNS record"},
		{"ok.example.com", nil, Warn, "couldn't be detected"},
	}
	for _, tc := range cases {
		got := c.DNS(ctx, tc.domain, tc.ips)
		if got.Status != tc.want || !strings.Contains(got.Message, tc.text) {
			t.Errorf("%s: got %s %q, want %s containing %q", tc.domain, got.Status, got.Message, tc.want, tc.text)
		}
	}
	// The advice must tell you the address to use.
	if m := c.DNS(ctx, "missing.example.com", mine).Message; !strings.Contains(m, "203.0.113.10") {
		t.Errorf("a missing record should say which IP to point at: %s", m)
	}
}

func serve(t *testing.T, status int) (port int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().(*net.TCPAddr).Port
}

func TestPortCheck(t *testing.T) {
	c := NewChecker()
	c.Local.Timeout = 500 * time.Millisecond
	ctx := context.Background()

	if r := c.Port(ctx, serve(t, 200), "App"); r.Status != OK {
		t.Errorf("200: %+v", r)
	}
	if r := c.Port(ctx, serve(t, 404), "App"); r.Status != OK {
		t.Errorf("a 404 still means the app is up: %+v", r)
	}
	if r := c.Port(ctx, serve(t, 500), "App"); r.Status != Warn {
		t.Errorf("500: %+v", r)
	}

	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := l.Addr().(*net.TCPAddr).Port
	l.Close()
	if r := c.Port(ctx, closed, "App"); r.Status != Fail || !strings.Contains(r.Message, "Nothing is listening") {
		t.Errorf("closed port: %+v", r)
	}

	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(2 * time.Second) }))
	defer hang.Close()
	if r := c.Port(ctx, hang.Listener.Addr().(*net.TCPAddr).Port, "App"); r.Status != Warn || !strings.Contains(r.Message, "didn't answer") {
		t.Errorf("hang: %+v", r)
	}
}

func TestHTTPSCheck(t *testing.T) {
	ctx := context.Background()
	handler := func(status int) *httptest.Server {
		s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		t.Cleanup(s.Close)
		return s
	}
	host := func(s *httptest.Server) string { return strings.TrimPrefix(s.URL, "https://") }
	trusting := func(s *httptest.Server) *Checker {
		c := NewChecker()
		c.HTTP = s.Client()
		c.HTTP.CheckRedirect = noRedirect
		return c
	}

	for status, want := range map[int]Status{200: OK, 301: OK, 404: Warn, 403: Warn, 500: Warn, 502: Fail, 503: Fail} {
		s := handler(status)
		if r := trusting(s).HTTPS(ctx, host(s)); r.Status != want {
			t.Errorf("HTTP %d: got %s (%s), want %s", status, r.Status, r.Message, want)
		}
	}
	if r := trusting(handler(502)).HTTPS(ctx, host(handler(502))); !strings.Contains(r.Message, "can't reach the app") {
		t.Errorf("502 should blame the backend: %s", r.Message)
	}

	// An untrusted certificate is what a visitor sees before Caddy has issued one.
	s := handler(200)
	if r := NewChecker().HTTPS(ctx, host(s)); r.Status != Warn || !strings.Contains(r.Message, "certificate isn't ready") {
		t.Errorf("untrusted cert: %+v", r)
	}

	l, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := l.Addr().String()
	l.Close()
	if r := NewChecker().HTTPS(ctx, dead); r.Status != Fail || !strings.Contains(r.Message, "Couldn't connect") {
		t.Errorf("refused: %+v", r)
	}
}

func TestStaticDirAndService(t *testing.T) {
	dir := t.TempDir()
	if r := StaticDir(filepath.Join(dir, "dist")); r.Status != Fail || !strings.Contains(r.Message, "doesn't exist yet") {
		t.Errorf("missing folder: %+v", r)
	}
	os.MkdirAll(filepath.Join(dir, "dist"), 0o755)
	if r := StaticDir(filepath.Join(dir, "dist")); r.Status != Fail || !strings.Contains(r.Message, "no index.html") {
		t.Errorf("empty folder: %+v", r)
	}
	os.WriteFile(filepath.Join(dir, "dist", "index.html"), []byte("<html>"), 0o644)
	if r := StaticDir(filepath.Join(dir, "dist")); r.Status != OK {
		t.Errorf("built: %+v", r)
	}

	for state, want := range map[string]Status{"active": OK, "failed": Fail, "inactive": Fail, "not-installed": Fail, "unknown": Skip} {
		if r := Service(state, "running"); r.Status != want {
			t.Errorf("service %s: %+v", state, r)
		}
	}
}

func TestIPDetector(t *testing.T) {
	d := &IPDetector{Override: "203.0.113.9"}
	if ips := d.IPs(context.Background()); len(ips) != 1 || ips[0] != "203.0.113.9" {
		t.Errorf("override: %v", ips)
	}

	calls := 0
	d = &IPDetector{Lookup: func(context.Context) (string, error) { calls++; return "198.51.100.1", nil }}
	first := d.IPs(context.Background())
	d.IPs(context.Background())
	if len(InterfaceIPs()) == 0 {
		if len(first) != 1 || first[0] != "198.51.100.1" || calls != 1 {
			t.Errorf("behind NAT the outside lookup is used once and cached: %v calls=%d", first, calls)
		}
	} else if calls != 0 {
		t.Error("a machine with a public interface address must not call out")
	}
}
