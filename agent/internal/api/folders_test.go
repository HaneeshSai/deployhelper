package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppsFolderDefaultsAndCanBeChanged(t *testing.T) {
	s := newDeployServer(t)
	def := s.Paths.Apps
	if got := s.appsRoot(); got != def {
		t.Fatalf("default apps root = %q, want %q", got, def)
	}

	custom := filepath.Join(t.TempDir(), "projects")
	code, raw := do(t, s.handleSetAppsDir, "PUT", `{"path":"`+custom+`"}`, nil)
	if code != 200 {
		t.Fatalf("set: %d %s", code, raw)
	}
	if info, err := os.Stat(custom); err != nil || !info.IsDir() {
		t.Errorf("the folder should have been created: %v", err)
	}
	if got := s.appsRoot(); got != custom {
		t.Errorf("apps root = %q, want %q", got, custom)
	}

	// New apps are checked out under the new folder...
	_, app, raw := createApp(t, s, `{"name":"shop","repoUrl":"https://github.com/a/b","startCmd":"x"}`)
	if app["workdir"] != filepath.Join(custom, "shop", "repo") {
		t.Errorf("workdir = %v (%s)", app["workdir"], raw)
	}
	// ...and an explicit folder for one app still wins.
	elsewhere := filepath.Join(t.TempDir(), "mine")
	_, app2, raw := createApp(t, s, `{"name":"blog","repoUrl":"https://github.com/a/c","startCmd":"x","workdir":"`+elsewhere+`"}`)
	if app2["workdir"] != elsewhere {
		t.Errorf("explicit workdir = %v (%s)", app2["workdir"], raw)
	}

	// The system info (which the New app form reads) reports the folder in use.
	_, raw = do(t, s.handleSystemInfo, "GET", "", nil)
	var info struct{ AppsDir string }
	json.Unmarshal([]byte(raw), &info)
	if info.AppsDir != custom {
		t.Errorf("system info appsDir = %q, want the chosen folder %q", info.AppsDir, custom)
	}

	// Empty goes back to the install default.
	if code, _ := do(t, s.handleSetAppsDir, "PUT", `{"path":""}`, nil); code != 200 || s.appsRoot() != def {
		t.Errorf("reset: code=%d root=%q", code, s.appsRoot())
	}
}

func TestFolderChecksRefuseDangerousLocations(t *testing.T) {
	s := newDeployServer(t)
	for name, p := range map[string]string{
		"relative":   "projects/app",
		"root":       "/",
		"etc":        "/etc",
		"under usr":  "/usr/local/app",
		"proc":       "/proc/self",
		"agent data": s.Paths.Data,
		"under data": filepath.Join(s.Paths.Data, "keys"),
		"empty":      "   ",
	} {
		if _, err := s.checkFolder(p); err == nil {
			t.Errorf("%s (%q) was accepted", name, p)
		}
		if code, _ := do(t, s.handleSetAppsDir, "PUT", `{"path":"`+p+`"}`, nil); p != "   " && code != 400 {
			t.Errorf("set apps dir %s: got %d, want 400", name, code)
		}
	}
	if got, err := s.checkFolder("/srv/my-app/"); err != nil || got != "/srv/my-app" {
		t.Errorf("a normal folder: %q, %v", got, err)
	}
}

func TestOnlyFoldersDeployhelperCreatedAreDeleted(t *testing.T) {
	s := newDeployServer(t)
	root2 := filepath.Join(t.TempDir(), "projects")
	os.MkdirAll(root2, 0o755)
	do(t, s.handleSetAppsDir, "PUT", `{"path":"`+root2+`"}`, nil)

	if got := s.managedFolder("shop", filepath.Join(root2, "shop", "repo")); got != filepath.Join(root2, "shop") {
		t.Errorf("current apps folder: managed = %q", got)
	}
	// Apps created before the folder was changed still count as managed.
	if got := s.managedFolder("old", filepath.Join(s.Paths.Apps, "old", "repo")); got != filepath.Join(s.Paths.Apps, "old") {
		t.Errorf("install default folder: managed = %q", got)
	}
	// A folder you chose yourself, or one that only looks similar, is never ours.
	for name, wd := range map[string]string{
		"mine":  "/home/me/projects/mine",
		"shop":  filepath.Join(root2, "other", "repo"),
		"shop2": filepath.Join(root2, "shop2"),
	} {
		if got := s.managedFolder(name, wd); got != "" {
			t.Errorf("%s at %s was treated as managed (%q)", name, wd, got)
		}
	}
	if got := s.managedFolder("../x", filepath.Join(root2, "../x", "repo")); got != "" {
		t.Errorf("a path-like name was treated as managed: %q", got)
	}
}

