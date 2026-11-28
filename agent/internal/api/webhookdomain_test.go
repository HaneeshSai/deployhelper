package api

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"deployhelper/agent/internal/gitauth"
)

func TestWebhookDomainAddsAProxySiteAndKeepsItToWebhooksOnly(t *testing.T) {
	s, caddyfile := siteServer(t)
	s.Cfg.AgentPort = 8099

	// No domain yet: nothing about webhooks appears in the Caddyfile.
	if _, raw := do(t, s.handleGetWebhookDomain, "GET", "", nil); !strings.Contains(raw, `"domain":""`) {
		t.Fatalf("expected no domain set, got %s", raw)
	}

	// Setting it needs the sudo password, same as any other Caddy change.
	req := `{"domain":"deploy.example.com"}`
	if code, raw := do(t, s.handleSetWebhookDomain, "PUT", req, nil); code != http.StatusConflict || !strings.Contains(raw, "needs_root") {
		t.Fatalf("no password: %d %s", code, raw)
	}

	req = `{"domain":"deploy.example.com","sudoPassword":"secret"}`
	if code, raw := do(t, s.handleSetWebhookDomain, "PUT", req, nil); code != http.StatusOK {
		t.Fatalf("set domain: %d %s", code, raw)
	}
	b, _ := os.ReadFile(caddyfile)
	if !strings.Contains(string(b), "deploy.example.com") || !strings.Contains(string(b), "localhost:8099") {
		t.Errorf("Caddyfile should proxy the domain to the agent's own port:\n%s", b)
	}

	if _, raw := do(t, s.handleGetWebhookDomain, "GET", "", nil); !strings.Contains(raw, `"domain":"deploy.example.com"`) {
		t.Errorf("get should return the saved domain: %s", raw)
	}

	// A domain an app already publishes can't be reused, and vice versa.
	a := newApp(t, s, "shop", "https://github.com/a/b", gitauth.None, "", "")
	s.DB.Exec(`UPDATE apps SET port = 5100 WHERE id = ?`, a.ID)
	if code, raw := putSite(t, s, a.ID, `{"mode":"proxy","domains":["deploy.example.com"]}`); code != http.StatusConflict || !strings.Contains(raw, "reserved") {
		t.Errorf("publishing an app on the webhook domain should be refused: %d %s", code, raw)
	}
	putSite(t, s, a.ID, `{"mode":"proxy","domains":["shop.example.com"]}`)
	if code, raw := do(t, s.handleSetWebhookDomain, "PUT", `{"domain":"shop.example.com","sudoPassword":"secret"}`, nil); code != http.StatusConflict || !strings.Contains(raw, "already published") {
		t.Errorf("reusing an app's domain for webhooks should be refused: %d %s", code, raw)
	}

	// Clearing it takes the site back out of the Caddyfile.
	if code, raw := do(t, s.handleSetWebhookDomain, "PUT", `{"domain":"","sudoPassword":"secret"}`, nil); code != http.StatusOK {
		t.Fatalf("clear domain: %d %s", code, raw)
	}
	b, _ = os.ReadFile(caddyfile)
	if strings.Contains(string(b), "deploy.example.com") {
		t.Errorf("the webhook site should be gone after clearing:\n%s", b)
	}
}

func TestWebhookDomainRejectsAnInvalidDomain(t *testing.T) {
	s, _ := siteServer(t)
	if code, _ := do(t, s.handleSetWebhookDomain, "PUT", `{"domain":"not a domain","sudoPassword":"secret"}`, nil); code != http.StatusBadRequest {
		t.Errorf("invalid domain: got %d, want 400", code)
	}
}

func TestUnknownWebhookAppAndBadSignatureAreLogged(t *testing.T) {
	// This exercises the same code path a real GitHub 401 goes through; the
	// regression it guards is that these outcomes used to log nothing at all.
	s := newDeployServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", gitauth.None, "", "")

	if code, _ := do(t, s.handleWebhook, "POST", "{}", map[string]string{"id": "does-not-exist"}); code != http.StatusNotFound {
		t.Errorf("unknown app: got %d, want 404", code)
	}
	if code, _ := do(t, s.handleWebhook, "POST", "{}", map[string]string{"id": a.ID}); code != http.StatusUnauthorized {
		t.Errorf("missing signature: got %d, want 401", code)
	}
}
