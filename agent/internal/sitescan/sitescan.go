// Package sitescan works out what is behind a site in the Caddyfile. For a site
// that serves files it finds the project they were built from: the build folder,
// the git repository (and its GitHub address), the branch, the commit, and what
// the project is (React with Vite, Create React App, plain HTML, ...). For a site
// that proxies to a port it finds the program listening there and the systemd
// service that runs it.
//
// Everything is read from files. Git is never run: running git as root inside a
// folder somebody else can write to lets that folder's own git config run
// commands, which is exactly what git's "dubious ownership" check exists to stop.
package sitescan

import (
	"bufio"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Project is what was found behind a site's file root.
type Project struct {
	BuildDir    string `json:"buildDir"`    // the folder Caddy serves
	BuildExists bool   `json:"buildExists"` // it is there
	HasIndex    bool   `json:"hasIndex"`    // and has an index.html
	BuiltAt     string `json:"builtAt"`     // when index.html was last written

	ProjectDir  string `json:"projectDir"`  // the folder with package.json or .git
	OutputDir   string `json:"outputDir"`   // the build folder relative to it, such as dist
	Framework   string `json:"framework"`   // "React (Vite)", "Plain HTML", ...
	BuildCmd    string `json:"buildCmd"`    // the project's own build script, if it has one
	InstallCmd  string `json:"installCmd"`  // how to install its dependencies, from its lockfile
	NodeSetup   string `json:"nodeSetup"`   // lines that make node available when it is only in the owner's nvm
	Prisma      bool   `json:"prisma"`      // uses Prisma, so a deploy may need to update the database schema
	PackageName string `json:"packageName"` // name in package.json

	IsGit      bool   `json:"isGit"`
	RepoURL    string `json:"repoUrl"`    // origin, with any credentials removed
	RepoWebURL string `json:"repoWebUrl"` // the same as a page you can open
	Branch     string `json:"branch"`
	Commit     string `json:"commit"`    // what the folder is checked out at
	UpdatedAt  string `json:"updatedAt"` // when HEAD last moved here (the last pull or deploy)
	UpdatedBy  string `json:"updatedBy"` // what moved it, e.g. "pull: Fast-forward"

	Notes []string `json:"notes"`
}

// stopDirs end the walk up from a build folder: a project never lives in them.
var stopDirs = map[string]bool{
	"/": true, "/var": true, "/var/www": true, "/srv": true, "/home": true, "/opt": true,
	"/usr": true, "/etc": true, "/root": true, "/tmp": true, "/mnt": true, "/media": true,
}

const maxWalkUp = 8

// findUp returns the nearest folder at or above start that contains name (a file
// or a folder), or "".
func findUp(start, name string) string {
	dir := start
	for i := 0; i < maxWalkUp; i++ {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return dir
		}
		if stopDirs[dir] {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
	return ""
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type packageJSON struct {
	Name            string            `json:"name"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func readPackage(dir string) (*packageJSON, bool) {
	f, err := os.Open(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	var p packageJSON
	if err := json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&p); err != nil {
		return nil, true // there is a package.json, but not one we can read
	}
	return &p, true
}

func (p *packageJSON) has(dep string) bool {
	if _, ok := p.Dependencies[dep]; ok {
		return true
	}
	_, ok := p.DevDependencies[dep]
	return ok
}

// framework names a project from its dependencies.
func framework(p *packageJSON) string {
	switch {
	case p == nil:
		return "Node project"
	case p.has("next"):
		return "Next.js"
	case p.has("react-scripts"):
		return "React (Create React App)"
	case p.has("@nestjs/core"):
		return "Node (NestJS)"
	case p.has("fastify") && !p.has("react") && !p.has("vue"):
		return "Node (Fastify)"
	case p.has("express") && !p.has("react") && !p.has("vue") && !p.has("vite"):
		return "Node (Express)"
	case p.has("koa") && !p.has("react"):
		return "Node (Koa)"
	case p.has("@sveltejs/kit"):
		return "SvelteKit"
	case p.has("astro"):
		return "Astro"
	case p.has("gatsby"):
		return "Gatsby"
	case p.has("@angular/core"):
		return "Angular"
	case p.has("react") && p.has("vite"):
		return "React (Vite)"
	case p.has("vue") && p.has("vite"):
		return "Vue (Vite)"
	case p.has("vue"):
		return "Vue"
	case p.has("svelte"):
		return "Svelte"
	case p.has("react"):
		return "React"
	case p.has("vite"):
		return "Vite"
	}
	return "Node project"
}

// Inspect looks behind a file root served by Caddy.
func Inspect(root string) Project {
	pr := Project{BuildDir: root, Notes: []string{}}
	root = strings.TrimSpace(root)
	if root == "" || strings.ContainsAny(root, "{}") || !filepath.IsAbs(root) {
		pr.Notes = append(pr.Notes, "the folder is set with a Caddy placeholder, so it can't be looked at")
		pr.Framework = "Unknown"
		return pr
	}
	root = filepath.Clean(root)
	real := root
	if r, err := filepath.EvalSymlinks(root); err == nil {
		real = r
	}

	if fi, err := os.Stat(root); err == nil && fi.IsDir() {
		pr.BuildExists = true
		if ii, err := os.Stat(filepath.Join(root, "index.html")); err == nil && !ii.IsDir() {
			pr.HasIndex = true
			pr.BuiltAt = ii.ModTime().UTC().Format(time.RFC3339)
		}
	} else {
		pr.Notes = append(pr.Notes, "this folder doesn't exist on the server")
	}

	gitRoot := findUp(real, ".git")
	pkgDir := findUp(real, "package.json")
	// A package.json above the repository belongs to something else.
	if gitRoot != "" && pkgDir != "" && !within(gitRoot, pkgDir) {
		pkgDir = ""
	}
	switch {
	case pkgDir != "":
		pr.ProjectDir = pkgDir
	case gitRoot != "":
		pr.ProjectDir = gitRoot
	}
	if pr.ProjectDir != "" {
		if rel, err := filepath.Rel(pr.ProjectDir, real); err == nil {
			pr.OutputDir = rel
		}
	}

	var pkg *packageJSON
	if pkgDir != "" {
		var ok bool
		pkg, ok = readPackage(pkgDir)
		install, build := commandsFor(pkgDir)
		if ok && pkg != nil {
			pr.PackageName = pkg.Name
			if b := strings.TrimSpace(pkg.Scripts["build"]); b != "" {
				pr.BuildCmd = build
			}
		}
		pr.InstallCmd = install
		pr.NodeSetup = nodeSetupFor(pkgDir)
		pr.Prisma = usesPrisma(pkgDir, pkg)
		pr.Framework = framework(pkg)
	} else if pr.HasIndex {
		pr.Framework = "Plain HTML"
	} else {
		pr.Framework = "Unknown"
	}

	if gitRoot != "" {
		pr.IsGit = true
		fillGit(&pr, gitRoot)
	} else {
		pr.Notes = append(pr.Notes, "this folder isn't inside a git repository, so it isn't linked to GitHub")
	}
	if pr.BuildExists && !pr.HasIndex {
		pr.Notes = append(pr.Notes, "there is no index.html in this folder")
	}
	return pr
}

// ---- git, read from the .git folder ----

var hashRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

func fillGit(pr *Project, gitRoot string) {
	gitDir := filepath.Join(gitRoot, ".git")
	fi, err := os.Stat(gitDir)
	if err != nil || !fi.IsDir() {
		pr.Notes = append(pr.Notes, "this is a git worktree or submodule; its repository details aren't shown")
		return
	}
	if raw := originURL(filepath.Join(gitDir, "config")); raw != "" {
		pr.RepoURL, pr.RepoWebURL = CleanRepoURL(raw)
	} else {
		pr.Notes = append(pr.Notes, "the repository has no origin remote")
	}

	head := readSmall(filepath.Join(gitDir, "HEAD"))
	if ref, ok := strings.CutPrefix(head, "ref: "); ok {
		pr.Branch = strings.TrimPrefix(ref, "refs/heads/")
		pr.Commit = resolveRef(gitDir, ref)
	} else if hashRe.MatchString(head) {
		pr.Commit = head
		pr.Branch = "(detached)"
	}
	if t, msg := lastMove(filepath.Join(gitDir, "logs", "HEAD")); !t.IsZero() {
		pr.UpdatedAt = t.UTC().Format(time.RFC3339)
		pr.UpdatedBy = msg
	}
}

func readSmall(path string) string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 4096 {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// originURL reads [remote "origin"] url = ... from a git config.
func originURL(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	in := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			in = line == `[remote "origin"]`
			continue
		}
		if in {
			if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == "url" {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// resolveRef turns refs/heads/main into a commit hash, from the loose ref file or
// packed-refs.
func resolveRef(gitDir, ref string) string {
	if !strings.HasPrefix(ref, "refs/") || strings.Contains(ref, "..") {
		return ""
	}
	if h := readSmall(filepath.Join(gitDir, filepath.FromSlash(ref))); hashRe.MatchString(h) {
		return h
	}
	f, err := os.Open(filepath.Join(gitDir, "packed-refs"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if hash, name, ok := strings.Cut(strings.TrimSpace(sc.Text()), " "); ok && name == ref && hashRe.MatchString(hash) {
			return hash
		}
	}
	return ""
}

// lastMove reads the last line of the HEAD reflog: when the checked-out commit
// last changed here, and why ("pull: Fast-forward", "reset: moving to origin/main").
func lastMove(path string) (time.Time, string) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, ""
	}
	defer f.Close()
	var last string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		last = sc.Text()
	}
	// <old> <new> Name <email> <unix> <tz>\t<message>
	meta, msg, _ := strings.Cut(last, "\t")
	end := strings.LastIndex(meta, ">")
	if end < 0 {
		return time.Time{}, ""
	}
	fields := strings.Fields(meta[end+1:])
	if len(fields) == 0 {
		return time.Time{}, ""
	}
	var sec int64
	for _, c := range fields[0] {
		if c < '0' || c > '9' {
			return time.Time{}, ""
		}
		sec = sec*10 + int64(c-'0')
	}
	return time.Unix(sec, 0), strings.TrimSpace(msg)
}

// CleanRepoURL returns the repository address with any credentials removed (a
// token pasted into a remote URL must never reach the browser) and the address of
// its web page.
func CleanRepoURL(raw string) (clean, web string) {
	raw = strings.TrimSpace(raw)
	var host, path string
	switch {
	case strings.Contains(raw, "://"):
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return "", ""
		}
		host, path = u.Hostname(), strings.TrimPrefix(u.Path, "/")
		clean = u.Scheme + "://" + u.Host + "/" + path // built from the parts, so no user:token@
	case strings.Contains(raw, "@") && strings.Contains(raw, ":"):
		// git@github.com:owner/repo.git
		afterAt := raw[strings.Index(raw, "@")+1:]
		h, p, ok := strings.Cut(afterAt, ":")
		if !ok {
			return "", ""
		}
		host, path = h, p
		clean = "git@" + h + ":" + p
	default:
		return "", ""
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host != "" && path != "" && !strings.ContainsAny(host+path, " \t\n\"'<>") {
		web = "https://" + host + "/" + path
	}
	return clean, web
}

// commandsFor picks the install and build commands from the lockfile the project
// already has, so a deploy installs exactly what its owner does.
func commandsFor(dir string) (install, build string) {
	exists := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	switch {
	case exists("pnpm-lock.yaml"):
		return "pnpm install --frozen-lockfile", "pnpm run build"
	case exists("yarn.lock"):
		return "yarn install --frozen-lockfile", "yarn build"
	case exists("package-lock.json"), exists("npm-shrinkwrap.json"):
		return "npm ci", "npm run build"
	}
	return "npm install", "npm run build"
}

// npmOnPath and homeOf are variables so tests can stand in for the machine.
var (
	npmOnPath = func() bool { _, err := exec.LookPath("npm"); return err == nil }
	homeOf    = func(uid int) string {
		u, err := user.LookupId(strconv.Itoa(uid))
		if err != nil {
			return ""
		}
		return u.HomeDir
	}
)

// nodeSetupFor returns the lines that make node and npm available to a deploy
// when they exist only in the folder owner's nvm: the agent runs as root, which has
// no nvm, so without them the first deploy would die with "npm: command not found".
func nodeSetupFor(dir string) string {
	if npmOnPath() {
		return ""
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return ""
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	home := homeOf(int(st.Uid))
	if home == "" {
		return ""
	}
	nvm := filepath.Join(home, ".nvm")
	if _, err := os.Stat(filepath.Join(nvm, "nvm.sh")); err != nil || !filepath.IsAbs(nvm) || strings.ContainsAny(nvm, " \t\n\"'$`\\") {
		return ""
	}
	return "export NVM_DIR=" + nvm + "\n. \"$NVM_DIR/nvm.sh\""
}

// usesPrisma reports whether the project has a Prisma schema or depends on Prisma.
func usesPrisma(dir string, p *packageJSON) bool {
	if _, err := os.Stat(filepath.Join(dir, "prisma", "schema.prisma")); err == nil {
		return true
	}
	return p != nil && (p.has("prisma") || p.has("@prisma/client"))
}
