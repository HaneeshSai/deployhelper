package firewall

import (
	"context"
	"regexp"
	"strings"
)

type ufw struct {
	run       Exec
	protected []string
}

func (u *ufw) Name() string { return "ufw" }

var (
	splitCols = regexp.MustCompile(`\s{2,}`)
	ufwToRe   = regexp.MustCompile(`^(\d[\d:,]*)(?:/(tcp|udp))?$`)
)

// parseUFW reads `ufw status` output. IPv4 and IPv6 twins are merged into one row.
func parseUFW(out string) (active bool, rules []Rule) {
	seen := map[string]bool{}
	inTable := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, " \t\r")
		switch {
		case strings.HasPrefix(line, "Status:"):
			active = strings.Contains(line, "active") && !strings.Contains(line, "inactive")
			continue
		case strings.HasPrefix(line, "--"):
			inTable = true
			continue
		case !inTable || strings.TrimSpace(line) == "":
			continue
		}
		cols := splitCols.Split(strings.TrimSpace(line), -1)
		if len(cols) < 3 {
			continue
		}
		to := strings.TrimSpace(strings.ReplaceAll(cols[0], "(v6)", ""))
		from := strings.TrimSpace(strings.ReplaceAll(cols[2], "(v6)", ""))
		action := strings.ToLower(strings.Fields(cols[1])[0])

		r := Rule{Action: action, From: strings.ToLower(from)}
		if m := ufwToRe.FindStringSubmatch(to); m != nil {
			r.Port, r.Proto = strings.ReplaceAll(m[1], ":", "-"), m[2]
		} else {
			r.Service = to
		}
		key := strings.Join([]string{r.Port, r.Proto, r.Service, r.Action, r.From}, "|")
		if seen[key] {
			continue
		}
		seen[key] = true
		r.Managed = r.Port != "" && !strings.Contains(r.Port, ",") && r.Action == "allow" && r.From == "anywhere"
		rules = append(rules, r)
	}
	return active, rules
}

func (u *ufw) Status(ctx context.Context) (*Status, error) {
	out, err := u.run(ctx, "ufw", "status")
	if err != nil {
		return nil, err
	}
	active, rules := parseUFW(out)
	markProtected(rules, u.protected)
	return &Status{Backend: "ufw", Active: active, Rules: rules, Protected: u.protected}, nil
}

func (u *ufw) spec(port, proto string) (string, error) {
	lo, hi, err := normalizePort(port)
	if err != nil {
		return "", err
	}
	if err := validProto(proto); err != nil {
		return "", err
	}
	return portText(lo, hi, ":") + "/" + proto, nil
}

func (u *ufw) Allow(ctx context.Context, port, proto string) error {
	spec, err := u.spec(port, proto)
	if err != nil {
		return err
	}
	_, err = u.run(ctx, "ufw", "allow", spec)
	return err
}

func (u *ufw) Remove(ctx context.Context, port, proto string) error {
	lo, hi, err := normalizePort(port)
	if err != nil {
		return err
	}
	if touchesProtected(u.protected, lo, hi) {
		return inputf("port %s is needed to reach this server (SSH or this panel); closing it from here could lock you out", port)
	}
	spec, err := u.spec(port, proto)
	if err != nil {
		return err
	}
	_, err = u.run(ctx, "ufw", "--force", "delete", "allow", spec)
	return err
}

// Enable opens the protected ports first: turning ufw on without an SSH rule
// cuts off the session you are using.
func (u *ufw) Enable(ctx context.Context) (string, error) {
	for _, p := range u.protected {
		if _, err := u.run(ctx, "ufw", "allow", p+"/tcp"); err != nil {
			return "", err
		}
	}
	if _, err := u.run(ctx, "ufw", "--force", "enable"); err != nil {
		return "", err
	}
	return "Firewall enabled. Ports " + strings.Join(u.protected, ", ") + " were opened first so you stay connected.", nil
}

func (u *ufw) Disable(ctx context.Context) error {
	_, err := u.run(ctx, "ufw", "disable")
	return err
}
