// Package services discovers the systemd services already on the server, whoever
// created them, and controls them. It reads systemctl's own output, so it sees
// exactly what `systemctl` would.
package services

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"deployhelper/agent/internal/privileged"
)

type Service struct {
	Unit        string `json:"unit"` // nginx.service
	Name        string `json:"name"` // nginx
	Description string `json:"description"`
	Load        string `json:"load"`    // loaded | not-found | masked | ...
	Active      string `json:"active"`  // active | inactive | failed | activating | ...
	Sub         string `json:"sub"`     // running | dead | exited | failed ...
	Enabled     string `json:"enabled"` // enabled | disabled | static | masked | ...
	Path        string `json:"path"`    // the unit file
	// Origin says who made the unit: "custom" (a file someone put in
	// /etc/systemd/system or /usr/local), "package" (shipped by the distro or an
	// installed package) or "runtime".
	Origin string `json:"origin"`
	// Protected units can't be stopped or disabled from here: doing so could lock
	// you out of the server or cut off the console itself.
	Protected bool   `json:"protected"`
	Why       string `json:"why,omitempty"`
}

// Detail is one service in full.
type Detail struct {
	Service
	ExecStart        string `json:"execStart"`
	WorkingDirectory string `json:"workingDirectory"`
	User             string `json:"user"`
	MainPID          int    `json:"mainPid"`
	MemoryBytes      int64  `json:"memoryBytes"`
	ActiveSince      string `json:"activeSince"`
	Restarts         int    `json:"restarts"`
	UnitFile         string `json:"unitFile"` // `systemctl cat`
}

var unitRe = regexp.MustCompile(`^[A-Za-z0-9:_.@\\-]{1,200}\.service$`)

// ValidUnit reports whether name looks like a service unit name. Anything else
// is refused before it reaches a command line.
func ValidUnit(name string) bool { return unitRe.MatchString(name) && !strings.HasPrefix(name, "-") }

// Available reports whether this host runs systemd at all.
func Available() bool {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	return true
}

// ParseListUnits reads `systemctl list-units --type=service --all --plain --no-legend`.
func ParseListUnits(out string) []Service {
	var list []Service
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		// A leading "●" marks failed/not-found units on some versions.
		if len(f) > 0 && (f[0] == "●" || f[0] == "○" || f[0] == "*") {
			f = f[1:]
		}
		if len(f) < 4 || !strings.HasSuffix(f[0], ".service") {
			continue
		}
		list = append(list, Service{
			Unit: f[0], Name: strings.TrimSuffix(f[0], ".service"),
			Load: f[1], Active: f[2], Sub: f[3], Description: strings.Join(f[4:], " "),
		})
	}
	return list
}

// ParseUnitFiles reads `systemctl list-unit-files --type=service --no-legend`
// into unit -> state.
func ParseUnitFiles(out string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && strings.HasSuffix(f[0], ".service") {
			m[f[0]] = f[1]
		}
	}
	return m
}

// ParseShow reads the blank-line separated Key=Value blocks of
// `systemctl show` into one map per unit.
func ParseShow(out string) []map[string]string {
	var all []map[string]string
	cur := map[string]string{}
	flush := func() {
		if len(cur) > 0 {
			all = append(all, cur)
		}
		cur = map[string]string{}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			cur[k] = v
		}
	}
	flush()
	return all
}

// originOf classifies a unit file by where it lives.
func originOf(path string) string {
	switch {
	case path == "":
		return "runtime"
	case strings.HasPrefix(path, "/etc/systemd/system/"), strings.HasPrefix(path, "/usr/local/"), strings.HasPrefix(path, "/home/"), strings.HasPrefix(path, "/opt/"):
		// A symlink in /etc/systemd/system that points into /usr/lib is the
		// distro's unit, just enabled. A real file there was written by a person.
		if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return "package"
		}
		return "custom"
	case strings.HasPrefix(path, "/run/"):
		return "runtime"
	}
	return "package"
}

// protectedUnits can't be stopped or disabled from the console.
var protectedUnits = map[string]string{
	"deployhelper-agent.service": "this is the console itself",
	"ssh.service":                "stopping it could lock you out of the server",
	"sshd.service":               "stopping it could lock you out of the server",
	"dbus.service":               "the system message bus; the server stops working without it",
	"systemd-logind.service":     "needed for logins",
	"systemd-journald.service":   "the system logger",
	"systemd-networkd.service":   "stopping it could cut the server's network",
	"NetworkManager.service":     "stopping it could cut the server's network",
	"networking.service":         "stopping it could cut the server's network",
	"cloud-init.service":         "first-boot setup; leave it alone",
}

func protection(unit string) (bool, string) {
	why, ok := protectedUnits[unit]
	return ok, why
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "SYSTEMD_COLORS=0", "SYSTEMD_PAGER=")
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	return string(out), err
}

