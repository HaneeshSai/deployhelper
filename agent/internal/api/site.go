package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"deployhelper/agent/internal/caddycfg"
	"deployhelper/agent/internal/checks"
	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/metrics"
	"deployhelper/agent/internal/privileged"
)

var staticDirRe = regexp.MustCompile(`^[A-Za-z0-9._@+/-]+$`)

// cleanStaticDir validates the folder of built files, relative to the checkout.
func cleanStaticDir(d string) (string, bool) {
	d = strings.Trim(strings.TrimSpace(d), "/")
	if d == "" || !staticDirRe.MatchString(d) || strings.Contains(d, "..") {
		return "", false
	}
	return d, true
}

// expandedDomains lists every host the site answers to, including www. twins.
func expandedDomains(c db.SiteConfig) []string {
	out := []string{}
	for _, d := range c.Domains {
		out = append(out, d)
		if c.WWW && !strings.HasPrefix(d, "www.") {
			out = append(out, "www."+d)
		}
	}
	return out
}

// normalizeSite checks a submitted site config and returns it in canonical form.
func normalizeSite(a *db.App, in db.SiteConfig, all []db.App) (db.SiteConfig, error) {
	out := db.SiteConfig{Domains: []string{}}
	if in.Mode == "" {
		return out, nil
	}
	switch in.Mode {
	case caddycfg.ModeProxy, caddycfg.ModeStatic, caddycfg.ModeCombined:
	default:
		return out, errors.New("choose how this app is published")
	}
	out.Mode, out.WWW, out.SPA = in.Mode, in.WWW, in.SPA

	seen := map[string]bool{}
	for _, d := range in.Domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if in.WWW {
			d = strings.TrimPrefix(d, "www.")
		}
		if d == "" || seen[d] {
			continue
		}
		if !caddycfg.ValidDomain(d) {
			return out, fmt.Errorf("%q isn't a valid domain; use lowercase names like app.example.com", d)
		}
		seen[d] = true
		out.Domains = append(out.Domains, d)
	}
	if len(out.Domains) == 0 {
		return out, errors.New("add at least one domain")
	}

	// A host can only belong to one app.
	mine := map[string]bool{}
	for _, d := range expandedDomains(out) {
		mine[d] = true
	}
	for _, other := range all {
		if other.ID == a.ID || other.Site.Mode == "" {
			continue
		}
		for _, d := range expandedDomains(other.Site) {
			if mine[d] {
				return out, fmt.Errorf("%s is already used by the app %q", d, other.Name)
			}
		}
	}

	switch in.Mode {
	case caddycfg.ModeProxy:
		if a.Port < 1 {
			return out, errors.New("this app has no port set; a backend needs the port it listens on")
		}
	case caddycfg.ModeStatic, caddycfg.ModeCombined:
		dir, ok := cleanStaticDir(in.StaticDir)
		if !ok {
			return out, errors.New("enter the folder the build produces, relative to the repository, for example dist")
		}
		out.StaticDir = dir
		if in.Mode == caddycfg.ModeCombined {
			out.APIPrefix = strings.TrimSpace(in.APIPrefix)
			if out.APIPrefix == "" {
				out.APIPrefix = "/api"
			}
			if !caddycfg.ValidPrefix(out.APIPrefix) {
				return out, errors.New("the API path must look like /api")
			}
			switch {
			case in.APIApp != "":
				var target *db.App
				for i := range all {
					if all[i].ID == in.APIApp {
						target = &all[i]
					}
				}
				if target == nil {
					return out, errors.New("the chosen API backend app no longer exists")
				}
				if target.Port < 1 {
					return out, fmt.Errorf("the app %q has no port set", target.Name)
				}
				out.APIApp = in.APIApp
			case in.APIPort >= 1 && in.APIPort <= 65535:
				out.APIPort = in.APIPort
			default:
				return out, errors.New("choose which backend serves the API, or enter its port")
			}
		}
	}
	return out, nil
}

