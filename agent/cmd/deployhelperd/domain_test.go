package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deployhelper/agent/internal/privileged"
)

func TestPortOf(t *testing.T) {
	for addr, want := range map[string]int{
		"": 8099, ":8099": 8099, "127.0.0.1:9000": 9000, "0.0.0.0:80": 80, "garbage": 8099, "127.0.0.1:99999": 8099,
	} {
		if got := portOf(addr); got != want {
			t.Errorf("portOf(%q) = %d, want %d", addr, got, want)
		}
	}
}

// Run by hand on a server, `passwd` and `domain` must find the agent's own data
// folder (named in /etc/deployhelper/agent.env), not a ./data next to wherever
// the command was typed.
func TestServerCommandsReadTheServersEnvFile(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, "agent.env")
	data := filepath.Join(dir, "var-lib")
	os.WriteFile(envFile, []byte("DEPLOYHELPER_DATA_DIR="+data+"\nDEPLOYHELPER_APPS_DIR="+filepath.Join(dir, "apps")+"\n"), 0o600)
	t.Setenv("DEPLOYHELPER_ENV_FILE", envFile)
	t.Setenv("DEPLOYHELPER_DATA_DIR", "")
	t.Setenv("DEPLOYHELPER_APPS_DIR", "")
	os.Unsetenv("DEPLOYHELPER_DATA_DIR")
	os.Unsetenv("DEPLOYHELPER_APPS_DIR")
	t.Chdir(t.TempDir()) // somewhere else entirely

	loadServerEnv()
	var out strings.Builder
	if code := runPasswd([]string{"--stdin"}, strings.NewReader("correct horse battery\n"), &out); code != 0 {
		t.Fatalf("passwd: %d %s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(data, "deployhelper.db")); err != nil {
		t.Errorf("the password went somewhere other than the server's data folder: %v", err)
	}
	if _, err := os.Stat("data"); err == nil {
		t.Error("a ./data folder was created in the current directory")
	}
}

func TestDomainCommandShowsAndRefusesWithoutRoot(t *testing.T) {
	if privileged.IsRoot() {
		t.Skip("exercises the non-root path")
	}
	dir := t.TempDir()
	t.Setenv("DEPLOYHELPER_DATA_DIR", filepath.Join(dir, "data"))
	t.Setenv("DEPLOYHELPER_APPS_DIR", filepath.Join(dir, "apps"))
	caddyfile := filepath.Join(dir, "Caddyfile")
	os.WriteFile(caddyfile, []byte("existing.example.com {\n\trespond hi\n}\n"), 0o644)
	t.Setenv("DEPLOYHELPER_CADDYFILE", caddyfile)
	t.Setenv("DEPLOYHELPER_ADDR", "127.0.0.1:8099")
	// A stand-in caddy that accepts everything.
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "caddy"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	var out strings.Builder
	if code := runDomain([]string{"show"}, &out); code != 0 || strings.TrimSpace(out.String()) != "(none)" {
		t.Fatalf("show on a fresh install: code=%d %q", code, out.String())
	}

	out.Reset()
	if code := runDomain([]string{"set", "not a domain"}, &out); code == 0 || !strings.Contains(out.String(), "valid domain") {
		t.Errorf("a bad domain: code=%d %q", code, out.String())
	}

	// Writing the Caddyfile needs root; without it the command says so and keeps nothing.
	out.Reset()
	if code := runDomain([]string{"set", "devops.example.com"}, &out); code == 0 || !strings.Contains(out.String(), "needs root") {
		t.Errorf("set without root: code=%d %q", code, out.String())
	}
	out.Reset()
	runDomain([]string{"show"}, &out)
	if strings.TrimSpace(out.String()) != "(none)" {
		t.Errorf("the refused domain was still saved: %q", out.String())
	}
	if b, _ := os.ReadFile(caddyfile); !strings.HasPrefix(string(b), "existing.example.com {") || strings.Contains(string(b), "devops") {
		t.Errorf("the Caddyfile was changed:\n%s", b)
	}

	out.Reset()
	if code := runDomain(nil, &out); code != 2 {
		t.Errorf("no subcommand: code=%d", code)
	}
}
