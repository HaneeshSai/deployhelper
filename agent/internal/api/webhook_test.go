package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
	"deployhelper/agent/internal/gittest"
)

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// hook sends what GitHub sends: a signed body with an event header.
func hook(t *testing.T, s *Server, a *db.App, event, contentType, body string, mutate func(*http.Request)) (int, map[string]string) {
	t.Helper()
	req := httptest.NewRequest("POST", "/webhooks/"+a.ID, strings.NewReader(body))
	req.SetPathValue("id", a.ID)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", "d-"+event)
	req.Header.Set("X-Hub-Signature-256", sign(a.WebhookSecret, []byte(body)))
	if mutate != nil {
		mutate(req)
	}
	rec := httptest.NewRecorder()
	s.handleWebhook(rec, req)
	var out map[string]string
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func waitForDeploys(t *testing.T, s *Server, appID string, want int) []db.DeployLog {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		logs, _ := s.DB.ListDeployLogs(appID)
		done := 0
		for _, l := range logs {
			if l.Status != "running" {
				done++
			}
		}
		if len(logs) == want && done == want {
			return logs
		}
		time.Sleep(50 * time.Millisecond)
	}
	logs, _ := s.DB.ListDeployLogs(appID)
	t.Fatalf("wanted %d finished deploys, have %d", want, len(logs))
	return nil
}

const pushMain = `{"ref":"refs/heads/main","after":"abc","repository":{"full_name":"acme/shop"},"head_commit":{"message":"Fix the cart total\n\nlonger text"}}`

func TestAPushToTheTrackedBranchDeploysAndIsLogged(t *testing.T) {
	s := newDeployServer(t)
	bare := gittest.BareRepo(t, t.TempDir())
	a := newApp(t, s, "shop", bare, gitauth.None, "", "")

	code, out := hook(t, s, a, "push", "application/json", pushMain, nil)
	if code != http.StatusAccepted || out["status"] != "deploy started" {
		t.Fatalf("push: %d %v", code, out)
	}
	logs := waitForDeploys(t, s, a.ID, 1)
	if logs[0].Trigger != "webhook" || logs[0].Status != "success" {
		t.Errorf("deploy = %+v", logs[0])
	}
	list, _ := s.DB.ListWebhookDeliveries(a.ID)
	if len(list) != 1 || list[0].Result != "deployed" || !strings.Contains(list[0].Detail, "Fix the cart total") || list[0].Event != "push" || list[0].Delivery != "d-push" {
		t.Errorf("delivery log = %+v", list)
	}
	if strings.Contains(list[0].Detail, "longer text") {
		t.Errorf("only the first line of the commit message belongs in the log: %q", list[0].Detail)
	}
}

// Only a push to the tracked branch may deploy. Everything else GitHub can send to a
// webhook is answered 200 and ignored, with the reason in the log.
func TestOtherEventsBranchesAndDeletesAreIgnored(t *testing.T) {
	s := newDeployServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", gitauth.None, "", "")

	cases := []struct {
		name, event, body, wantDetail string
	}{
		{"another branch", "push", `{"ref":"refs/heads/feature/x"}`, "this app tracks main"},
		{"a tag", "push", `{"ref":"refs/tags/v1"}`, "this app tracks main"},
		{"a deleted branch", "push", `{"ref":"refs/heads/main","deleted":true}`, "was deleted"},
		{"a push with no ref", "push", `{}`, "this app tracks main"},
		{"an issue event", "issues", `{"ref":"refs/heads/main","action":"opened"}`, "not a push event"},
		{"a star", "star", `{}`, "not a push event"},
		{"a pull request", "pull_request", `{"ref":"refs/heads/main"}`, "not a push event"},
	}
	for _, c := range cases {
		code, out := hook(t, s, a, c.event, "application/json", c.body, nil)
		if code != http.StatusOK || !strings.HasPrefix(out["status"], "ignored") {
			t.Errorf("%s: %d %v (want 200 ignored)", c.name, code, out)
		}
	}
	if logs, _ := s.DB.ListDeployLogs(a.ID); len(logs) != 0 {
		t.Fatalf("an ignored event started %d deploy(s)", len(logs))
	}
	list, _ := s.DB.ListWebhookDeliveries(a.ID)
	if len(list) != len(cases) {
		t.Fatalf("logged %d deliveries, want %d", len(list), len(cases))
	}
	// newest first: the cases in reverse
	for i, c := range cases {
		got := list[len(cases)-1-i]
		if got.Result != "ignored" || !strings.Contains(got.Detail, c.wantDetail) {
			t.Errorf("%s logged as %+v, want ignored containing %q", c.name, got, c.wantDetail)
		}
	}
}