// siteFor turns an app's saved config into a Caddy site, resolving the API
// backend's current port.
func siteFor(a *db.App, byID map[string]db.App) (caddycfg.Site, error) {
	c := a.Site
	cs := caddycfg.Site{App: a.Name, Domains: expandedDomains(c), Mode: c.Mode, SPA: c.SPA}
	switch c.Mode {
	case caddycfg.ModeProxy:
		cs.Port = a.Port
	case caddycfg.ModeStatic, caddycfg.ModeCombined:
		cs.Root = filepath.Join(a.Workdir, c.StaticDir)
		cs.HideSecrets = cs.Root == filepath.Clean(a.Workdir)
		if c.Mode == caddycfg.ModeCombined {
			cs.APIPrefix, cs.APIPort = c.APIPrefix, c.APIPort
			if c.APIApp != "" {
				t, ok := byID[c.APIApp]
				if !ok {
					return cs, fmt.Errorf("%s: its API backend app was deleted; choose a new one", a.Name)
				}
				cs.APIPort = t.Port
			}
		}
	}
	return cs, nil
}

func (s *Server) caddySites(skipID string) ([]caddycfg.Site, error) {
	apps, err := s.DB.ListApps()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]db.App, len(apps))
	for _, a := range apps {
		byID[a.ID] = a
	}
	var out []caddycfg.Site
	for i := range apps {
		if apps[i].ID == skipID || apps[i].Site.Mode == "" {
			continue
		}
		cs, err := siteFor(&apps[i], byID)
		if err != nil {
			return nil, err
		}
		out = append(out, cs)
	}
	wh, err := s.webhookSite()
	if err != nil {
		return nil, err
	}
	if wh != nil {
		out = append(out, *wh)
	}
	con, err := s.consoleSite()
	if err != nil {
		return nil, err
	}
	if con != nil {
		out = append(out, *con)
	}
	return out, nil
}

// The two domains that belong to the panel itself rather than to an app.
const (
	webhookDomainKey = "webhook_domain"
	consoleDomainKey = "console_domain"
)

// webhookSite is the Caddy site that sends GitHub's calls to this agent, if a
// domain for it has been set on the System page. It forwards only /webhooks/*
// and answers 404 to everything else, so giving a git host a domain never
// exposes the console (which, with the password login, is no longer protected
// by a Host check).
func (s *Server) webhookSite() (*caddycfg.Site, error) {
	domain, err := s.DB.GetSetting(webhookDomainKey)
	if err != nil || domain == "" {
		return nil, err
	}
	return &caddycfg.Site{App: "deployhelper-webhooks", Domains: []string{domain}, Mode: caddycfg.ModeWebhook, Port: s.Cfg.AgentPort}, nil
}

// consoleSite is the Caddy site that puts the console itself on a domain of its
// own, with HTTPS from Caddy. The agent keeps listening on loopback only; the
// password login is what lets people in.
func (s *Server) consoleSite() (*caddycfg.Site, error) {
	domain, err := s.DB.GetSetting(consoleDomainKey)
	if err != nil || domain == "" {
		return nil, err
	}
	return &caddycfg.Site{App: "deployhelper-console", Domains: []string{domain}, Mode: caddycfg.ModeProxy, Port: s.Cfg.AgentPort}, nil
}

// domainError carries the HTTP status a failed domain change should be answered with.
type domainError struct {
	code int
	err  error
}

func (e domainError) Error() string { return e.err.Error() }
func (e domainError) Unwrap() error { return e.err }

func otherDomainKey(key string) string {
	if key == webhookDomainKey {
		return consoleDomainKey
	}
	return webhookDomainKey
}

