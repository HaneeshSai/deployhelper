package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func putConsole(t *testing.T, s *Server, body string) (int, string) {
	t.Helper()
	return do(t, s.handleSetConsoleDomain, "PUT", body, nil)
}

func TestConsoleDomainPutsThePanelBehindCaddyAndBackOut(t *testing.T) {
	s, caddyfile := siteServer(t)
	s.Cfg.AgentPort = 8099

	if code, raw := putConsole(t, s, `{"domain":"devops.example.com","sudoPassword":"secret"}`); code != 200 {
		t.Fatalf("set: %d %s", code, raw)
	}
	got := mustRead(t, caddyfile)
	if !strings.HasPrefix(got, yourCaddyfile) {
		t.Errorf("your own sites must stay exactly as they were:\n%s", got)
	}
	if !strings.Contains(got, "# app: deployhelper-console\ndevops.example.com {\n    reverse_proxy localhost:8099\n}") {
		t.Errorf("the console site is missing:\n%s", got)
	}
	// What the System page and the install command read back.
	if code, raw := do(t, s.handleGetConsoleDomain, "GET", "", nil); code != 200 || !strings.Contains(raw, `"domain":"devops.example.com"`) {
		t.Errorf("get: %d %s", code, raw)
	}

	if code, raw := putConsole(t, s, `{"domain":"","sudoPassword":"secret"}`); code != 200 {
		t.Fatalf("clear: %d %s", code, raw)
	}
	if got := mustRead(t, caddyfile); strings.Contains(got, "deployhelper-console") || strings.Contains(got, "devops.example.com") {
		t.Errorf("clearing left the site behind:\n%s", got)
	}
	if !strings.Contains(mustRead(t, caddyfile), "n8n.example.com") {
		t.Error("clearing removed one of your own sites")
	}
}

func TestConsoleDomainCannotClashWithAnAppOrTheWebhookDomain(t *testing.T) {
	s, _ := siteServer(t)
	s.Cfg.AgentPort = 8099
	app := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	s.DB.Exec(`UPDATE apps SET port = 5100 WHERE id = ?`, app.ID)
	if code, raw := putSite(t, s, app.ID, `{"mode":"proxy","domains":["shop.example.com"]}`); code != 200 {
		t.Fatalf("publish: %d %s", code, raw)
	}

	if code, raw := putConsole(t, s, `{"domain":"shop.example.com","sudoPassword":"secret"}`); code != 409 || !strings.Contains(raw, "already published by the app") {
		t.Errorf("a domain an app uses: %d %s", code, raw)
	}
	if code, raw := do(t, s.handleSetWebhookDomain, "PUT", `{"domain":"hooks.example.com","sudoPassword":"secret"}`, nil); code != 200 {
		t.Fatalf("webhook domain: %d %s", code, raw)
	}
	if code, raw := putConsole(t, s, `{"domain":"hooks.example.com","sudoPassword":"secret"}`); code != 409 || !strings.Contains(raw, "webhook receiver") {
		t.Errorf("the webhook domain as the console domain: %d %s", code, raw)
	}
	// ...and an app can't take the console's domain afterwards.
	if code, raw := putConsole(t, s, `{"domain":"devops.example.com","sudoPassword":"secret"}`); code != 200 {
		t.Fatalf("console domain: %d %s", code, raw)
	}
	if code, raw := putSite(t, s, app.ID, `{"mode":"proxy","domains":["devops.example.com"]}`); code != 409 || !strings.Contains(raw, "console") {
		t.Errorf("an app taking the console's domain: %d %s", code, raw)
	}
	// Capitals are folded to lower case rather than refused.
	if code, raw := putConsole(t, s, `{"domain":"  DevOps.Example.COM ","sudoPassword":"secret"}`); code != 200 || !strings.Contains(raw, `"domain":"devops.example.com"`) {
		t.Errorf("a mixed-case domain: %d %s", code, raw)
	}
	for _, bad := range []string{"no spaces.example.com", "*.example.com", "x/y.example.com", "localhost"} {
		if code, _ := putConsole(t, s, `{"domain":"`+bad+`","sudoPassword":"secret"}`); code != 400 {
			t.Errorf("domain %q accepted (%d)", bad, code)
		}
	}
}

func TestACaddyRefusalLeavesNoConsoleDomainBehind(t *testing.T) {
	s, caddyfile := siteServer(t)
	s.Cfg.AgentPort = 8099
	before := mustRead(t, caddyfile)
	// The stand-in caddy rejects fail.example.com the way real Caddy rejects a duplicate.
	if code, raw := putConsole(t, s, `{"domain":"fail.example.com","sudoPassword":"secret"}`); code != 400 || !strings.Contains(raw, "nothing was changed") {
		t.Fatalf("a refused domain: %d %s", code, raw)
	}
	if got := mustRead(t, caddyfile); got != before {
		t.Errorf("the Caddyfile changed after a refusal:\n%s", got)
	}
	if code, raw := do(t, s.handleGetConsoleDomain, "GET", "", nil); !strings.Contains(raw, `"domain":""`) {
		t.Errorf("the refused domain was still saved: %d %s", code, raw)
	}
}

