package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deployhelper/agent/internal/checks"
	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gittest"
	"deployhelper/agent/internal/metrics"
	"deployhelper/agent/internal/privileged"
	"deployhelper/agent/internal/sysunit"
)

const yourCaddyfile = `n8n.example.com {
    reverse_proxy localhost:5678
}
`

// siteServer sets up a server whose Caddyfile is a temp file, with stand-in
// caddy, systemctl and sudo. A site on fail.example.com is rejected by "caddy
// validate", the way a real duplicate definition would be.
func siteServer(t *testing.T) (*Server, string) {
	t.Helper()
	if privileged.IsRoot() {
		t.Skip("uses the sudo path")
	}
	s := newDeployServer(t)
	s.sudoLimiter = newRateLimiter(2, time.Minute)

	dir := t.TempDir()
	caddyfile := filepath.Join(dir, "Caddyfile")
	os.WriteFile(caddyfile, []byte(yourCaddyfile), 0o644)
	s.Cfg.CaddyfilePath = caddyfile

	caddy := "#!/bin/sh\nif [ \"$1\" = validate ]; then grep -q fail.example.com \"$3\" && { echo 'Error: adapting config using caddyfile: ambiguous site definition: fail.example.com' >&2; exit 1; }; echo 'Valid configuration'; exit 0; fi\nexit 0\n"
	systemctl := "#!/bin/sh\nexit 0\n"
	sudo := "#!/bin/sh\nwhile [ \"${1#-}\" != \"$1\" ]; do case $1 in -p|-u) shift 2 ;; --) shift; break ;; *) shift ;; esac; done\nIFS= read -r pw\n[ \"$pw\" = secret ] || { echo 'Sorry, try again.' >&2; exit 1; }\nexec \"$@\"\n"
	for name, body := range map[string]string{"caddy": caddy, "systemctl": systemctl, "sudo": sudo} {
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return s, caddyfile
}

func putSite(t *testing.T, s *Server, id, siteJSON string) (int, string) {
	t.Helper()
	return do(t, s.handlePutSite, "PUT", `{"site":`+siteJSON+`,"sudoPassword":"secret"}`, map[string]string{"id": id})
}

func TestPublishingASiteEditsYourRealCaddyfileSafely(t *testing.T) {
	s, caddyfile := siteServer(t)
	api := newApp(t, s, "shop-api", "https://github.com/a/b", "none", "", "")
	s.DB.Exec(`UPDATE apps SET port = 5100 WHERE id = ?`, api.ID)
	web := newApp(t, s, "shop-web", "https://github.com/a/c", "none", "", "")

	// Backend on its own subdomain.
	if code, raw := putSite(t, s, api.ID, `{"mode":"proxy","domains":["api.shop.example.com"]}`); code != 200 {
		t.Fatalf("proxy site: %d %s", code, raw)
	}
	// Frontend with /api proxied to the backend app, plus a www twin.
	code, raw := putSite(t, s, web.ID, `{"mode":"combined","domains":["shop.example.com"],"www":true,"staticDir":"dist","spa":true,"apiPrefix":"/api","apiApp":"`+api.ID+`"}`)
	if code != 200 {
		t.Fatalf("combined site: %d %s", code, raw)
	}

	file, _ := os.ReadFile(caddyfile)
	got := string(file)
	if !strings.HasPrefix(got, yourCaddyfile) {
		t.Errorf("your own blocks must stay exactly as they were:\n%s", got)
	}
	for _, want := range []string{
		"api.shop.example.com {\n    reverse_proxy localhost:5100\n}",
		"shop.example.com, www.shop.example.com {\n    handle /api/* {\n        reverse_proxy localhost:5100\n    }",
		"root * " + filepath.Join(s.Paths.Apps, "shop-web", "repo", "dist"),
		"try_files {path} /index.html",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Caddyfile is missing %q:\n%s", want, got)
		}
	}
	var info siteInfo
	json.Unmarshal([]byte(raw), &info)
	if info.Preview == "" || len(info.Domains) != 2 || info.Applied == nil || !info.Applied.Changed {
		t.Errorf("response: %s", raw)
	}
	if a, _ := s.DB.GetApp(web.ID); a.Domain != "shop.example.com" {
		t.Errorf("the app's display domain should follow: %q", a.Domain)
	}
}

