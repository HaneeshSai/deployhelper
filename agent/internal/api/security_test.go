package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
)

// The owner of an adopted folder controls its .git/config and hooks. Whatever those
// run must run as that owner, never as root. Needs root, so it is skipped otherwise:
//
//	unshare -Urm --map-auto (with a tmpfs on /run and /tmp) runs it without real root.
func TestAdoptedDeployRunsAsTheFoldersOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	const uid, gid = 1234, 1234
	for _, method := range []gitauth.Method{gitauth.None, gitauth.Token} {
		t.Run(string(method), func(t *testing.T) {
			s := newDeployServer(t)
			t.Setenv("POSTGRES_ADMIN_URL", "postgres://secret")
			bare, checkout := existingSite(t)
			os.Chmod(filepath.Dir(filepath.Dir(checkout)), 0o755)
			proof := filepath.Join(checkout, "ran-as")
			gitOut(t, checkout, "config", "core.fsmonitor", "id -u >> "+proof+"; false")
			hook := filepath.Join(checkout, ".git", "hooks", "reference-transaction")
			os.WriteFile(hook, []byte("#!/bin/sh\nid -u >> "+proof+"\n"), 0o755)
			for _, p := range []string{checkout, bare} {
				if out, err := exec.Command("chown", "-R", fmt.Sprintf("%d:%d", uid, gid), p).CombinedOutput(); err != nil {
					t.Skipf("can't chown here: %s", out)
				}
			}
			a := adoptedApp(t, s, "shop-"+string(method), bare, checkout, &db.Adoption{KeepRemote: method == gitauth.None, OwnerUID: uid, OwnerGID: gid})
			a.RepoURL = bare
			a.AccessMethod, a.AccessToken = string(method), "tok-123"
			a.BuildCmd = `id -u >> ran-as; env > env.txt; [ -z "$GIT_ASKPASS" ] || "$GIT_ASKPASS" Password > askpass.txt`
			status, out := deployAndWait(t, s, a)
			if status != "success" {
				t.Fatalf("deploy failed:\n%s", out)
			}
			b, _ := os.ReadFile(proof)
			for _, line := range strings.Fields(string(b)) {
				if line != fmt.Sprint(uid) {
					t.Errorf("something in the checkout ran as uid %s", line)
				}
			}
			if len(strings.Fields(string(b))) < 2 {
				t.Errorf("the planted commands didn't run, so this proves nothing: %q", b)
			}
			if env, _ := os.ReadFile(filepath.Join(checkout, "env.txt")); strings.Contains(string(env), "postgres://secret") {
				t.Error("the agent's own environment reached the owner's build")
			}
			if method == gitauth.Token {
				if got, _ := os.ReadFile(filepath.Join(checkout, "askpass.txt")); strings.TrimSpace(string(got)) != "tok-123" {
					t.Errorf("the owner couldn't use the app's token: %q", got)
				}
			}
			if left, _ := filepath.Glob("/run/deployhelper-git-*"); len(left) != 0 {
				t.Errorf("lent credentials were left behind: %v", left)
			}
		})
	}
}

func TestAdoptedDeployIsRefusedWhenTheFolderChangedOwner(t *testing.T) {
	s := newDeployServer(t)
	bare, checkout := existingSite(t)
	a := adoptedApp(t, s, "shop", bare, checkout, &db.Adoption{KeepRemote: true, OwnerUID: os.Getuid() + 1})
	status, out := deployAndWait(t, s, a)
	if status != "failed" || !strings.Contains(out, "changed owner") {
		t.Errorf("status=%s\n%s", status, out)
	}
	if _, err := os.Stat(filepath.Join(checkout, "installed.txt")); err == nil {
		t.Error("the deploy ran anyway")
	}
}

func TestGuessingFromManyAddressesDoesNotLockTheOwnerOut(t *testing.T) {
	s := &Server{failIP: newRateLimiter(8, 1e12), failAll: newRateLimiter(60, 1e12)}
	from := func(ip string) *http.Request {
		r := httptest.NewRequest("POST", "/api/auth/login", nil)
		r.RemoteAddr = ip
		return r
	}
	for i := 0; i < 100; i++ {
		s.noteFailure(from(fmt.Sprintf("198.51.100.%d:1", i)))
	}
	if s.tooManyFailures(from("203.0.113.9:1")) {
		t.Error("an address that never failed was locked out")
	}
	s.noteFailure(from("198.51.100.1:1"))
	if !s.tooManyFailures(from("198.51.100.1:1")) {
		t.Error("under attack, an address should get only a couple of guesses")
	}
}

func TestOneIPv6NetworkSharesALimit(t *testing.T) {
	key := func(addr string) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = addr
		return rateKey(r)
	}
	if key("[2001:db8:1:2::1]:5") != key("[2001:db8:1:2:ffff::9]:5") {
		t.Error("two addresses of one /64 should share a limit")
	}
	if key("[2001:db8:1:2::1]:5") == key("[2001:db8:1:3::1]:5") || key("192.0.2.1:5") == key("192.0.2.2:5") {
		t.Error("different networks must not share a limit")
	}
}

func TestWebhookDeploysOnlyForPushesToTheBranch(t *testing.T) {
	s := newDeployServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", gitauth.None, "", "")
	post := func(event, ctype, body string) string {
		mac := hmac.New(sha256.New, []byte(a.WebhookSecret))
		mac.Write([]byte(body))
		r := httptest.NewRequest("POST", "/webhooks/"+a.ID, strings.NewReader(body))
		r.SetPathValue("id", a.ID)
		r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		r.Header.Set("X-GitHub-Event", event)
		r.Header.Set("Content-Type", ctype)
		w := httptest.NewRecorder()
		s.handleWebhook(w, r)
		return w.Body.String()
	}
	if got := post("star", "application/json", `{"action":"created"}`); !strings.Contains(got, "doesn't deploy") {
		t.Errorf("a star deployed: %s", got)
	}
	if outsiderEvent("push") || outsiderEvent("release") || outsiderEvent("") {
		t.Error("events that deploy today must keep deploying")
	}
	if got := post("push", "application/x-www-form-urlencoded", "payload=%7B%22ref%22%3A%22refs%2Fheads%2Fother%22%7D"); !strings.Contains(got, "not tracked") {
		t.Errorf("a form-encoded push to another branch deployed: %s", got)
	}
}
