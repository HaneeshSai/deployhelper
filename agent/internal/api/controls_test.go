package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/sysunit"
)

// controlServer is siteServer plus a systemctl that records what it was asked
// to do, and a scratch folder for unit files.
func controlServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	s, caddyfile := siteServer(t)
	unitDir := t.TempDir()
	t.Setenv("DEPLOYHELPER_UNIT_DIR", unitDir)

	bin := t.TempDir()
	calls := filepath.Join(bin, "calls.log")
	stub := "#!/bin/sh\necho \"$@\" >> " + calls + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return s, caddyfile, calls
}

func writeUnit(t *testing.T, a *db.App) {
	t.Helper()
	if _, err := sysunit.Write(a, ""); err != nil {
		t.Fatal(err)
	}
}

func readCalls(t *testing.T, path string) string {
	t.Helper()
	b, _ := os.ReadFile(path)
	return string(b)
}

const goodEdit = `{"branch":"release","runtime":"node","installCmd":"npm ci","buildCmd":"npm run build","startCmd":"node server.js","port":4100}`

func TestEditAppSavesAndValidates(t *testing.T) {
	s, _, _ := controlServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	id := map[string]string{"id": a.ID}

	code, raw := do(t, s.handleUpdateApp, "PUT", goodEdit, id)
	if code != http.StatusOK {
		t.Fatalf("edit: %d %s", code, raw)
	}
	got, _ := s.DB.GetApp(a.ID)
	if got.Branch != "release" || got.StartCmd != "node server.js" || got.Port != 4100 || got.InstallCmd != "npm ci" || got.BuildCmd != "npm run build" {
		t.Errorf("edit not saved: %+v", got)
	}
	if got.Name != "shop" || got.RepoURL != a.RepoURL || got.Workdir != a.Workdir {
		t.Errorf("the name, repository and folder must not change: %+v", got)
	}
	var resp struct {
		NeedsServiceUpdate bool `json:"needsServiceUpdate"`
	}
	_ = json.Unmarshal([]byte(raw), &resp)
	if resp.NeedsServiceUpdate {
		t.Error("no service was written yet, so there is nothing to update")
	}

	bad := map[string]string{
		"no start command": `{"branch":"main","runtime":"node","startCmd":"","port":3000}`,
		"bad branch":       `{"branch":"--force","runtime":"node","startCmd":"x","port":3000}`,
		"port too high":    `{"branch":"main","runtime":"node","startCmd":"x","port":70000}`,
		"negative port":    `{"branch":"main","runtime":"node","startCmd":"x","port":-1}`,
	}
	for name, body := range bad {
		if code, _ := do(t, s.handleUpdateApp, "PUT", body, id); code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", name, code)
		}
	}
	if again, _ := s.DB.GetApp(a.ID); again.Branch != "release" || again.Port != 4100 {
		t.Error("a rejected edit must leave the app as it was")
	}
	if code, _ := do(t, s.handleUpdateApp, "PUT", goodEdit, map[string]string{"id": "nope"}); code != http.StatusNotFound {
		t.Errorf("unknown app: %d", code)
	}

	// A static frontend needs no start command.
	if code, raw := do(t, s.handleUpdateApp, "PUT", `{"branch":"main","runtime":"static","startCmd":"","port":0}`, id); code != http.StatusOK {
		t.Errorf("static edit: %d %s", code, raw)
	}
}

func TestEditingARunningServicesCommandOrPortFlagsItForUpdate(t *testing.T) {
	s, _, _ := controlServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	s.DB.Exec(`UPDATE apps SET port = 3000 WHERE id = ?`, a.ID)
	a.Port = 3000
	writeUnit(t, a)
	id := map[string]string{"id": a.ID}

	// Changing only the build command doesn't touch the running service.
	code, raw := do(t, s.handleUpdateApp, "PUT", `{"branch":"main","runtime":"node","buildCmd":"make","startCmd":"true","port":3000}`, id)
	if code != http.StatusOK || strings.Contains(raw, `"needsServiceUpdate":true`) {
		t.Errorf("build-only edit: %d %s", code, raw)
	}
	// A new start command or port does.
	code, raw = do(t, s.handleUpdateApp, "PUT", `{"branch":"main","runtime":"node","startCmd":"node other.js","port":3000}`, id)
	if code != http.StatusOK || !strings.Contains(raw, `"needsServiceUpdate":true`) {
		t.Errorf("new start command should flag the service: %d %s", code, raw)
	}
	// The env file follows a port change, so the next restart listens on it.
	if code, _ := do(t, s.handleUpdateApp, "PUT", `{"branch":"main","runtime":"node","startCmd":"node other.js","port":4200}`, id); code != http.StatusOK {
		t.Fatal("port edit failed")
	}
	if b, _ := os.ReadFile(s.Paths.EnvFile("shop")); !strings.Contains(string(b), `PORT="4200"`) {
		t.Errorf("env file should carry the new port:\n%s", b)
	}
}

