package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deployhelper/agent/internal/gitauth"
	"deployhelper/agent/internal/gittest"
)

// Two deploys of one app must never run at the same time (they would fight over
// the same checkout), but a push that arrives mid-deploy must not be lost either:
// it is queued and runs once the first finishes.
func TestOnlyOneDeployPerAppRunsAndALaterPushIsQueued(t *testing.T) {
	s := newDeployServer(t)
	bare := gittest.BareRepo(t, t.TempDir())
	a := newApp(t, s, "shop", bare, gitauth.None, "", "")
	a.InstallCmd = "sleep 1"

	first, started := s.runDeploy(a, "manual")
	if !started {
		t.Fatal("the first deploy should start")
	}
	second, started := s.runDeploy(a, "webhook")
	if started || second != first {
		t.Errorf("a second deploy while one runs: started=%v job=%q (want not started, job %q)", started, second, first)
	}

	// The queued deploy runs after the first one: two deploys end up in the history.
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		logs, _ := s.DB.ListDeployLogs(a.ID)
		done := 0
		for _, l := range logs {
			if l.Status != "running" {
				done++
			}
		}
		if len(logs) == 2 && done == 2 {
			triggers := logs[0].Trigger + "," + logs[1].Trigger
			if !strings.Contains(triggers, "queued") {
				t.Errorf("the second deploy should be the queued one, got triggers %s", triggers)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the queued deploy never ran")
}

// Someone who keeps sending webhook calls with a bad signature is cut off, so the
// agent isn't kept busy hashing request bodies.
func TestWebhookSourcesThatKeepFailingAreCutOff(t *testing.T) {
	s := newDeployServer(t)
	s.hookFail = newRateLimiter(3, time.Minute)
	newApp(t, s, "shop", "https://github.com/a/b", gitauth.None, "", "")

	post := func() int {
		code, _ := do(t, s.handleWebhook, "POST", `{"ref":"refs/heads/main"}`, map[string]string{"id": "shop-id"})
		return code
	}
	for i := 0; i < 3; i++ {
		if code := post(); code != 401 {
			t.Fatalf("bad signature %d: got %d, want 401", i, code)
		}
	}
	if code := post(); code != 429 {
		t.Errorf("after repeated failures: got %d, want 429", code)
	}
}

func TestFoldersWithShellOrUnitSyntaxAreRefused(t *testing.T) {
	s := newDeployServer(t)
	for name, p := range map[string]string{
		"space":        "/srv/my app",
		"semicolon":    "/srv/a;reboot",
		"newline":      "/srv/a\nExecStartPre=/bin/evil",
		"dollar":       "/srv/$HOME",
		"percent":      "/srv/a%n",
		"quote":        `/srv/a"b`,
		"backtick":     "/srv/`id`",
		"parent":       "/srv/a/../../etc",
		"glob":         "/srv/*",
		"unicode lead": "/srv/‮evil",
	} {
		if _, err := s.checkFolder(p); err == nil {
			t.Errorf("%s (%q) was accepted", name, p)
		}
	}
	if _, err := s.checkFolder("/srv/my-app_2.0/repo"); err != nil {
		t.Errorf("an ordinary path was refused: %v", err)
	}
}

// A symbolic link must not be a way into a folder that is off limits.
func TestSymlinkIntoASystemFolderIsRefused(t *testing.T) {
	s := newDeployServer(t)
	dir := t.TempDir()
	if err := os.Symlink("/etc", filepath.Join(dir, "innocent")); err != nil {
		t.Skip("symlinks not available")
	}
	if _, err := s.checkFolder(filepath.Join(dir, "innocent")); err == nil {
		t.Error("a link to /etc was accepted")
	}
	// even a folder that doesn't exist yet under such a link
	if _, err := s.checkFolder(filepath.Join(dir, "innocent", "newapp", "repo")); err == nil {
		t.Error("a new folder under a link to /etc was accepted")
	}
	// and a link to the agent's own data folder
	if err := os.Symlink(s.Paths.Data, filepath.Join(dir, "keys-link")); err == nil {
		if _, err := s.checkFolder(filepath.Join(dir, "keys-link")); err == nil {
			t.Error("a link to the agent's data folder was accepted")
		}
	}
	// a link to an ordinary folder is fine
	ok := filepath.Join(dir, "projects")
	os.MkdirAll(ok, 0o755)
	os.Symlink(ok, filepath.Join(dir, "shortcut"))
	if _, err := s.checkFolder(filepath.Join(dir, "shortcut")); err != nil {
		t.Errorf("a link to an ordinary folder was refused: %v", err)
	}
}
