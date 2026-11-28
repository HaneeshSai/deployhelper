// Package installer knows how to check for and install the runtimes/tools
// this project manages (Node, Java, Go, Rust, Postgres, Caddy, ...) on the
// distro family the user picked (apt, dnf or pacman based). Anything not in
// the built-in catalog can be added as a custom tool with its own commands.
package installer

import (
	"context"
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
	return "set -e\n" +
		"if command -v " + bin + " >/dev/null 2>&1; then\n" +
		"  echo \"" + label + " already installed\"\n" +
		"  exit 0\n" +
		"fi\n" +
		body
}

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
		return guard("node", "node", nodeBody(d)), true
	case "go":
		return guard("go", "go", goBody(d)), true
	case "rust":
		return guard("cargo", "rust", rustBody(d)), true
	case "python":
		return guard("python3", "python", pythonBody(d)), true
	case "bun":
		return guard("bun", "bun", bunBody(d)), true
	case "postgres":
		return guard("psql", "postgres", postgresBody(d)), true
	case "caddy":
		return guard("caddy", "caddy", caddyBody(d)), true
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
GO_VERSION="$(curl -fsSL 'https://go.dev/VERSION?m=text' | head -n1)"
echo "installing ${GO_VERSION} (${GOARCH})"
curl -fsSL "https://go.dev/dl/${GO_VERSION}.linux-${GOARCH}.tar.gz" -o /tmp/go.tar.gz
rm -rf /usr/local/go
tar -C /usr/local -xzf /tmp/go.tar.gz
rm -f /tmp/go.tar.gz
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
