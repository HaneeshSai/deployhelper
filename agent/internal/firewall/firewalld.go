package firewall

import (
	"context"
	"strings"
)

type firewalld struct {
	run       Exec
	protected []string
}

func (f *firewalld) Name() string { return "firewalld" }

func (f *firewalld) active(ctx context.Context) bool {
	out, err := f.run(ctx, "firewall-cmd", "--state")
	return err == nil && strings.TrimSpace(out) == "running"
}

func (f *firewalld) Status(ctx context.Context) (*Status, error) {
	st := &Status{Backend: "firewalld", Protected: f.protected, Rules: []Rule{}}
	if !f.active(ctx) {
		return st, nil
	}
	st.Active = true

	ports, err := f.run(ctx, "firewall-cmd", "--permanent", "--list-ports")
	if err != nil {
		return nil, err
	}
	for _, tok := range strings.Fields(ports) {
		p, proto, _ := strings.Cut(tok, "/")
		st.Rules = append(st.Rules, Rule{Port: p, Proto: proto, Action: "allow", From: "anywhere", Managed: true})
	}
	services, err := f.run(ctx, "firewall-cmd", "--permanent", "--list-services")
	if err != nil {
		return nil, err
	}
	for _, svc := range strings.Fields(services) {
		st.Rules = append(st.Rules, Rule{Service: svc, Action: "allow", From: "anywhere", Protected: svc == "ssh"})
	}
	markProtected(st.Rules, f.protected)
	return st, nil
}

func (f *firewalld) spec(port, proto string) (string, error) {
	lo, hi, err := normalizePort(port)
	if err != nil {
		return "", err
	}
	if err := validProto(proto); err != nil {
		return "", err
	}
	return portText(lo, hi, "-") + "/" + proto, nil
}

func (f *firewalld) change(ctx context.Context, flag, spec string) error {
	if _, err := f.run(ctx, "firewall-cmd", "--permanent", flag+"="+spec); err != nil {
		return err
	}
	_, err := f.run(ctx, "firewall-cmd", "--reload")
	return err
}

func (f *firewalld) Allow(ctx context.Context, port, proto string) error {
	spec, err := f.spec(port, proto)
	if err != nil {
		return err
	}
	return f.change(ctx, "--add-port", spec)
}

func (f *firewalld) Remove(ctx context.Context, port, proto string) error {
	lo, hi, err := normalizePort(port)
	if err != nil {
		return err
	}
	if touchesProtected(f.protected, lo, hi) {
		return inputf("port %s is needed to reach this server (SSH or this panel); closing it from here could lock you out", port)
	}
	spec, err := f.spec(port, proto)
	if err != nil {
		return err
	}
	return f.change(ctx, "--remove-port", spec)
}

func (f *firewalld) Enable(ctx context.Context) (string, error) {
	// ssh is allowed by default, but make sure, and open this panel's port too.
	if _, err := f.run(ctx, "systemctl", "enable", "--now", "firewalld"); err != nil {
		return "", err
	}
	if _, err := f.run(ctx, "firewall-cmd", "--permanent", "--add-service=ssh"); err != nil {
		return "", err
	}
	for _, p := range f.protected {
		if p == "22" {
			continue
		}
		if _, err := f.run(ctx, "firewall-cmd", "--permanent", "--add-port="+p+"/tcp"); err != nil {
			return "", err
		}
	}
	if _, err := f.run(ctx, "firewall-cmd", "--reload"); err != nil {
		return "", err
	}
	return "Firewall enabled. SSH and this panel's port were allowed first so you stay connected.", nil
}

func (f *firewalld) Disable(ctx context.Context) error {
	_, err := f.run(ctx, "systemctl", "disable", "--now", "firewalld")
	return err
}
