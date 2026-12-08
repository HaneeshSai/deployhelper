package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deployhelper/agent/internal/db"
)

func TestCloneTargetOK(t *testing.T) {
	root := t.TempDir()
	if err := cloneTargetOK(filepath.Join(root, "new"), "web"); err != nil {
		t.Errorf("a folder that doesn't exist yet: %v", err)
	}
	empty := filepath.Join(root, "empty")
	os.Mkdir(empty, 0o755)
	if err := cloneTargetOK(empty, "web"); err != nil {
		t.Errorf("an empty folder: %v", err)
	}
	checkout := filepath.Join(root, "checkout")
	os.MkdirAll(filepath.Join(checkout, ".git"), 0o755)
	os.WriteFile(filepath.Join(checkout, "README"), []byte("x"), 0o644)
	if err := cloneTargetOK(checkout, "web"); err != nil {
		t.Errorf("an existing checkout: %v", err)
	}
	busy := filepath.Join(root, "busy")
	os.Mkdir(busy, 0o755)
	os.WriteFile(filepath.Join(busy, "other.txt"), []byte("x"), 0o644)
	err := cloneTargetOK(busy, "web")
	if err == nil || !strings.Contains(err.Error(), filepath.Join(busy, "web")) {
		t.Errorf("a folder with other files must be refused with a suggestion, got %v", err)
	}
}

func TestMoveFolderBeforeFirstCheckout(t *testing.T) {
	s := newDeployServer(t)
	busy := filepath.Join(t.TempDir(), "www")
	os.Mkdir(busy, 0o755)
	// Created while empty; other files arrived before the first deploy.
	code, app, raw := createApp(t, s, `{"name":"web","repoUrl":"https://github.com/acme/web","workdir":"`+busy+`","startCmd":"npm start"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, raw)
	}
	os.WriteFile(filepath.Join(busy, "index.html"), []byte("x"), 0o644)
	id := app["id"].(string)

	if code, raw := do(t, s.handleMoveFolder, "POST", `{"workdir":"`+busy+`"}`, map[string]string{"id": id}); code != http.StatusBadRequest {
		t.Errorf("same folder: %d %s", code, raw)
	}
	target := filepath.Join(busy, "web")
	code, raw = do(t, s.handleMoveFolder, "POST", `{"workdir":"`+target+`"}`, map[string]string{"id": id})
	if code != http.StatusOK {
		t.Fatalf("move: %d %s", code, raw)
	}
	if fi, err := os.Stat(target); err != nil || !fi.IsDir() {
		t.Errorf("the new folder was not created: %v", err)
	}
	if a, _ := s.DB.GetApp(id); a.Workdir != target {
		t.Errorf("workdir = %q, want %q", a.Workdir, target)
	}
	if !strings.Contains(deployScript(mustApp(t, s, id)), "cd '"+target+"'") {
		t.Error("the deploy script doesn't use the new folder")
	}

	// Once the code is checked out the folder stays put.
	os.Mkdir(filepath.Join(target, ".git"), 0o755)
	if code, raw := do(t, s.handleMoveFolder, "POST", `{"workdir":"`+filepath.Join(busy, "other")+`"}`, map[string]string{"id": id}); code != http.StatusConflict {
		t.Errorf("move after checkout: %d %s", code, raw)
	}
}

func mustApp(t *testing.T, s *Server, id string) *db.App {
	t.Helper()
	a, err := s.DB.GetApp(id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