func TestSiteRefusedByCaddyIsUndone(t *testing.T) {
	s, caddyfile := siteServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	s.DB.Exec(`UPDATE apps SET port = 5100 WHERE id = ?`, a.ID)

	code, raw := putSite(t, s, a.ID, `{"mode":"proxy","domains":["fail.example.com"]}`)
	if code != http.StatusBadRequest || !strings.Contains(raw, "ambiguous site definition") {
		t.Fatalf("Caddy's message should reach the user: %d %s", code, raw)
	}
	if b, _ := os.ReadFile(caddyfile); string(b) != yourCaddyfile {
		t.Error("a config Caddy rejected must never reach the real file")
	}
	if got, _ := s.DB.GetApp(a.ID); got.Site.Mode != "" || got.Domain != "" {
		t.Errorf("the saved config must be rolled back too: %+v", got.Site)
	}
}

func TestSiteValidation(t *testing.T) {
	s, _ := siteServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	other := newApp(t, s, "other", "https://github.com/a/c", "none", "", "")
	s.DB.Exec(`UPDATE apps SET port = 5100 WHERE id = ?`, other.ID)
	if code, raw := putSite(t, s, other.ID, `{"mode":"proxy","domains":["taken.example.com"],"www":true}`); code != 200 {
		t.Fatalf("setup: %d %s", code, raw)
	}
	s.DB.Exec(`UPDATE apps SET port = 5200 WHERE id = ?`, a.ID)

	bad := map[string]string{
		"invalid domain":          `{"mode":"proxy","domains":["bad domain.com"]}`,
		"injection attempt":       `{"mode":"proxy","domains":["a.example.com {\n reverse_proxy evil:1\n}\nb.example.com"]}`,
		"no domains":              `{"mode":"proxy","domains":[]}`,
		"unknown mode":            `{"mode":"run","domains":["a.example.com"]}`,
		"domain used elsewhere":   `{"mode":"proxy","domains":["taken.example.com"]}`,
		"www twin used elsewhere": `{"mode":"proxy","domains":["www.taken.example.com"]}`,
		"static without folder":   `{"mode":"static","domains":["a.example.com"]}`,
		"folder traversal":        `{"mode":"static","domains":["a.example.com"],"staticDir":"../../etc"}`,
		"combined no backend":     `{"mode":"combined","domains":["a.example.com"],"staticDir":"dist"}`,
		"backend without port":    `{"mode":"combined","domains":["a.example.com"],"staticDir":"dist","apiApp":"` + a.ID + `x"}`,
		"bad api path":            `{"mode":"combined","domains":["a.example.com"],"staticDir":"dist","apiPort":5000,"apiPrefix":"/api }"}`,
	}
	for name, body := range bad {
		if code, raw := putSite(t, s, a.ID, body); code != http.StatusBadRequest && code != http.StatusConflict {
			t.Errorf("%s: got %d %s", name, code, raw)
		}
	}

	// A backend needs a port.
	s.DB.Exec(`UPDATE apps SET port = 0 WHERE id = ?`, a.ID)
	if code, raw := putSite(t, s, a.ID, `{"mode":"proxy","domains":["a.example.com"]}`); code != http.StatusBadRequest || !strings.Contains(raw, "no port") {
		t.Errorf("proxy without a port: %d %s", code, raw)
	}

	// Off a server the write needs the sudo password.
	req := `{"site":{"mode":"static","domains":["a.example.com"],"staticDir":"dist"}}`
	if code, raw := do(t, s.handlePutSite, "PUT", req, map[string]string{"id": a.ID}); code != http.StatusConflict || !strings.Contains(raw, "needs_root") {
		t.Errorf("no password: %d %s", code, raw)
	}
}

