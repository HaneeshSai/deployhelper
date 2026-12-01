package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"deployhelper/agent/internal/caddycfg"
	"deployhelper/agent/internal/firewall"
	"deployhelper/agent/internal/services"
	"deployhelper/agent/internal/sitescan"
)

// The Sites section of the Apps page. Sites are read from the real Caddyfile:
// for each one that serves files, the project behind it (build folder, the git
// repository and its GitHub address, branch, last update, what it is built with);
// for each one that proxies to a port, the program and systemd service listening
// there. Nothing is changed.

type siteUpstream struct {
	Target   string `json:"target"` // as written in the Caddyfile
	Port     int    `json:"port"`
	Local    bool   `json:"local"` // on this machine; only those can be matched to a service
	Found    bool   `json:"found"` // something is listening on that port
	Process  string `json:"process"`
	Unit     string `json:"unit"`
	UserUnit string `json:"userUnit"`
	Docker   bool   `json:"docker"`
	Public   bool   `json:"public"`

	// For a backend that runs as a system service: how the service is set up and the
	// project in its working folder, which is what auto-deploy needs.
	Service *siteService      `json:"service,omitempty"`
	Project *sitescan.Project `json:"project,omitempty"`
	// Adopted is the app that already deploys this service, if any.
	App   string `json:"app,omitempty"`
	AppID string `json:"appId,omitempty"`
}

type siteService struct {
	Unit             string `json:"unit"`
	Description      string `json:"description"`
	WorkingDirectory string `json:"workingDirectory"`
	ExecStart        string `json:"execStart"`
	User             string `json:"user"`
	Active           string `json:"active"`
}

type discoveredSite struct {
	Addresses []string           `json:"addresses"`
	Kind      string             `json:"kind"` // frontend | backend | frontend+backend | redirect | other
	Managed   bool               `json:"managed"`
	App       string             `json:"app,omitempty"`
	AppID     string             `json:"appId,omitempty"`
	Features  []string           `json:"features"`
	Projects  []sitescan.Project `json:"projects"`
	Upstreams []siteUpstream     `json:"upstreams"`
	Redirects []string           `json:"redirects"`
}

type sitesScan struct {
	Installed bool             `json:"installed"`
	Running   bool             `json:"running"`
	Path      string           `json:"path"`
	Exists    bool             `json:"exists"`
	Problem   string           `json:"problem,omitempty"`
	Sites     []discoveredSite `json:"sites"`
}

func isLocalHost(host string) bool {
	switch strings.Trim(host, "[]") {
	case "", "localhost", "127.0.0.1", "::1", "0.0.0.0":
		return true
	}
	return false
}

// upstreamHost is the host part of "localhost:3000", "http://127.0.0.1:3000" or ":3000".
func upstreamHost(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "http://"), "https://")
	if i := strings.IndexAny(u, "/"); i >= 0 {
		u = u[:i]
	}
	if i := strings.LastIndex(u, ":"); i >= 0 {
		return u[:i]
	}
	return u
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func (s *Server) handleSitesScan(w http.ResponseWriter, r *http.Request) {
	req, ok := readCaddyReq(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	scan, err := s.scanCaddy(ctx, req.SudoPassword)
	if err != nil {
		s.caddyErr(w, err)
		return
	}
	apps, _ := s.DB.ListApps()
	listening, _ := firewall.Listening(ctx)

	out := sitesScan{Installed: scan.Installed, Running: scan.Running, Path: scan.Path, Exists: scan.Exists, Problem: scan.Problem, Sites: []discoveredSite{}}
	for _, cs := range scan.Sites {
		if cs.Kind != caddycfg.KindSite || len(out.Sites) >= 300 {
			continue
		}
		site := discoveredSite{
			Addresses: cs.Addresses, Managed: cs.Managed, App: cs.App, AppID: cs.AppID,
			Features: orEmpty(cs.Features), Redirects: orEmpty(cs.Redirects), Projects: []sitescan.Project{}, Upstreams: []siteUpstream{},
		}
		for _, root := range uniq(cs.Roots) {
			site.Projects = append(site.Projects, sitescan.Inspect(root))
		}
		for _, target := range cs.Upstreams {
			up := siteUpstream{Target: target, Port: portOf(target), Local: isLocalHost(upstreamHost(target))}
			if up.Local && up.Port > 0 {
				if l, found := sitescan.ListenerFor(listening, up.Port); found {
					up.Found, up.Process, up.Unit, up.UserUnit, up.Docker, up.Public = true, l.Process, l.Unit, l.UserUnit, l.Docker, l.Public
				}
				if up.Unit != "" {
					if d, err := services.Get(ctx, up.Unit); err == nil {
						up.Service = &siteService{Unit: d.Unit, Description: d.Description, WorkingDirectory: d.WorkingDirectory, ExecStart: d.ExecStart, User: d.User, Active: d.Active}
						if d.WorkingDirectory != "" {
							p := sitescan.Inspect(d.WorkingDirectory)
							up.Project = &p
						}
						for _, a := range apps {
							if a.ServiceUnit() == up.Unit && !a.OwnsItsUnit() {
								up.App, up.AppID = a.Name, a.ID
							}
						}
					}
				}
			}
			site.Upstreams = append(site.Upstreams, up)
		}
		switch {
		case len(site.Projects) > 0 && len(site.Upstreams) > 0:
			site.Kind = "frontend+backend"
		case len(site.Projects) > 0:
			site.Kind = "frontend"
		case len(site.Upstreams) > 0:
			site.Kind = "backend"
		case len(site.Redirects) > 0:
			site.Kind = "redirect"
		default:
			site.Kind = "other"
		}
		out.Sites = append(out.Sites, site)
	}
	writeJSON(w, http.StatusOK, out)
}

func orEmpty(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
