package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gittest"
)

// monorepo makes a bare repository shaped like an npm workspace: a shared library, a backend
// and a frontend whose code reads VITE_API_URL.
func monorepo(t *testing.T, root string) {
	t.Helper()
	gittest.BareRepo(t, root) // checks git is usable
	bare := filepath.Join(root, "mono.git")
	work := filepath.Join(root, "mono")
	files := map[string]string{
		"package.json":        `{"name":"mono","private":true,"workspaces":["shared","server","web"]}`,
		"shared/package.json": `{"name":"@mono/shared","scripts":{"build":"tsc"}}`,
		"server/package.json": `{"name":"@mono/server","scripts":{"build":"tsc","start":"node --env-file=.env dist/server.js"},"dependencies":{"fastify":"5"}}`,
		"server/.env.example": "NODE_ENV=development   # development | production\nPORT=4000\nSECRET=change-me\n",
		"web/package.json":    `{"name":"@mono/web","scripts":{"build":"vite build"},"devDependencies":{"vite":"7"}}`,
		"web/src/api.ts":      "export const base = import.meta.env.VITE_API_URL\n",
		"web/index.html":      "<h1>dev</h1>",
		"docs/notes.md":       "not an app",
		"package-lock.json":   "{}",
	}
	for name, body := range files {
		p := filepath.Join(work, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git(root, "init", "-q", "--bare", "-b", "main", bare)
	git(work, "init", "-q", "-b", "main")
	git(work, "add", ".")
	git(work, "commit", "-q", "-m", "monorepo")
	git(work, "push", "-q", bare, "main")
}

// publicGitServer serves the repositories under root over plain http with no login, like a
// public repository.
func publicGitServer(t *testing.T, root string) *httptest.Server {
	t.Helper()
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("git not available")
	}
	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend not available")
	}
	srv := httptest.NewServer(&cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}})
	t.Cleanup(srv.Close)
	return srv
}

func doJSON(t *testing.T, h http.HandlerFunc, method string, body any, path map[string]string, out any) int {
	t.Helper()
	b, _ := json.Marshal(body)
	code, raw := do(t, h, method, string(b), path)
	if out != nil {
		if err := json.Unmarshal([]byte(raw), out); err != nil && code < 300 {
			t.Fatalf("decode %s: %v", raw, err)
		}
	}
	if code >= 300 && out == nil {
		t.Logf("%d %s", code, raw)
	}
	return code
}