func TestDeletingAPublishedAppRemovesItFromCaddyFirst(t *testing.T) {
	s, caddyfile := siteServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	s.DB.Exec(`UPDATE apps SET port = 5100 WHERE id = ?`, a.ID)
	putSite(t, s, a.ID, `{"mode":"proxy","domains":["shop.example.com"]}`)
	if b, _ := os.ReadFile(caddyfile); !strings.Contains(string(b), "shop.example.com") {
		t.Fatal("setup failed")
	}

	if code, _ := do(t, s.handleDeleteApp, "DELETE", "", map[string]string{"id": a.ID}); code != http.StatusConflict {
		t.Errorf("without a password the delete must ask for one, got %d", code)
	}
	if _, err := s.DB.GetApp(a.ID); err != nil {
		t.Error("the app must not be deleted before its site is out of Caddy")
	}
	if code, raw := do(t, s.handleDeleteApp, "DELETE", `{"sudoPassword":"secret"}`, map[string]string{"id": a.ID}); code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", code, raw)
	}
	if b, _ := os.ReadFile(caddyfile); string(b) != yourCaddyfile {
		t.Errorf("Caddyfile should be back to just your own blocks:\n%s", b)
	}
	if _, err := s.DB.GetApp(a.ID); err == nil {
		t.Error("the app should be gone")
	}
}

// ---- health checks ----

type fakeResolver map[string][]string

func (f fakeResolver) LookupHost(_ context.Context, h string) ([]string, error) {
	if v, ok := f[h]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: h, IsNotFound: true}
}