// SetDomain gives the panel (key consoleDomainKey) or its webhook receiver
// (webhookDomainKey) a domain, or clears it when domain is empty, and applies the
// change to Caddy. If Caddy refuses, the old value is put back so the database
// and the Caddyfile never disagree. pw is the sudo password when the agent isn't
// root. It is the one place both the System page and `deployhelperd domain` use.
func (s *Server) SetDomain(ctx context.Context, key, domain, pw string) error {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain != "" {
		if !caddycfg.ValidDomain(domain) {
			return domainError{http.StatusBadRequest, errors.New("that isn't a valid domain; use a lowercase name like devops.example.com")}
		}
		owner, err := s.domainOwner(domain, "")
		if err != nil {
			return domainError{http.StatusInternalServerError, err}
		}
		if owner != "" {
			return domainError{http.StatusConflict, fmt.Errorf("%s is already published by the app %q", domain, owner)}
		}
		if other, _ := s.DB.GetSetting(otherDomainKey(key)); other == domain {
			return domainError{http.StatusConflict, fmt.Errorf("%s is already used for the %s", domain, map[string]string{webhookDomainKey: "webhook receiver", consoleDomainKey: "console"}[otherDomainKey(key)])}
		}
	}
	old, err := s.DB.GetSetting(key)
	if err != nil {
		return domainError{http.StatusInternalServerError, err}
	}
	if domain == old {
		return nil
	}
	if err := s.DB.SetSetting(key, domain); err != nil {
		return domainError{http.StatusInternalServerError, err}
	}
	if _, err := s.applyCaddy(ctx, pw, ""); err != nil {
		_ = s.DB.SetSetting(key, old) // keep the database and Caddyfile in step
		if errors.Is(err, privileged.ErrBadPassword) || errors.Is(err, privileged.ErrNeedsRoot) {
			return err
		}
		return domainError{http.StatusBadRequest, fmt.Errorf("Caddy refused that domain, so nothing was changed: %w", err)}
	}
	return nil
}

// Domain returns the current value of a panel domain setting.
func (s *Server) Domain(key string) (string, error) { return s.DB.GetSetting(key) }

// Exported names for the settings, for the command line.
const (
	WebhookDomain = webhookDomainKey
	ConsoleDomain = consoleDomainKey
)

// ---- webhook domain (System page) ----

func (s *Server) handleGetWebhookDomain(w http.ResponseWriter, r *http.Request) {
	s.getDomain(w, webhookDomainKey)
}

func (s *Server) handleSetWebhookDomain(w http.ResponseWriter, r *http.Request) {
	s.putDomain(w, r, webhookDomainKey, "webhook")
}

// handleGetConsoleDomain / handleSetConsoleDomain put the console itself on a
// domain of its own (HTTPS by Caddy).
func (s *Server) handleGetConsoleDomain(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"serverIps": s.IPs.IPs(r.Context())}
	domain, err := s.DB.GetSetting(consoleDomainKey)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out["domain"] = domain
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSetConsoleDomain(w http.ResponseWriter, r *http.Request) {
	s.putDomain(w, r, consoleDomainKey, "console")
}

func (s *Server) getDomain(w http.ResponseWriter, key string) {
	domain, err := s.DB.GetSetting(key)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"domain": domain})
}

type setDomainReq struct {
	Domain       string `json:"domain"`
	SudoPassword string `json:"sudoPassword"`
}

// putDomain points a domain at this agent: for the webhook receiver so GitHub
// (or GitLab, etc.) can reach /webhooks/* without opening the panel, or for the
// console itself. An empty domain clears it, taking the site back out of Caddy.
func (s *Server) putDomain(w http.ResponseWriter, r *http.Request, key, label string) {
	var req setDomainReq
	if !decode(w, r, &req) {
		return
	}
	domain := strings.ToLower(strings.TrimSpace(req.Domain))
	if old, err := s.DB.GetSetting(key); err == nil && old == domain {
		writeJSON(w, http.StatusOK, map[string]string{"domain": domain})
		return
	}
	pw, ok := s.sudoCheck(w, r, req.SudoPassword)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if err := s.SetDomain(ctx, key, domain, pw); err != nil {
		var de domainError
		switch {
		case errors.As(err, &de):
			writeErr(w, de.code, err)
		case errors.Is(err, privileged.ErrBadPassword):
			writeErr(w, http.StatusForbidden, err)
		default:
			writeErr(w, http.StatusBadRequest, err)
		}
		return
	}
	shown := domain
	if shown == "" {
		shown = "(none)"
	}
	s.audit(r, "set the "+label+" domain to "+shown)
	writeJSON(w, http.StatusOK, map[string]string{"domain": domain})
}

