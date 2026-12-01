package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
	"deployhelper/agent/internal/privileged"
)

// fakeBackendHost stands in for systemd on a server whose backends already run as
// services of their own. Known services: billingbackend and skaraerp. Every call is
// recorded in calls; creating the "down" file makes is-active report a failed service.
func fakeBackendHost(t *testing.T) (calls, down string) {
	t.Helper()
	if privileged.IsRoot() {
		t.Skip("uses the sudo path")
	}
	dir := t.TempDir()
	calls, down = filepath.Join(dir, "calls"), filepath.Join(dir, "down")
	os.WriteFile(filepath.Join(dir, "workdir"), []byte("/home/ubuntu/billing/billing-backend"), 0o644) // tests may point it at a real folder
	systemctl := `#!/bin/sh
echo "systemctl $*" >> ` + calls + `
case "$1" in
  show)
    case "$2" in
      billingbackend.service)
        printf 'Id=billingbackend.service\nDescription=Billing API\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\nFragmentPath=/etc/systemd/system/billingbackend.service\nExecStart={ path=/usr/bin/node ; argv[]=/usr/bin/node server.js ; ignore_errors=no }\nWorkingDirectory=%s\nUser=ubuntu\nMainPID=4242\nNRestarts=0\n' "$(cat ` + filepath.Join(dir, "workdir") + ` 2>/dev/null)" ;;
      skaraerp.service)
        printf 'Id=skaraerp.service\nDescription=ERP\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\nFragmentPath=/etc/systemd/system/skaraerp.service\nExecStart={ path=/usr/bin/node ; argv[]=/usr/bin/node index.js ; ignore_errors=no }\n' ;;
      *) printf 'Id=%s\nLoadState=not-found\n' "$2" ;;
    esac ;;
  cat) for last; do :; done
       case "$last" in billingbackend.service|skaraerp.service|sshd.service|deployhelper-agent.service) echo "[Service]"; exit 0 ;; *) exit 1 ;; esac ;;
  is-active) [ -f ` + down + ` ] && exit 3; exit 0 ;;
  *) exit 0 ;;
esac
`
	sudo := "#!/bin/sh\nwhile [ \"${1#-}\" != \"$1\" ]; do case $1 in -p|-u) shift 2 ;; --) shift; break ;; *) shift ;; esac; done\nIFS= read -r pw\n[ \"$pw\" = secret ] || { echo 'Sorry, try again.' >&2; exit 1; }\nexec \"$@\"\n"
	journalctl := "#!/bin/sh\necho 'Nov 30 12:00:00 srv billing[1]: Error: listen EADDRINUSE :::4000'\n"
	for name, body := range map[string]string{"systemctl": systemctl, "sudo": sudo, "journalctl": journalctl} {
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return calls, down
}

func backendReq(name, workdir string, extra string) createAppReq {
	var r createAppReq
	json.Unmarshal([]byte(`{"name":"`+name+`","repoUrl":"https://github.com/acme/billing-backend","branch":"main","workdir":"`+workdir+`",`+
		`"adopt":true,"installCmd":"cp README installed.txt"`+extra+`}`), &r)
	return r
}

// Adopting a backend that already runs as billingbackend.service: a deploy pulls,
// installs, and restarts THAT unit, then checks it is running. deployhelper never
// invents a deployhelper-... service for it.
func TestAdoptedBackendDeployRestartsTheExistingServiceAndChecksIt(t *testing.T) {
	s := newDeployServer(t)
	calls, _ := fakeBackendHost(t)
	_, checkout := existingSite(t)

	a, code, err := s.createApp(t.Context(), backendReq("billing-backend", checkout, `,"serviceUnit":"billingbackend.service"`))
	if err != nil {
		t.Fatalf("adopt: %d %v", code, err)
	}
	if a.Adoption == nil || a.Adoption.ServiceUnit != "billingbackend.service" || a.ServiceUnit() != "billingbackend.service" || a.OwnsItsUnit() {
		t.Fatalf("adoption = %+v", a.Adoption)
	}
	if a.StartCmd != "/usr/bin/node server.js" || a.Runtime != "node" {
		t.Errorf("the start command should come from the service itself: %q, runtime %q", a.StartCmd, a.Runtime)
	}

	status, out := deployAndWait(t, s, a)
	if status != "success" {
		t.Fatalf("deploy failed:\n%s", out)
	}
	if !strings.Contains(out, "billingbackend.service is running") {
		t.Errorf("the deploy should confirm the service came back:\n%s", out)
	}
	log, _ := os.ReadFile(calls)
	if !strings.Contains(string(log), "systemctl restart billingbackend.service") {
		t.Errorf("the existing service was not restarted:\n%s", log)
	}
	if strings.Contains(string(log), "deployhelper-billing-backend") {
		t.Errorf("a deployhelper-... unit was used for an adopted service:\n%s", log)
	}
	if b, _ := os.ReadFile(filepath.Join(checkout, "installed.txt")); string(b) != "hello" {
		t.Errorf("the install step did not run: %q", b)
	}
}

// A service that doesn't come back after the deploy must fail it, and show why,
// instead of the deploy looking fine while the backend is down.
func TestADeployThatLeavesTheServiceDownFailsAndShowsTheJournal(t *testing.T) {
	s := newDeployServer(t)
	_, down := fakeBackendHost(t)
	_, checkout := existingSite(t)
	a, code, err := s.createApp(t.Context(), backendReq("billing-backend", checkout, `,"serviceUnit":"billingbackend.service"`))
	if err != nil {
		t.Fatalf("adopt: %d %v", code, err)
	}
	os.WriteFile(down, nil, 0o644)
	status, out := deployAndWait(t, s, a)
	if status != "failed" || !strings.Contains(out, "did not start after the deploy") || !strings.Contains(out, "EADDRINUSE") {
		t.Errorf("status=%s, log:\n%s", status, out)
	}
}

func TestOnlyRealUnprotectedServicesCanBeAdopted(t *testing.T) {
	s := newDeployServer(t)
	fakeBackendHost(t)
	_, checkout := existingSite(t)
	try := func(name, unit string) (int, string) {
		_, code, err := s.createApp(t.Context(), backendReq(name, checkout, `,"serviceUnit":"`+unit+`"`))
		if err == nil {
			return code, ""
		}
		return code, err.Error()
	}
	for unit, want := range map[string]string{
		"nonexistent.service":        "no service called",
		"sshd.service":               "can't be adopted",
		"deployhelper-agent.service": "can't be adopted",
		"deployhelper-shop.service":  "can't be adopted",
		"../etc/passwd":              "isn't a service name",
		"--now":                      "isn't a service name",
	} {
		if code, msg := try("x", unit); code != 400 || !strings.Contains(msg, want) {
			t.Errorf("%s: got %d %q, want 400 containing %q", unit, code, msg, want)
		}
	}
	// a service can't be added to an app that isn't being adopted
	r := backendReq("x", checkout, `,"serviceUnit":"billingbackend.service"`)
	r.Adopt = false
	if _, code, err := s.createApp(t.Context(), r); err == nil || code != 400 {
		t.Errorf("serviceUnit without adopt: %d %v", code, err)
	}
	// and the same service can't be adopted twice
	if _, _, err := s.createApp(t.Context(), backendReq("billing-backend", checkout, `,"serviceUnit":"billingbackend.service"`)); err != nil {
		t.Fatal(err)
	}
	_, other := existingSite(t)
	if _, code, err := s.createApp(t.Context(), backendReq("billing-two", other, `,"serviceUnit":"billingbackend.service"`)); err == nil || code != 409 || !strings.Contains(err.Error(), "already deployed") {
		t.Errorf("adopting a service twice: %d %v", code, err)
	}
}

// The service belongs to the server's owner: deployhelper never writes it, never
// removes it when the app is deleted, and controls it by its real name.
func TestAnAdoptedServiceIsNeverRewrittenOrRemoved(t *testing.T) {
	s := newDeployServer(t)
	calls, _ := fakeBackendHost(t)
	s.sudoLimiter = newRateLimiter(5, time.Minute)
	_, checkout := existingSite(t)
	a, _, err := s.createApp(t.Context(), backendReq("billing-backend", checkout, `,"serviceUnit":"billingbackend.service"`))
	if err != nil {
		t.Fatal(err)
	}

	if code, raw := do(t, s.handleWriteSystemd, "POST", "", map[string]string{"id": a.ID}); code != 409 || !strings.Contains(raw, "never rewrites it") {
		t.Errorf("writing a unit for an adopted service: %d %s", code, raw)
	}

	if code, raw := do(t, s.handleServiceAction, "POST", `{"sudoPassword":"secret"}`, map[string]string{"id": a.ID, "action": "restart"}); code != 200 {
		t.Fatalf("restart: %d %s", code, raw)
	}
	log, _ := os.ReadFile(calls)
	if !strings.Contains(string(log), "restart billingbackend.service") {
		t.Errorf("restart did not use the adopted unit:\n%s", log)
	}

	code, raw := do(t, s.handleAppStatus, "GET", "", map[string]string{"id": a.ID})
	if code != 200 || !strings.Contains(raw, `"installed":true`) {
		t.Errorf("status: %d %s", code, raw)
	}

	os.WriteFile(calls, nil, 0o644)
	if code, raw := do(t, s.handleDeleteApp, "DELETE", `{"sudoPassword":"secret"}`, map[string]string{"id": a.ID}); code != 204 {
		t.Fatalf("delete: %d %s", code, raw)
	}
	log, _ = os.ReadFile(calls)
	for _, bad := range []string{"disable", "stop", "rm "} {
		if strings.Contains(string(log), bad) {
			t.Errorf("deleting the app touched the service (%q):\n%s", bad, log)
		}
	}
	if _, err := os.Stat(filepath.Join(checkout, ".git")); err != nil {
		t.Errorf("deleting the app removed the project folder: %v", err)
	}
	// the Backends page still shows the service, no longer tied to an app
	if _, err := s.DB.GetApp(a.ID); err == nil {
		t.Error("the app should be gone")
	}
}

// The "set up auto-deploy" page creates every project in one request and hands back
// each webhook secret; a project that can't be adopted is reported, not fatal.
func TestAdoptingManyAtOnceReportsEachOneAndReturnsTheirSecrets(t *testing.T) {
	s := newDeployServer(t)
	fakeBackendHost(t)
	_, frontend := existingSite(t)
	_, backend := existingSite(t)
	notRepo := t.TempDir()

	item := func(name, dir, extra string) createAppReq { return backendReq(name, dir, extra) }
	body, _ := json.Marshal(adoptManyReq{Items: []createAppReq{
		func() createAppReq {
			r := item("shop-web", frontend, `,"runtime":"static","buildDir":"`+filepath.Join(frontend, "dist")+`"`)
			return r
		}(),
		item("billing-backend", backend, `,"serviceUnit":"billingbackend.service"`),
		item("broken", notRepo, `,"runtime":"static"`),
		item("shop-web", frontend, `,"runtime":"static"`), // the same folder again
	}})
	code, raw := do(t, s.handleAdoptMany, "POST", string(body), nil)
	if code != 200 {
		t.Fatalf("adopt many: %d %s", code, raw)
	}
	var out struct{ Results []adoptResult }
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Results) != 4 {
		t.Fatalf("results = %+v", out.Results)
	}
	good1, good2, bad1, bad2 := out.Results[0], out.Results[1], out.Results[2], out.Results[3]
	if !good1.OK || !good2.OK || good1.App == nil || good1.App.WebhookSecret == "" || good2.App.WebhookSecret == "" || good1.App.WebhookSecret == good2.App.WebhookSecret {
		t.Errorf("the good ones: %+v / %+v", good1, good2)
	}
	if good2.App.Adoption == nil || good2.App.Adoption.ServiceUnit != "billingbackend.service" {
		t.Errorf("service adoption through the bulk path: %+v", good2.App)
	}
	if bad1.OK || !strings.Contains(bad1.Error, "isn't a git checkout") {
		t.Errorf("a folder that isn't a checkout: %+v", bad1)
	}
	if bad2.OK || !strings.Contains(bad2.Error, "already deployed") {
		t.Errorf("the same folder twice: %+v", bad2)
	}
	apps, _ := s.DB.ListApps()
	if len(apps) != 2 {
		t.Errorf("%d apps were created, want 2", len(apps))
	}

	if code, _ := do(t, s.handleAdoptMany, "POST", `{"items":[]}`, nil); code != 400 {
		t.Errorf("no projects: got %d, want 400", code)
	}
	_ = db.Adoption{}
	_ = gitauth.None
}

