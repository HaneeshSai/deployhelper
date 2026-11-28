package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"time"

	"deployhelper/agent/internal/firewall"
	"deployhelper/agent/internal/privileged"
)

var sshdPortRe = regexp.MustCompile(`(?mi)^\s*Port\s+(\d{1,5})\s*$`)

// sshPorts finds where sshd listens, from the running listeners and its
// config, so the firewall never cuts that port off. It falls back to 22.
func sshPorts(ctx context.Context) []int {
	set := map[int]bool{}
	if ports, err := firewall.Listening(ctx); err == nil {
		for _, p := range ports {
			if p.Proto == "tcp" && (p.Process == "sshd" || p.Process == "ssh") {
				set[p.Port] = true
			}
		}
	}
	if b, err := os.ReadFile("/etc/ssh/sshd_config"); err == nil {
		for _, m := range sshdPortRe.FindAllStringSubmatch(string(b), -1) {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && n < 65536 {
				set[n] = true
			}
		}
	}
	if len(set) == 0 {
		set[22] = true
	}
	out := make([]int, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Ints(out)
	return out
}

// protectedPorts are the ports that must stay reachable: SSH and this panel.
func (s *Server) protectedPorts(ctx context.Context) []int {
	ports := sshPorts(ctx)
	if s.Cfg.AgentPort > 0 {
		ports = append(ports, s.Cfg.AgentPort)
	}
	return ports
}

func writeFirewallErr(w http.ResponseWriter, err error) {
	var ie *firewall.InputError
	switch {
	case errors.Is(err, privileged.ErrBadPassword):
		writeErr(w, http.StatusForbidden, err)
	case errors.As(err, &ie):
		writeErr(w, http.StatusBadRequest, ie)
	case errors.Is(err, privileged.ErrNeedsRoot):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "needs_root"})
	default:
		writeErr(w, http.StatusBadGateway, err)
	}
}

type fwRequest struct {
	Port         string `json:"port"`
	Proto        string `json:"proto"` // tcp | udp | both
	SudoPassword string `json:"sudoPassword"`
}

// firewallFor resolves the firewall backend after checking privileges. It has
// already written the response when ok is false.
func (s *Server) firewallFor(w http.ResponseWriter, r *http.Request, sudoPassword string) (firewall.Backend, bool) {
	preferred := ""
	if d, ok := s.selectedDistro(); ok {
		preferred = d.Firewall
	}
	kind := firewall.Detect(preferred)
	if kind == "" {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "no firewall is installed; install one from the System page first",
			"code":  "not_installed",
		})
		return nil, false
	}
	pw, ok := s.sudoCheck(w, r, sudoPassword)
	if !ok {
		return nil, false
	}
	b, err := firewall.New(kind, firewall.NewExec(pw), s.protectedPorts(r.Context()))
	if err != nil {
		writeFirewallErr(w, err)
		return nil, false
	}
	return b, true
}

type portEntry struct {
	firewall.ListeningPort
	App       string `json:"app,omitempty"`
	Protected bool   `json:"protected"`
}

// handleFirewallPorts lists what is listening. It needs no privileges.
func (s *Server) handleFirewallPorts(w http.ResponseWriter, r *http.Request) {
	ports, err := firewall.Listening(r.Context())
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, errors.New("could not list listening ports (is `ss` installed?)"))
		return
	}
	apps, _ := s.DB.ListApps()
	appByPort := map[int]string{}
	for _, a := range apps {
		if a.Port > 0 {
			appByPort[a.Port] = a.Name
		}
	}
	protected := map[int]bool{}
	for _, p := range s.protectedPorts(r.Context()) {
		protected[p] = true
	}
	out := make([]portEntry, 0, len(ports))
	for _, p := range ports {
		e := portEntry{ListeningPort: p, App: appByPort[p.Port]}
		if e.Process == "deployhelper" || (s.Cfg.AgentPort > 0 && p.Port == s.Cfg.AgentPort) {
			e.App = "deployhelper panel"
		}
		e.Protected = p.Proto == "tcp" && protected[p.Port]
		out = append(out, e)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleFirewallStatus(w http.ResponseWriter, r *http.Request) {
	var req fwRequest
	if !decode(w, r, &req) {
		return
	}
	if !firewallInstalled(s) {
		writeJSON(w, http.StatusOK, map[string]any{"installed": false})
		return
	}
	b, ok := s.firewallFor(w, r, req.SudoPassword)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	st, err := b.Status(ctx)
	if err != nil {
		writeFirewallErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"installed": true, "backend": st.Backend, "active": st.Active, "rules": st.Rules, "protected": st.Protected,
	})
}

func firewallInstalled(s *Server) bool {
	preferred := ""
	if d, ok := s.selectedDistro(); ok {
		preferred = d.Firewall
	}
	return firewall.Detect(preferred) != ""
}

func protoList(p string) []string {
	if p == "both" {
		return []string{"tcp", "udp"}
	}
	return []string{p}
}

func (s *Server) handleFirewallAllow(w http.ResponseWriter, r *http.Request) {
	var req fwRequest
	if !decode(w, r, &req) {
		return
	}
	b, ok := s.firewallFor(w, r, req.SudoPassword)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	for _, proto := range protoList(req.Proto) {
		if err := b.Allow(ctx, req.Port, proto); err != nil {
			writeFirewallErr(w, err)
			return
		}
	}
	s.audit(r, "opened port "+req.Port+"/"+req.Proto)
	writeJSON(w, http.StatusOK, map[string]string{"status": "opened"})
}

func (s *Server) handleFirewallRemove(w http.ResponseWriter, r *http.Request) {
	var req fwRequest
	if !decode(w, r, &req) {
		return
	}
	b, ok := s.firewallFor(w, r, req.SudoPassword)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	for _, proto := range protoList(req.Proto) {
		if err := b.Remove(ctx, req.Port, proto); err != nil {
			writeFirewallErr(w, err)
			return
		}
	}
	s.audit(r, "closed port "+req.Port+"/"+req.Proto)
	writeJSON(w, http.StatusOK, map[string]string{"status": "closed"})
}

func (s *Server) handleFirewallEnable(w http.ResponseWriter, r *http.Request) {
	var req fwRequest
	if !decode(w, r, &req) {
		return
	}
	b, ok := s.firewallFor(w, r, req.SudoPassword)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	msg, err := b.Enable(ctx)
	if err != nil {
		writeFirewallErr(w, err)
		return
	}
	s.audit(r, "enabled the firewall")
	writeJSON(w, http.StatusOK, map[string]string{"message": msg})
}

func (s *Server) handleFirewallDisable(w http.ResponseWriter, r *http.Request) {
	var req fwRequest
	if !decode(w, r, &req) {
		return
	}
	b, ok := s.firewallFor(w, r, req.SudoPassword)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := b.Disable(ctx); err != nil {
		writeFirewallErr(w, err)
		return
	}
	s.audit(r, "disabled the firewall")
	writeJSON(w, http.StatusOK, map[string]string{"status": "disabled"})
}
