// Package projscan looks at a checked-out repository and suggests how to deploy it: which
// folders are apps (a backend, a frontend, or a shared library the others build on), how to
// install, build and start each one, which folder a frontend's build ends up in, and which
// environment variables each one reads. The suggestions only fill in a form; the person
// picks what each folder is and can change every command.
package projscan

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Folder is one candidate part of the project.
type Folder struct {
	Path        string   `json:"path"`        // relative to the repository, "." for the root
	Name        string   `json:"name"`        // package name, or the folder name
	Kind        string   `json:"kind"`        // suggested: backend, frontend, build or skip
	Why         string   `json:"why"`         // what the suggestion is based on, in words
	Framework   string   `json:"framework"`   // vite, next, express, fastify, ... when recognised
	BuildCmd    string   `json:"buildCmd"`    // run inside the folder
	StartCmd    string   `json:"startCmd"`    // backends
	OutputDir   string   `json:"outputDir"`   // frontends: built files, relative to the folder
	Env         []EnvVar `json:"env"`         // from .env.example, or the names the code reads
	HasPrisma   bool     `json:"hasPrisma"`   // migrations are part of the suggested build
	PackageJSON bool     `json:"packageJson"` // false for a plain static folder
}

type EnvVar struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Result is the whole suggestion.
type Result struct {
	Workspaces     bool     `json:"workspaces"`     // an npm/yarn/pnpm workspace: one install at the root
	PackageManager string   `json:"packageManager"` // npm, pnpm, yarn or ""
	InstallCmd     string   `json:"installCmd"`     // run once at the root (workspaces only)
	Folders        []Folder `json:"folders"`
}