func TestFolderPickerListsOnlyFoldersAndKeepsDataPrivate(t *testing.T) {
	s := newDeployServer(t)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "alpha"), 0o755)
	os.MkdirAll(filepath.Join(root, "Beta"), 0o755)
	os.MkdirAll(filepath.Join(root, ".hidden"), 0o755)
	os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0o644)
	os.Symlink(filepath.Join(root, "alpha"), filepath.Join(root, "link-to-alpha"))

	get := func(query string) (int, dirListing) {
		r := newGet("/api/fs/dirs?" + query)
		rec := record(s.handleFsDirs, r)
		var out dirListing
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, out := get("path=" + root)
	if code != 200 {
		t.Fatalf("list: %d", code)
	}
	var names []string
	for _, d := range out.Dirs {
		names = append(names, d.Name)
	}
	if strings.Join(names, ",") != "alpha,Beta,link-to-alpha" {
		t.Errorf("folders = %v (files and dot-folders should be left out, links to folders kept)", names)
	}
	if out.Parent != filepath.Dir(root) || !out.Writable {
		t.Errorf("parent=%q writable=%v", out.Parent, out.Writable)
	}
	if _, out := get("path=" + root + "&hidden=1"); len(out.Dirs) != 4 {
		t.Errorf("with hidden: %d folders, want 4", len(out.Dirs))
	}
	// A path that doesn't exist opens its nearest parent.
	if _, out := get("path=" + filepath.Join(root, "alpha", "not", "yet")); out.Path != filepath.Join(root, "alpha") {
		t.Errorf("missing path opened %q", out.Path)
	}
	// The agent's data folder can't be browsed.
	if code, _ := get("path=" + filepath.Join(s.Paths.Data, "keys")); code != http403 {
		t.Errorf("browsing the data folder: got %d, want 403", code)
	}
	if code, _ := get("path=relative"); code != 400 {
		t.Errorf("relative path: got %d, want 400", code)
	}
}

func TestCreatingAFolderFromThePicker(t *testing.T) {
	s := newDeployServer(t)
	root := t.TempDir()
	mk := func(parent, name string) int {
		b, _ := json.Marshal(map[string]string{"parent": parent, "name": name})
		code, _ := do(t, s.handleFsMkdir, "POST", string(b), nil)
		return code
	}
	if code := mk(root, "my-app"); code != 201 {
		t.Fatalf("mkdir: %d", code)
	}
	if info, err := os.Stat(filepath.Join(root, "my-app")); err != nil || !info.IsDir() {
		t.Errorf("folder not created: %v", err)
	}
	if code := mk(root, "my-app"); code != 400 {
		t.Errorf("creating it twice: %d", code)
	}
	for _, bad := range []string{"../escape", "a/b", "", ".hidden", "..", "x y"} {
		if code := mk(root, bad); code != 400 {
			t.Errorf("name %q accepted (%d)", bad, code)
		}
	}
	if code := mk("/etc", "x"); code != 400 {
		t.Errorf("creating inside /etc: %d", code)
	}
	if code := mk(filepath.Join(root, "missing"), "x"); code != 400 {
		t.Errorf("missing parent: %d", code)
	}
}

const http403 = 403

func newGet(target string) *http.Request { return httptest.NewRequest("GET", target, nil) }

func record(h http.HandlerFunc, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h(rec, r)
	return rec
}
