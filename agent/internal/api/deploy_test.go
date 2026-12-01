package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deployhelper/agent/internal/checks"
	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
	"deployhelper/agent/internal/gittest"
	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/metrics"
	"deployhelper/agent/internal/runner"
	"deployhelper/agent/internal/wsstream"
)

func newDeployServer(t *testing.T) *Server {
	t.Helper()
	// A stand-in systemctl: the deploy script's last step restarts the app's
	// unit, and on a desktop the real one can pop up a polkit password dialog.
	stub := t.TempDir()
	if err := os.WriteFile(filepath.Join(stub, "systemctl"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stub+":"+os.Getenv("PATH"))

	root := t.TempDir()
	paths, err := layout.New(filepath.Join(root, "data"), filepath.Join(root, "apps"))
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := gitauth.EnsureAskPass(paths); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(filepath.Join(paths.Data, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return &Server{
		DB: database, Runner: runner.New(wsstream.NewHub(), paths.Logs()), Paths: paths,
		IPs: &checks.IPDetector{Override: "203.0.113.10"}, Checker: checks.NewChecker(),
		Units: metrics.NewUnitReader(), Metrics: metrics.NewCollector(),
	}
}

// deployAndWait runs a real deploy and returns its final status and log text.
func deployAndWait(t *testing.T, s *Server, a *db.App) (status, logText string) {
	t.Helper()
	jobID, _ := s.runDeploy(a, "manual")
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		logs, err := s.DB.ListDeployLogs(a.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range logs {
			// Match on the job id: history is ordered by second-resolution
			// timestamps, so two deploys in one second can swap places.
			if l.JobID == jobID && l.Status != "running" {
				b, _ := os.ReadFile(s.Runner.LogPath(jobID))
				return l.Status, string(b)
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("deploy did not finish")
	return "", ""
}

func newApp(t *testing.T, s *Server, name, repo string, method gitauth.Method, user, token string) *db.App {
	t.Helper()
	a := &db.App{
		ID: name + "-id", Name: name, RepoURL: repo, Branch: "main",
		Workdir:       s.Paths.RepoDir(name),
		InstallCmd:    "cp README installed.txt",
		StartCmd:      "true",
		WebhookSecret: "x", Env: map[string]string{},
		AccessMethod: string(method), AccessUser: user, AccessToken: token,
	}
	if err := s.ensureAppFolders(a); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.CreateApp(a); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestDeployPrivateRepoWithToken(t *testing.T) {
	s := newDeployServer(t)
	root := t.TempDir()
	gittest.BareRepo(t, root)
	srv := gittest.TokenServer(t, root, "ci-bot", "good-token")
	url := srv.URL + "/repo.git"

	a := newApp(t, s, "shop", url, gitauth.Token, "ci-bot", "good-token")
	status, out := deployAndWait(t, s, a)
	if status != "success" {
		t.Fatalf("deploy failed:\n%s", out)
	}
	// It landed in the managed <apps>/<name>/repo folder, and the install step ran.
	if b, _ := os.ReadFile(filepath.Join(s.Paths.Apps, "shop", "repo", "installed.txt")); string(b) != "hello" {
		t.Errorf("checkout or install step missing: %q", b)
	}
	if status, out := deployAndWait(t, s, a); status != "success" {
		t.Fatalf("second deploy (fetch path) failed:\n%s", out)
	}

	bad := newApp(t, s, "bad", url, gitauth.Token, "ci-bot", "wrong-token-value")
	status, out = deployAndWait(t, s, bad)
	if status != "failed" {
		t.Fatalf("a wrong token should fail the deploy, got %s", status)
	}
	if strings.Contains(out, "wrong-token-value") || strings.Contains(out, "good-token") {
		t.Errorf("a token leaked into the deploy log:\n%s", out)
	}
}

func TestDeployPrivateRepoWithSSHDeployKey(t *testing.T) {
	s := newDeployServer(t)
	dir := t.TempDir()
	bare := gittest.BareRepo(t, dir)

	a := &db.App{ID: "blog-id", Name: "blog"}
	key, err := gitauth.GenerateKey(s.Paths, a.ID, "deployhelper:blog")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := gittest.SSHD(t, dir, bare, key.PublicKey)
	url, err := gitauth.NormalizeRepoURL(gitauth.SSH, raw)
	if err != nil {
		t.Fatal(err)
	}

	a = newApp(t, s, "blog", url, gitauth.SSH, "", "")
	status, out := deployAndWait(t, s, a)
	if status != "success" {
		t.Fatalf("deploy over ssh failed:\n%s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(s.Paths.Apps, "blog", "repo", "installed.txt")); string(b) != "hello" {
		t.Errorf("checkout or install step missing: %q", b)
	}

	// Without its deploy key the same app must be refused.
	if err := gitauth.RemoveKey(s.Paths, a.ID); err != nil {
		t.Fatal(err)
	}
	if status, out := deployAndWait(t, s, a); status != "failed" {
		t.Errorf("deploy without a key should fail, got %s\n%s", status, out)
	}
}

func TestDeployScriptQuotesEverythingItInterpolates(t *testing.T) {
	a := &db.App{Name: "x", Workdir: "/srv/it's here", Branch: "main", RepoURL: "https://h/o/r.git", AccessMethod: "none"}
	script := deployScript(a)
	if !strings.Contains(script, `'/srv/it'\''s here'`) {
		t.Errorf("workdir isn't shell-quoted:\n%s", script)
	}
	if strings.Contains(script, `"`) && strings.Contains(script, `%q`) {
		t.Error("double-quoted interpolation is unsafe in bash")
	}
	if !strings.Contains(script, "credential.helper=") {
		t.Error("every git command must disable credential helpers")
	}
	for _, bad := range []string{"main; rm -rf /", "$(id)", "-x", "a..b", "", "a b"} {
		if validBranch(bad) {
			t.Errorf("branch %q must be rejected", bad)
		}
	}
	for _, ok := range []string{"main", "release/1.2", "feature-x", "v1.0.0"} {
		if !validBranch(ok) {
			t.Errorf("branch %q should be valid", ok)
		}
	}
}

// A failing fetch must fail the deploy. This guards against the set -e pitfall
// where a failure inside an && chain is silently ignored.
func TestDeployFailsWhenFetchFails(t *testing.T) {
	s := newDeployServer(t)
	root := t.TempDir()
	bare := gittest.BareRepo(t, root)
	a := newApp(t, s, "fetchy", bare, gitauth.None, "", "")
	if status, out := deployAndWait(t, s, a); status != "success" {
		t.Fatalf("first deploy failed:\n%s", out)
	}
	if err := os.RemoveAll(bare); err != nil { // the remote disappears
		t.Fatal(err)
	}
	if status, out := deployAndWait(t, s, a); status != "failed" {
		t.Errorf("a failed fetch must fail the deploy, got %s\n%s", status, out)
	}
}