func TestProjectScanCreateDeployDelete(t *testing.T) {
	s := newDeployServer(t)
	unitDir := t.TempDir()
	t.Setenv("DEPLOYHELPER_UNIT_DIR", unitDir)
	root := t.TempDir()
	monorepo(t, root)
	srv := publicGitServer(t, root)
	repo := srv.URL + "/mono.git"
	access := map[string]any{"repoUrl": repo, "branch": "main", "accessMethod": "none"}

	// Scan suggests the parts.
	var scan struct {
		Scan struct {
			Workspaces bool   `json:"workspaces"`
			InstallCmd string `json:"installCmd"`
			Folders    []struct {
				Path, Kind, StartCmd, OutputDir string
				Env                             []struct{ Key, Value string }
			} `json:"folders"`
		} `json:"scan"`
	}
	if code := doJSON(t, s.handleProjectScan, "POST", access, nil, &scan); code != 200 {
		t.Fatalf("scan: %d %+v", code, scan)
	}
	kinds := map[string]string{}
	for _, f := range scan.Scan.Folders {
		kinds[f.Path] = f.Kind
		switch f.Path {
		case "server":
			if f.StartCmd != "node dist/server.js" {
				t.Errorf("start command %q: the --env-file flag should be dropped", f.StartCmd)
			}
			for _, e := range f.Env {
				if e.Key == "PORT" {
					t.Error("PORT must not be suggested; deployhelper sets it")
				}
				if e.Key == "NODE_ENV" && e.Value != "production" {
					t.Errorf("NODE_ENV suggested as %q", e.Value)
				}
			}
		case "web":
			if len(f.Env) != 1 || f.Env[0].Key != "VITE_API_URL" || f.OutputDir != "dist" {
				t.Errorf("frontend suggestion: %+v", f)
			}
		}
	}
	if !scan.Scan.Workspaces || scan.Scan.InstallCmd != "npm ci --include=dev" ||
		kinds["shared"] != "build" || kinds["server"] != "backend" || kinds["web"] != "frontend" || kinds["docs"] != "" {
		t.Fatalf("scan: %+v", scan.Scan)
	}

	// Create with commands that need no npm, so the deploy really runs here.
	create := map[string]any{
		"name": "mono", "installCmd": "echo \"installed secret=$SECRET api=$VITE_API_URL port=${PORT:-none}\" > .installed",
		"parts": []map[string]any{
			{"path": "shared", "kind": "build", "buildCmd": "echo shared > built.txt"},
			{"path": "server", "kind": "backend", "buildCmd": "test -f ../shared/built.txt\necho \"port=$PORT secret=$SECRET\" > built.txt", "startCmd": "node dist/server.js",
				"env": map[string]string{"SECRET": "s3", "PORT": "4000"}},
			{"path": "web", "kind": "frontend", "outputDir": "dist", "buildCmd": "mkdir -p dist && echo \"api=$VITE_API_URL secret=${SECRET:-none}\" > dist/index.html",
				"env": map[string]string{"VITE_API_URL": "https://api.example.com"}},
			{"path": "docs", "kind": "skip"},
		},
	}
	for k, v := range access {
		create[k] = v
	}
	var proj struct {
		ID         string `json:"id"`
		Workdir    string `json:"workdir"`
		OwnsFolder bool   `json:"ownsFolder"`
		Parts      []struct {
			ID, Name, Kind, Subdir, Workdir string
			Port                            int
			Env                             map[string]string
		} `json:"parts"`
	}
	if code := doJSON(t, s.handleCreateProject, "POST", create, nil, &proj); code != http.StatusCreated {
		t.Fatalf("create: %d %+v", code, proj)
	}
	if len(proj.Parts) != 3 || !proj.OwnsFolder {
		t.Fatalf("parts: %+v", proj)
	}
	var backendPort int
	for _, p := range proj.Parts {
		if p.Kind == "backend" {
			backendPort = p.Port
			if p.Name != "mono-server" || p.Port < 3001 || p.Env["PORT"] != "" || p.Workdir != filepath.Join(proj.Workdir, "server") {
				t.Errorf("backend part: %+v", p)
			}
		}
	}
	if code := doJSON(t, s.handleCreateProject, "POST", create, nil, nil); code != http.StatusConflict {
		t.Errorf("a second project with the same name: %d", code)
	}

	// One deploy: one checkout, one install, every part built with its own variables.
	jobID, started := s.runProjectDeploy(mustProject(t, s, proj.ID), "manual")
	if !started {
		t.Fatal("deploy did not start")
	}
	status, logText := waitForJob(t, s, proj.ID, jobID)
	if status != "success" {
		t.Fatalf("deploy %s:\n%s", status, logText)
	}
	read := func(rel string) string {
		b, _ := os.ReadFile(filepath.Join(proj.Workdir, rel))
		return strings.TrimSpace(string(b))
	}
	// The install sees every part's variables (a postinstall such as prisma generate needs the
	// backend's), but not a backend's PORT.
	if read(".installed") != "installed secret=s3 api=https://api.example.com port=none" || read("shared/built.txt") != "shared" {
		t.Errorf("install or shared build didn't run:\n%s", logText)
	}
	if got := read("server/built.txt"); got != "port="+itoa(backendPort)+" secret=s3" {
		t.Errorf("backend build env: %q", got)
	}
	if got := read("web/dist/index.html"); got != "api=https://api.example.com secret=none" {
		t.Errorf("frontend build env (must not see the backend's variables): %q", got)
	}
	unit, err := os.ReadFile(filepath.Join(unitDir, "deployhelper-mono-server.service"))
	if err != nil || !strings.Contains(string(unit), "WorkingDirectory="+filepath.Join(proj.Workdir, "server")) {
		t.Errorf("backend unit: %v\n%s", err, unit)
	}
	envFile, _ := os.ReadFile(s.Paths.EnvFile("mono-server"))
	if !strings.Contains(string(envFile), `PORT="`+itoa(backendPort)+`"`) {
		t.Errorf("backend env file: %s", envFile)
	}
	if left, _ := filepath.Glob(filepath.Join(s.Paths.Env(), "*.sh")); len(left) > 0 {
		t.Error("build environment files must be removed after the deploy")
	}

	// A part's own Deploy button deploys the whole project.
	part, _ := s.DB.GetApp(proj.Parts[0].ID)
	if job, _ := s.runDeployFor(part, "manual"); job == "" {
		t.Fatal("part deploy")
	} else {
		waitForJob(t, s, proj.ID, job)
	}

	// The project's webhook answers with the project's secret.
	p := mustProject(t, s, proj.ID)
	body := []byte(`{"zen":"hi"}`)
	mac := hmac.New(sha256.New, []byte(p.WebhookSecret))
	mac.Write(body)
	req := httptest.NewRequest("POST", "/webhooks/"+p.ID, strings.NewReader(string(body)))
	req.SetPathValue("id", p.ID)
	req.Header.Set("X-GitHub-Event", "ping")
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	rec := httptest.NewRecorder()
	s.handleWebhook(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "pong") {
		t.Errorf("project webhook ping: %d %s", rec.Code, rec.Body.String())
	}

	// Delete removes every trace. (The unit is removed by hand here: removing a real one
	// needs root.)
	os.Remove(filepath.Join(unitDir, "deployhelper-mono-server.service"))
	logs, _ := s.DB.ListDeployLogs(proj.ID)
	var out struct {
		RemovedFolder string   `json:"removedFolder"`
		Problems      []string `json:"problems"`
	}
	if code := doJSON(t, s.handleDeleteProject, "DELETE", map[string]any{}, map[string]string{"id": proj.ID}, &out); code != 200 {
		t.Fatalf("delete: %d %+v", code, out)
	}
	if _, err := os.Stat(proj.Workdir); !os.IsNotExist(err) {
		t.Error("the checkout deployhelper made must be deleted")
	}
	if apps, _ := s.DB.ListApps(); len(apps) != 0 {
		t.Errorf("parts left behind: %d", len(apps))
	}
	if left, _ := s.DB.ListDeployLogs(proj.ID); len(left) != 0 {
		t.Error("deploy history left behind")
	}
	for _, l := range logs {
		if _, err := os.Stat(l.LogPath); !os.IsNotExist(err) {
			t.Errorf("deploy log file left behind: %s", l.LogPath)
		}
	}
	if _, err := os.Stat(s.Paths.EnvFile("mono-server")); !os.IsNotExist(err) {
		t.Error("env file left behind")
	}
}