// domainOwner returns the app name that already publishes domain (ignoring
// exceptApp), or "" if it's free.
func (s *Server) domainOwner(domain, exceptApp string) (string, error) {
	apps, err := s.DB.ListApps()
	if err != nil {
		return "", err
	}
	for _, a := range apps {
		if a.ID == exceptApp {
			continue
		}
		for _, d := range expandedDomains(a.Site) {
			if d == domain {
				return a.Name, nil
			}
		}
	}
	return "", nil
}

// applyCaddy rewrites the managed section of the Caddyfile from every app's
// saved site (optionally leaving one app out) and reloads Caddy.
func (s *Server) applyCaddy(ctx context.Context, sudoPassword, skipID string) (*caddycfg.Result, error) {
	// Serialised with edits made on the Caddy page, so neither overwrites the other.
	s.caddyMu.Lock()
	defer s.caddyMu.Unlock()
	sites, err := s.caddySites(skipID)
	if err != nil {
		return nil, err
	}
	managed, err := caddycfg.Render(sites)
	if err != nil {
		return nil, err
	}
	return caddycfg.Apply(ctx, caddycfg.Options{
		Path: s.Cfg.CaddyfilePath, BackupDir: s.Paths.Backups(), TempDir: s.Paths.Tmp(), SudoPassword: sudoPassword,
	}, managed)
}

type siteInfo struct {
	Site           db.SiteConfig    `json:"site"`
	Domains        []string         `json:"domains"`
	Preview        string           `json:"preview"`
	CaddyInstalled bool             `json:"caddyInstalled"`
	Caddyfile      string           `json:"caddyfile"`
	ServerIPs      []string         `json:"serverIps"`
	Applied        *caddycfg.Result `json:"applied,omitempty"`
}

func (s *Server) siteInfoFor(ctx context.Context, a *db.App) siteInfo {
	info := siteInfo{
		Site: a.Site, Domains: expandedDomains(a.Site), CaddyInstalled: caddycfg.Installed(),
		Caddyfile: s.Cfg.CaddyfilePath, ServerIPs: s.IPs.IPs(ctx),
	}
	if a.Site.Mode != "" {
		apps, _ := s.DB.ListApps()
		byID := map[string]db.App{}
		for _, o := range apps {
			byID[o.ID] = o
		}
		if cs, err := siteFor(a, byID); err == nil {
			info.Preview, _ = caddycfg.Block(cs)
		}
	}
	return info
}

func (s *Server) handleGetSite(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	writeJSON(w, http.StatusOK, s.siteInfoFor(r.Context(), a))
}

func (s *Server) handlePutSite(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	var req struct {
		Site         db.SiteConfig `json:"site"`
		SudoPassword string        `json:"sudoPassword"`
	}
	if !decode(w, r, &req) {
		return
	}
	all, err := s.DB.ListApps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	site, err := normalizeSite(a, req.Site, all)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	for key, what := range map[string]string{webhookDomainKey: "the webhook receiver", consoleDomainKey: "the console"} {
		reserved, err := s.DB.GetSetting(key)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if reserved == "" {
			continue
		}
		for _, d := range expandedDomains(site) {
			if d == reserved {
				writeErr(w, http.StatusConflict, fmt.Errorf("%s is reserved for %s (System page)", d, what))
				return
			}
		}
	}

	old := a.Site
	if old.Mode == "" && site.Mode == "" {
		writeJSON(w, http.StatusOK, s.siteInfoFor(r.Context(), a))
		return
	}
	pw, ok := s.sudoCheck(w, r, req.SudoPassword)
	if !ok {
		return
	}

	if err := s.DB.SetAppSite(a.ID, site); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	res, err := s.applyCaddy(ctx, pw, "")
	if err != nil {
		// Caddy refused it (or the file couldn't be written): keep the old config.
		_ = s.DB.SetAppSite(a.ID, old)
		if errors.Is(err, privileged.ErrBadPassword) {
			writeErr(w, http.StatusForbidden, err)
		} else {
			writeErr(w, http.StatusBadRequest, err)
		}
		return
	}

	s.audit(r, "changed the site for "+a.Name+" ("+strings.Join(expandedDomains(site), ", ")+")")
	a, _ = s.DB.GetApp(a.ID)
	info := s.siteInfoFor(r.Context(), a)
	info.Applied = res
	writeJSON(w, http.StatusOK, info)
}

