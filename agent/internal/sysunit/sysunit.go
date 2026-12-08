// Package sysunit generates and installs systemd unit files for
// registered apps, and wraps the systemctl calls to control them. This is
// what replaces the manual "create a systemd service" step and gives us a
// real status/log source instead of guessing.
package sysunit

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/privileged"
)

// UnitDir is where unit files get written. Defaults to the real systemd
// path, but can be overridden (e.g. for local dev without root) via
// DEPLOYHELPER_UNIT_DIR.
func UnitDir() string {
	if v := os.Getenv("DEPLOYHELPER_UNIT_DIR"); v != "" {
		return v
	}
	return "/etc/systemd/system"
}

func UnitName(appName string) string {
	return fmt.Sprintf("deployhelper-%s.service", appName)
}

// Generate builds the unit file. The app's environment lives in envFile (owner
// only), not in the unit itself, because unit files are readable by every user.
func Generate(a *db.App, envFile string) string {
	envLine := ""
	if envFile != "" {
		envLine = "EnvironmentFile=-" + envFile + "\n"
	}
	return fmt.Sprintf(`[Unit]
Description=deployhelper managed app: %s
After=network.target postgresql.service

[Service]
Type=simple
WorkingDirectory=%s
ExecStart=/bin/bash -lc %q
Restart=on-failure
RestartSec=3
%s
[Install]
WantedBy=multi-user.target
`, a.Name, unitEscape(a.Workdir), unitEscape(a.StartCmd), envLine)
}

// unitEscape protects a value from systemd's own expansion. In a unit file `%`
// starts a specifier (%n, %i, %Y...: a start command like `date +%Y` would stop
// the unit from loading) and `$` starts a variable that systemd substitutes
// before the shell ever sees it. Doubling them hands the text through untouched,
// so bash expands $PORT and friends itself from the unit's environment.
func unitEscape(v string) string {
	return strings.NewReplacer("%", "%%", "$", "$$").Replace(v)
}