// A backend found through Caddy: the proxy, the service listening behind it, the
// project in that service's working folder, and then, once adopted, the app that
// deploys it.
func TestSitesScanTracesABackendToItsServiceAndProject(t *testing.T) {
	s, caddyfile := siteServer(t)
	dir := filepath.Dir(caddyfile)
	_, checkout := existingSite(t)
	os.WriteFile(filepath.Join(checkout, "package.json"), []byte(`{"name":"billing-backend","dependencies":{"express":"4","@prisma/client":"5"}}`), 0o644)
	os.WriteFile(filepath.Join(checkout, "package-lock.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(checkout, ".git", "config"), []byte("[remote \"origin\"]\n\turl = git@github.com:skaradigital/billing-backend.git\n"), 0o644)
	os.WriteFile(caddyfile, []byte("billing.example.com {\n\treverse_proxy localhost:4000\n}\n"), 0o644)

	// the service tooling: billingbackend.service runs in the checkout, listening on 4000
	for name, body := range map[string]string{
		"ss": "#!/bin/sh\necho 'tcp LISTEN 0 511 127.0.0.1:4000 0.0.0.0:* users:((\"node\",pid=4242,fd=3))'\n",
		"systemctl": `#!/bin/sh
case "$1" in
  show) printf 'Id=billingbackend.service\nLoadState=loaded\nActiveState=active\nSubState=running\nFragmentPath=/etc/systemd/system/billingbackend.service\nExecStart={ path=/usr/bin/node ; argv[]=/usr/bin/node server.js ; ignore_errors=no }\nWorkingDirectory=` + checkout + `\nUser=ubuntu\nDescription=Billing API\n' ;;
  cat) exit 0 ;;
  *) exit 0 ;;
esac
`,
	} {
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755)
	}
	old := sitescanReadCgroup()
	defer old()

	scan := func() scannedSites2 {
		code, raw := do(t, s.handleSitesScan, "POST", `{"sudoPassword":"secret"}`, nil)
		if code != 200 {
			t.Fatalf("scan: %d %s", code, raw)
		}
		var out scannedSites2
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := scan()
	if len(out.Sites) != 1 || len(out.Sites[0].Upstreams) != 1 {
		t.Fatalf("scan = %+v", out)
	}
	u := out.Sites[0].Upstreams[0]
	if u.Unit != "billingbackend.service" || u.Service == nil || u.Service.WorkingDirectory != checkout || u.Service.ExecStart != "/usr/bin/node server.js" {
		t.Fatalf("the service behind the proxy = %+v", u)
	}
	p := u.Project
	if p == nil || p.Framework != "Node (Express)" || !p.Prisma || p.InstallCmd != "npm ci" || p.RepoWebURL != "https://github.com/skaradigital/billing-backend" || p.ProjectDir != checkout {
		t.Errorf("the project in the service's folder = %+v", p)
	}
	if u.App != "" {
		t.Errorf("nothing deploys it yet, but app = %q", u.App)
	}

	// once adopted, the scan says which app deploys the service
	if _, _, err := s.createApp(t.Context(), backendReq("billing-backend", checkout, `,"serviceUnit":"billingbackend.service"`)); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if u := scan().Sites[0].Upstreams[0]; u.App != "billing-backend" {
		t.Errorf("after adopting, app = %q", u.App)
	}
}

type scannedSites2 struct {
	Sites []struct {
		Upstreams []struct {
			Unit    string `json:"unit"`
			App     string `json:"app"`
			Service *struct {
				WorkingDirectory string `json:"workingDirectory"`
				ExecStart        string `json:"execStart"`
			} `json:"service"`
			Project *struct {
				Framework  string `json:"framework"`
				Prisma     bool   `json:"prisma"`
				InstallCmd string `json:"installCmd"`
				RepoWebURL string `json:"repoWebUrl"`
				ProjectDir string `json:"projectDir"`
			} `json:"project"`
		} `json:"upstreams"`
	} `json:"sites"`
}

// An old deploy script relied on root's own git access (its SSH key, its stored
// credentials). Choosing "the server's own access" must keep that working: the
// checkout's remote stays, no credential helper is switched off.
func TestServerAccessAdoptionKeepsTheRemoteAndTheServersCredentials(t *testing.T) {
	_, checkout := existingSite(t)
	s := newDeployServer(t)
	r := backendReq("shop-web", checkout, `,"runtime":"static","accessMethod":"system"`)
	r.RepoURL = "git@github.com:acme/shop-web.git"
	a, code, err := s.createApp(t.Context(), r)
	if err != nil {
		t.Fatalf("adopt: %d %v", code, err)
	}
	if a.AccessMethod != "system" || a.RepoURL != "git@github.com:acme/shop-web.git" || a.Adoption == nil || !a.Adoption.KeepRemote {
		t.Errorf("app = %+v adoption %+v", a, a.Adoption)
	}
	script := deployScript(a)
	if strings.Contains(script, "credential.helper") || strings.Contains(script, "remote set-url") {
		t.Errorf("the server's own access must not disable credential helpers or rewrite the remote:\n%s", script)
	}
	// If a deploy key or token is chosen afterwards, deployhelper's own remote and flags apply.
	a.AccessMethod = "ssh"
	if s := deployScript(a); !strings.Contains(s, "remote set-url") || !strings.Contains(s, "credential.helper=") {
		t.Errorf("after switching to a deploy key:\n%s", s)
	}
}
