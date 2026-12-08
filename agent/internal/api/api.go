// Package api wires up the HTTP + WebSocket surface the React UI talks to.
package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/bcrypt"

	"deployhelper/agent/internal/authdb"
	"deployhelper/agent/internal/checks"
	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
	"deployhelper/agent/internal/installer"
	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/metrics"
	"deployhelper/agent/internal/privileged"
	"deployhelper/agent/internal/runner"
	"deployhelper/agent/internal/services"
	"deployhelper/agent/internal/sysunit"
	"deployhelper/agent/internal/wsstream"
)

type Server struct {
	DB     *db.DB
	Auth   *authdb.Store
	Hub    *wsstream.Hub
	Runner *runner.Runner
	Cfg    Config
	Paths  layout.Paths
	Mux    *http.ServeMux
	// Handler is Mux wrapped in CORS and the session gate; serve this one.
	Handler http.Handler

	limiter     *rateLimiter
	sudoLimiter *rateLimiter
	// failIP and failAll count wrong owner passwords (and wrong setup codes);
	// hookFail counts webhook calls with a bad signature.
	failIP   *rateLimiter
	failAll  *rateLimiter
	hookFail *rateLimiter

	// One deploy per app at a time: appID -> job id of the running deploy.
	deployMu  sync.Mutex
	deploying map[string]string
	queued    map[string]bool // a deploy was asked for while one ran: run once more after it
	// Serialises every change to the Caddyfile, so an edit made on the Caddy page
	// and a site published from an app page can't overwrite each other.
	caddyMu   sync.Mutex
	dummyHash []byte
	termSlots chan struct{}
	logSlots  chan struct{}

	// Metrics is sampled in the background by main; Units reads systemd stats.
	Checker *checks.Checker
	IPs     *checks.IPDetector
	Metrics *metrics.Collector
	Units   *metrics.UnitReader
}

