package sitescan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deployhelper/agent/internal/firewall"
)

const hash1 = "0123456789abcdef0123456789abcdef01234567"
const hash2 = "89abcdef0123456789abcdef0123456789abcdef"

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repo lays out a git checkout the way git does, without running git.
func repo(t *testing.T, dir, origin, branch, commit string) {
	t.Helper()
	write(t, filepath.Join(dir, ".git", "config"), "[core]\n\tbare = false\n[remote \"origin\"]\n\turl = "+origin+"\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n[branch \""+branch+"\"]\n\tremote = origin\n")
	write(t, filepath.Join(dir, ".git", "HEAD"), "ref: refs/heads/"+branch+"\n")
	write(t, filepath.Join(dir, ".git", "refs", "heads", branch), commit+"\n")
	write(t, filepath.Join(dir, ".git", "logs", "HEAD"),
		hash2+" "+commit+" Deploy Bot <bot@example.com> 1764575000 +0000\tclone: from "+origin+"\n"+
			commit+" "+commit+" Deploy Bot <bot@example.com> 1764661400 +0000\tpull: Fast-forward\n")
}

func TestAViteReactSiteIsTracedToItsRepoAndBuildFolder(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "shop-web")
	repo(t, proj, "https://github.com/acme/shop-web.git", "main", hash1)
	write(t, filepath.Join(proj, "package.json"), `{"name":"shop-web","scripts":{"build":"vite build"},"dependencies":{"react":"^18"},"devDependencies":{"vite":"^5"}}`)
	write(t, filepath.Join(proj, "dist", "index.html"), "<html></html>")

	p := Inspect(filepath.Join(proj, "dist"))
	if p.Framework != "React (Vite)" || p.PackageName != "shop-web" || p.BuildCmd != "npm run build" {
		t.Errorf("project = %+v", p)
	}
	if p.ProjectDir != proj || p.OutputDir != "dist" || !p.BuildExists || !p.HasIndex || p.BuiltAt == "" {
		t.Errorf("folders = project %q output %q exists=%v index=%v built=%q", p.ProjectDir, p.OutputDir, p.BuildExists, p.HasIndex, p.BuiltAt)
	}
	if !p.IsGit || p.RepoURL != "https://github.com/acme/shop-web.git" || p.RepoWebURL != "https://github.com/acme/shop-web" {
		t.Errorf("repo = %q / %q", p.RepoURL, p.RepoWebURL)
	}
	if p.Branch != "main" || p.Commit != hash1 {
		t.Errorf("branch=%q commit=%q", p.Branch, p.Commit)
	}
	if p.UpdatedBy != "pull: Fast-forward" || !strings.HasPrefix(p.UpdatedAt, "2025-12-02") {
		t.Errorf("last move = %q at %q", p.UpdatedBy, p.UpdatedAt)
	}
}

func TestFrameworksAreRecognisedFromPackageJSON(t *testing.T) {
	cases := map[string]string{
		`{"dependencies":{"react-scripts":"5","react":"18"}}`:         "React (Create React App)",
		`{"dependencies":{"next":"14","react":"18"}}`:                 "Next.js",
		`{"dependencies":{"vue":"3"},"devDependencies":{"vite":"5"}}`: "Vue (Vite)",
		`{"dependencies":{"react":"18"}}`:                             "React",
		`{"dependencies":{"@angular/core":"17"}}`:                     "Angular",
		`{"dependencies":{"left-pad":"1"}}`:                           "Node project",
		`not json at all`:                                             "Node project",
	}
	for pkg, want := range cases {
		proj := t.TempDir()
		write(t, filepath.Join(proj, "package.json"), pkg)
		write(t, filepath.Join(proj, "build", "index.html"), "x")
		if got := Inspect(filepath.Join(proj, "build")).Framework; got != want {
			t.Errorf("%s -> %q, want %q", pkg, got, want)
		}
	}
}

func TestPlainHTMLRepoServedFromItsTopFolder(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "landing")
	repo(t, proj, "git@github.com:acme/landing.git", "master", hash1)
	write(t, filepath.Join(proj, "index.html"), "<html></html>")

	p := Inspect(proj)
	if p.Framework != "Plain HTML" || p.OutputDir != "." || p.ProjectDir != proj {
		t.Errorf("plain repo = %+v", p)
	}
	if p.RepoURL != "git@github.com:acme/landing.git" || p.RepoWebURL != "https://github.com/acme/landing" || p.Branch != "master" {
		t.Errorf("ssh remote = %q / %q branch %q", p.RepoURL, p.RepoWebURL, p.Branch)
	}
}