// Write generates the unit file to UnitDir(). It does not touch systemd
// itself so it can be exercised without root during local development.
func Write(a *db.App, envFile string) (string, error) {
	path := filepath.Join(UnitDir(), UnitName(a.Name))
	if err := os.MkdirAll(UnitDir(), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(Generate(a, envFile)), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// systemctlAvailable reports whether we're on a real systemd host, so
// callers can skip the actual daemon-reload/enable/restart dance during
// desktop-only development.
func systemctlAvailable() bool {
	_, err := exec.LookPath("systemctl")
	return err == nil
}

func EnableAndStart(ctx context.Context, a *db.App) (string, error) {
	if !systemctlAvailable() {
		return "systemctl not available on this host (dev mode) - unit file written but not started", nil
	}
	unit := UnitName(a.Name)
	steps := [][]string{
		{"systemctl", "daemon-reload"},
		{"systemctl", "enable", unit},
		{"systemctl", "restart", unit},
	}
	var out strings.Builder
	for _, s := range steps {
		cmd := exec.CommandContext(ctx, s[0], s[1:]...)
		b, err := cmd.CombinedOutput()
		out.Write(b)
		if err != nil {
			return out.String(), fmt.Errorf("%s: %w", strings.Join(s, " "), err)
		}
	}
	return out.String(), nil
}

// Reload makes systemd read rewritten unit files. The service keeps running until it is
// restarted (a deploy restarts it).
func Reload(ctx context.Context) error {
	if !systemctlAvailable() {
		return nil
	}
	if out, err := exec.CommandContext(ctx, "systemctl", "daemon-reload").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func Status(ctx context.Context, appName string) (string, error) {
	if !systemctlAvailable() {
		return "unknown (dev mode, no systemd)", nil
	}
	cmd := exec.CommandContext(ctx, "systemctl", "is-active", UnitName(appName))
	b, _ := cmd.CombinedOutput()
	return strings.TrimSpace(string(b)), nil
}

// Path is where the app's unit file lives.
func Path(appName string) string { return filepath.Join(UnitDir(), UnitName(appName)) }

// Exists reports whether the app's service has been written. Unit files are
// world-readable, so this needs no privileges.
func Exists(appName string) bool {
	_, err := os.Stat(Path(appName))
	return err == nil
}

// ErrNoService is returned when a service is controlled before it was written.
var ErrNoService = fmt.Errorf("this app has no service yet: deploy it, then press \"Write & start systemd service\"")

// Control starts, stops or restarts the app's service. Start and stop also
// enable and disable the unit, so the choice survives a reboot. It needs root;
// opt carries the sudo password when the agent isn't root.
func Control(ctx context.Context, action, appName string, opt privileged.Options) error {
	unit := UnitName(appName)
	var args []string
	switch action {
	case "start":
		args = []string{"enable", "--now", unit}
	case "stop":
		args = []string{"disable", "--now", unit}
	case "restart":
		args = []string{"restart", unit}
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	if !Exists(appName) {
		return ErrNoService
	}
	if !systemctlAvailable() {
		return nil
	}
	return runPrivileged(ctx, opt, "systemctl", args...)
}

// Remove stops the app's service and deletes its unit file. It does nothing
// when there is no unit.
func Remove(ctx context.Context, appName string, opt privileged.Options) error {
	if !Exists(appName) {
		return nil
	}
	if systemctlAvailable() {
		// A unit that isn't loaded or enabled makes this fail; that's fine.
		_ = runPrivileged(ctx, opt, "systemctl", "disable", "--now", UnitName(appName))
	}
	if err := runPrivileged(ctx, opt, "rm", "-f", "--", Path(appName)); err != nil {
		return fmt.Errorf("remove the service file: %w", err)
	}
	if systemctlAvailable() {
		_ = runPrivileged(ctx, opt, "systemctl", "daemon-reload")
	}
	return nil
}

func runPrivileged(ctx context.Context, opt privileged.Options, name string, args ...string) error {
	cmd, err := privileged.Command(ctx, opt, nil, name, args...)
	if err != nil {
		return err
	}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if privileged.IsBadPassword(string(out)) {
		return privileged.ErrBadPassword
	}
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		msg = err.Error()
	}
	return fmt.Errorf("%s %s: %s", name, args[0], msg)
}

func RecentLogs(ctx context.Context, appName string, lines int) (string, error) {
	if !systemctlAvailable() {
		return "", fmt.Errorf("journalctl not available on this host (dev mode)")
	}
	cmd := exec.CommandContext(ctx, "journalctl", "-u", UnitName(appName), "-n", fmt.Sprintf("%d", lines), "--no-pager")
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// ExistsUnit reports whether systemd knows the unit: a file in the unit folder, or
// any unit file on the system (an adopted service lives wherever its owner put it).
func ExistsUnit(ctx context.Context, unit string) bool {
	if _, err := os.Stat(filepath.Join(UnitDir(), unit)); err == nil {
		return true
	}
	if !systemctlAvailable() {
		return false
	}
	return exec.CommandContext(ctx, "systemctl", "cat", "--no-pager", "--", unit).Run() == nil
}

// ControlUnit starts, stops or restarts a unit by its full name. It does not check
// that the unit exists; callers do.
func ControlUnit(ctx context.Context, action, unit string, opt privileged.Options) error {
	var args []string
	switch action {
	case "start":
		args = []string{"enable", "--now", unit}
	case "stop":
		args = []string{"disable", "--now", unit}
	case "restart":
		args = []string{"restart", unit}
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	if !systemctlAvailable() {
		return nil
	}
	return runPrivileged(ctx, opt, "systemctl", args...)
}

// StatusUnit is `systemctl is-active` for a unit by its full name.
func StatusUnit(ctx context.Context, unit string) (string, error) {
	if !systemctlAvailable() {
		return "unknown (dev mode, no systemd)", nil
	}
	b, _ := exec.CommandContext(ctx, "systemctl", "is-active", unit).CombinedOutput()
	return strings.TrimSpace(string(b)), nil
}

// RecentLogsUnit returns the last lines of a unit's journal.
func RecentLogsUnit(ctx context.Context, unit string, lines int) (string, error) {
	if !systemctlAvailable() {
		return "", fmt.Errorf("journalctl not available on this host (dev mode)")
	}
	b, err := exec.CommandContext(ctx, "journalctl", "-u", unit, "-n", fmt.Sprintf("%d", lines), "--no-pager").CombinedOutput()
	return string(b), err
}