func New(database *db.DB, auth *authdb.Store, hub *wsstream.Hub, r *runner.Runner, cfg Config) (*Server, error) {
	dummy, err := bcrypt.GenerateFromPassword([]byte("deployhelper-dummy"), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	s := &Server{
		DB: database, Auth: auth, Hub: hub, Runner: r, Cfg: cfg, Paths: cfg.Paths,
		Mux:         http.NewServeMux(),
		limiter:     newRateLimiter(20, time.Minute),
		sudoLimiter: newRateLimiter(2, 15*time.Minute),
		failIP:      newRateLimiter(8, 15*time.Minute),
		failAll:     newRateLimiter(60, time.Hour),
		hookFail:    newRateLimiter(30, time.Minute),
		deploying:   map[string]string{},
		queued:      map[string]bool{},
		dummyHash:   dummy,
		termSlots:   make(chan struct{}, maxTerminals),
		logSlots:    make(chan struct{}, maxLogStreams),
		Checker:     checks.NewChecker(),
		IPs:         &checks.IPDetector{Override: cfg.PublicIP},
		Metrics:     metrics.NewCollector(),
		Units:       metrics.NewUnitReader(),
	}
	s.routes()
	s.Handler = WithHeaders(s.withCORS(s.withAuth(s.Mux)))
	if cfg.AuthDisabled && !cfg.AllowPublicNoAuth {
		s.Handler = s.withLoopbackHost(s.Handler)
	}
	return s, nil
}

func (s *Server) routes() {
	s.Mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	s.Mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	s.Mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	s.Mux.HandleFunc("GET /api/auth/me", s.handleMe)
	s.Mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	s.Mux.HandleFunc("POST /api/auth/setup", s.handleOwnerSetup)
	s.Mux.HandleFunc("POST /api/auth/password", s.handleOwnerPassword)

	s.Mux.HandleFunc("GET /api/system/status", s.handleSystemStatus)
	s.Mux.HandleFunc("GET /api/system/info", s.handleSystemInfo)
	s.Mux.HandleFunc("GET /api/system/distro", s.handleGetDistro)
	s.Mux.HandleFunc("PUT /api/system/distro", s.handleSetDistro)
	s.Mux.HandleFunc("POST /api/system/install/{tool}", s.handleSystemInstall)
	s.Mux.HandleFunc("POST /api/system/custom-tools", s.handleCreateCustomTool)
	s.Mux.HandleFunc("DELETE /api/system/custom-tools/{id}", s.handleDeleteCustomTool)
	s.Mux.HandleFunc("POST /api/system/custom-tools/{id}/install", s.handleInstallCustomTool)
	s.Mux.HandleFunc("GET /api/system/webhook-domain", s.handleGetWebhookDomain)
	s.Mux.HandleFunc("PUT /api/system/webhook-domain", s.handleSetWebhookDomain)
	s.Mux.HandleFunc("GET /api/system/webhook-base", s.handleWebhookBase)
	s.Mux.HandleFunc("GET /api/system/console-domain", s.handleGetConsoleDomain)
	s.Mux.HandleFunc("PUT /api/system/console-domain", s.handleSetConsoleDomain)

	s.Mux.HandleFunc("GET /api/terminal", s.handleTerminal)
	s.Mux.HandleFunc("GET /api/metrics", s.handleMetrics)
	s.Mux.HandleFunc("GET /api/firewall/ports", s.handleFirewallPorts)
	s.Mux.HandleFunc("POST /api/firewall/status", s.handleFirewallStatus)
	s.Mux.HandleFunc("POST /api/firewall/allow", s.handleFirewallAllow)
	s.Mux.HandleFunc("POST /api/firewall/remove", s.handleFirewallRemove)
	s.Mux.HandleFunc("POST /api/firewall/enable", s.handleFirewallEnable)
	s.Mux.HandleFunc("POST /api/firewall/disable", s.handleFirewallDisable)
	s.Mux.HandleFunc("POST /api/sites/scan", s.handleSitesScan)
	s.Mux.HandleFunc("POST /api/caddy/scan", s.handleCaddyScan)
	s.Mux.HandleFunc("POST /api/caddy/blocks/add", s.handleCaddyAddBlock)
	s.Mux.HandleFunc("POST /api/caddy/blocks/edit", s.handleCaddyEditBlock)
	s.Mux.HandleFunc("POST /api/caddy/blocks/delete", s.handleCaddyDeleteBlock)
	s.Mux.HandleFunc("POST /api/caddy/file", s.handleCaddySaveFile)
	s.Mux.HandleFunc("POST /api/caddy/validate", s.handleCaddyValidate)
	s.Mux.HandleFunc("POST /api/caddy/reload", s.handleCaddyReload)
	s.Mux.HandleFunc("GET /api/caddy/backups", s.handleCaddyBackups)
	s.Mux.HandleFunc("POST /api/caddy/restore", s.handleCaddyRestore)
	s.Mux.HandleFunc("GET /api/services", s.handleServicesList)
	s.Mux.HandleFunc("GET /api/services/{unit}", s.handleServiceGet)
	s.Mux.HandleFunc("POST /api/services/{unit}/{action}", s.handleUnitAction)
	s.Mux.HandleFunc("GET /api/logs/sources", s.handleLogSources)
	s.Mux.HandleFunc("GET /api/logs/stream", s.handleLogStream)
	s.Mux.HandleFunc("GET /api/databases/discover", s.handleDatabasesDiscover)
	s.Mux.HandleFunc("GET /api/system/apps-dir", s.handleGetAppsDir)
	s.Mux.HandleFunc("PUT /api/system/apps-dir", s.handleSetAppsDir)
	s.Mux.HandleFunc("GET /api/fs/dirs", s.handleFsDirs)
	s.Mux.HandleFunc("POST /api/fs/mkdir", s.handleFsMkdir)
	s.pgRoutes()

	s.Mux.HandleFunc("GET /api/apps", s.handleListApps)
	s.Mux.HandleFunc("POST /api/apps", s.handleCreateApp)
	s.Mux.HandleFunc("POST /api/apps/adopt-many", s.handleAdoptMany)
	s.Mux.HandleFunc("GET /api/apps/{id}", s.handleGetApp)
	s.Mux.HandleFunc("PUT /api/apps/{id}", s.handleUpdateApp)
	s.Mux.HandleFunc("DELETE /api/apps/{id}", s.handleDeleteApp)

	s.Mux.HandleFunc("GET /api/apps/{id}/access", s.handleGetAccess)
	s.Mux.HandleFunc("PUT /api/apps/{id}/access", s.handleSetAccess)
	s.Mux.HandleFunc("POST /api/apps/{id}/access/key", s.handleRegenerateKey)
	s.Mux.HandleFunc("POST /api/apps/{id}/access/test", s.handleTestAccess)
	s.Mux.HandleFunc("POST /api/access/probe", s.handleProbeAccess)

	s.Mux.HandleFunc("POST /api/apps/{id}/deploy", s.handleDeploy)
	s.Mux.HandleFunc("POST /api/apps/{id}/folder", s.handleMoveFolder)
	s.Mux.HandleFunc("POST /api/apps/{id}/systemd", s.handleWriteSystemd)
	s.Mux.HandleFunc("GET /api/apps/{id}/status", s.handleAppStatus)
	s.Mux.HandleFunc("POST /api/apps/{id}/service/{action}", s.handleServiceAction)
	s.Mux.HandleFunc("GET /api/apps/{id}/site", s.handleGetSite)
	s.Mux.HandleFunc("PUT /api/apps/{id}/site", s.handlePutSite)
	s.Mux.HandleFunc("POST /api/apps/{id}/checks", s.handleChecks)
	s.Mux.HandleFunc("GET /api/apps/{id}/env", s.handleGetEnv)
	s.Mux.HandleFunc("PUT /api/apps/{id}/env", s.handlePutEnv)
	s.Mux.HandleFunc("GET /api/apps/{id}/logs", s.handleDeployLogs)
	s.Mux.HandleFunc("GET /api/apps/{id}/webhook-log", s.handleWebhookLog)
	s.Mux.HandleFunc("GET /api/apps/{id}/journal", s.handleJournal)

	s.projectRoutes()

	s.Mux.HandleFunc("POST /webhooks/{id}", s.handleWebhook)

	s.Mux.HandleFunc("GET /ws", s.handleWS)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// ---- system ----

// selectedDistro returns the distro the user confirmed, if any.
func (s *Server) selectedDistro() (installer.Distro, bool) {
	id, err := s.DB.GetSetting("distro")
	if err != nil || id == "" {
		return installer.Distro{}, false
	}
	return installer.Lookup(id)
}

func (s *Server) handleGetDistro(w http.ResponseWriter, r *http.Request) {
	selected := ""
	if d, ok := s.selectedDistro(); ok {
		selected = d.ID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"selected": selected,
		"detected": installer.Detect(),
		"options":  installer.Distros,
		"root":     isRoot(),
	})
}

func (s *Server) handleSetDistro(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if _, ok := installer.Lookup(req.ID); !ok {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("unsupported distro %q", req.ID))
		return
	}
	if err := s.DB.SetSetting("distro", req.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"selected": req.ID})
}