type pkgJSON struct {
	Name            string            `json:"name"`
	Main            string            `json:"main"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
	Workspaces      json.RawMessage   `json:"workspaces"`
}

func (p *pkgJSON) has(dep string) bool {
	_, a := p.Dependencies[dep]
	_, b := p.DevDependencies[dep]
	return a || b
}

func readPkg(dir string) *pkgJSON {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil
	}
	var p pkgJSON
	if json.Unmarshal(b, &p) != nil {
		return nil
	}
	return &p
}

// skipDirs are never parts of their own.
var skipDirs = map[string]bool{
	"node_modules": true, ".git": true, ".github": true, "docs": true, "doc": true, "scripts": true,
	"test": true, "tests": true, "e2e": true, ".vscode": true, ".idea": true, "dist": true, "build": true,
	"coverage": true, "public": true, "assets": true, ".husky": true, ".changeset": true,
}

// Scan looks at the checkout in root.
func Scan(root string) Result {
	res := Result{Folders: []Folder{}}
	rootPkg := readPkg(root)
	res.PackageManager = packageManager(root, rootPkg)

	var dirs []string
	if rootPkg != nil {
		if globs := workspaceGlobs(rootPkg.Workspaces); len(globs) > 0 {
			res.Workspaces = true
			dirs = expandWorkspaces(root, globs)
		}
	}
	if pnpm := pnpmWorkspaces(root); !res.Workspaces && len(pnpm) > 0 {
		res.Workspaces = true
		dirs = expandWorkspaces(root, pnpm)
	}
	if res.Workspaces {
		res.InstallCmd = installCmd(res.PackageManager)
	} else {
		// Folders of their own at the top (frontend/, backend/, client/, server/ ...), and the
		// root itself when it is an app.
		entries, _ := os.ReadDir(root)
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || skipDirs[e.Name()] {
				continue
			}
			dirs = append(dirs, e.Name())
		}
		if rootPkg != nil || fileExists(filepath.Join(root, "index.html")) {
			dirs = append([]string{"."}, dirs...)
		}
	}

	for _, rel := range dirs {
		f, ok := scanFolder(root, rel, res.Workspaces, res.PackageManager)
		if ok {
			res.Folders = append(res.Folders, f)
		}
	}
	// A root that only holds the workspace (or only folders of its own) isn't a part.
	if !res.Workspaces && len(res.Folders) > 1 && res.Folders[0].Path == "." && res.Folders[0].Kind == "skip" {
		res.Folders = res.Folders[1:]
	}
	order := map[string]int{"build": 0, "backend": 1, "frontend": 2, "skip": 3}
	sort.SliceStable(res.Folders, func(i, j int) bool { return order[res.Folders[i].Kind] < order[res.Folders[j].Kind] })
	return res
}

func scanFolder(root, rel string, workspace bool, pm string) (Folder, bool) {
	dir := filepath.Join(root, rel)
	f := Folder{Path: rel, Name: filepath.Base(filepath.Clean(dir)), Kind: "skip", Env: []EnvVar{}}
	if rel == "." {
		f.Name = filepath.Base(root)
	}
	pkg := readPkg(dir)
	if pkg == nil {
		switch {
		case fileExists(filepath.Join(dir, "index.html")):
			f.Kind, f.OutputDir, f.Why = "frontend", ".", "plain HTML (index.html), served as it is"
			return f, true
		case fileExists(filepath.Join(dir, "go.mod")):
			f.Kind, f.Framework, f.Why = "backend", "go", "a Go module"
			f.BuildCmd, f.StartCmd = "go build -o app .", "./app"
		case fileExists(filepath.Join(dir, "requirements.txt")) || fileExists(filepath.Join(dir, "pyproject.toml")):
			f.Kind, f.Framework, f.Why = "backend", "python", "a Python project"
			f.BuildCmd = "python3 -m venv .venv && .venv/bin/pip install -r requirements.txt"
			f.StartCmd = ".venv/bin/python main.py"
		default:
			return f, false
		}
		f.Env = envExample(dir)
		return f, true
	}
	f.PackageJSON = true
	if pkg.Name != "" {
		f.Name = pkg.Name
	}

	front := firstDep(pkg, "vite", "react-scripts", "next", "@angular/core", "nuxt", "@sveltejs/kit", "astro", "parcel", "vue", "react")
	back := firstDep(pkg, "express", "fastify", "@nestjs/core", "koa", "hono", "@hapi/hapi", "restify", "@adonisjs/core", "socket.io")
	_, hasBuild := pkg.Scripts["build"]
	_, hasStart := pkg.Scripts["start"]
	library := regexp.MustCompile(`(?i)(^|[/@-])(shared|common|core|types|utils?|lib|libs|config|ui|sdk)$`).MatchString(f.Name)

	switch {
	case back != "" && front != "next":
		f.Kind, f.Framework, f.Why = "backend", back, "uses "+back
	case front != "":
		f.Kind, f.Framework, f.Why = "frontend", front, "uses "+front
	case hasStart:
		f.Kind, f.Why = "backend", "has a start script"
	case library && hasBuild:
		f.Kind, f.Why = "build", "a shared package the other folders build on"
	case hasBuild && workspace:
		f.Kind, f.Why = "build", "has a build script but nothing to serve or run"
	default:
		f.Why = "nothing to build, serve or run was found"
	}

	var build []string
	if !workspace {
		build = append(build, installCmd(firstNonEmpty(packageManager(dir, pkg), pm)))
	}
	if hasBuild && f.Kind != "skip" {
		build = append(build, runScript(pm, "build"))
	}
	if pkg.has("prisma") || pkg.has("@prisma/client") {
		if dirExists(filepath.Join(dir, "prisma")) && f.Kind == "backend" {
			f.HasPrisma = true
			build = append(build, "npx prisma migrate deploy")
		}
	}
	f.BuildCmd = strings.Join(build, "\n")

	switch f.Kind {
	case "backend":
		f.StartCmd = startCmd(pkg, pm)
		f.Env = envExample(dir)
	case "frontend":
		f.OutputDir = outputDir(front)
		f.Env = envExample(dir)
		if len(f.Env) == 0 {
			f.Env = envReads(dir, front)
		}
	}
	return f, true
}

func firstDep(p *pkgJSON, deps ...string) string {
	for _, d := range deps {
		if p.has(d) {
			return strings.TrimPrefix(strings.TrimPrefix(d, "@nestjs/"), "@")
		}
	}
	return ""
}

func outputDir(framework string) string {
	switch framework {
	case "react-scripts":
		return "build"
	case "next":
		return "out"
	case "nuxt":
		return ".output/public"
	case "sveltejs/kit":
		return "build"
	}
	return "dist"
}

var envFileFlag = regexp.MustCompile(`\s*--env-file(-if-exists)?(=\S+|\s+\S+)`)

// startCmd is the folder's start script with any --env-file flag taken out: deployhelper hands
// the app its environment itself, and a missing .env file would stop node from starting.
func startCmd(p *pkgJSON, pm string) string {
	if s := strings.TrimSpace(p.Scripts["start"]); s != "" {
		cleaned := strings.TrimSpace(envFileFlag.ReplaceAllString(s, ""))
		if cleaned != s && !strings.ContainsAny(cleaned, "&|;") {
			return cleaned
		}
		return runScript(pm, "start")
	}
	if p.Main != "" {
		return "node " + p.Main
	}
	return "node index.js"
}

func runScript(pm, script string) string {
	switch pm {
	case "pnpm":
		return "pnpm run " + script
	case "yarn":
		return "yarn " + script
	}
	if script == "start" {
		return "npm start"
	}
	return "npm run " + script
}

func installCmd(pm string) string {
	switch pm {
	case "pnpm":
		return "corepack enable && pnpm install --frozen-lockfile --prod=false"
	case "yarn":
		return "corepack enable && yarn install --frozen-lockfile --production=false"
	case "npm-ci":
		return "npm ci --include=dev"
	}
	return "npm install --include=dev"
}

// packageManager is npm-ci when there is a package-lock (a clean, exact install), pnpm or yarn
// by their lock files, or npm.
func packageManager(dir string, p *pkgJSON) string {
	switch {
	case fileExists(filepath.Join(dir, "pnpm-lock.yaml")):
		return "pnpm"
	case fileExists(filepath.Join(dir, "yarn.lock")):
		return "yarn"
	case fileExists(filepath.Join(dir, "package-lock.json")):
		return "npm-ci"
	case p != nil:
		return "npm"
	}
	return ""
}

func workspaceGlobs(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var obj struct {
		Packages []string `json:"packages"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return obj.Packages
	}
	return nil
}