func TestAFolderOutsideAnyRepoSaysSo(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "www")
	write(t, filepath.Join(dir, "index.html"), "x")
	p := Inspect(dir)
	if p.IsGit || p.Framework != "Plain HTML" || p.RepoURL != "" {
		t.Errorf("no repo = %+v", p)
	}
	if !strings.Contains(strings.Join(p.Notes, " "), "isn't inside a git repository") {
		t.Errorf("notes = %v", p.Notes)
	}
	missing := Inspect(filepath.Join(t.TempDir(), "gone"))
	if missing.BuildExists || !strings.Contains(strings.Join(missing.Notes, " "), "doesn't exist") {
		t.Errorf("missing folder = %+v", missing)
	}
	empty := t.TempDir()
	if p := Inspect(empty); !strings.Contains(strings.Join(p.Notes, " "), "no index.html") {
		t.Errorf("empty folder notes = %v", p.Notes)
	}
}

// A token pasted into a remote URL must never reach the browser.
func TestCredentialsInTheRemoteURLAreRemoved(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "private")
	repo(t, proj, "https://ci-bot:ghp_SECRETTOKEN123@github.com/acme/private.git", "main", hash1)
	write(t, filepath.Join(proj, "index.html"), "x")
	p := Inspect(proj)
	if strings.Contains(p.RepoURL+p.RepoWebURL, "SECRETTOKEN") || strings.Contains(p.RepoURL+p.RepoWebURL, "ci-bot") {
		t.Errorf("a credential leaked: %q %q", p.RepoURL, p.RepoWebURL)
	}
	if p.RepoWebURL != "https://github.com/acme/private" {
		t.Errorf("web url = %q", p.RepoWebURL)
	}
	for _, n := range p.Notes {
		if strings.Contains(n, "SECRETTOKEN") {
			t.Errorf("a credential leaked into a note: %q", n)
		}
	}
}

func TestCleanRepoURL(t *testing.T) {
	cases := []struct{ in, clean, web string }{
		{"https://github.com/a/b.git", "https://github.com/a/b.git", "https://github.com/a/b"},
		{"https://tok@github.com/a/b", "https://github.com/a/b", "https://github.com/a/b"},
		{"https://u:p@gitlab.example.com/g/sub/r.git", "https://gitlab.example.com/g/sub/r.git", "https://gitlab.example.com/g/sub/r"},
		{"git@github.com:a/b.git", "git@github.com:a/b.git", "https://github.com/a/b"},
		{"ssh://git@bitbucket.org/a/b.git", "ssh://bitbucket.org/a/b.git", "https://bitbucket.org/a/b"},
		{"/srv/git/local.git", "", ""},
		{"file:///srv/git/x.git", "", ""},
		{"", "", ""},
		{"not a url", "", ""},
	}
	for _, c := range cases {
		clean, web := CleanRepoURL(c.in)
		if c.in == "file:///srv/git/x.git" {
			// a file:// remote has no host to link to
			if web != "" {
				t.Errorf("%q web = %q", c.in, web)
			}
			continue
		}
		if clean != c.clean || web != c.web {
			t.Errorf("CleanRepoURL(%q) = %q, %q; want %q, %q", c.in, clean, web, c.clean, c.web)
		}
	}
}

func TestCommitIsFoundInPackedRefsAndDetachedHeads(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "p")
	repo(t, proj, "https://github.com/a/b.git", "main", hash1)
	os.Remove(filepath.Join(proj, ".git", "refs", "heads", "main"))
	write(t, filepath.Join(proj, ".git", "packed-refs"), "# pack-refs with: peeled fully-peeled sorted\n"+hash2+" refs/heads/other\n"+hash1+" refs/heads/main\n")
	write(t, filepath.Join(proj, "index.html"), "x")
	if p := Inspect(proj); p.Commit != hash1 || p.Branch != "main" {
		t.Errorf("packed refs: commit=%q branch=%q", p.Commit, p.Branch)
	}

	write(t, filepath.Join(proj, ".git", "HEAD"), hash2+"\n")
	if p := Inspect(proj); p.Commit != hash2 || p.Branch != "(detached)" {
		t.Errorf("detached: commit=%q branch=%q", p.Commit, p.Branch)
	}
	// a ref that tries to leave the .git folder resolves to nothing
	write(t, filepath.Join(proj, ".git", "HEAD"), "ref: refs/heads/../../../../etc/passwd\n")
	if p := Inspect(proj); p.Commit != "" {
		t.Errorf("a path-like ref was followed: %q", p.Commit)
	}
}

