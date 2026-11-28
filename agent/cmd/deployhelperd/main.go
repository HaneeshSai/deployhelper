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
		default:
			fmt.Fprintf(os.Stderr, "unknown command %q\nusage: deployhelperd [version | setup --tools git,caddy,node,postgres]\n", os.Args[1])
			os.Exit(2)
		}
	}

	// A local .env is optional; real environment variables win over it.
	_ = godotenv.Load()

	authDisabled := strings.EqualFold(os.Getenv("DEPLOYHELPER_AUTH"), "off")
	allowPublic := os.Getenv("DEPLOYHELPER_ALLOW_PUBLIC_NOAUTH") == "1"
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" && !authDisabled {
		log.Fatal("DATABASE_URL is required (Postgres for accounts), or set DEPLOYHELPER_AUTH=off to run without a login. For local dev run `npm run db:start` and copy agent/.env.example to agent/.env")
	}
	addr, err := chooseAddr(os.Getenv("DEPLOYHELPER_ADDR"), authDisabled, allowPublic)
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

	// Accounts live in Postgres. With the login off there are no accounts, so no
	// database is needed at all.
	var authStore *authdb.Store
	if !authDisabled {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		authStore, err = authdb.Open(ctx, dbURL)
		cancel()
		if err != nil {
			log.Fatalf("accounts database: %v", err)
		}
		defer authStore.Close()
	}

	cfg := api.Config{
		AllowedOrigins: splitList(getenv("DEPLOYHELPER_ALLOWED_ORIGINS", "http://localhost:3000,http://localhost:5173")),
		AllowSignup:    getenv("DEPLOYHELPER_ALLOW_SIGNUP", "false") == "true",
		Paths:          paths,
		CaddyfilePath:  getenv("DEPLOYHELPER_CADDYFILE", "/etc/caddy/Caddyfile"),
		PublicIP:       os.Getenv("DEPLOYHELPER_PUBLIC_IP"),

		AuthDisabled:      authDisabled,
		AllowPublicNoAuth: allowPublic,
		AllowedHosts:      splitList(os.Getenv("DEPLOYHELPER_ALLOWED_HOSTS")),
		Version:           version,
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
		mux.Handle("/", spaHandler(staticDir))
		log.Printf("serving UI from %s", staticDir)
	} else {
		log.Printf("no built UI found at %s (run the Vite dev server separately during development)", staticDir)
	}

	if authDisabled {
		if allowPublic {
			log.Printf("WARNING: the login is turned off AND the panel is open to the network on %s; anyone who can reach it controls this server", addr)
		} else {
			log.Printf("the login is turned off; the panel is only reachable from this machine on %s", addr)
		}
	}
	log.Printf("deployhelper %s listening on %s (data: %s, apps: %s)", version, addr, paths.Data, paths.Apps)
	if err := http.ListenAndServe(addr, withLogging(mux)); err != nil {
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
		log.Printf("%s %s", req.Method, req.URL.Path)
		next.ServeHTTP(w, req)
	})
}
