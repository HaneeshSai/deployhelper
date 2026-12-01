// Command deployhelperd is the deployhelper agent daemon: it exposes the
// REST/WebSocket API the React UI talks to, and is the only thing that
// needs to run on a fresh VPS (installed itself via scripts/install.sh)
// before it can bootstrap Node/Java/Postgres/Caddy and manage apps.
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"

	"deployhelper/agent/internal/api"
	"deployhelper/agent/internal/authdb"
	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/metrics"
	"deployhelper/agent/internal/ownerauth"
	"deployhelper/agent/internal/privileged"
	"deployhelper/agent/internal/runner"
	"deployhelper/agent/internal/wsstream"
)

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version", "-v":
			fmt.Println("deployhelperd", version)
			return
		case "setup":
			os.Exit(runSetup(os.Args[2:]))
		case "passwd":
			_ = godotenv.Load()
			loadServerEnv()
			os.Exit(main_passwd())
		case "domain":
			_ = godotenv.Load()
			loadServerEnv()
			os.Exit(runDomain(os.Args[2:], os.Stdout))
		default:
			fmt.Fprintf(os.Stderr, "unknown command %q\nusage: deployhelperd [version | setup --tools git,caddy,node,postgres | passwd [--stdin] | domain set <domain>|clear|show]\n", os.Args[1])
			os.Exit(2)
		}
	}

	// A local .env is optional; real environment variables win over it.
	_ = godotenv.Load()

	// How people sign in:
	//   DEPLOYHELPER_AUTH=off        no login (loopback only, see bind.go)
	//   DEPLOYHELPER_AUTH=password   one owner password stored in the agent's SQLite
	//   DATABASE_URL set             accounts in Postgres
	//   neither                      the owner password (no Postgres needed)
	authMode := strings.ToLower(os.Getenv("DEPLOYHELPER_AUTH"))
	authDisabled := authMode == "off"
	allowPublic := os.Getenv("DEPLOYHELPER_ALLOW_PUBLIC_NOAUTH") == "1"
	dbURL := os.Getenv("DATABASE_URL")
	ownerMode := !authDisabled && (authMode == "password" || dbURL == "")

	listen := os.Getenv("DEPLOYHELPER_ADDR")
	if listen == "" && ownerMode {
		// Until you choose to expose it, the panel is only reachable from this machine.
		listen = "127.0.0.1:8099"
	}
	addr, err := chooseAddr(listen, authDisabled, allowPublic)
	if err != nil {
		log.Fatal(err)
	}

	dataDir, err := filepath.Abs(getenv("DEPLOYHELPER_DATA_DIR", "./data"))
	if err != nil {
		log.Fatalf("data dir: %v", err)
	}
	paths, err := layout.New(dataDir, getenv("DEPLOYHELPER_APPS_DIR", layout.DefaultAppsDir(dataDir, privileged.IsRoot())))
	if err != nil {
		log.Fatalf("folders: %v", err)
	}
	// Creates the data folders (0700, they hold keys and settings) and the apps folder.
	if err := paths.Ensure(); err != nil {
		log.Fatal(err)
	}
	if err := gitauth.EnsureAskPass(paths); err != nil {
		log.Fatalf("git helper: %v", err)
	}

	database, err := db.Open(filepath.Join(paths.Data, "deployhelper.db"))
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer database.Close()

	// The owner password lives in the agent's own SQLite database.
	var owner *ownerauth.Store
	if ownerMode {
		owner, err = ownerauth.Open(database.DB, paths.Data)
		if err != nil {
			log.Fatalf("owner password: %v", err)
		}
		// DEPLOYHELPER_PASSWORD sets the password when starting. Prefer
		// `deployhelperd passwd`, which doesn't leave the password in an env file.
		if pw := os.Getenv("DEPLOYHELPER_PASSWORD"); pw != "" {
			if configured, _ := owner.Configured(context.Background()); !configured {
				if err := owner.Set(context.Background(), pw); err != nil {
					log.Fatalf("DEPLOYHELPER_PASSWORD: %v", err)
				}
				log.Printf("owner password set from DEPLOYHELPER_PASSWORD; remove it from the environment now")
			}
		}
	}

	// Accounts live in Postgres. With the login off, or the owner password in
	// use, there are no accounts, so no Postgres is needed for them.
	var authStore *authdb.Store
	if !authDisabled && !ownerMode {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		authStore, err = authdb.Open(ctx, dbURL)
		cancel()
		if err != nil {
			log.Fatalf("accounts database: %v", err)
		}
		defer authStore.Close()
	}

	cfg := api.Config{
		// Other sites may call the API with the console's cookie only if listed here
		// (the dev servers, via agent/.env). By default only the console's own
		// address is accepted, so a production server trusts no localhost origins.
		AllowedOrigins: splitList(os.Getenv("DEPLOYHELPER_ALLOWED_ORIGINS")),
		AllowSignup:    getenv("DEPLOYHELPER_ALLOW_SIGNUP", "false") == "true",
		Paths:          paths,
		CaddyfilePath:  getenv("DEPLOYHELPER_CADDYFILE", "/etc/caddy/Caddyfile"),
		PublicIP:       os.Getenv("DEPLOYHELPER_PUBLIC_IP"),

		AuthDisabled:      authDisabled,
		AllowPublicNoAuth: allowPublic,
		AllowedHosts:      splitList(os.Getenv("DEPLOYHELPER_ALLOWED_HOSTS")),
		Version:           version,
		Owner:             owner,
		LoopbackOnly:      isLoopbackAddr(addr),
	}
	if dbURL != "" {
		if pc, err := pgx.ParseConfig(dbURL); err == nil {
			cfg.ProtectedDatabases = []string{pc.Database}
			cfg.ProtectedRoles = []string{pc.User}
		}
	}

	if _, portStr, err := net.SplitHostPort(addr); err == nil {
		cfg.AgentPort, _ = strconv.Atoi(portStr)
	}

	hub := wsstream.NewHub()
	r := runner.New(hub, paths.Logs())
	server, err := api.New(database, authStore, hub, r, cfg)
	if err != nil {
		log.Fatalf("api: %v", err)
	}

	go server.Metrics.Run(context.Background(), metrics.SampleInterval)

	staticDir := getenv("DEPLOYHELPER_WEB_DIR", "../web/dist")
	mux := http.NewServeMux()
	mux.Handle("/api/", server.Handler)
	mux.Handle("/webhooks/", server.Handler)
	mux.Handle("/ws", server.Handler)
	if info, err := os.Stat(staticDir); err == nil && info.IsDir() {
		mux.Handle("/", api.WithHeaders(spaHandler(staticDir)))
		log.Printf("serving UI from %s", staticDir)
	} else {
		log.Printf("no built UI found at %s (run the Vite dev server separately during development)", staticDir)
	}

	if owner != nil {
		if configured, _ := owner.Configured(context.Background()); !configured {
			if cfg.LoopbackOnly {
				log.Printf("no password yet: open the console and choose one (or run `deployhelperd passwd`)")
			} else if code, err := owner.SetupCode(context.Background()); err == nil && code != "" {
				log.Printf("no password yet. Open the console and choose one with this setup code: %s (also in %s)", code, filepath.Join(paths.Data, "setup-code"))
			}
		}
	}
	if authDisabled {
		if allowPublic {
			log.Printf("WARNING: the login is turned off AND the panel is open to the network on %s; anyone who can reach it controls this server", addr)
		} else {
			log.Printf("the login is turned off; the panel is only reachable from this machine on %s", addr)
		}
	}
	log.Printf("deployhelper %s listening on %s (data: %s, apps: %s)", version, addr, paths.Data, paths.Apps)
	// A client that opens a connection and never finishes its request headers
	// must not be able to hold it (and the agent's resources) forever. Only the
	// header read and idle time are limited: deploy logs, the terminal and live
	// logs are long-lived WebSockets and responses that must stay open.
	srv := &http.Server{
		Addr:              addr,
		Handler:           withLogging(mux),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		log.Printf("%s %q", req.Method, req.URL.Path) // %q: a path can contain line breaks
		next.ServeHTTP(w, req)
	})
}

// isLoopbackAddr reports whether a listen address only accepts connections from
// this machine.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