func TestPingAnswersAndIsLogged(t *testing.T) {
	s := newDeployServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", gitauth.None, "", "")
	code, out := hook(t, s, a, "ping", "application/json", `{"zen":"keep it logically awesome"}`, nil)
	if code != 200 || out["status"] != "pong" {
		t.Fatalf("ping: %d %v", code, out)
	}
	list, _ := s.DB.ListWebhookDeliveries(a.ID)
	if len(list) != 1 || !strings.Contains(list[0].Detail, "URL and secret work") {
		t.Errorf("log = %+v", list)
	}
}

// Without the secret nothing deploys, and the log says why, so a mismatch on the
// GitHub side is easy to find.
func TestACallWithoutTheSecretIsRejectedAndExplained(t *testing.T) {
	s := newDeployServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", gitauth.None, "", "")
	s.hookFail = newRateLimiter(100, time.Minute)

	for name, mutate := range map[string]func(*http.Request){
		"no signature":    func(r *http.Request) { r.Header.Del("X-Hub-Signature-256") },
		"wrong secret":    func(r *http.Request) { r.Header.Set("X-Hub-Signature-256", sign("not-the-secret", []byte(pushMain))) },
		"not a signature": func(r *http.Request) { r.Header.Set("X-Hub-Signature-256", "sha1=abc") },
	} {
		if code, _ := hook(t, s, a, "push", "application/json", pushMain, mutate); code != http.StatusUnauthorized {
			t.Errorf("%s: got %d, want 401", name, code)
		}
	}
	if logs, _ := s.DB.ListDeployLogs(a.ID); len(logs) != 0 {
		t.Fatal("a rejected call started a deploy")
	}
	list, _ := s.DB.ListWebhookDeliveries(a.ID)
	if len(list) != 3 || list[0].Result != "rejected" || !strings.Contains(list[0].Detail, "signature didn't match") {
		t.Errorf("log = %+v", list)
	}
}

// GitHub's "application/x-www-form-urlencoded" option sends payload=<json>; the
// signature still covers the whole raw body.
func TestFormEncodedDeliveriesWork(t *testing.T) {
	s := newDeployServer(t)
	bare := gittest.BareRepo(t, t.TempDir())
	a := newApp(t, s, "shop", bare, gitauth.None, "", "")

	body := "payload=" + url.QueryEscape(pushMain)
	code, out := hook(t, s, a, "push", "application/x-www-form-urlencoded", body, nil)
	if code != http.StatusAccepted || out["status"] != "deploy started" {
		t.Fatalf("form-encoded push: %d %v", code, out)
	}
	waitForDeploys(t, s, a.ID, 1)

	other := "payload=" + url.QueryEscape(`{"ref":"refs/heads/dev"}`)
	if code, out := hook(t, s, a, "push", "application/x-www-form-urlencoded", other, nil); code != 200 || !strings.HasPrefix(out["status"], "ignored") {
		t.Errorf("form-encoded push to another branch: %d %v", code, out)
	}
}

func TestDeliveryLogIsNewestFirstCappedAndServedByTheAPI(t *testing.T) {
	s := newDeployServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", gitauth.None, "", "")
	for i := 0; i < 40; i++ {
		s.DB.AddWebhookDelivery(db.WebhookDelivery{AppID: a.ID, Event: "push", Result: "ignored", Detail: "n" + string(rune('A'+i%26))})
	}
	s.DB.AddWebhookDelivery(db.WebhookDelivery{AppID: "other-app", Event: "push", Result: "ignored", Detail: "elsewhere"})
	code, raw := do(t, s.handleWebhookLog, "GET", "", map[string]string{"id": a.ID})
	var list []db.WebhookDelivery
	json.Unmarshal([]byte(raw), &list)
	if code != 200 || len(list) != 30 {
		t.Fatalf("log: %d, %d entries (want 30)", code, len(list))
	}
	if list[0].ID <= list[1].ID {
		t.Error("newest should come first")
	}
	for _, d := range list {
		if d.Detail == "elsewhere" {
			t.Error("another app's delivery leaked in")
		}
	}
	// an app with none gets an empty list, not null
	if _, raw := do(t, s.handleWebhookLog, "GET", "", map[string]string{"id": "none-yet"}); strings.TrimSpace(raw) != "[]" {
		t.Errorf("empty log = %q", raw)
	}
}