// ---- health checks ----

func (s *Server) handleChecks(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	var out []checks.Check
	showLogs := false
	add := func(c checks.Check, logsIfFail bool) {
		out = append(out, c)
		if logsIfFail && c.Status == checks.Fail {
			showLogs = true
		}
	}

	hasService := a.StartCmd != "" && a.Runtime != "static"
	if hasService {
		st := s.Units.Read(ctx, a.ServiceUnit())
		add(checks.Service(st.State, st.SubState), true)
		if a.Port > 0 {
			c := s.Checker.Port(ctx, a.Port, fmt.Sprintf("App on port %d", a.Port))
			if v := strings.TrimSpace(a.Env["PORT"]); c.Status == checks.Fail && v != "" && v != fmt.Sprint(a.Port) && a.ProjectID == "" {
				c.Message += fmt.Sprintf(" Its environment variables set PORT=%s, so it listens there: remove PORT or set it to %d, then update the service.", v, a.Port)
			}
			add(c, true)
		}
	}
	c := a.Site
	if c.Mode == caddycfg.ModeStatic || c.Mode == caddycfg.ModeCombined {
		add(checks.StaticDir(filepath.Join(a.Workdir, c.StaticDir)), false)
	}
	if c.Mode == caddycfg.ModeCombined {
		port := c.APIPort
		label := fmt.Sprintf("API backend on port %d", port)
		if c.APIApp != "" {
			if t, err := s.DB.GetApp(c.APIApp); err == nil {
				port, label = t.Port, fmt.Sprintf("API backend %q on port %d", t.Name, t.Port)
			}
		}
		if port > 0 {
			add(s.Checker.Port(ctx, port, label), false)
		}
	}

	if c.Mode != "" {
		ips := s.IPs.IPs(ctx)
		domains := expandedDomains(c)
		results := make([][]checks.Check, len(domains))
		var wg sync.WaitGroup
		for i, d := range domains {
			wg.Add(1)
			go func(i int, d string) {
				defer wg.Done()
				dns := s.Checker.DNS(ctx, d, ips)
				results[i] = []checks.Check{dns}
				if dns.Status == checks.Fail {
					results[i] = append(results[i], checks.Check{ID: "https:" + d, Label: "https://" + d, Status: checks.Skip, Message: "Skipped until DNS points to this server."})
					return
				}
				results[i] = append(results[i], s.Checker.HTTPS(ctx, d))
			}(i, d)
		}
		wg.Wait()
		for _, rs := range results {
			out = append(out, rs...)
		}
	}
	if len(out) == 0 {
		out = append(out, checks.Check{ID: "none", Label: "Nothing to check", Status: checks.Skip, Message: "This app has no service and isn't published on a domain yet."})
	}

	writeJSON(w, http.StatusOK, map[string]any{"checks": out, "showLogs": showLogs, "serverIps": s.IPs.IPs(ctx)})
}

// ---- environment variables ----

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)

var reservedEnv = map[string]bool{"PATH": true, "HOME": true, "SHELL": true, "USER": true, "LD_PRELOAD": true, "LD_LIBRARY_PATH": true}

func validateEnv(env map[string]string) error {
	if len(env) > 200 {
		return errors.New("too many variables (200 max)")
	}
	for k, v := range env {
		switch {
		case !envKeyRe.MatchString(k):
			return fmt.Errorf("%q isn't a valid variable name (letters, digits and underscores, not starting with a digit)", k)
		case reservedEnv[k] || strings.HasPrefix(k, "GIT_") || strings.HasPrefix(k, "DEPLOYHELPER_"):
			return fmt.Errorf("%s is reserved and can't be set here", k)
		case strings.ContainsAny(v, "\n\r\x00"):
			return fmt.Errorf("the value of %s can't contain line breaks", k)
		case len(v) > 8192:
			return fmt.Errorf("the value of %s is too long", k)
		}
	}
	return nil
}