// The git host's domain must forward only /webhooks/*. With the password login
// there is no Host filter any more, so Caddy itself must refuse everything else.
func TestWebhookDomainForwardsOnlyWebhooks(t *testing.T) {
	s, caddyfile := siteServer(t)
	s.Cfg.AgentPort = 8099
	if code, raw := do(t, s.handleSetWebhookDomain, "PUT", `{"domain":"hooks.example.com","sudoPassword":"secret"}`, nil); code != 200 {
		t.Fatalf("set: %d %s", code, raw)
	}
	got := mustRead(t, caddyfile)
	for _, want := range []string{"hooks.example.com {", "handle /webhooks/* {", "reverse_proxy localhost:8099", `respond "not found" 404`} {
		if !strings.Contains(got, want) {
			t.Errorf("webhook site is missing %q:\n%s", want, got)
		}
	}
	block := got[strings.Index(got, "hooks.example.com {"):]
	if strings.Count(block, "reverse_proxy") != 1 || strings.Contains(strings.Split(block, "handle {")[1], "reverse_proxy") {
		t.Errorf("only the /webhooks/* path may be forwarded:\n%s", block)
	}
}

// Behind Caddy on this machine, every visitor arrives from 127.0.0.1. Their real
// address comes from X-Forwarded-For, but only when the connection is local, so
// it can't be faked from the network.
func TestClientIPUsesTheForwardedAddressOnlyBehindALocalProxy(t *testing.T) {
	mk := func(remote, xff string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		return r
	}
	for _, c := range []struct {
		name, remote, xff, want string
	}{
		{"direct visitor", "198.51.100.7:5555", "", "198.51.100.7"},
		{"behind caddy", "127.0.0.1:41000", "203.0.113.9", "203.0.113.9"},
		{"behind caddy over IPv6", "[::1]:41000", "2001:db8::5", "2001:db8::5"},
		{"the last hop is the proxy's, not the visitor's claim", "127.0.0.1:41000", "6.6.6.6, 203.0.113.9", "203.0.113.9"},
		{"a remote client can't pose as someone else", "198.51.100.7:5555", "10.0.0.1", "198.51.100.7"},
		{"garbage in the header is ignored", "127.0.0.1:41000", "not-an-ip", "127.0.0.1"},
	} {
		if got := clientIP(mk(c.remote, c.xff)); got != c.want {
			t.Errorf("%s: clientIP = %q, want %q", c.name, got, c.want)
		}
	}
}

// One visitor's wrong passwords must not lock out everyone coming through Caddy.
func TestOneVisitorsGuessesDoNotLockOutOthersBehindTheProxy(t *testing.T) {
	s, owner := ownerServer(t, true)
	if err := owner.Set(t.Context(), "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	s.limiter = newRateLimiter(1000, time.Minute)
	login := func(visitor, pw string) int {
		req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"password":"`+pw+`"}`))
		req.Host, req.RemoteAddr = "devops.example.com", "127.0.0.1:40000"
		req.Header.Set("X-Forwarded-For", visitor)
		req.Header.Set("X-Forwarded-Proto", "https")
		rec := httptest.NewRecorder()
		s.Handler.ServeHTTP(rec, req)
		if rec.Code == 200 && !strings.Contains(rec.Header().Get("Strict-Transport-Security"), "max-age") {
			t.Error("an HTTPS answer should carry Strict-Transport-Security")
		}
		return rec.Code
	}
	for i := 0; i < 8; i++ {
		login("203.0.113.66", "wrong guess")
	}
	if code := login("203.0.113.66", "correct horse battery"); code != 429 {
		t.Errorf("the guesser should be locked out, got %d", code)
	}
	if code := login("198.51.100.20", "correct horse battery"); code != 200 {
		t.Errorf("another visitor behind the same proxy must still get in, got %d", code)
	}
}

func TestWebhookBasePrefersTheWebhookOnlyDomain(t *testing.T) {
	s, _ := siteServer(t)
	s.Cfg.AgentPort = 8099
	get := func() map[string]string {
		_, raw := do(t, s.handleWebhookBase, "GET", "", nil)
		var m map[string]string
		json.Unmarshal([]byte(raw), &m)
		return m
	}
	if m := get(); m["url"] != "" || m["source"] != "" {
		t.Errorf("nothing set: %v", m)
	}
	putConsole(t, s, `{"domain":"devops.example.com","sudoPassword":"secret"}`)
	if m := get(); m["url"] != "https://devops.example.com" || m["source"] != "console-domain" {
		t.Errorf("console domain only: %v", m)
	}
	do(t, s.handleSetWebhookDomain, "PUT", `{"domain":"hooks.example.com","sudoPassword":"secret"}`, nil)
	if m := get(); m["url"] != "https://hooks.example.com" || m["source"] != "webhook-domain" || m["consoleDomain"] != "devops.example.com" {
		t.Errorf("both set: %v", m)
	}
}
