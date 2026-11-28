package api

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deployhelper/agent/internal/privileged"
)

const fakeUFWStatus = `Status: active

To                         Action      From
--                         ------      ----
22/tcp                     ALLOW       Anywhere
8080/tcp                   ALLOW       Anywhere
`

// fakeUFW installs a stand-in ufw that answers `status` and records every
// other invocation, one per line, in the returned log file.
func fakeUFW(t *testing.T) (logFile string) {
	t.Helper()
	dir := t.TempDir()
	logFile = filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\nif [ \"$1\" = status ]; then cat <<'EOF'\n" + fakeUFWStatus + "EOF\nexit 0; fi\necho \"$*\" >> " + logFile + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ufw"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return logFile
}

func newFirewallServer(t *testing.T) *Server {
	t.Helper()
	fakeSudoOnPath(t)
	s := newDeployServer(t)
	s.sudoLimiter = newRateLimiter(2, time.Minute)
	s.Cfg.AgentPort = 8099
	return s
}

func calls(t *testing.T, logFile string) []string {
	t.Helper()
	b, _ := os.ReadFile(logFile)
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func TestFirewallNeedsRootThenWorksWithPassword(t *testing.T) {
	if privileged.IsRoot() {
		t.Skip("root never prompts")
	}
	logFile := fakeUFW(t)
	s := newFirewallServer(t)

	if code, raw := do(t, s.handleFirewallStatus, "POST", `{}`, nil); code != http.StatusConflict || !strings.Contains(raw, "needs_root") {
		t.Errorf("no password: %d %s", code, raw)
	}
	code, raw := do(t, s.handleFirewallStatus, "POST", `{"sudoPassword":"secret"}`, nil)
	var st struct {
		Installed bool
		Backend   string
		Active    bool
		Rules     []struct {
			Port    string
			Managed bool
		}
	}
	json.Unmarshal([]byte(raw), &st)
	if code != 200 || !st.Installed || st.Backend != "ufw" || !st.Active || len(st.Rules) != 2 {
		t.Fatalf("status: %d %s", code, raw)
	}

	if code, raw := do(t, s.handleFirewallAllow, "POST", `{"port":"8080","proto":"both","sudoPassword":"secret"}`, nil); code != 200 {
		t.Fatalf("allow: %d %s", code, raw)
	}
	if got := calls(t, logFile); len(got) != 2 || got[0] != "allow 8080/tcp" || got[1] != "allow 8080/udp" {
		t.Errorf("ufw calls: %v", got)
	}

	if code, _ := do(t, s.handleFirewallAllow, "POST", `{"port":"8080; id","proto":"tcp","sudoPassword":"secret"}`, nil); code != http.StatusBadRequest {
		t.Errorf("hostile port: got %d, want 400", code)
	}
	if got := calls(t, logFile); len(got) != 2 {
		t.Errorf("hostile input reached ufw: %v", got)
	}
}

func TestFirewallRefusesToCloseAccessAndEnablesSafely(t *testing.T) {
	if privileged.IsRoot() {
		t.Skip("root never prompts")
	}
	logFile := fakeUFW(t)
	s := newFirewallServer(t)

	for _, port := range []string{"22", "8099"} {
		code, raw := do(t, s.handleFirewallRemove, "POST", `{"port":"`+port+`","proto":"tcp","sudoPassword":"secret"}`, nil)
		if code != http.StatusBadRequest || !strings.Contains(raw, "lock you out") {
			t.Errorf("closing %s: %d %s", port, code, raw)
		}
	}
	if got := calls(t, logFile); len(got) != 0 {
		t.Errorf("a refused removal still ran ufw: %v", got)
	}
	if code, _ := do(t, s.handleFirewallRemove, "POST", `{"port":"8080","proto":"tcp","sudoPassword":"secret"}`, nil); code != 200 {
		t.Errorf("closing 8080: %d", code)
	}

	os.WriteFile(logFile, nil, 0o644)
	if code, raw := do(t, s.handleFirewallEnable, "POST", `{"sudoPassword":"secret"}`, nil); code != 200 {
		t.Fatalf("enable: %d %s", code, raw)
	}
	got := calls(t, logFile)
	if len(got) < 3 || got[len(got)-1] != "--force enable" {
		t.Fatalf("enable must run last: %v", got)
	}
	opened := strings.Join(got[:len(got)-1], " ")
	if !strings.Contains(opened, "allow 22/tcp") || !strings.Contains(opened, "allow 8099/tcp") {
		t.Errorf("SSH and the panel must be allowed before enabling: %v", got)
	}
}

func TestFirewallNotInstalled(t *testing.T) {
	s := newFirewallServer(t)
	t.Setenv("PATH", t.TempDir()) // no ufw, no firewall-cmd
	code, raw := do(t, s.handleFirewallStatus, "POST", `{}`, nil)
	if code != 200 || !strings.Contains(raw, `"installed":false`) {
		t.Errorf("status: %d %s", code, raw)
	}
	if code, raw := do(t, s.handleFirewallAllow, "POST", `{"port":"80","proto":"tcp"}`, nil); code != http.StatusConflict || !strings.Contains(raw, "not_installed") {
		t.Errorf("allow: %d %s", code, raw)
	}
}

func TestListeningPortsEndpointLabelsApps(t *testing.T) {
	s := newDeployServer(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	a.Port = port
	s.DB.Exec(`UPDATE apps SET port = ? WHERE id = ?`, port, a.ID)

	code, raw := do(t, s.handleFirewallPorts, "GET", "", nil)
	if code == http.StatusServiceUnavailable {
		t.Skip("ss not available")
	}
	var ports []portEntry
	if err := json.Unmarshal([]byte(raw), &ports); err != nil || code != 200 {
		t.Fatalf("%d %s %v", code, raw, err)
	}
	for _, p := range ports {
		if p.Port == port {
			if p.App != "shop" || p.Exposure != "local" {
				t.Errorf("app port should be labelled and local-only: %+v", p)
			}
			return
		}
	}
	t.Errorf("port %d not listed", port)
}