// pnpmWorkspaces reads the packages list of pnpm-workspace.yaml without a YAML parser: it is
// a plain list of quoted or unquoted globs.
func pnpmWorkspaces(root string) []string {
	fh, err := os.Open(filepath.Join(root, "pnpm-workspace.yaml"))
	if err != nil {
		return nil
	}
	defer fh.Close()
	var out []string
	in := false
	sc := bufio.NewScanner(fh)
	for sc.Scan() {
		line := sc.Text()
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "packages:"):
			in = true
		case in && strings.HasPrefix(t, "-"):
			g := strings.Trim(strings.TrimSpace(strings.TrimPrefix(t, "-")), `"'`)
			if g != "" && !strings.HasPrefix(g, "!") {
				out = append(out, g)
			}
		case in && t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(line, " "):
			in = false
		}
	}
	return out
}

func expandWorkspaces(root string, globs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, g := range globs {
		g = strings.TrimSuffix(strings.TrimPrefix(g, "./"), "/")
		if strings.HasPrefix(g, "!") || strings.Contains(g, "..") {
			continue
		}
		g = strings.ReplaceAll(g, "**", "*")
		matches, _ := filepath.Glob(filepath.Join(root, g))
		for _, m := range matches {
			rel, err := filepath.Rel(root, m)
			if err != nil || seen[rel] || !dirExists(m) || !fileExists(filepath.Join(m, "package.json")) {
				continue
			}
			seen[rel] = true
			out = append(out, rel)
		}
	}
	sort.Strings(out)
	return out
}

// envExample reads .env.example (or a similar sample) into variables, comments dropped.
func envExample(dir string) []EnvVar {
	for _, name := range []string{".env.example", ".env.sample", ".env.template", "example.env", ".env.dist"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		return ParseDotenv(string(b))
	}
	return []EnvVar{}
}

// ParseDotenv reads KEY=value lines the way dotenv does: export and quotes are dropped, and an
// unquoted value ends where a " #" comment starts.
func ParseDotenv(text string) []EnvVar {
	out := []EnvVar{}
	seen := map[string]int{}
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 1 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		if !envKeyRe.MatchString(key) {
			continue
		}
		v := dotenvValue(line[eq+1:])
		if i, ok := seen[key]; ok {
			out[i].Value = v
			continue
		}
		seen[key] = len(out)
		out = append(out, EnvVar{Key: key, Value: v})
	}
	return out
}

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var quotedRe = regexp.MustCompile(`^(["'` + "`" + `])(.*?)(["'` + "`" + `])(\s+#.*)?\s*$`)
var commentRe = regexp.MustCompile(`\s+#.*$`)

func dotenvValue(rest string) string {
	v := strings.TrimSpace(rest)
	if m := quotedRe.FindStringSubmatch(v); m != nil && m[1] == m[3] {
		if m[1] == `"` {
			return strings.ReplaceAll(m[2], `\n`, "\n")
		}
		return m[2]
	}
	if strings.HasPrefix(v, "#") {
		return ""
	}
	return strings.TrimSpace(commentRe.ReplaceAllString(v, ""))
}

var viteEnvRe = regexp.MustCompile(`import\.meta\.env\.(VITE_[A-Z0-9_]+)`)
var processEnvRe = regexp.MustCompile(`process\.env\.((?:REACT_APP_|NEXT_PUBLIC_|PUBLIC_|NUXT_PUBLIC_)[A-Z0-9_]+)`)

// envReads finds the build-time variables a frontend's code reads (VITE_API_URL and the like),
// so the form can ask for them. It looks at no more than a few thousand source files.
func envReads(dir, framework string) []EnvVar {
	seen := map[string]bool{}
	var keys []string
	count := 0
	src := filepath.Join(dir, "src")
	if !dirExists(src) {
		src = dir
	}
	_ = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".") && path != src {
				return filepath.SkipDir
			}
			return nil
		}
		if count++; count > 3000 {
			return filepath.SkipAll
		}
		switch filepath.Ext(path) {
		case ".js", ".jsx", ".ts", ".tsx", ".vue", ".svelte", ".mjs":
		default:
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 512<<10 {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		for _, re := range []*regexp.Regexp{viteEnvRe, processEnvRe} {
			for _, m := range re.FindAllSubmatch(b, -1) {
				k := string(m[1])
				if !seen[k] {
					seen[k] = true
					keys = append(keys, k)
				}
			}
		}
		return nil
	})
	sort.Strings(keys)
	out := make([]EnvVar, 0, len(keys))
	for _, k := range keys {
		out = append(out, EnvVar{Key: k})
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}