// package.json in a sub-folder of a monorepo; the repository is above it.
func TestMonorepoSiteFindsItsPackageAndTheRepoAbove(t *testing.T) {
	top := filepath.Join(t.TempDir(), "mono")
	repo(t, top, "https://github.com/acme/mono.git", "main", hash1)
	write(t, filepath.Join(top, "package.json"), `{"name":"mono-root","private":true}`)
	write(t, filepath.Join(top, "apps", "web", "package.json"), `{"name":"web","scripts":{"build":"vite build"},"dependencies":{"react":"18"},"devDependencies":{"vite":"5"}}`)
	write(t, filepath.Join(top, "apps", "web", "dist", "index.html"), "x")

	p := Inspect(filepath.Join(top, "apps", "web", "dist"))
	if p.PackageName != "web" || p.Framework != "React (Vite)" || p.OutputDir != "dist" || p.ProjectDir != filepath.Join(top, "apps", "web") {
		t.Errorf("monorepo package = %+v", p)
	}
	if p.RepoWebURL != "https://github.com/acme/mono" {
		t.Errorf("repo above the package = %q", p.RepoWebURL)
	}
}

// Deploy tools often serve .../current, a symlink to the newest release.
func TestASymlinkedReleaseFolderIsFollowed(t *testing.T) {
	base := t.TempDir()
	proj := filepath.Join(base, "releases", "20251201")
	repo(t, proj, "https://github.com/acme/site.git", "main", hash1)
	write(t, filepath.Join(proj, "package.json"), `{"dependencies":{"react":"18"}}`)
	write(t, filepath.Join(proj, "build", "index.html"), "x")
	if err := os.Symlink(proj, filepath.Join(base, "current")); err != nil {
		t.Skip("symlinks not available")
	}
	p := Inspect(filepath.Join(base, "current", "build"))
	if p.RepoWebURL != "https://github.com/acme/site" || p.Framework != "React" {
		t.Errorf("through a symlink = %+v", p)
	}
}

func TestCaddyPlaceholderRootsAreNotFollowed(t *testing.T) {
	for _, root := range []string{"", "relative/dir", "/srv/{host}/public", "{env.SITE_ROOT}"} {
		p := Inspect(root)
		if p.BuildExists || p.Framework != "Unknown" || len(p.Notes) == 0 {
			t.Errorf("root %q = %+v", root, p)
		}
	}
}

func TestListenersAreMatchedToTheirServiceOrContainer(t *testing.T) {
	old := ReadCgroup
	defer func() { ReadCgroup = old }()
	ReadCgroup = func(pid int) string {
		return map[int]string{
			10: "0::/system.slice/myapi.service\n",
			11: "0::/user.slice/user-1000.slice/user@1000.service/app.slice/worker.service\n",
			12: "0::/system.slice/docker-abc123.scope\n",
			13: "0::/user.slice/user-1000.slice/session-3.scope\n",
		}[pid]
	}
	listening := []firewall.ListeningPort{
		{Port: 4000, Proto: "tcp", Process: "node", PID: 10, Exposure: "local"},
		{Port: 4001, Proto: "tcp", Process: "python", PID: 11, Exposure: "local"},
		{Port: 8080, Proto: "tcp", Process: "docker-proxy", PID: 12, Exposure: "public"},
		{Port: 9000, Proto: "tcp", Process: "node", PID: 13, Exposure: "local"},
		{Port: 5353, Proto: "udp", Process: "avahi", PID: 14},
	}
	check := func(port int, unit, userUnit string, docker, public bool) {
		l, ok := ListenerFor(listening, port)
		if !ok || l.Unit != unit || l.UserUnit != userUnit || l.Docker != docker || l.Public != public {
			t.Errorf("port %d = %+v (found %v), want unit=%q user=%q docker=%v public=%v", port, l, ok, unit, userUnit, docker, public)
		}
	}
	check(4000, "myapi.service", "", false, false)
	// A service of the user's own manager is not on the system list, and the manager
	// (user@1000.service) is never reported as the program's service.
	check(4001, "", "worker.service", false, false)
	check(8080, "", "", true, true)
	check(9000, "", "", false, false) // started by hand in a login session: no service
	if _, ok := ListenerFor(listening, 5353); ok {
		t.Error("a UDP socket was reported as a web backend")
	}
	if _, ok := ListenerFor(listening, 1234); ok {
		t.Error("a port nothing listens on was found")
	}
}