func TestChangingThePortOfAPublishedBackendRewritesCaddy(t *testing.T) {
	s, caddyfile, _ := controlServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	s.DB.Exec(`UPDATE apps SET port = 5100 WHERE id = ?`, a.ID)
	putSite(t, s, a.ID, `{"mode":"proxy","domains":["shop.example.com"]}`)
	id := map[string]string{"id": a.ID}
	edit := `{"branch":"main","runtime":"node","startCmd":"true","port":5200`

	if code, raw := do(t, s.handleUpdateApp, "PUT", edit+`}`, id); code != http.StatusConflict || !strings.Contains(raw, "needs_root") {
		t.Errorf("rewriting the Caddyfile needs the sudo password: %d %s", code, raw)
	}
	if got, _ := s.DB.GetApp(a.ID); got.Port != 5100 {
		t.Error("nothing may change before the password is accepted")
	}
	if code, raw := do(t, s.handleUpdateApp, "PUT", edit+`,"sudoPassword":"secret"}`, id); code != http.StatusOK {
		t.Fatalf("edit: %d %s", code, raw)
	}
	b, _ := os.ReadFile(caddyfile)
	if !strings.Contains(string(b), "localhost:5200") || strings.Contains(string(b), "localhost:5100") {
		t.Errorf("Caddy should point at the new port:\n%s", b)
	}

	// If Caddy refuses, the port change is undone rather than left half-applied.
	// The stand-in caddy rejects fail.example.com, as a real clash would be.
	if err := s.DB.SetAppSite(a.ID, db.SiteConfig{Mode: "proxy", Domains: []string{"fail.example.com"}}); err != nil {
		t.Fatal(err)
	}
	code, raw := do(t, s.handleUpdateApp, "PUT", `{"branch":"main","runtime":"node","startCmd":"true","port":5300,"sudoPassword":"secret"}`, id)
	if code != http.StatusBadRequest {
		t.Fatalf("Caddy refusing should fail the edit: %d %s", code, raw)
	}
	if got, _ := s.DB.GetApp(a.ID); got.Port != 5200 {
		t.Errorf("the port should be back at 5200, got %d", got.Port)
	}
}

func TestStartStopRestartControlTheService(t *testing.T) {
	s, _, calls := controlServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	act := func(action, body string) (int, string) {
		return do(t, s.handleServiceAction, "POST", body, map[string]string{"id": a.ID, "action": action})
	}

	// Before the service is written there is nothing to control, and no
	// password is needed to be told that.
	if code, raw := act("restart", ""); code != http.StatusConflict || !strings.Contains(raw, "no service yet") {
		t.Errorf("no unit: %d %s", code, raw)
	}
	writeUnit(t, a)

	if code, _ := act("explode", `{"sudoPassword":"secret"}`); code != http.StatusBadRequest {
		t.Errorf("unknown action: %d", code)
	}
	if code, raw := act("stop", ""); code != http.StatusConflict || !strings.Contains(raw, "needs_root") {
		t.Errorf("stop without a password: %d %s", code, raw)
	}
	if code, raw := act("stop", `{"sudoPassword":"wrong"}`); code != http.StatusForbidden {
		t.Errorf("stop with a wrong password: %d %s", code, raw)
	}
	if got := readCalls(t, calls); got != "" {
		t.Errorf("nothing may run before the password is accepted:\n%s", got)
	}

	for _, action := range []string{"stop", "start", "restart"} {
		if code, raw := act(action, `{"sudoPassword":"secret"}`); code != http.StatusOK {
			t.Fatalf("%s: %d %s", action, code, raw)
		}
	}
	got := readCalls(t, calls)
	// Stop and start also disable and enable the unit so they survive a reboot.
	for _, want := range []string{"disable --now deployhelper-shop.service", "enable --now deployhelper-shop.service", "restart deployhelper-shop.service"} {
		if !strings.Contains(got, want) {
			t.Errorf("systemctl was never called with %q:\n%s", want, got)
		}
	}
}