func (s *Server) handleSystemStatus(w http.ResponseWriter, r *http.Request) {
	tools, err := s.allTools(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, tools)
}

// isRoot reports whether the agent can run package managers directly. On a
// server the installer runs it as root; on a dev machine it runs as your own
// user and privileged actions ask for a sudo password instead.
func isRoot() bool { return privileged.IsRoot() }

// sudoFor returns the sudo password to use for a privileged action, or ok=false
// after writing the response. As root no password is needed. Otherwise the
// request body must carry sudoPassword, which is checked up front so a typo is
// reported before a long job starts.
func (s *Server) sudoFor(w http.ResponseWriter, r *http.Request) (string, bool) {
	if isRoot() {
		return "", true
	}
	var req struct {
		SudoPassword string `json:"sudoPassword"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req) // the body may be empty
	return s.sudoCheck(w, r, req.SudoPassword)
}

// sudoCheck is sudoFor for handlers that already read the request body and so
// hold the password themselves.
func (s *Server) sudoCheck(w http.ResponseWriter, r *http.Request, password string) (string, bool) {
	if isRoot() {
		return "", true
	}
	if password == "" {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "this needs root; enter your sudo password to continue",
			"code":  "needs_root",
		})
		return "", false
	}
	// PAM lockouts (faillock) commonly trip after 3 wrong passwords and lock the
	// whole account, so stop at 2 wrong guesses per window.
	ip := clientIP(r)
	if s.sudoLimiter.exhausted(ip) {
		writeErr(w, http.StatusTooManyRequests, errors.New("two wrong sudo passwords in a row; waiting 15 minutes so your account doesn't get locked out"))
		return "", false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	switch err := privileged.Check(ctx, password); {
	case errors.Is(err, privileged.ErrBadPassword):
		s.sudoLimiter.allow(ip) // counts this failure
		writeErr(w, http.StatusForbidden, err)
		return "", false
	case err != nil:
		writeErr(w, http.StatusBadRequest, err)
		return "", false
	}
	return password, true
}

func (s *Server) handleSystemInstall(w http.ResponseWriter, r *http.Request) {
	distro, ok := s.selectedDistro()
	if !ok {
		writeErr(w, http.StatusConflict, fmt.Errorf("choose your distro before installing anything"))
		return
	}
	tool := r.PathValue("tool")
	script, ok := installer.ScriptFor(tool, distro)
	if !ok {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("unknown tool %q", tool))
		return
	}
	sudoPassword, ok := s.sudoFor(w, r)
	if !ok {
		return
	}
	s.audit(r, "installing "+tool)
	jobID := runner.NewJobID()
	go func() {
		res := s.Runner.RunScriptSudo(context.Background(), jobID, script, "/", nil, sudoPassword)
		log.Printf("install %s finished: code=%d err=%v", tool, res.Code, res.Err)
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"jobId": jobID})
}

// ---- apps ----

type createAppReq struct {
	Name         string            `json:"name"`
	RepoURL      string            `json:"repoUrl"`
	Branch       string            `json:"branch"`
	Runtime      string            `json:"runtime"`
	Workdir      string            `json:"workdir"`
	InstallCmd   string            `json:"installCmd"`
	BuildCmd     string            `json:"buildCmd"`
	StartCmd     string            `json:"startCmd"`
	Port         int               `json:"port"`
	Domain       string            `json:"domain"`
	Env          map[string]string `json:"env"`
	AccessMethod string            `json:"accessMethod"`
	AccessToken  string            `json:"accessToken"`
	AccessUser   string            `json:"accessUser"`

	// Adopt turns a site that is already on the server (a git checkout at Workdir,
	// served from BuildDir) into an app deployhelper deploys.
	Adopt    bool   `json:"adopt"`
	BuildDir string `json:"buildDir"`
	// ServiceUnit adopts a backend that already runs as this systemd service.
	ServiceUnit string `json:"serviceUnit"`
}

func (s *Server) handleCreateApp(w http.ResponseWriter, r *http.Request) {
	var req createAppReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	a, code, err := s.createApp(r.Context(), req)
	if err != nil {
		writeErr(w, code, err)
		return
	}
	s.audit(r, "created app "+a.Name)
	writeJSON(w, http.StatusCreated, a)
}

// createApp validates a request and creates the app. When it fails, the int is the
// HTTP status to answer with.
func (s *Server) createApp(ctx context.Context, req createAppReq) (*db.App, int, error) {
	req.Name = strings.TrimSpace(req.Name)
	if !layout.AppNameRe.MatchString(req.Name) {
		return nil, http.StatusBadRequest, errors.New("app names use lowercase letters, digits and hyphens (up to 40), for example my-api")
	}
	if req.Branch == "" {
		req.Branch = "main"
	}
	// A backend that already runs as its own service: its start command is whatever the
	// service runs. It is shown for reference; deployhelper never rewrites the service.
	if req.ServiceUnit != "" {
		if !req.Adopt {
			return nil, http.StatusBadRequest, errors.New("a service can only be added when adopting an existing project")
		}
		if !services.ValidUnit(req.ServiceUnit) {
			return nil, http.StatusBadRequest, fmt.Errorf("%q isn't a service name", req.ServiceUnit)
		}
		if prot, why := services.Protected(req.ServiceUnit); prot || strings.HasPrefix(req.ServiceUnit, "deployhelper-") {
			if why == "" {
				why = "deployhelper manages those itself"
			}
			return nil, http.StatusBadRequest, fmt.Errorf("%s can't be adopted: %s", req.ServiceUnit, why)
		}
		d, err := services.Get(ctx, req.ServiceUnit)
		if err != nil {
			return nil, http.StatusBadRequest, fmt.Errorf("there is no service called %s on this server", req.ServiceUnit)
		}
		if strings.TrimSpace(req.StartCmd) == "" {
			req.StartCmd = d.ExecStart
		}
		if strings.TrimSpace(req.StartCmd) == "" {
			req.StartCmd = "(runs as " + req.ServiceUnit + ")"
		}
		if req.Runtime == "" || req.Runtime == "static" {
			req.Runtime = "node"
		}
	}
	if err := checkSettings(req.Runtime, req.StartCmd, req.Branch, req.Port); err != nil {
		return nil, http.StatusBadRequest, err
	}
	if err := validateEnv(req.Env); err != nil {
		return nil, http.StatusBadRequest, err
	}
	method := gitauth.Method(req.AccessMethod)
	if method == "" {
		method = gitauth.None
	}
	if !method.Valid() {
		return nil, http.StatusBadRequest, errors.New("choose public, SSH deploy key or access token")
	}
	repo, err := gitauth.NormalizeRepoURL(method, req.RepoURL)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	token := strings.TrimSpace(req.AccessToken)
	if method == gitauth.Token && token == "" {
		return nil, http.StatusBadRequest, errors.New("enter an access token")
	}
	if method != gitauth.Token {
		token = ""
	}
	workdir, err := s.resolveWorkdir(req.Name, req.Workdir)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	if !req.Adopt && strings.TrimSpace(req.Workdir) != "" {
		if err := cloneTargetOK(workdir, req.Name); err != nil {
			return nil, http.StatusBadRequest, err
		}
	}
	if req.Env == nil {
		req.Env = map[string]string{}
	}
	var adoption *db.Adoption
	if req.Adopt {
		var aerr error
		if adoption, aerr = s.adoptionFor(ctx, workdir, req.Workdir, req.BuildDir, req.ServiceUnit, method); aerr != nil {
			var de domainError
			if errors.As(aerr, &de) {
				return nil, de.code, aerr
			}
			return nil, http.StatusBadRequest, aerr
		}
	}

	a := &db.App{
		ID:            uuid.NewString(),
		Name:          req.Name,
		RepoURL:       repo,
		Branch:        req.Branch,
		Runtime:       req.Runtime,
		Workdir:       workdir,
		InstallCmd:    req.InstallCmd,
		BuildCmd:      req.BuildCmd,
		StartCmd:      req.StartCmd,
		Port:          req.Port,
		Env:           req.Env,
		WebhookSecret: uuid.NewString(),
		AccessMethod:  string(method),
		AccessToken:   token,
		Adoption:      adoption,
	}
	if method == gitauth.Token {
		a.AccessUser = strings.TrimSpace(req.AccessUser)
	}

	if err := s.ensureAppFolders(a); err != nil {
		log.Printf("create app folders: %v", err)
		return nil, http.StatusInternalServerError, errors.New("could not create the app's folder " + workdir)
	}
	if method == gitauth.SSH {
		if _, err := gitauth.GenerateKey(s.Paths, a.ID, "deployhelper:"+a.Name); err != nil {
			log.Printf("generate deploy key: %v", err)
			return nil, http.StatusInternalServerError, errors.New("could not create a deploy key")
		}
	}
	if err := s.DB.CreateApp(a); err != nil {
		_ = gitauth.RemoveKey(s.Paths, a.ID)
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, http.StatusConflict, errors.New("an app with that name already exists")
		}
		return nil, http.StatusInternalServerError, err
	}
	return a, http.StatusCreated, nil
}

// checkSettings validates the fields an app can be created or edited with.
func checkSettings(runtime, startCmd, branch string, port int) error {
	switch {
	case startCmd == "" && runtime != "static":
		return errors.New("a start command is required (static sites don't need one)")
	case !validBranch(branch):
		return errors.New("that isn't a valid branch name")
	case port < 0 || port > 65535:
		return errors.New("the port must be a number up to 65535")
	}
	return nil
}

type updateAppReq struct {
	Branch       string `json:"branch"`
	Runtime      string `json:"runtime"`
	InstallCmd   string `json:"installCmd"`
	BuildCmd     string `json:"buildCmd"`
	StartCmd     string `json:"startCmd"`
	Port         int    `json:"port"`
	SudoPassword string `json:"sudoPassword"`
}

// handleUpdateApp edits how an app is built and run. The name, folder and
// repository are fixed (the repository has its own access settings). If the
// port changed, the app's env file and any Caddy site that points at it follow;
// a change to the running service is left for the user to apply, because it
// restarts the app.
func (s *Server) handleUpdateApp(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	var req updateAppReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	req.Branch = strings.TrimSpace(req.Branch)
	req.StartCmd = strings.TrimSpace(req.StartCmd)
	if err := checkSettings(req.Runtime, req.StartCmd, req.Branch, req.Port); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	old := db.AppSettings{Branch: a.Branch, Runtime: a.Runtime, InstallCmd: a.InstallCmd, BuildCmd: a.BuildCmd, StartCmd: a.StartCmd, Port: a.Port}
	next := db.AppSettings{Branch: req.Branch, Runtime: req.Runtime, InstallCmd: strings.TrimSpace(req.InstallCmd),
		BuildCmd: strings.TrimSpace(req.BuildCmd), StartCmd: req.StartCmd, Port: req.Port}

	// Caddy points at the app's port, either as its own site or as another
	// frontend's API backend, so a new port means rewriting the Caddyfile.
	needsCaddy := false
	if next.Port != old.Port {
		if a.Site.Mode == "proxy" {
			needsCaddy = true
		}
		others, err := s.DB.ListApps()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		for _, o := range others {
			if o.Site.Mode == "combined" && o.Site.APIApp == a.ID {
				needsCaddy = true
			}
		}
	}
	password := ""
	if needsCaddy {
		var ok bool
		if password, ok = s.sudoCheck(w, r, req.SudoPassword); !ok {
			return
		}
	}

	if err := s.DB.UpdateAppSettings(a.ID, next); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if needsCaddy {
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		if _, err := s.applyCaddy(ctx, password, ""); err != nil {
			_ = s.DB.UpdateAppSettings(a.ID, old) // keep the database and Caddyfile in step
			writeErr(w, http.StatusBadRequest, fmt.Errorf("Caddy refused the new port, so nothing was changed: %w", err))
			return
		}
	}

	updated, err := s.DB.GetApp(a.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	installed := updated.OwnsItsUnit() && sysunit.Exists(updated.Name)
	if installed && next.Port != old.Port {
		if err := s.writeEnvFile(updated); err != nil {
			log.Printf("rewrite env file after port change: %v", err)
		}
	}
	s.audit(r, "edited app "+updated.Name)
	writeJSON(w, http.StatusOK, map[string]any{
		"app": updated,
		// The running service still has the old command, folder and port until it
		// is rewritten and restarted.
		"needsServiceUpdate": installed && (next.StartCmd != old.StartCmd || next.Port != old.Port),
	})
}

func (s *Server) handleListApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.DB.ListApps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, apps)
}

func (s *Server) handleGetApp(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

type deleteAppReq struct {
	SudoPassword string `json:"sudoPassword"`
	DeleteFiles  bool   `json:"deleteFiles"`
}

// handleDeleteApp removes an app from deployhelper and from the server: its
// Caddy site, its service, its keys and env file, and (if asked) the code
// folder deployhelper created for it.
func (s *Server) handleDeleteApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a, err := s.DB.GetApp(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	var req deleteAppReq
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req) // the body may be empty

	// Taking the app out of the Caddyfile and removing its service both need root.
	published := a.Site.Mode != ""
	hasUnit := a.OwnsItsUnit() && sysunit.Exists(a.Name) // an adopted service is never removed
	pw := ""
	if published || hasUnit {
		var ok bool
		if pw, ok = s.sudoCheck(w, r, req.SudoPassword); !ok {
			return
		}
	}
	// A published app must leave the Caddyfile first, or its domain would keep
	// pointing at nothing.
	if published {
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		if _, err := s.applyCaddy(ctx, pw, id); err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("could not remove its site from Caddy, so the app was not deleted: %w", err))
			return
		}
	}
	if hasUnit {
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		if err := sysunit.Remove(ctx, a.Name, privileged.Options{Password: pw}); err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("could not remove its service, so the app was not deleted: %w", err))
			return
		}
	}
	logs, err := s.DB.DeleteAppRecords(id)
	if err != nil {
		log.Printf("delete deploy history of %s: %v", a.Name, err)
	}
	for _, l := range logs {
		_ = os.Remove(l)
	}
	if err := s.DB.DeleteApp(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Secrets tied to this app go with it.
	_ = gitauth.RemoveKey(s.Paths, id)
	_ = os.Remove(s.Paths.EnvFile(a.Name))
	_ = os.Remove(s.buildEnvPath(a.Name))
	if req.DeleteFiles {
		s.removeAppFolder(a)
	}
	s.audit(r, "deleted app "+a.Name)
	w.WriteHeader(http.StatusNoContent)
}

// removeAppFolder deletes <apps>/<name> only when the app used the folder
// deployhelper manages. A folder the user chose is never touched.
func (s *Server) removeAppFolder(a *db.App) {
	dir := s.managedFolder(a.Name, a.Workdir)
	if dir == "" {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("delete app folder %s: %v", dir, err)
	}
}

// deployScript builds the pull/install/build/restart script for an app. Every
// value that came from a user is single-quoted; credentials are not in the
// script at all, they travel in the environment (see gitauth.Env).
func deployScript(a *db.App) string {
	var b strings.Builder
	b.WriteString("set -e\n")
	// If the server runs out of memory, the kernel should stop this build, not the
	// agent (which runs with a protected OOM score that children would inherit).
	b.WriteString("echo 500 > /proc/self/oom_score_adj 2>/dev/null || true\n")
	if gitauth.Method(a.AccessMethod) == gitauth.SSH {
		b.WriteString(`command -v ssh >/dev/null 2>&1 || { echo "the ssh client isn't installed; install git from the System page (it adds ssh) and deploy again" >&2; exit 1; }` + "\n")
	}
	git := gitauth.GitPrefix(gitauth.Method(a.AccessMethod))
	fmt.Fprintf(&b, "mkdir -p %s\n", shellQuote(a.Workdir))
	fmt.Fprintf(&b, "cd %s\n", shellQuote(a.Workdir))
	// One command per line: under `set -e`, a failure in the middle of an
	// `a && b && c` chain does not stop the script, which would let a failed
	// fetch fall through to building and restarting stale code.
	fmt.Fprintf(&b, "if [ -d .git ]; then\n")
	// An adopted checkout keeps its own remote while it uses access that needs none of
	// deployhelper's (public, or the server's own). Choosing a deploy key or token later
	// means the remote must be the matching address, so it is set again.
	m := gitauth.Method(a.AccessMethod)
	if a.Adoption == nil || !a.Adoption.KeepRemote || (m != gitauth.None && m != gitauth.System) {
		fmt.Fprintf(&b, "  %s remote set-url origin -- %s\n", git, shellQuote(a.RepoURL))
	}
	fmt.Fprintf(&b, "  %s fetch origin %s\n", git, shellQuote(a.Branch))
	fmt.Fprintf(&b, "  %s reset --hard %s\n", git, shellQuote("origin/"+a.Branch))
	fmt.Fprintf(&b, "else\n")
	// git only clones into an empty folder; say why instead of git's bare "already exists".
	fmt.Fprintf(&b, "  if [ -n \"$(ls -A)\" ]; then echo \"%s already has files in it but isn't a git checkout, so the repository can't be cloned there. Change the app's folder to an empty or new one (for example %s), or empty this one, then deploy again.\" >&2; exit 1; fi\n",
		shellEcho(a.Workdir), shellEcho(filepath.Join(a.Workdir, a.Name)))
	fmt.Fprintf(&b, "  %s clone --branch %s -- %s .\n", git, shellQuote(a.Branch), shellQuote(a.RepoURL))
	fmt.Fprintf(&b, "fi\n")
	if a.InstallCmd != "" {
		fmt.Fprintf(&b, "%s\n", a.InstallCmd)
	}
	if a.BuildCmd != "" {
		fmt.Fprintf(&b, "%s\n", a.BuildCmd)
	}
	if ad := a.Adoption; ad != nil && ad.BuildDir != "" {
		// A build that leaves no index.html would leave the live site broken: say so.
		fmt.Fprintf(&b, "if [ -f %s ]; then echo \"==> %s is in place\"; else echo \"warning: %s is missing after the build, so the site may be showing an error\" >&2; fi\n",
			shellQuote(filepath.Join(ad.BuildDir, "index.html")), shellEcho(filepath.Join(ad.BuildDir, "index.html")), shellEcho(filepath.Join(ad.BuildDir, "index.html")))
	}
	// An adopted app deploys as the folder's owner, who may not restart services;
	// runDeployScript restarts its service afterwards (as root) and checks it came back.
	if a.StartCmd != "" && a.Runtime != "static" && a.Adoption == nil {
		fmt.Fprintf(&b, "systemctl restart %s || true\n", sysunit.UnitName(a.Name))
	}
	return b.String()
}

// runDeploy starts a deploy of a in the background and returns its job id. Only
// one deploy of an app runs at a time (two at once would fight over the same git
// checkout and build folder). If one is already going, that deploy's job id comes
// back with started=false and one more deploy is queued to run when it finishes,
// so a push that arrives mid-deploy is never lost.
func (s *Server) runDeploy(a *db.App, trigger string) (jobID string, started bool) {
	s.deployMu.Lock()
	if s.deploying == nil {
		s.deploying, s.queued = map[string]string{}, map[string]bool{}
	}
	if running, ok := s.deploying[a.ID]; ok {
		s.queued[a.ID] = true
		s.deployMu.Unlock()
		return running, false
	}
	jobID = runner.NewJobID()
	s.deploying[a.ID] = jobID
	s.deployMu.Unlock()

	dl := &db.DeployLog{ID: uuid.NewString(), AppID: a.ID, JobID: jobID, Trigger: trigger, Status: "running", LogPath: s.Runner.LogPath(jobID)}
	if err := s.DB.CreateDeployLog(dl); err != nil {
		log.Printf("save deploy log: %v", err)
	}

	script := deployScript(a)
	go func() {
		defer func() {
			s.deployMu.Lock()
			delete(s.deploying, a.ID)
			again := s.queued[a.ID]
			delete(s.queued, a.ID)
			s.deployMu.Unlock()
			if again {
				// Re-read the app: its settings may have changed, or it may be gone.
				if fresh, err := s.DB.GetApp(a.ID); err == nil {
					s.runDeploy(fresh, "queued")
				}
			}
		}()
		res := s.runDeployScript(jobID, script, a)
		status := "success"
		if res.Err != nil || res.Code != 0 {
			status = "failed"
		}
		if err := s.DB.FinishDeployLog(dl.ID, status); err != nil {
			log.Printf("finish deploy log: %v", err)
		}
	}()
	return jobID, true
}

// hookTarget is what a webhook deploys: an app or a whole project.
type hookTarget struct {
	ID, Name, Branch, WebhookSecret string
	deploy                          func(trigger string) (string, bool)
}

// runDeployFor deploys an app, or the whole project when it is part of one (its folder is
// inside the project's checkout, which only the project pulls and installs).
func (s *Server) runDeployFor(a *db.App, trigger string) (string, bool) {
	if a.ProjectID != "" {
		if p, err := s.DB.GetProject(a.ProjectID); err == nil {
			return s.runProjectDeploy(p, trigger)
		}
	}
	return s.runDeploy(a, trigger)
}

func (s *Server) handleDeploy(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	jobID, started := s.runDeployFor(a, "manual")
	status := "deploy started"
	if !started {
		status = "a deploy is already running; another will follow it"
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": status, "jobId": jobID})
}

func (s *Server) handleWriteSystemd(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if !a.OwnsItsUnit() {
		writeErr(w, http.StatusConflict, fmt.Errorf("this app runs as your own service %s; deployhelper restarts it on deploy but never rewrites it", a.ServiceUnit()))
		return
	}
	// A project's backend is started by the project's deploy once everything built; starting
	// it before then only loops on a missing build.
	if a.ProjectID != "" && !s.projectDeployedOnce(a.ProjectID) {
		writeErr(w, http.StatusConflict, errors.New("deploy the project first: its backend starts by itself once the build succeeds"))
		return
	}
	if err := s.writeEnvFile(a); err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("could not write the app's environment file"))
		return
	}
	path, err := sysunit.Write(a, s.Paths.EnvFile(a.Name))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out, err := sysunit.EnableAndStart(r.Context(), a)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]string{"unitFile": path, "output": out, "warning": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"unitFile": path, "output": out})
}

func (s *Server) handleAppStatus(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	status, err := sysunit.StatusUnit(r.Context(), a.ServiceUnit())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": status, "installed": s.unitExists(r.Context(), a)})
}

// handleServiceAction starts, stops or restarts an app's service.
func (s *Server) handleServiceAction(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	action := r.PathValue("action")
	if action != "start" && action != "stop" && action != "restart" {
		writeErr(w, http.StatusBadRequest, errors.New("the action must be start, stop or restart"))
		return
	}
	if !s.unitExists(r.Context(), a) {
		writeErr(w, http.StatusConflict, sysunit.ErrNoService)
		return
	}
	pw, ok := s.sudoFor(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if err := sysunit.ControlUnit(ctx, action, a.ServiceUnit(), privileged.Options{Password: pw}); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.audit(r, action+" "+a.Name)
	writeJSON(w, http.StatusOK, map[string]string{"status": action})
}

func (s *Server) handleDeployLogs(w http.ResponseWriter, r *http.Request) {
	logs, err := s.DB.ListDeployLogs(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

func (s *Server) handleJournal(w http.ResponseWriter, r *http.Request) {
	a, err := s.DB.GetApp(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	out, err := sysunit.RecentLogsUnit(r.Context(), a.ServiceUnit(), 200)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"log": out})
}

// ---- github webhook ----

func verifyGithubSignature(secret string, body []byte, sigHeader string) bool {
	if sigHeader == "" || !strings.HasPrefix(sigHeader, "sha256=") {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(sigHeader))
}

// outsiderEvent reports whether a GitHub event can be caused by someone without
// write access to the repository. (The webhook is stricter than this list: only a push deploys,
// so these are ignored along with every other kind of event.)
func outsiderEvent(event string) bool {
	switch event {
	case "star", "watch", "fork", "issues", "issue_comment", "commit_comment", "discussion", "discussion_comment":
		return true
	}
	return strings.HasPrefix(event, "pull_request")
}

// pushPayload is the part of a push event that matters here.
type pushPayload struct {
	Ref     string `json:"ref"`
	Deleted bool   `json:"deleted"`
	After   string `json:"after"`
	Repo    struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	HeadCommit struct {
		Message string `json:"message"`
	} `json:"head_commit"`
}

// webhookBody returns the event JSON. GitHub can send it raw (content type
// application/json) or form-encoded as payload=...; the signature always covers the
// raw body, which is checked before this is called.
func webhookBody(contentType string, body []byte) []byte {
	if strings.HasPrefix(contentType, "application/x-www-form-urlencoded") {
		if vals, err := url.ParseQuery(string(body)); err == nil {
			return []byte(vals.Get("payload"))
		}
	}
	return body
}

// handleWebhook is what GitHub calls on a push. It checks the signature (so only
// someone who knows the secret can start a deploy), then deploys only for a real
// push to the branch the app tracks. Every other event (issues, stars, a push to
// another branch, a deleted branch) is acknowledged and ignored, and each delivery
// is written to the app's delivery log so a missing deploy can be explained.
func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	// Anyone can reach this endpoint, so a source that keeps sending bad calls is
	// cut off for a minute instead of making the agent hash 5 MB bodies forever.
	if s.hookFail.exhausted(rateKey(r)) {
		writeErr(w, http.StatusTooManyRequests, errors.New("too many rejected webhook calls; slow down"))
		return
	}
	id := r.PathValue("id")
	// A webhook belongs to an app or to a project; both deploy the same way from here.
	var a *hookTarget
	if app, err := s.DB.GetApp(id); err == nil {
		a = &hookTarget{ID: app.ID, Name: app.Name, Branch: app.Branch, WebhookSecret: app.WebhookSecret,
			deploy: func(trigger string) (string, bool) { return s.runDeployFor(app, trigger) }}
	} else if p, err := s.DB.GetProject(id); err == nil {
		a = &hookTarget{ID: p.ID, Name: p.Name, Branch: p.Branch, WebhookSecret: p.WebhookSecret,
			deploy: func(trigger string) (string, bool) { return s.runProjectDeploy(p, trigger) }}
	} else {
		s.hookFail.allow(rateKey(r))
		log.Printf("webhook: unknown app id %q from %s", id, clientIP(r))
		writeErr(w, http.StatusNotFound, fmt.Errorf("not found"))
		return
	}
	done := limitBodyTime(w, 30*time.Second)
	event := r.Header.Get("X-GitHub-Event")
	note := func(result, detail string) {
		if err := s.DB.AddWebhookDelivery(db.WebhookDelivery{
			AppID: a.ID, Event: event, Result: result, Detail: detail,
			Delivery: r.Header.Get("X-GitHub-Delivery"), Remote: clientIP(r),
		}); err != nil {
			log.Printf("webhook: could not record the delivery: %v", err)
		}
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 5<<20))
	done()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if a.WebhookSecret == "" || !verifyGithubSignature(a.WebhookSecret, body, r.Header.Get("X-Hub-Signature-256")) {
		s.hookFail.allow(rateKey(r))
		note("rejected", "the signature didn't match: the secret on GitHub differs from this app's, or the content type isn't application/json")
		log.Printf("webhook: rejected for app %s from %s: bad or missing signature (check the secret configured on the git host)", a.Name, clientIP(r))
		writeErr(w, http.StatusUnauthorized, fmt.Errorf("invalid signature"))
		return
	}

	if event == "ping" {
		note("ignored", "ping from GitHub: the URL and secret work")
		log.Printf("webhook: ping for app %s from %s", a.Name, clientIP(r))
		writeJSON(w, http.StatusOK, map[string]string{"status": "pong"})
		return
	}
	if event != "push" {
		note("ignored", "not a push event ("+event+"); the webhook can be set to send only push events")
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored, this event doesn't deploy"})
		return
	}

	var payload pushPayload
	_ = json.Unmarshal(webhookBody(r.Header.Get("Content-Type"), body), &payload)
	switch {
	case payload.Deleted:
		note("ignored", "branch "+payload.Ref+" was deleted")
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored, branch deleted"})
		return
	case payload.Ref != "refs/heads/"+a.Branch:
		note("ignored", "push to "+payload.Ref+", but this app tracks "+a.Branch)
		log.Printf("webhook: ignored for app %s: ref %s isn't the tracked branch %s", a.Name, payload.Ref, a.Branch)
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored, ref not tracked branch"})
		return
	}

	jobID, started := a.deploy("webhook")
	if !started {
		note("queued", "a deploy was already running; one more will follow it")
		log.Printf("webhook: a deploy of app %s is already running (%s); one more is queued behind it", a.Name, jobID)
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "a deploy is already running; another will follow it", "jobId": jobID})
		return
	}
	detail := "deploy started"
	if m := strings.TrimSpace(payload.HeadCommit.Message); m != "" {
		if i := strings.IndexByte(m, '\n'); i >= 0 {
			m = m[:i]
		}
		detail += " for “" + m + "”"
	}
	note("deployed", detail)
	log.Printf("webhook: deploy %s started for app %s from %s", jobID, a.Name, clientIP(r))
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "deploy started", "jobId": jobID})
}

func (s *Server) handleWebhookLog(w http.ResponseWriter, r *http.Request) {
	list, err := s.DB.ListWebhookDeliveries(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// ---- websocket ----

func (s *Server) upgrader() *websocket.Upgrader {
	return &websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			return origin == "" || s.originAllowed(origin, r)
		},
	}
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	jobID := r.URL.Query().Get("job")
	if jobID == "" {
		http.Error(w, "missing job query param", http.StatusBadRequest)
		return
	}
	conn, err := s.upgrader().Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	defer s.closeWhenSignedOut(r, conn)()

	ch, backlog := s.Hub.Subscribe(jobID)
	defer s.Hub.Unsubscribe(jobID, ch)

	for _, line := range backlog {
		if err := conn.WriteJSON(line); err != nil {
			return
		}
	}

	pingTicker := time.NewTicker(30 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case line, ok := <-ch:
			if !ok {
				return
			}
			if err := conn.WriteJSON(line); err != nil {
				return
			}
			if line.Done {
				return
			}
		case <-pingTicker.C:
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// unitExists says whether the app's systemd service is there to control. An adopted
// service is looked up through systemd; one deployhelper writes is a file it owns.
func (s *Server) unitExists(ctx context.Context, a *db.App) bool {
	if !a.OwnsItsUnit() {
		return sysunit.ExistsUnit(ctx, a.ServiceUnit())
	}
	return sysunit.Exists(a.Name)
}
