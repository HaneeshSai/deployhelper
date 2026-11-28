package firewall

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"deployhelper/agent/internal/privileged"
)

// InputError is a problem with the request itself; its message is safe to show.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputf(format string, a ...any) error { return &InputError{fmt.Sprintf(format, a...)} }

// Exec runs a command with the privileges firewall changes need.
type Exec func(ctx context.Context, name string, args ...string) (string, error)

// NewExec runs commands as root: directly when the agent is root, otherwise
// through sudo with the password the user just gave.
func NewExec(sudoPassword string) Exec {
	return func(ctx context.Context, name string, args ...string) (string, error) {
		cmd, err := privileged.Command(ctx, privileged.Options{Password: sudoPassword}, nil, name, args...)
		if err != nil {
			return "", err
		}
		out, err := cmd.CombinedOutput()
		text := strings.TrimSpace(string(out))
		if err != nil {
			if privileged.IsBadPassword(text) {
				return text, privileged.ErrBadPassword
			}
			return text, fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), text)
		}
		return text, nil
	}
}

type Rule struct {
	Port      string `json:"port"`    // "8080" or "6000:6100"; empty for a named service
	Proto     string `json:"proto"`   // tcp | udp | "" (both)
	Service   string `json:"service"` // e.g. ssh, when the rule is a named service
	Action    string `json:"action"`  // allow | deny | reject | limit
	From      string `json:"from"`    // anywhere, or the source it is limited to
	Protected bool   `json:"protected"`
	Managed   bool   `json:"managed"` // a plain "allow from anywhere" port rule: can be removed here
}

type Status struct {
	Backend   string   `json:"backend"` // ufw | firewalld
	Active    bool     `json:"active"`
	Rules     []Rule   `json:"rules"`
	Protected []string `json:"protected"` // ports that can't be closed from here
}

type Backend interface {
	Name() string
	Status(ctx context.Context) (*Status, error)
	Allow(ctx context.Context, port, proto string) error
	Remove(ctx context.Context, port, proto string) error
	Enable(ctx context.Context) (string, error)
	Disable(ctx context.Context) error
}

// Detect picks the installed firewall, preferring `preferred` (from the chosen
// distro) when both exist. It returns "" when neither is installed.
func Detect(preferred string) string {
	has := func(bin string) bool { _, err := exec.LookPath(bin); return err == nil }
	ufw, fwd := has("ufw"), has("firewall-cmd")
	switch {
	case preferred == "firewalld" && fwd, preferred == "ufw" && ufw:
		return preferred
	case ufw:
		return "ufw"
	case fwd:
		return "firewalld"
	}
	return ""
}

// New returns the backend for `kind`. protected lists the ports that must stay
// open (SSH, this panel): they are opened before the firewall is turned on and
// can't be removed.
func New(kind string, run Exec, protected []int) (Backend, error) {
	ps := make([]string, 0, len(protected))
	for _, p := range protected {
		ps = append(ps, strconv.Itoa(p))
	}
	switch kind {
	case "ufw":
		return &ufw{run: run, protected: ps}, nil
	case "firewalld":
		return &firewalld{run: run, protected: ps}, nil
	}
	return nil, errors.New("no supported firewall is installed")
}

var portRe = regexp.MustCompile(`^(\d{1,5})(?:[:-](\d{1,5}))?$`)

// normalizePort validates a port or range and returns its low and high ends.
func normalizePort(s string) (lo, hi int, err error) {
	m := portRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, 0, inputf("enter a port like 8080, or a range like 6000-6100")
	}
	lo, _ = strconv.Atoi(m[1])
	hi = lo
	if m[2] != "" {
		hi, _ = strconv.Atoi(m[2])
	}
	if lo < 1 || hi > 65535 || hi < lo {
		return 0, 0, inputf("ports must be between 1 and 65535")
	}
	return lo, hi, nil
}

func validProto(p string) error {
	if p != "tcp" && p != "udp" {
		return inputf("choose tcp or udp")
	}
	return nil
}

func portText(lo, hi int, sep string) string {
	if lo == hi {
		return strconv.Itoa(lo)
	}
	return fmt.Sprintf("%d%s%d", lo, sep, hi)
}

// touchesProtected reports whether a port range includes a protected port.
func touchesProtected(protected []string, lo, hi int) bool {
	for _, p := range protected {
		if n, err := strconv.Atoi(p); err == nil && n >= lo && n <= hi {
			return true
		}
	}
	return false
}

func markProtected(rules []Rule, protected []string) {
	for i := range rules {
		if rules[i].Port == "" {
			continue
		}
		if lo, hi, err := normalizePort(rules[i].Port); err == nil && touchesProtected(protected, lo, hi) {
			rules[i].Protected = true
			rules[i].Managed = false
		}
	}
}
