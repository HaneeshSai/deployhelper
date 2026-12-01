// Package installer knows how to check for and install the runtimes/tools
// this project manages (Node, Java, Go, Rust, Postgres, Caddy, ...) on the
// distro family the user picked (apt, dnf or pacman based). Anything not in
// the built-in catalog can be added as a custom tool with its own commands.
package installer

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type Tool struct {
	ID        string `json:"id,omitempty"` // set for custom tools only
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
	Custom    bool   `json:"custom"`
	// Checkable is false for custom tools saved without a check command,
	// whose installed state can't be known.
	Checkable bool `json:"checkable"`
}

// run executes a detection command and returns its first line of output.
func run(ctx context.Context, name string, args ...string) (string, bool) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return "", false
	}
	return firstLine(string(out)), true
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	line, _, _ := strings.Cut(s, "\n")
	line = strings.TrimSpace(line)
	if len(line) > 80 {
		line = line[:80]
	}
	return line
}

// CheckAll runs cheap local detection commands for the built-in catalog;
// nothing is installed. The firewall entry checks the binary that matches
// the chosen distro; an empty Distro falls back to ufw.
func CheckAll(ctx context.Context, d Distro) []Tool {
	fwBin := "ufw"
	if d.Firewall == "firewalld" {
		fwBin = "firewall-cmd"
	}

	checks := []struct {
		name string
		cmd  string
		args []string
	}{
		{"git", "git", []string{"--version"}},
		{"node", "node", []string{"--version"}},
		{"java", "java", []string{"--version"}},
		{"go", "go", []string{"version"}},
		{"rust", "rustc", []string{"--version"}},
		{"python", "python3", []string{"--version"}},
		{"bun", "bun", []string{"--version"}},
		{"postgres", "psql", []string{"--version"}},
		{"caddy", "caddy", []string{"version"}},
		{"nginx", "nginx", []string{"-v"}},
		{"firewall", fwBin, []string{"--version"}},
	}

	out := make([]Tool, 0, len(checks))
	for _, c := range checks {
		t := Tool{Name: c.name, Checkable: true}
		if v, ok := run(ctx, c.cmd, c.args...); ok {
			t.Installed = true
			t.Version = v
		}
		// SSH deploy keys need the ssh client, which git doesn't always bring.
		if c.name == "git" && t.Installed {
			if _, err := exec.LookPath("ssh"); err != nil {
				t.Installed = false
				t.Version = "git found, but the ssh client is missing"
			}
		}
		out = append(out, t)
	}
	return out
}