// List returns every service unit systemd knows about, with its unit file and
// who made it.
func List(ctx context.Context) ([]Service, error) {
	if !Available() {
		return nil, fmt.Errorf("this machine doesn't run systemd, so there are no services to list")
	}
	out, err := run(ctx, "systemctl", "list-units", "--type=service", "--all", "--plain", "--no-legend", "--no-pager")
	if err != nil {
		return nil, fmt.Errorf("systemctl list-units: %w", err)
	}
	list := ParseListUnits(out)
	files, _ := run(ctx, "systemctl", "list-unit-files", "--type=service", "--plain", "--no-legend", "--no-pager")
	state := ParseUnitFiles(files)

	seen := map[string]bool{}
	for _, s := range list {
		seen[s.Unit] = true
	}
	// Installed but never loaded (disabled, not running): list-units omits them.
	for u, st := range state {
		if !seen[u] && !strings.HasSuffix(u, "@.service") {
			list = append(list, Service{Unit: u, Name: strings.TrimSuffix(u, ".service"), Load: "not-loaded", Active: "inactive", Sub: "dead", Enabled: st})
		}
	}
	names := make([]string, 0, len(list))
	for _, s := range list {
		if s.Load != "not-found" {
			names = append(names, s.Unit)
		}
	}
	paths := map[string]string{}
	if len(names) > 0 {
		args := append([]string{"show", "-p", "Id,FragmentPath,Description"}, names...)
		if show, err := run(ctx, "systemctl", args...); err == nil {
			for _, blk := range ParseShow(show) {
				paths[blk["Id"]] = blk["FragmentPath"]
				_ = blk
			}
		}
	}
	for i := range list {
		s := &list[i]
		if s.Enabled == "" {
			s.Enabled = state[s.Unit]
		}
		if s.Enabled == "" {
			s.Enabled = "—"
		}
		s.Path = paths[s.Unit]
		s.Origin = originOf(s.Path)
		s.Protected, s.Why = protection(s.Unit)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
}

// Get returns one service in full, including its unit file.
func Get(ctx context.Context, unit string) (*Detail, error) {
	if !ValidUnit(unit) {
		return nil, fmt.Errorf("%q isn't a service name", unit)
	}
	out, err := run(ctx, "systemctl", "show", unit, "-p",
		"Id,Description,LoadState,ActiveState,SubState,UnitFileState,FragmentPath,ExecStart,WorkingDirectory,User,MainPID,MemoryCurrent,ActiveEnterTimestamp,NRestarts")
	if err != nil {
		return nil, fmt.Errorf("systemctl show: %w", err)
	}
	blocks := ParseShow(out)
	if len(blocks) == 0 {
		return nil, fmt.Errorf("no such service")
	}
	m := blocks[0]
	if m["LoadState"] == "not-found" {
		return nil, fmt.Errorf("no such service")
	}
	d := &Detail{Service: Service{
		Unit: unit, Name: strings.TrimSuffix(unit, ".service"), Description: m["Description"],
		Load: m["LoadState"], Active: m["ActiveState"], Sub: m["SubState"], Enabled: m["UnitFileState"], Path: m["FragmentPath"],
	}}
	d.Origin = originOf(d.Path)
	d.Protected, d.Why = protection(unit)
	d.ExecStart = execLine(m["ExecStart"])
	d.WorkingDirectory = m["WorkingDirectory"]
	d.User = m["User"]
	d.ActiveSince = m["ActiveEnterTimestamp"]
	fmt.Sscanf(m["MainPID"], "%d", &d.MainPID)
	fmt.Sscanf(m["NRestarts"], "%d", &d.Restarts)
	if v := m["MemoryCurrent"]; v != "" && v != "[not set]" && v != "infinity" {
		fmt.Sscanf(v, "%d", &d.MemoryBytes)
	}
	if cat, err := run(ctx, "systemctl", "cat", "--no-pager", unit); err == nil {
		d.UnitFile = cat
	}
	return d, nil
}

// execLine pulls the command out of systemd's "{ path=... ; argv[]=... ; ...}".
func execLine(v string) string {
	i := strings.Index(v, "argv[]=")
	if i < 0 {
		return v
	}
	rest := v[i+len("argv[]="):]
	if j := strings.Index(rest, " ;"); j >= 0 {
		rest = rest[:j]
	}
	return strings.TrimSpace(rest)
}

// Actions the console may run on any service.
var actions = map[string][]string{
	"start":   {"start"},
	"stop":    {"stop"},
	"restart": {"restart"},
	"reload":  {"reload"},
	"enable":  {"enable"},
	"disable": {"disable"},
}

// Control runs a systemctl action. Stopping or disabling a protected unit is
// refused. It needs root; opt carries the sudo password when the agent isn't root.
func Control(ctx context.Context, action, unit string, opt privileged.Options) error {
	args, ok := actions[action]
	if !ok {
		return fmt.Errorf("unknown action %q", action)
	}
	if !ValidUnit(unit) {
		return fmt.Errorf("%q isn't a service name", unit)
	}
	if prot, why := protection(unit); prot && (action == "stop" || action == "disable" || action == "restart") {
		return fmt.Errorf("%s can't be %s from here: %s", unit, pastTense(action), why)
	}
	cmd, err := privileged.Command(ctx, opt, nil, "systemctl", append(append([]string{}, args...), "--", unit)...)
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
	return fmt.Errorf("systemctl %s %s: %s", action, unit, msg)
}

func pastTense(a string) string {
	switch a {
	case "stop":
		return "stopped"
	case "disable":
		return "disabled"
	}
	return "restarted"
}

// Protected reports whether a unit can't be stopped, restarted or taken over from the
// console, and why.
func Protected(unit string) (bool, string) { return protection(unit) }