func envQuote(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return `"` + v + `"`
}

// writeEnvFile stores the app's runtime environment where only the owner (and
// systemd, as root) can read it. PORT is added when the app has a port and the
// user hasn't set one.
func (s *Server) writeEnvFile(a *db.App) error {
	keys := make([]string, 0, len(a.Env)+1)
	env := map[string]string{}
	for k, v := range a.Env {
		env[k] = v
	}
	// The app's port is the one Caddy and the health checks use. A project's backend always gets
	// it; an app on its own keeps a PORT it was given, as it always has.
	if _, ok := env["PORT"]; (!ok || a.ProjectID != "") && a.Port > 0 {
		env["PORT"] = fmt.Sprint(a.Port)
	}
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s=%s\n", k, envQuote(env[k]))
	}
	return writeFile0600(s.Paths.EnvFile(a.Name), []byte(b.String()))
}

// buildHeapMB is how big a Node heap a build may use on this machine: the
// memory plus swap, minus what the system, agent, Caddy and database need.
// Node's own default is about half of RAM, which on a small server is less
// than a normal frontend build needs and makes it abort.
func buildHeapMB(memBytes, swapBytes uint64) int {
	const reserveMB, minMB, maxMB = 400, 512, 4096
	mb := int((memBytes+swapBytes)/(1<<20)) - reserveMB
	return min(max(mb, minMB), maxMB)
}

// nodeOptionsFor adds a heap limit to NODE_OPTIONS unless the user already set
// one, in which case theirs wins.
func nodeOptionsFor(existing string, memBytes, swapBytes uint64) string {
	if memBytes == 0 || strings.Contains(existing, "max-old-space-size") {
		return existing
	}
	flag := fmt.Sprintf("--max-old-space-size=%d", buildHeapMB(memBytes, swapBytes))
	if strings.TrimSpace(existing) == "" {
		return flag
	}
	return existing + " " + flag
}

// deployEnv is the app's variables in KEY=VALUE form for the build/deploy
// process, so frontends can read things like VITE_API_URL while building. It
// also sizes Node's heap for this server, so a build doesn't die at the
// default limit while swap sits unused.
func deployEnv(a *db.App) []string {
	env := make(map[string]string, len(a.Env)+1)
	for k, v := range a.Env {
		env[k] = v
	}
	mem, swap := metrics.MemoryTotals()
	if opts := nodeOptionsFor(env["NODE_OPTIONS"], mem, swap); opts != "" {
		env["NODE_OPTIONS"] = opts
	}
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

func (s *Server) handleGetEnv(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"env": a.Env})
}

func (s *Server) handlePutEnv(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	var req struct {
		Env map[string]string `json:"env"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Env == nil {
		req.Env = map[string]string{}
	}
	if err := validateEnv(req.Env); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.DB.SetAppEnv(a.ID, req.Env); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	a.Env = req.Env
	if err := s.writeEnvFile(a); err != nil {
		log.Printf("write env file: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("saved, but could not write the service's environment file"))
		return
	}
	s.audit(r, "changed the environment variables of "+a.Name)
	writeJSON(w, http.StatusOK, map[string]any{"env": a.Env})
}

func writeFile0600(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// Create with 0600 from the start so the secrets are never briefly readable.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	_, err = f.Write(data)
	return err
}

// handleWebhookBase says which public address GitHub should call. The webhook-only domain is
// preferred (it forwards nothing but /webhooks/*); the console's own domain works too, because
// webhooks authenticate with their signature and need no sign-in. With neither set there is no
// address GitHub can reach.
func (s *Server) handleWebhookBase(w http.ResponseWriter, r *http.Request) {
	hook, err := s.DB.GetSetting(webhookDomainKey)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	console, _ := s.DB.GetSetting(consoleDomainKey)
	out := map[string]string{"url": "", "source": "", "webhookDomain": hook, "consoleDomain": console}
	switch {
	case hook != "":
		out["url"], out["source"] = "https://"+hook, "webhook-domain"
	case console != "":
		out["url"], out["source"] = "https://"+console, "console-domain"
	}
	writeJSON(w, http.StatusOK, out)
}