func TestInstallAndBuildCommandsFollowTheProjectsLockfile(t *testing.T) {
	cases := map[string][2]string{
		"pnpm-lock.yaml":    {"pnpm install --frozen-lockfile", "pnpm run build"},
		"yarn.lock":         {"yarn install --frozen-lockfile", "yarn build"},
		"package-lock.json": {"npm ci", "npm run build"},
		"":                  {"npm install", "npm run build"},
	}
	for lock, want := range cases {
		proj := t.TempDir()
		write(t, filepath.Join(proj, "package.json"), `{"scripts":{"build":"vite build"},"dependencies":{"react":"18"}}`)
		write(t, filepath.Join(proj, "dist", "index.html"), "x")
		if lock != "" {
			write(t, filepath.Join(proj, lock), "")
		}
		p := Inspect(filepath.Join(proj, "dist"))
		if p.InstallCmd != want[0] || p.BuildCmd != want[1] {
			t.Errorf("lockfile %q -> install %q build %q, want %v", lock, p.InstallCmd, p.BuildCmd, want)
		}
	}
	// A project with no build script has no build command to suggest.
	proj := t.TempDir()
	write(t, filepath.Join(proj, "package.json"), `{"dependencies":{"react":"18"}}`)
	write(t, filepath.Join(proj, "dist", "index.html"), "x")
	if p := Inspect(filepath.Join(proj, "dist")); p.BuildCmd != "" {
		t.Errorf("no build script, but build command = %q", p.BuildCmd)
	}
}

// The agent runs deploys as root, which usually has no nvm. When node lives only in
// the folder owner's nvm, the suggested commands must load it, or the first deploy
// fails with "npm: command not found".
func TestNodeInTheOwnersNvmIsLoadedForDeploys(t *testing.T) {
	oldNpm, oldHome := npmOnPath, homeOf
	defer func() { npmOnPath, homeOf = oldNpm, oldHome }()

	home := t.TempDir()
	write(t, filepath.Join(home, ".nvm", "nvm.sh"), "# nvm")
	proj := filepath.Join(t.TempDir(), "web")
	write(t, filepath.Join(proj, "package.json"), `{"dependencies":{"react":"18"}}`)
	write(t, filepath.Join(proj, "dist", "index.html"), "x")

	homeOf = func(int) string { return home }
	npmOnPath = func() bool { return false }
	p := Inspect(filepath.Join(proj, "dist"))
	if want := "export NVM_DIR=" + filepath.Join(home, ".nvm") + "\n. \"$NVM_DIR/nvm.sh\""; p.NodeSetup != want {
		t.Errorf("nodeSetup = %q, want %q", p.NodeSetup, want)
	}

	npmOnPath = func() bool { return true }
	if p := Inspect(filepath.Join(proj, "dist")); p.NodeSetup != "" {
		t.Errorf("npm is on the PATH, so nothing needs loading: %q", p.NodeSetup)
	}

	npmOnPath = func() bool { return false }
	homeOf = func(int) string { return t.TempDir() } // an owner with no nvm
	if p := Inspect(filepath.Join(proj, "dist")); p.NodeSetup != "" {
		t.Errorf("no nvm for the owner: %q", p.NodeSetup)
	}

	// A home folder name that could break out of a shell line is never used.
	weird := filepath.Join(t.TempDir(), "my home;reboot")
	write(t, filepath.Join(weird, ".nvm", "nvm.sh"), "# nvm")
	homeOf = func(int) string { return weird }
	if p := Inspect(filepath.Join(proj, "dist")); p.NodeSetup != "" {
		t.Errorf("an unsafe home folder was put in a shell line: %q", p.NodeSetup)
	}
}

func TestBackendFrameworksAndPrismaAreRecognised(t *testing.T) {
	cases := []struct {
		pkg, framework string
		prisma         bool
	}{
		{`{"dependencies":{"express":"4","@prisma/client":"5"},"devDependencies":{"prisma":"5"}}`, "Node (Express)", true},
		{`{"dependencies":{"fastify":"4"}}`, "Node (Fastify)", false},
		{`{"dependencies":{"@nestjs/core":"10","@nestjs/common":"10"}}`, "Node (NestJS)", false},
		{`{"dependencies":{"koa":"2"}}`, "Node (Koa)", false},
		// a frontend that happens to ship an express dev server is still a frontend
		{`{"dependencies":{"express":"4","react":"18"},"devDependencies":{"vite":"5"}}`, "React (Vite)", false},
	}
	for _, c := range cases {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "package.json"), c.pkg)
		p := Inspect(dir)
		if p.Framework != c.framework || p.Prisma != c.prisma {
			t.Errorf("%s -> %q prisma=%v, want %q prisma=%v", c.pkg, p.Framework, p.Prisma, c.framework, c.prisma)
		}
	}
	// a schema file counts even without the dependency listed
	dir := t.TempDir()
	write(t, filepath.Join(dir, "package.json"), `{"dependencies":{"express":"4"}}`)
	write(t, filepath.Join(dir, "prisma", "schema.prisma"), "datasource db {}")
	if !Inspect(dir).Prisma {
		t.Error("prisma/schema.prisma should be detected")
	}
}
