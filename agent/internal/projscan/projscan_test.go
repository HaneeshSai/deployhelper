package projscan

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSeparateFoldersWithoutWorkspaces(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"frontend/package.json":      `{"scripts":{"build":"react-scripts build"},"dependencies":{"react-scripts":"5"}}`,
		"frontend/package-lock.json": `{}`,
		"backend/package.json":       `{"main":"src/index.js","dependencies":{"express":"4"}}`,
		"landing/index.html":         `<h1>hi</h1>`,
		"api-go/go.mod":              "module x",
		"docs/readme.md":             "x",
	})
	r := Scan(root)
	if r.Workspaces || r.InstallCmd != "" {
		t.Fatalf("not a workspace: %+v", r)
	}
	got := map[string]Folder{}
	for _, f := range r.Folders {
		got[f.Path] = f
	}
	if f := got["frontend"]; f.Kind != "frontend" || f.OutputDir != "build" || f.BuildCmd != "npm ci --include=dev\nnpm run build" {
		t.Errorf("frontend: %+v", f)
	}
	if f := got["backend"]; f.Kind != "backend" || f.StartCmd != "node src/index.js" || f.BuildCmd != "npm install --include=dev" {
		t.Errorf("backend: %+v", f)
	}
	if f := got["landing"]; f.Kind != "frontend" || f.OutputDir != "." || f.BuildCmd != "" {
		t.Errorf("plain html: %+v", f)
	}
	if f := got["api-go"]; f.Kind != "backend" || f.StartCmd != "./app" {
		t.Errorf("go: %+v", f)
	}
	if _, ok := got["docs"]; ok {
		t.Error("docs is not an app")
	}
	if r.Folders[0].Kind != "backend" {
		t.Errorf("backends come before frontends: %+v", r.Folders)
	}
}

func TestPnpmWorkspaceAndSingleApp(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"package.json":          `{"name":"root"}`,
		"pnpm-lock.yaml":        "",
		"pnpm-workspace.yaml":   "packages:\n  - 'apps/*'\n  - \"!apps/ignored\"\n",
		"apps/web/package.json": `{"name":"web","scripts":{"build":"next build"},"dependencies":{"next":"15"}}`,
	})
	r := Scan(root)
	if !r.Workspaces || r.PackageManager != "pnpm" || len(r.Folders) != 1 || r.Folders[0].Path != "apps/web" || r.Folders[0].BuildCmd != "pnpm run build" {
		t.Fatalf("%+v", r)
	}

	single := t.TempDir()
	write(t, single, map[string]string{
		"package.json": `{"name":"site","scripts":{"build":"vite build"},"devDependencies":{"vite":"7"}}`,
		"src/main.ts":  "import.meta.env.VITE_API_URL; import.meta.env.VITE_API_URL; import.meta.env.VITE_KEY",
	})
	r = Scan(single)
	if len(r.Folders) != 1 || r.Folders[0].Path != "." || r.Folders[0].Kind != "frontend" || len(r.Folders[0].Env) != 2 {
		t.Fatalf("single app: %+v", r)
	}
}

func TestParseDotenv(t *testing.T) {
	got := ParseDotenv("# c\nexport A=1   # one\nB=\"two # not a comment\" # yes\nC=  # empty\nD=pa#ss\nbad line\nA=again\n")
	want := []EnvVar{{"A", "again"}, {"B", "two # not a comment"}, {"C", ""}, {"D", "pa#ss"}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
}
