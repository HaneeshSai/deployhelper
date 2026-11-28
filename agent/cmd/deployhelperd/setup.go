package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/installer"
	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/privileged"
)

// parseTools turns "git, caddy,node" into an ordered, de-duplicated list.
// "none" or an empty string means install nothing.
func parseTools(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.Split(s, ",") {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || t == "none" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// runSetup installs the basic tools on a fresh server using the same scripts as
// the console's System page, and records the detected distro so the console
// doesn't have to ask. It returns the process exit code.
func runSetup(args []string) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	tools := fs.String("tools", "git,caddy,node,postgres", "comma-separated tools to install, or none")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if !privileged.IsRoot() {
		fmt.Fprintln(os.Stderr, "setup installs system packages, so it must run as root")
		return 1
	}

	distro, ok := installer.Lookup(installer.Detect())
	if !ok {
		fmt.Fprintln(os.Stderr, "This Linux distribution isn't one deployhelper can install packages on (supported: Ubuntu, Debian, Fedora, RHEL family, Arch).")
		fmt.Fprintln(os.Stderr, "The agent itself works; install Node, Caddy and the rest yourself.")
		return 0
	}
	fmt.Printf("==> detected %s (%s)\n", distro.Name, distro.PkgManager)

	// Remember the distro so the console shows it as already confirmed.
	dataDir, err := filepath.Abs(getenv("DEPLOYHELPER_DATA_DIR", "./data"))
	if err == nil {
		if paths, err := layout.New(dataDir, getenv("DEPLOYHELPER_APPS_DIR", layout.DefaultAppsDir(dataDir, true))); err == nil && paths.Ensure() == nil {
			if d, err := db.Open(filepath.Join(paths.Data, "deployhelper.db")); err == nil {
				_ = d.SetSetting("distro", distro.ID)
				d.Close()
			}
		}
	}

	var failed []string
	for _, tool := range parseTools(*tools) {
		script, ok := installer.ScriptFor(tool, distro)
		if !ok {
			fmt.Printf("==> skipping %q: not a tool deployhelper knows how to install\n", tool)
			failed = append(failed, tool)
			continue
		}
		fmt.Printf("==> installing %s\n", tool)
		cmd := exec.Command("bash", "-c", script)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Printf("==> %s failed: %v\n", tool, err)
			failed = append(failed, tool)
		}
	}
	if len(failed) > 0 {
		fmt.Printf("==> could not install: %s (you can retry from the console's System page)\n", strings.Join(failed, ", "))
		return 3
	}
	fmt.Println("==> basics installed")
	return 0
}
