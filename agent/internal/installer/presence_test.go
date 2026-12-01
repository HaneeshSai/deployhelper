package installer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runInSandbox runs the real install script for tool with a PATH that contains
// only stub commands (each one just records that it was called) plus grep, so
// nothing on the machine can be touched and the test sees exactly what the script
// decided. stubs maps a command name to the text it prints.
func runInSandbox(t *testing.T, tool string, stubs map[string]string) (output string, calls string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	grep, err := exec.LookPath("grep")
	if err != nil {
		t.Skip("grep not available")
	}
	var apt Distro
	for _, d := range Distros {
		if d.PkgManager == "apt" {
			apt = d
			break
		}
	}
	script, ok := ScriptFor(tool, apt)
	if !ok {
		t.Fatalf("no script for %s", tool)
	}

	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	if err := os.Symlink(grep, filepath.Join(dir, "grep")); err != nil {
		t.Skip("symlinks not available")
	}
	// Every command a script might run is a stub. Names in stubs print their text.
	names := map[string]bool{}
	for _, n := range []string{"apt-get", "curl", "gpg", "tee", "systemctl", "ss", "bash", "tar", "ln", "rm", "su", "sh", "uname", "head", "cargo", "rustc", "unzip", "cc", "bun", "git", "ssh", "psql", "node", "go", "caddy", "dnf", "pacman"} {
		names[n] = true
	}
	for n := range stubs {
		names[n] = true
	}
	for n := range names {
		if n == "grep" {
			continue
		}
		body := "#!/bin/sh\necho \"" + n + " $*\" >> " + log + "\n"
		if out, ok := stubs[n]; ok {
			body += "printf '%s\\n' '" + out + "'\n"
		}
		if err := os.WriteFile(filepath.Join(dir, n), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A command that exists only if the test says so: remove the stubs for the
	// tool binaries that weren't asked for, so `command -v` reports them missing.
	for _, n := range []string{"cargo", "rustc", "bun", "psql", "node", "go", "caddy", "git", "ssh", "unzip", "cc"} {
		if _, wanted := stubs[n]; !wanted {
			os.Remove(filepath.Join(dir, n))
		}
	}
	cmd := exec.Command(bash, "-c", script)
	cmd.Env = []string{"PATH=" + dir}
	out, _ := cmd.CombinedOutput()
	b, _ := os.ReadFile(log)
	return string(out), string(b)
}

// hostHasTool reports whether the machine running the test already has files that
// the script treats as "installed" (a test that expects an install can't run there).
func hostHasTool(globs ...string) bool {
	for _, g := range globs {
		if m, _ := filepath.Glob(g); len(m) > 0 {
			return true
		}
	}
	return false
}

func installedSomething(calls string) bool {
	for _, c := range []string{"apt-get install", "systemctl enable", "tee ", "dnf ", "pacman ", "rm "} {
		if strings.Contains(calls, c) {
			return true
		}
	}
	return false
}

func TestExistingToolsAreLeftAloneAndNothingIsInstalledOverThem(t *testing.T) {
	listening := func(ports ...string) string {
		lines := "State Recv-Q Send-Q Local Address:Port Peer Address:Port"
		for _, p := range ports {
			lines += "\nLISTEN 0 4096 " + p + " 0.0.0.0:*"
		}
		return lines
	}
	cases := []struct {
		name  string
		tool  string
		stubs map[string]string
		why   string
	}{
		{"postgres client on the PATH", "postgres", map[string]string{"psql": "psql 16"}, "psql is installed"},
		{"postgres service exists", "postgres", map[string]string{"systemctl": "postgresql@16-main.service enabled enabled"}, "PostgreSQL service"},
		{"something listens on 5432", "postgres", map[string]string{"ss": listening("127.0.0.1:5432")}, "port 5432"},
		{"caddy on the PATH", "caddy", map[string]string{"caddy": "v2"}, "caddy is installed"},
		{"caddy service exists", "caddy", map[string]string{"systemctl": "caddy.service enabled enabled"}, "Caddy service"},
		{"another server holds port 80", "caddy", map[string]string{"ss": listening("0.0.0.0:80")}, "port 80"},
		{"another server holds port 443 (IPv6)", "caddy", map[string]string{"ss": listening("[::]:443")}, "port 443"},
		{"node on the PATH", "node", map[string]string{"node": "v20"}, "node is installed"},
		{"go on the PATH", "go", map[string]string{"go": "go1.22"}, "go is installed"},
		{"rust on the PATH", "rust", map[string]string{"cargo": "cargo 1.80"}, "cargo is installed"},
		{"bun on the PATH", "bun", map[string]string{"bun": "1.1"}, "bun is installed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, calls := runInSandbox(t, c.tool, c.stubs)
			if !strings.Contains(out, "leaving it alone") || !strings.Contains(out, c.why) {
				t.Errorf("expected a skip mentioning %q, got:\n%s", c.why, out)
			}
			if installedSomething(calls) {
				t.Errorf("an install command ran on a server that already has it:\n%s", calls)
			}
		})
	}
}

// A port that merely contains the digits (15432, 8080) is not 5432 or 80.
func TestPortChecksMatchWholePortsOnly(t *testing.T) {
	ss := "State Recv-Q Send-Q Local Address:Port Peer Address:Port\nLISTEN 0 4096 0.0.0.0:15432 0.0.0.0:*\nLISTEN 0 4096 0.0.0.0:8080 0.0.0.0:*\nLISTEN 0 4096 0.0.0.0:4430 0.0.0.0:*"
	for _, tool := range []string{"postgres", "caddy"} {
		out, _ := runInSandbox(t, tool, map[string]string{"ss": ss})
		if strings.Contains(out, "port 5432") || strings.Contains(out, "port 80 ") || strings.Contains(out, "port 443") {
			t.Errorf("%s: a lookalike port was taken for the real one:\n%s", tool, out)
		}
	}
}

// With nothing on the machine, the install does go ahead (this only runs on a
// host that has no PostgreSQL files of its own).
func TestInstallsWhenNothingIsThere(t *testing.T) {
	if hostHasTool("/usr/lib/postgresql/*/bin/postgres", "/usr/pgsql-*/bin/postgres", "/var/lib/postgresql/*", "/var/lib/pgsql/data") {
		t.Skip("this machine already has PostgreSQL files, so the script rightly refuses to install")
	}
	out, calls := runInSandbox(t, "postgres", nil)
	if strings.Contains(out, "leaving it alone") {
		t.Fatalf("skipped on an empty machine:\n%s", out)
	}
	if !strings.Contains(calls, "apt-get install -y postgresql") || !strings.Contains(calls, "systemctl enable --now postgresql") {
		t.Errorf("the install did not run:\n%s", calls)
	}
}

// Replacing a Go that sits in /usr/local/go (off root's PATH) was the one install
// script that deleted something. It must now see it and stop.
func TestGoInstallNeverDeletesAnExistingUsrLocalGo(t *testing.T) {
	script, _ := ScriptFor("go", Distros[0])
	guardEnd := strings.Index(script, "rm -rf /usr/local/go")
	guard := strings.Index(script, "/usr/local/go/bin/go")
	if guardEnd < 0 || guard < 0 || guard > guardEnd {
		t.Errorf("the check for an existing /usr/local/go must come before the rm -rf:\n%s", script)
	}
}