func TestProjectFolderTheUserAlreadyHadIsKept(t *testing.T) {
	s := newDeployServer(t)
	root := t.TempDir()
	monorepo(t, root)
	srv := publicGitServer(t, root)
	existing := filepath.Join(t.TempDir(), "checkout")
	os.MkdirAll(filepath.Join(existing, ".git"), 0o755)
	create := map[string]any{
		"repoUrl": srv.URL + "/mono.git", "accessMethod": "none", "name": "keep",
		"workdir": existing, "parts": []map[string]any{{"path": "web", "kind": "frontend"}},
	}
	var proj struct {
		ID         string `json:"id"`
		OwnsFolder bool   `json:"ownsFolder"`
	}
	if code := doJSON(t, s.handleCreateProject, "POST", create, nil, &proj); code != http.StatusCreated || proj.OwnsFolder {
		t.Fatalf("create: %d %+v", code, proj)
	}
	doJSON(t, s.handleDeleteProject, "DELETE", map[string]any{}, map[string]string{"id": proj.ID}, nil)
	if _, err := os.Stat(existing); err != nil {
		t.Errorf("a folder that was already there must be kept: %v", err)
	}
}

func TestPartNamesAndSubdirs(t *testing.T) {
	if got := partName("simba", "admin-portal"); got != "simba-admin-portal" {
		t.Error(got)
	}
	if got := partName("simba", "@paw/server"); got != "simba-server" {
		t.Error(got)
	}
	if got := partName("a-very-long-project-name-here", "another-long-folder-name"); len(got) > 40 || strings.HasSuffix(got, "-") {
		t.Error(got)
	}
	for _, bad := range []string{"../etc", "a/../../b", "x y", "$(id)"} {
		if _, err := cleanSubdir(bad); err == nil {
			t.Errorf("cleanSubdir(%q) accepted", bad)
		}
	}
	if d, err := cleanSubdir("apps/web/"); err != nil || d != "apps/web" {
		t.Error(d, err)
	}
}

func mustProject(t *testing.T, s *Server, id string) *db.Project {
	t.Helper()
	p, err := s.DB.GetProject(id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func waitForJob(t *testing.T, s *Server, ownerID, jobID string) (string, string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		logs, _ := s.DB.ListDeployLogs(ownerID)
		for _, l := range logs {
			if l.JobID == jobID && l.Status != "running" {
				s.deployMu.Lock()
				_, busy := s.deploying[ownerID]
				s.deployMu.Unlock()
				if !busy {
					b, _ := os.ReadFile(s.Runner.LogPath(jobID))
					return l.Status, string(b)
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("deploy did not finish")
	return "", ""
}
