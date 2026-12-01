package api

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
	"deployhelper/agent/internal/gittest"
)

// existingSite makes what a person leaves on a server: a git checkout of a GitHub
// repository (here a local bare repo standing in for it) that Caddy serves.
func existingSite(t *testing.T) (bare, checkout string) {
	t.Helper()
	bare = gittest.BareRepo(t, t.TempDir())
	checkout = filepath.Join(t.TempDir(), "shop-web")
	if out, err := exec.Command("git", "clone", "-q", bare, checkout).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	return bare, checkout
}

func adoptedApp(t *testing.T, s *Server, name, bare, checkout string, ad *db.Adoption) *db.App {
	t.Helper()
	a := &db.App{
		ID: name + "-id", Name: name, RepoURL: "https://github.com/acme/shop-web", Branch: "main", Runtime: "static",
		Workdir:       checkout,
		InstallCmd:    "cp README installed.txt",
		BuildCmd:      "mkdir -p dist\necho built > dist/index.html",
		WebhookSecret: "x", Env: map[string]string{}, AccessMethod: "none", Adoption: ad,
	}
	if err := s.DB.CreateApp(a); err != nil {
		t.Fatal(err)
	}
	return a
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// The point of adopting: GitHub's version replaces what is on the server, but only
// what git tracks. The owner's untracked files (.env, node_modules) are not touched,
// and the checkout keeps the remote it already works with.
func TestDeployingAnAdoptedSiteResetsTrackedFilesAndLeavesTheRest(t *testing.T) {
	s := newDeployServer(t)
	bare, checkout := existingSite(t)
	os.WriteFile(filepath.Join(checkout, "README"), []byte("edited by hand on the server"), 0o644) // local change to a tracked file
	os.WriteFile(filepath.Join(checkout, ".env"), []byte("API_URL=https://api.example.com\n"), 0o600)
	os.MkdirAll(filepath.Join(checkout, "node_modules", "left-pad"), 0o755)
	os.WriteFile(filepath.Join(checkout, "node_modules", "left-pad", "index.js"), []byte("module.exports=1"), 0o644)

	a := adoptedApp(t, s, "shop-web", bare, checkout, &db.Adoption{
		KeepRemote: true, BuildDir: filepath.Join(checkout, "dist"), OwnerUID: os.Getuid(), OwnerGID: os.Getgid(),
	})
	status, out := deployAndWait(t, s, a)
	if status != "success" {
		t.Fatalf("deploy failed:\n%s", out)
	}

	if b, _ := os.ReadFile(filepath.Join(checkout, "README")); string(b) != "hello" {
		t.Errorf("GitHub's version should replace the hand edit, got %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(checkout, ".env")); !strings.Contains(string(b), "API_URL") {
		t.Error("the owner's untracked .env was touched")
	}
	if _, err := os.Stat(filepath.Join(checkout, "node_modules", "left-pad", "index.js")); err != nil {
		t.Errorf("untracked node_modules was removed: %v", err)
	}
	if got := gitOut(t, checkout, "remote", "get-url", "origin"); got != bare {
		t.Errorf("the checkout's own remote was rewritten: %q (want %q), which would break a private repo that works today", got, bare)
	}
	if b, _ := os.ReadFile(filepath.Join(checkout, "dist", "index.html")); !strings.Contains(string(b), "built") {
		t.Errorf("the build did not run: %q", b)
	}
	if !strings.Contains(out, "dist/index.html is in place") {
		t.Errorf("the deploy should confirm the served build exists:\n%s", out)
	}
}

func TestADeployThatLeavesNoIndexHTMLSaysSo(t *testing.T) {
	s := newDeployServer(t)
	bare, checkout := existingSite(t)
	a := adoptedApp(t, s, "shop-web", bare, checkout, &db.Adoption{KeepRemote: true, BuildDir: filepath.Join(checkout, "dist"), OwnerUID: os.Getuid(), OwnerGID: os.Getgid()})
	a.BuildCmd = "true" // builds nothing
	status, out := deployAndWait(t, s, a)
	if status != "success" || !strings.Contains(out, "is missing after the build") {
		t.Errorf("status=%s, log:\n%s", status, out)
	}
}

func TestAdoptedDeployScriptHandlesOwnershipRemoteAndGitSafety(t *testing.T) {
	a := &db.App{
		Name: "shop", Workdir: "/home/ubuntu/shop-web", RepoURL: "https://github.com/acme/shop-web", Branch: "main",
		Runtime: "static", AccessMethod: "none",
		Adoption: &db.Adoption{KeepRemote: true, BuildDir: "/home/ubuntu/shop-web/dist", OwnerUID: 1000, OwnerGID: 1000},
	}
	script := deployScript(a)
	for _, want := range []string{
		// git refuses a root deploy in another user's checkout unless this folder is named safe
		"-c safe.directory='/home/ubuntu/shop-web' fetch origin 'main'",
		// files the deploy creates as root go back to the owner, even when the deploy fails
		"trap 'chown -R --from=0:0 1000:1000 '/home/ubuntu/shop-web' 2>/dev/null || true' EXIT",
		"/home/ubuntu/shop-web/dist/index.html",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script is missing %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "remote set-url") {
		t.Errorf("an adopted checkout keeps its own remote:\n%s", script)
	}
	if strings.Contains(script, "git clean") {
		t.Errorf("untracked files must never be cleaned:\n%s", script)
	}

	// Choosing a deploy key or token means deployhelper's credentials must be used, so
	// the remote is rewritten as for any app.
	a.Adoption.KeepRemote = false
	if !strings.Contains(deployScript(a), "remote set-url") {
		t.Error("with deployhelper's own access method the remote must be set")
	}
	// A folder that root already owns needs no ownership fix-up.
	a.Adoption.OwnerUID = 0
	if strings.Contains(deployScript(a), "chown") {
		t.Error("no chown for a root-owned folder")
	}
	// An ordinary app is unaffected.
	plain := &db.App{Name: "x", Workdir: "/srv/x", RepoURL: "https://github.com/a/b", Branch: "main", AccessMethod: "none"}
	if s := deployScript(plain); strings.Contains(s, "safe.directory") || strings.Contains(s, "chown") || !strings.Contains(s, "remote set-url") {
		t.Errorf("a normal app's script changed:\n%s", s)
	}
}

func createAdopted(t *testing.T, s *Server, body string) (int, string) {
	t.Helper()
	return do(t, s.handleCreateApp, "POST", body, nil)
}

func TestAdoptingValidatesTheFolderAndRecordsItsOwner(t *testing.T) {
	s := newDeployServer(t)
	_, checkout := existingSite(t)
	mk := func(extra string) string {
		return `{"name":"shop-web","repoUrl":"https://github.com/acme/shop-web","branch":"main","runtime":"static",` +
			`"workdir":"` + checkout + `","adopt":true,` + extra + `"installCmd":"npm ci","buildCmd":"npm run build"}`
	}

	code, raw := createAdopted(t, s, mk(`"buildDir":"`+filepath.Join(checkout, "dist")+`",`))
	if code != 201 && code != 200 {
		t.Fatalf("adopt: %d %s", code, raw)
	}
	var app db.App
	json.Unmarshal([]byte(raw), &app)
	if app.Adoption == nil || app.Adoption.OwnerUID != os.Getuid() || app.Adoption.BuildDir != filepath.Join(checkout, "dist") || !app.Adoption.KeepRemote {
		t.Errorf("adoption = %+v", app.Adoption)
	}
	if app.Workdir != checkout {
		t.Errorf("workdir = %q", app.Workdir)
	}

	// The same folder can't be adopted twice.
	if code, raw := createAdopted(t, s, strings.Replace(mk(""), `"shop-web"`, `"shop-two"`, 1)); code != 409 || !strings.Contains(raw, "already deployed") {
		t.Errorf("second adoption: %d %s", code, raw)
	}

	// Not a checkout, missing, or a build folder outside the project: all refused.
	plain := t.TempDir()
	bad := map[string]string{
		"no .git":        `{"name":"a","repoUrl":"https://github.com/a/b","runtime":"static","workdir":"` + plain + `","adopt":true}`,
		"missing folder": `{"name":"b","repoUrl":"https://github.com/a/b","runtime":"static","workdir":"/srv/does-not-exist-xyz","adopt":true}`,
		"no folder":      `{"name":"c","repoUrl":"https://github.com/a/b","runtime":"static","adopt":true}`,
	}
	for name, body := range bad {
		if code, _ := createAdopted(t, s, body); code != 400 {
			t.Errorf("%s: got %d, want 400", name, code)
		}
	}
	_, other := existingSite(t)
	outside := `{"name":"d","repoUrl":"https://github.com/a/b","runtime":"static","workdir":"` + other + `","adopt":true,"buildDir":"` + checkout + `"}`
	if code, raw := createAdopted(t, s, outside); code != 400 || !strings.Contains(raw, "inside the project") {
		t.Errorf("build folder outside the project: %d %s", code, raw)
	}
	// A deploy key (not "keep the checkout's remote") means deployhelper's credentials are used.
	_, third := existingSite(t)
	withKey := `{"name":"e","repoUrl":"git@github.com:a/b.git","runtime":"static","workdir":"` + third + `","adopt":true,"accessMethod":"ssh"}`
	code, raw = createAdopted(t, s, withKey)
	if code != 201 && code != 200 {
		t.Fatalf("adopt with a deploy key: %d %s", code, raw)
	}
	json.Unmarshal([]byte(raw), &app)
	if app.Adoption == nil || app.Adoption.KeepRemote {
		t.Errorf("with a deploy key the remote must be managed: %+v", app.Adoption)
	}
	_ = gitauth.None
}

// Removing an adopted app never deletes the project folder: it was not created here.
func TestDeletingAnAdoptedAppLeavesTheFolder(t *testing.T) {
	s := newDeployServer(t)
	bare, checkout := existingSite(t)
	a := adoptedApp(t, s, "shop-web", bare, checkout, &db.Adoption{KeepRemote: true, OwnerUID: os.Getuid()})
	s.removeAppFolder(a)
	if _, err := os.Stat(filepath.Join(checkout, ".git")); err != nil {
		t.Errorf("an adopted checkout was deleted: %v", err)
	}
}
