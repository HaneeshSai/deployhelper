package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deployhelper/agent/internal/privileged"
)

// fakeSystemd puts a stand-in systemctl (and sudo, which asks for "secret") on PATH.
// Actions are recorded in the returned log file.
func fakeSystemd(t *testing.T) string {
	t.Helper()
	if privileged.IsRoot() {
		t.Skip("uses the sudo path")
	}
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	systemctl := `#!/bin/sh
case "$1" in
  list-units) cat <<'LIST'
  nginx.service        loaded active   running A high performance web server
  myapp.service        loaded failed   failed  My hand-made app
  deployhelper-shop.service loaded active running deployhelper managed app: shop
  sshd.service         loaded active   running OpenSSH server
LIST
  ;;
  list-unit-files) printf 'nginx.service enabled enabled\nmyapp.service enabled enabled\ndeployhelper-shop.service enabled enabled\nsshd.service enabled enabled\nidle.service disabled enabled\n' ;;
  show)
    if [ "$2" = myapp.service ]; then
      printf 'Id=myapp.service\nDescription=My hand-made app\nLoadState=loaded\nActiveState=failed\nSubState=failed\nUnitFileState=enabled\nFragmentPath=/etc/systemd/system/myapp.service\nExecStart={ path=/usr/bin/node ; argv[]=/usr/bin/node /srv/myapp/server.js ; ignore_errors=no }\nWorkingDirectory=/srv/myapp\nUser=deploy\nMainPID=0\nMemoryCurrent=[not set]\nNRestarts=5\n'
    else
      for u in "$@"; do case "$u" in *.service) printf 'Id=%s\nFragmentPath=/usr/lib/systemd/system/%s\n\n' "$u" "$u" ;; esac; done
    fi ;;
  cat) printf '# /etc/systemd/system/myapp.service\n[Service]\nExecStart=/usr/bin/node /srv/myapp/server.js\n' ;;
  *) echo "$@" >> ` + calls + `; exit 0 ;;
esac
`
	sudo := "#!/bin/sh\nwhile [ \"${1#-}\" != \"$1\" ]; do case $1 in -p|-u) shift 2 ;; --) shift; break ;; *) shift ;; esac; done\nIFS= read -r pw\n[ \"$pw\" = secret ] || { echo 'Sorry, try again.' >&2; exit 1; }\nexec \"$@\"\n"
	os.WriteFile(filepath.Join(dir, "systemctl"), []byte(systemctl), 0o755)
	os.WriteFile(filepath.Join(dir, "sudo"), []byte(sudo), 0o755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return calls
}

func TestServicesPageListsEveryServiceAndMarksOurApps(t *testing.T) {
	s := newDeployServer(t)
	fakeSystemd(t) // after the server: newDeployServer puts its own stub systemctl first on PATH
	newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")

	code, raw := do(t, s.handleServicesList, "GET", "", nil)
	if code != 200 {
		t.Fatalf("list: %d %s", code, raw)
	}
	var rows []struct {
		Unit, Active, Enabled, Origin, App string
		Protected                          bool
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatal(err)
	}
	by := map[string]int{}
	for i, r := range rows {
		by[r.Unit] = i
	}
	for _, u := range []string{"nginx.service", "myapp.service", "deployhelper-shop.service", "sshd.service", "idle.service"} {
		if _, ok := by[u]; !ok {
			t.Fatalf("%s missing from the list: %s", u, raw)
		}
	}
	if r := rows[by["myapp.service"]]; r.Active != "failed" {
		t.Errorf("myapp = %+v", r)
	}
	if r := rows[by["deployhelper-shop.service"]]; r.App != "shop" {
		t.Errorf("our own service should name its app: %+v", r)
	}
	if r := rows[by["sshd.service"]]; !r.Protected {
		t.Errorf("sshd should be protected: %+v", r)
	}
	if r := rows[by["idle.service"]]; r.Enabled != "disabled" || r.Active != "inactive" {
		t.Errorf("a disabled, never-started unit still shows up: %+v", r)
	}
}

func TestServiceDetailShowsTheCommandFolderAndUnitFile(t *testing.T) {
	s := newDeployServer(t)
	fakeSystemd(t)
	code, raw := do(t, s.handleServiceGet, "GET", "", map[string]string{"unit": "myapp.service"})
	if code != 200 {
		t.Fatalf("detail: %d %s", code, raw)
	}
	var d struct {
		ExecStart, WorkingDirectory, User, UnitFile, Origin string
		Restarts                                            int
	}
	json.Unmarshal([]byte(raw), &d)
	if d.ExecStart != "/usr/bin/node /srv/myapp/server.js" || d.WorkingDirectory != "/srv/myapp" || d.User != "deploy" || d.Restarts != 5 {
		t.Errorf("detail = %+v", d)
	}
	if !strings.Contains(d.UnitFile, "[Service]") {
		t.Errorf("unit file = %q", d.UnitFile)
	}
	if code, _ := do(t, s.handleServiceGet, "GET", "", map[string]string{"unit": "../../etc/passwd"}); code != 400 {
		t.Errorf("a path as a unit name: %d", code)
	}
}

func TestServiceActionsNeedThePasswordAndRefuseDangerousOnes(t *testing.T) {
	s := newDeployServer(t)
	calls := fakeSystemd(t)
	s.sudoLimiter = newRateLimiter(5, time.Minute)

	act := func(unit, action, pw string) (int, string) {
		return do(t, s.handleUnitAction, "POST", `{"sudoPassword":"`+pw+`"}`, map[string]string{"unit": unit, "action": action})
	}
	if code, _ := act("nginx.service", "restart", ""); code != 409 {
		t.Errorf("no password: got %d, want 409 needs_root", code)
	}
	if code, _ := act("nginx.service", "restart", "wrong"); code != 403 {
		t.Errorf("wrong password: got %d, want 403", code)
	}
	if code, raw := act("nginx.service", "restart", "secret"); code != 200 {
		t.Errorf("restart: %d %s", code, raw)
	}
	if code, raw := act("sshd.service", "stop", "secret"); code != 403 || !strings.Contains(raw, "lock you out") {
		t.Errorf("stopping sshd: %d %s", code, raw)
	}
	if code, _ := act("deployhelper-agent.service", "disable", "secret"); code != 403 {
		t.Errorf("disabling the agent: %d", code)
	}
	if code, _ := act("nginx.service", "explode", "secret"); code != 403 {
		t.Errorf("unknown action: %d", code)
	}
	log, _ := os.ReadFile(calls)
	if !strings.Contains(string(log), "restart -- nginx.service") {
		t.Errorf("systemctl was not asked to restart nginx; calls:\n%s", log)
	}
	if strings.Contains(string(log), "sshd") || strings.Contains(string(log), "deployhelper-agent") {
		t.Errorf("a protected service reached systemctl:\n%s", log)
	}
}
