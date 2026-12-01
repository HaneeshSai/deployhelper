package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"

	"deployhelper/agent/internal/api"
	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/privileged"
	"deployhelper/agent/internal/runner"
	"deployhelper/agent/internal/wsstream"
)

// serverEnvFile is where the installer keeps the agent's settings. The commands
// that work on the agent's data (`passwd`, `domain`) read it, so running them by
// hand on a server finds the same data folder the agent uses instead of ./data.
func serverEnvFile() string {
	if v := os.Getenv("DEPLOYHELPER_ENV_FILE"); v != "" {
		return v
	}
	return "/etc/deployhelper/agent.env"
}

// loadServerEnv reads the server's settings file if there is one. Real
// environment variables win over it.
func loadServerEnv() {
	if _, err := os.Stat(serverEnvFile()); err == nil {
		_ = godotenv.Load(serverEnvFile())
	}
}

// portOf pulls the port out of a listen address such as ":8099" or "127.0.0.1:8099".
func portOf(addr string) int {
	if addr == "" {
		return 8099
	}
	if _, p, err := net.SplitHostPort(addr); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
			return n
		}
	}
	return 8099
}

// runDomain gives the console a domain of its own, served over HTTPS by Caddy:
//
//	deployhelperd domain set devops.example.com
//	deployhelperd domain clear
//	deployhelperd domain show
//
// It writes the setting and applies it to the Caddyfile the same way the System
// page does (Caddy validates it first and the old file is kept if it refuses), so
// it works whether or not the agent is running. It needs root, like Caddy itself.
func runDomain(args []string, out io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(out, "usage: deployhelperd domain set <domain> | clear | show")
		return 2
	}
	dataDir, err := filepath.Abs(getenv("DEPLOYHELPER_DATA_DIR", "./data"))
	if err != nil {
		fmt.Fprintf(out, "error: data dir: %v\n", err)
		return 1
	}
	paths, err := layout.New(dataDir, getenv("DEPLOYHELPER_APPS_DIR", layout.DefaultAppsDir(dataDir, privileged.IsRoot())))
	if err != nil {
		fmt.Fprintf(out, "error: %v\n", err)
		return 1
	}
	if err := paths.Ensure(); err != nil {
		fmt.Fprintf(out, "error: %v\n", err)
		return 1
	}
	database, err := db.Open(filepath.Join(paths.Data, "deployhelper.db"))
	if err != nil {
		fmt.Fprintf(out, "error: open database: %v\n", err)
		return 1
	}
	defer database.Close()

	hub := wsstream.NewHub()
	srv, err := api.New(database, nil, hub, runner.New(hub, paths.Logs()), api.Config{
		Paths:         paths,
		CaddyfilePath: getenv("DEPLOYHELPER_CADDYFILE", "/etc/caddy/Caddyfile"),
		AgentPort:     portOf(os.Getenv("DEPLOYHELPER_ADDR")),
	})
	if err != nil {
		fmt.Fprintf(out, "error: %v\n", err)
		return 1
	}

	switch args[0] {
	case "show":
		d, err := srv.Domain(api.ConsoleDomain)
		if err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
			return 1
		}
		if d == "" {
			d = "(none)"
		}
		fmt.Fprintln(out, d)
		return 0
	case "set", "clear":
		domain := ""
		if args[0] == "set" {
			if len(args) != 2 {
				fmt.Fprintln(out, "usage: deployhelperd domain set <domain>")
				return 2
			}
			domain = strings.ToLower(strings.TrimSpace(args[1]))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if err := srv.SetDomain(ctx, api.ConsoleDomain, domain, ""); err != nil {
			if errors.Is(err, privileged.ErrNeedsRoot) {
				fmt.Fprintln(out, "error: changing the Caddyfile needs root; run this with sudo")
			} else {
				fmt.Fprintf(out, "error: %v\n", err)
			}
			return 1
		}
		if domain == "" {
			fmt.Fprintln(out, "The console no longer has its own domain.")
		} else {
			fmt.Fprintf(out, "The console is set up at https://%s (Caddy gets the HTTPS certificate once the domain's DNS points at this server).\n", domain)
		}
		return 0
	}
	fmt.Fprintf(out, "unknown domain command %q (use set, clear or show)\n", args[0])
	return 2
}