func TestChecksReportWhatIsWrongAndWhenToShowLogs(t *testing.T) {
	s := newDeployServer(t)
	s.IPs = &checks.IPDetector{Override: "203.0.113.10"}
	s.Checker = &checks.Checker{
		Resolver: fakeResolver{"shop.example.com": {"203.0.113.10"}, "www.shop.example.com": {"198.51.100.4"}},
		HTTP:     &http.Client{Timeout: 500 * time.Millisecond},
		Local:    &http.Client{Timeout: 500 * time.Millisecond},
	}
	// Make the service state deterministic: no systemctl on PATH.
	t.Setenv("PATH", t.TempDir())
	s.Units = metrics.NewUnitReader()

	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := l.Addr().(*net.TCPAddr).Port
	l.Close()
	s.DB.Exec(`UPDATE apps SET port = ? WHERE id = ?`, dead, a.ID)
	a, _ = s.DB.GetApp(a.ID)
	s.DB.SetAppSite(a.ID, db.SiteConfig{Mode: "proxy", Domains: []string{"shop.example.com"}, WWW: true})

	code, raw := do(t, s.handleChecks, "POST", "", map[string]string{"id": a.ID})
	var got struct {
		Checks []checks.Check `json:"checks"`
		Show   bool           `json:"showLogs"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil || code != 200 {
		t.Fatalf("%d %s %v", code, raw, err)
	}
	byID := map[string]checks.Check{}
	for _, c := range got.Checks {
		byID[c.ID] = c
	}
	if c := byID["port:"+itoa(dead)]; c.Status != checks.Fail || !strings.Contains(c.Message, "Nothing is listening") {
		t.Errorf("dead port: %+v", c)
	}
	if c := byID["dns:shop.example.com"]; c.Status != checks.OK {
		t.Errorf("dns ok: %+v", c)
	}
	if c := byID["dns:www.shop.example.com"]; c.Status != checks.Fail || !strings.Contains(c.Message, "198.51.100.4") {
		t.Errorf("www points elsewhere: %+v", c)
	}
	if c := byID["https:www.shop.example.com"]; c.Status != checks.Skip {
		t.Errorf("https is skipped until DNS is right: %+v", c)
	}
	if !got.Show {
		t.Error("a dead service should ask the page to show the logs")
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// ---- environment variables ----

func TestEnvVarsValidationAndFiles(t *testing.T) {
	s := newDeployServer(t)
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	s.DB.Exec(`UPDATE apps SET port = 5100 WHERE id = ?`, a.ID)
	path := map[string]string{"id": a.ID}

	for name, body := range map[string]string{
		"bad name":         `{"env":{"1BAD":"x"}}`,
		"dash in name":     `{"env":{"MY-VAR":"x"}}`,
		"path override":    `{"env":{"PATH":"/tmp"}}`,
		"git override":     `{"env":{"GIT_SSH_COMMAND":"evil"}}`,
		"our own prefix":   `{"env":{"DEPLOYHELPER_X":"1"}}`,
		"newline in value": `{"env":{"A":"line1\nline2"}}`,
	} {
		if code, _ := do(t, s.handlePutEnv, "PUT", body, path); code != http.StatusBadRequest {
			t.Errorf("%s should be refused, got %d", name, code)
		}
	}

	body := `{"env":{"VITE_API_URL":"https://api.shop.example.com","DATABASE_URL":"postgres://u:p\"w@127.0.0.1/db","EMPTY":""}}`
	if code, raw := do(t, s.handlePutEnv, "PUT", body, path); code != 200 {
		t.Fatalf("put env: %d %s", code, raw)
	}
	_, raw := do(t, s.handleGetEnv, "GET", "", path)
	if !strings.Contains(raw, "VITE_API_URL") {
		t.Errorf("get env: %s", raw)
	}

	envFile := s.Paths.EnvFile("shop")
	if fi, err := os.Stat(envFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("env file: %v %v", fi, err)
	}
	b, _ := os.ReadFile(envFile)
	for _, want := range []string{`VITE_API_URL="https://api.shop.example.com"`, `DATABASE_URL="postgres://u:p\"w@127.0.0.1/db"`, `PORT="5100"`, `EMPTY=""`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("env file missing %s:\n%s", want, b)
		}
	}

	// The systemd unit points at the file; the secrets never enter the unit.
	unit := sysunit.Generate(a, envFile)
	if !strings.Contains(unit, "EnvironmentFile=-"+envFile) || strings.Contains(unit, "postgres://") || strings.Contains(unit, "Environment=") {
		t.Errorf("unit:\n%s", unit)
	}

	// A user-set PORT wins over the automatic one.
	do(t, s.handlePutEnv, "PUT", `{"env":{"PORT":"9999"}}`, path)
	if b, _ := os.ReadFile(envFile); strings.Count(string(b), "PORT=") != 1 || !strings.Contains(string(b), `PORT="9999"`) {
		t.Errorf("PORT handling:\n%s", b)
	}
}

// A frontend has to see its backend URL while it builds; this is the whole
// reason a separate frontend and backend can be wired together.
func TestDeployGivesTheBuildItsEnvVars(t *testing.T) {
	s := newDeployServer(t)
	root := t.TempDir()
	bare := gittest.BareRepo(t, root)

	a := newApp(t, s, "web", bare, "none", "", "")
	a.Env = map[string]string{"VITE_API_URL": "https://api.shop.example.com", "WITH_SPACES": "a b 'c' $HOME"}
	a.InstallCmd = `printf '%s|%s' "$VITE_API_URL" "$WITH_SPACES" > built.txt`
	s.DB.SetAppEnv(a.ID, a.Env)
	s.DB.Exec(`UPDATE apps SET install_cmd = ? WHERE id = ?`, a.InstallCmd, a.ID)
	a, _ = s.DB.GetApp(a.ID)

	if status, out := deployAndWait(t, s, a); status != "success" {
		t.Fatalf("deploy failed:\n%s", out)
	}
	b, _ := os.ReadFile(filepath.Join(a.Workdir, "built.txt"))
	if string(b) != "https://api.shop.example.com|a b 'c' $HOME" {
		t.Errorf("the build saw %q", b)
	}
}

func TestStaticAppsNeedNoStartCommandOrService(t *testing.T) {
	s := newDeployServer(t)
	code, _, raw := createApp(t, s, `{"name":"docs","repoUrl":"https://github.com/a/b","runtime":"static","buildCmd":"npm run build"}`)
	if code != http.StatusCreated {
		t.Fatalf("a static app without a start command: %d %s", code, raw)
	}
	if code, _, _ := createApp(t, s, `{"name":"api","repoUrl":"https://github.com/a/b","runtime":"node"}`); code != http.StatusBadRequest {
		t.Error("a service still needs a start command")
	}
	a, _ := s.DB.GetAppByName("docs")
	if script := deployScript(a); strings.Contains(script, "systemctl") {
		t.Errorf("a static site has no service to restart:\n%s", script)
	}
}