func TestDeleteRemovesTheServiceAndOptionallyTheCode(t *testing.T) {
	s, _, calls := controlServer(t)
	del := func(a *db.App, body string) (int, string) {
		return do(t, s.handleDeleteApp, "DELETE", body, map[string]string{"id": a.ID})
	}

	// Keep the files: the service goes, the checkout stays.
	keep := newApp(t, s, "keep", "https://github.com/a/b", "none", "", "")
	writeUnit(t, keep)
	if code, _ := del(keep, ""); code != http.StatusConflict {
		t.Errorf("removing a service needs the sudo password, got %d", code)
	}
	if _, err := s.DB.GetApp(keep.ID); err != nil {
		t.Fatal("the app must survive a refused delete")
	}
	if code, raw := del(keep, `{"sudoPassword":"secret"}`); code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", code, raw)
	}
	if sysunit.Exists("keep") {
		t.Error("the unit file should be gone")
	}
	if got := readCalls(t, calls); !strings.Contains(got, "disable --now deployhelper-keep.service") || !strings.Contains(got, "daemon-reload") {
		t.Errorf("the service should be stopped and systemd reloaded:\n%s", got)
	}
	if _, err := os.Stat(s.Paths.RepoDir("keep")); err != nil {
		t.Error("without deleteFiles the checkout must stay")
	}

	// Delete the files too: the managed folder goes.
	gone := newApp(t, s, "gone", "https://github.com/a/b", "none", "", "")
	os.WriteFile(filepath.Join(gone.Workdir, "file.txt"), []byte("x"), 0o644)
	os.WriteFile(s.Paths.EnvFile("gone"), []byte("A=1\n"), 0o600)
	if code, raw := del(gone, `{"deleteFiles":true}`); code != http.StatusNoContent {
		t.Fatalf("delete with files (no unit, so no password): %d %s", code, raw)
	}
	if _, err := os.Stat(s.Paths.AppDir("gone")); !os.IsNotExist(err) {
		t.Error("the app folder should be deleted")
	}
	if _, err := os.Stat(s.Paths.EnvFile("gone")); !os.IsNotExist(err) {
		t.Error("the env file should be deleted")
	}
	if _, err := os.Stat(s.Paths.AppDir("keep")); err != nil {
		t.Error("deleting one app must not touch another's folder")
	}
}

func TestDeleteNeverRemovesAFolderTheUserChose(t *testing.T) {
	s, _, _ := controlServer(t)
	custom := filepath.Join(t.TempDir(), "my-own-checkout")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(custom, "precious.txt"), []byte("x"), 0o644)
	a := newApp(t, s, "mine", "https://github.com/a/b", "none", "", "")
	s.DB.Exec(`UPDATE apps SET workdir = ? WHERE id = ?`, custom, a.ID)

	if code, raw := do(t, s.handleDeleteApp, "DELETE", `{"deleteFiles":true}`, map[string]string{"id": a.ID}); code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", code, raw)
	}
	if _, err := os.Stat(filepath.Join(custom, "precious.txt")); err != nil {
		t.Error("a folder the user chose must never be deleted")
	}
}

func TestAppStatusReportsWhetherTheServiceExists(t *testing.T) {
	s, _, _ := controlServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	get := func() string {
		_, raw := do(t, s.handleAppStatus, "GET", "", map[string]string{"id": a.ID})
		return raw
	}
	if !strings.Contains(get(), `"installed":false`) {
		t.Errorf("no unit yet: %s", get())
	}
	writeUnit(t, a)
	if !strings.Contains(get(), `"installed":true`) {
		t.Errorf("unit written: %s", get())
	}
}