// CheckCustom runs a user-supplied check command; exit status 0 means the
// tool is installed and the first line of output is shown as its version.
func CheckCustom(ctx context.Context, checkCmd string) (bool, string) {
	if strings.TrimSpace(checkCmd) == "" {
		return false, ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	v, ok := run(ctx, "bash", "-c", checkCmd)
	return ok, v
}

// ---- scripts ----
// Scripts assume root and stream through runner.RunScript.

// guard makes a script a no-op when `bin` already exists, so installs are
// idempotent.
func guard(bin, label, body string) string {
	return guardAny(label, []presence{binOnPath(bin)}, body)
}

// presence is one way to tell that a tool is already on the server: a shell
// condition that succeeds if it is, and a plain-words reason shown to the user.
type presence struct{ why, cond string }

func binOnPath(bin string) presence {
	return presence{bin + " is installed", "command -v " + bin}
}

// somewhere is a folder or file (globs allowed) where an existing install of the
// tool lives even when its command isn't on root's PATH, which is common: nvm,
// rustup and a hand-unpacked Go all keep their tools out of the PATH that
// `sudo` gives a script.
//
// patterns is one or more space-separated paths or globs; any match counts. (It
// is built from compgen -G, one per pattern: `ls -d a b` would fail whenever one
// of the two is missing, even if the other exists.)
func somewhere(patterns string) presence {
	list := strings.Fields(patterns)
	conds := make([]string, len(list))
	for i, p := range list {
		conds[i] = "compgen -G '" + p + "'"
	}
	return presence{strings.Join(list, " or ") + " exists", "{ " + strings.Join(conds, " || ") + "; }"}
}

func hasUnit(pattern, what string) presence {
	return presence{"a " + what + " service is already set up", "systemctl list-unit-files '" + pattern + "' --no-legend | grep -q ."}
}

func portInUse(port int, why string) presence {
	return presence{why, fmt.Sprintf("ss -ltn | grep -Eq '[:.]%d[[:space:]]'", port)}
}

// guardAny turns a script into a no-op when ANY of the checks says the tool is
// already there. Installing over a server that already runs things is never a
// goal: a second Node, a second PostgreSQL cluster or a second web server on
// ports 80/443 would only cause trouble, and nothing here replaces or deletes
// what exists.
func guardAny(label string, checks []presence, body string) string {
	var b strings.Builder
	b.WriteString("set -e\n")
	for _, c := range checks {
		msg := label + " is already on this server (" + c.why + "); leaving it alone"
		b.WriteString("if " + c.cond + " >/dev/null 2>&1; then\n")
		b.WriteString("  echo '" + strings.ReplaceAll(msg, "'", "") + "'\n")
		b.WriteString("  exit 0\nfi\n")
	}
	b.WriteString(body)
	return b.String()
}

// What counts as "already installed", per tool.
var (
	nodePresence = []presence{
		binOnPath("node"),
		somewhere("/usr/local/bin/node"),
		somewhere("/root/.nvm/versions/node /home/*/.nvm/versions/node"),
		somewhere("/root/.volta /home/*/.volta"),
		somewhere("/root/.local/share/fnm /home/*/.local/share/fnm"),
		somewhere("/usr/local/n /usr/local/lib/nodejs /opt/node*"),
	}
	postgresPresence = []presence{
		binOnPath("psql"), binOnPath("postgres"), binOnPath("pg_ctl"), binOnPath("pg_ctlcluster"),
		somewhere("/usr/lib/postgresql/*/bin/postgres"),
		somewhere("/usr/pgsql-*/bin/postgres"),
		somewhere("/var/lib/postgresql/*"),
		somewhere("/var/lib/pgsql/data"),
		hasUnit("postgresql*", "PostgreSQL"),
		portInUse(5432, "something is already listening on port 5432"),
	}
	caddyPresence = []presence{
		binOnPath("caddy"),
		somewhere("/usr/local/bin/caddy"),
		somewhere("/etc/caddy/Caddyfile"),
		hasUnit("caddy*", "Caddy"),
		// Caddy needs ports 80 and 443. If another web server (nginx, Apache, a
		// container) holds them, a second one would fight it, so don't add one.
		portInUse(80, "another web server already uses port 80, which Caddy needs"),
		portInUse(443, "another web server already uses port 443, which Caddy needs"),
	}
	goPresence = []presence{
		binOnPath("go"),
		somewhere("/usr/local/go/bin/go"),
		somewhere("/usr/lib/go*/bin/go /opt/go*/bin/go"),
		somewhere("/root/sdk/go*/bin/go /home/*/sdk/go*/bin/go"),
	}
	rustPresence = []presence{
		binOnPath("cargo"),
		somewhere("/root/.cargo/bin/cargo /home/*/.cargo/bin/cargo"),
		somewhere("/usr/local/cargo/bin/cargo"),
	}
	bunPresence = []presence{
		binOnPath("bun"),
		somewhere("/usr/local/bun /root/.bun /home/*/.bun"),
	}
)

// pkgInstall returns the non-interactive "install these packages" command.
func pkgInstall(d Distro, pkgs string) string {
	switch d.PkgManager {
	case "dnf":
		return "dnf install -y " + pkgs + "\n"
	case "pacman":
		return "pacman -Sy --noconfirm --needed " + pkgs + "\n"
	default:
		return "export DEBIAN_FRONTEND=noninteractive\napt-get update\napt-get install -y " + pkgs + "\n"
	}
}

// need installs pkg only when bin is missing. Minimal RHEL/Fedora images ship
// curl-minimal, which conflicts with the full curl package, so we must not
// blindly install curl.
func need(d Distro, bin, pkg string) string {
	return "command -v " + bin + " >/dev/null 2>&1 || {\n" + pkgInstall(d, pkg) + "}\n"
}

// ScriptFor returns the install script for a built-in tool on distro d.
func ScriptFor(tool string, d Distro) (string, bool) {
	switch d.PkgManager {
	case "apt", "dnf", "pacman":
	default:
		return "", false
	}

	switch tool {
	case "git":
		return gitScript(d), true
	case "java":
		return guard("java", "java", javaBody(d)), true
	case "node":
		return guardAny("node", nodePresence, nodeBody(d)), true
	case "go":
		return guardAny("go", goPresence, goBody(d)), true
	case "rust":
		return guardAny("rust", rustPresence, rustBody(d)), true
	case "python":
		return guard("python3", "python", pythonBody(d)), true
	case "bun":
		return guardAny("bun", bunPresence, bunBody(d)), true
	case "postgres":
		return guardAny("postgres", postgresPresence, postgresBody(d)), true
	case "caddy":
		return guardAny("caddy", caddyPresence, caddyBody(d)), true
	case "nginx":
		return guard("nginx", "nginx", nginxBody(d)), true
	case "firewall":
		return firewallScript(d), true
	default:
		return "", false
	}
}

// gitScript installs git and the ssh client (used for deploy keys), each only
// if missing.
func gitScript(d Distro) string {
	sshPkg := map[string]string{"apt": "openssh-client", "dnf": "openssh-clients", "pacman": "openssh"}[d.PkgManager]
	return "set -e\n" +
		need(d, "git", "git") +
		need(d, "ssh", sshPkg) +
		"git --version\nssh -V\n"
}

func javaBody(d Distro) string {
	switch d.PkgManager {
	case "dnf":
		return pkgInstall(d, "java-17-openjdk-devel")
	case "pacman":
		return pkgInstall(d, "jdk-openjdk")
	default:
		return pkgInstall(d, "default-jdk")
	}
}

func nodeBody(d Distro) string {
	switch d.PkgManager {
	case "dnf":
		return need(d, "curl", "curl") +
			"curl -fsSL https://rpm.nodesource.com/setup_lts.x | bash -\n" + pkgInstall(d, "nodejs")
	case "pacman":
		return pkgInstall(d, "nodejs npm")
	default:
		return need(d, "curl", "curl ca-certificates") +
			"curl -fsSL https://deb.nodesource.com/setup_lts.x | bash -\n" +
			pkgInstall(d, "nodejs")
	}
}

// goBody uses the official tarball on every distro so the version is current
// (distro Go packages are often several releases behind).
func goBody(d Distro) string {
	return need(d, "curl", "curl") + need(d, "tar", "tar") + `
case "$(uname -m)" in
  x86_64) GOARCH=amd64 ;;
  aarch64|arm64) GOARCH=arm64 ;;
  armv6l|armv7l) GOARCH=armv6l ;;
  *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac
GO_TGZ="$(mktemp)"
GO_VERSION="$(curl -fsSL 'https://go.dev/VERSION?m=text' | head -n1)"
echo "installing ${GO_VERSION} (${GOARCH})"
curl -fsSL "https://go.dev/dl/${GO_VERSION}.linux-${GOARCH}.tar.gz" -o "$GO_TGZ"
rm -rf /usr/local/go
tar -C /usr/local -xzf "$GO_TGZ"
rm -f "$GO_TGZ"
ln -sf /usr/local/go/bin/go /usr/local/bin/go
ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt
go version
`
}

func buildToolsPkg(d Distro) string {
	switch d.PkgManager {
	case "dnf":
		return "gcc gcc-c++ make"
	case "pacman":
		return "base-devel"
	default:
		return "build-essential"
	}
}

// rustBody installs rustup system-wide under /usr/local and puts small
// wrappers on PATH that set RUSTUP_HOME/CARGO_HOME, so cargo works from any
// shell or systemd unit without sourcing a profile.
func rustBody(d Distro) string {
	return need(d, "curl", "curl") +
		need(d, "cc", buildToolsPkg(d)) + `
export RUSTUP_HOME=/usr/local/rustup CARGO_HOME=/usr/local/cargo
curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh -s -- -y --no-modify-path --profile minimal
for bin in cargo rustc rustup; do
  printf '#!/bin/sh\nexport RUSTUP_HOME=/usr/local/rustup CARGO_HOME=/usr/local/cargo\nexec /usr/local/cargo/bin/%s "$@"\n' "$bin" > "/usr/local/bin/$bin"
  chmod +x "/usr/local/bin/$bin"
done
cargo --version
`
}

func pythonBody(d Distro) string {
	switch d.PkgManager {
	case "dnf":
		return pkgInstall(d, "python3 python3-pip")
	case "pacman":
		return pkgInstall(d, "python python-pip")
	default:
		return pkgInstall(d, "python3 python3-pip python3-venv")
	}
}

func bunBody(d Distro) string {
	return need(d, "curl", "curl") + need(d, "unzip", "unzip") + `
export BUN_INSTALL=/usr/local/bun
curl -fsSL https://bun.sh/install | bash
ln -sf /usr/local/bun/bin/bun /usr/local/bin/bun
bun --version
`
}

func postgresBody(d Distro) string {
	switch d.PkgManager {
	case "dnf":
		return pkgInstall(d, "postgresql-server postgresql-contrib") +
			"if [ ! -f /var/lib/pgsql/data/PG_VERSION ]; then postgresql-setup --initdb; fi\n" +
			"systemctl enable --now postgresql\n"
	case "pacman":
		return pkgInstall(d, "postgresql") +
			"if [ ! -f /var/lib/postgres/data/PG_VERSION ]; then su - postgres -c \"initdb -D /var/lib/postgres/data\"; fi\n" +
			"systemctl enable --now postgresql\n"
	default:
		return pkgInstall(d, "postgresql postgresql-contrib") +
			"systemctl enable --now postgresql\n"
	}
}

func caddyBody(d Distro) string {
	switch d.PkgManager {
	case "dnf":
		return pkgInstall(d, "dnf-plugins-core") +
			"dnf copr enable -y @caddy/caddy\n" +
			pkgInstall(d, "caddy") +
			"systemctl enable --now caddy\n"
	case "pacman":
		return pkgInstall(d, "caddy") + "systemctl enable --now caddy\n"
	default:
		return pkgInstall(d, "debian-keyring debian-archive-keyring apt-transport-https curl gpg") +
			"curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | gpg --dearmor --yes -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg\n" +
			"curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' | tee /etc/apt/sources.list.d/caddy-stable.list\n" +
			pkgInstall(d, "caddy") +
			"systemctl enable --now caddy\n"
	}
}

// nginxBody enables nginx but tolerates a failed start: it shares ports 80
// and 443 with Caddy, and only one of them can hold them.
func nginxBody(d Distro) string {
	return pkgInstall(d, "nginx") +
		"systemctl enable nginx\n" +
		"systemctl start nginx || echo \"nginx installed but could not start (ports 80/443 in use, e.g. by Caddy?)\"\n"
}

// firewallScript installs the distro's firewall. ufw is installed but not
// enabled (enabling it before SSH is allowed locks people out); firewalld
// ships with ssh allowed by default and is re-asserted here before use.
func firewallScript(d Distro) string {
	if d.Firewall == "firewalld" {
		return guard("firewall-cmd", "firewalld", pkgInstall(d, "firewalld")+
			"systemctl enable --now firewalld\n"+
			"firewall-cmd --permanent --add-service=ssh\n"+
			"firewall-cmd --reload\n")
	}
	return guard("ufw", "ufw", pkgInstall(d, "ufw"))
}
