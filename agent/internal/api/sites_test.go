package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type scannedSites struct {
	Installed bool `json:"installed"`
	Sites     []struct {
		Addresses []string `json:"addresses"`
		Kind      string   `json:"kind"`
		Managed   bool     `json:"managed"`
		App       string   `json:"app"`
		Projects  []struct {
			BuildDir   string `json:"buildDir"`
			Framework  string `json:"framework"`
			OutputDir  string `json:"outputDir"`
			RepoWebURL string `json:"repoWebUrl"`
			RepoURL    string `json:"repoUrl"`
			Branch     string `json:"branch"`
			Commit     string `json:"commit"`
			HasIndex   bool   `json:"hasIndex"`
		} `json:"projects"`
		Upstreams []struct {
			Target  string `json:"target"`
			Port    int    `json:"port"`
			Local   bool   `json:"local"`
			Found   bool   `json:"found"`
			Process string `json:"process"`
		} `json:"upstreams"`
	} `json:"sites"`
}

func TestSitesPageFindsFrontendProjectsAndBackendListeners(t *testing.T) {
	s, caddyfile := siteServer(t)

	// A React/Vite frontend checked out from GitHub, served from its dist folder.
	proj := filepath.Join(t.TempDir(), "shop-web")
	for path, body := range map[string]string{
		".git/config":          "[remote \"origin\"]\n\turl = https://ci-bot:ghp_TOPSECRET@github.com/acme/shop-web.git\n",
		".git/HEAD":            "ref: refs/heads/main\n",
		".git/refs/heads/main": "0123456789abcdef0123456789abcdef01234567\n",
		"package.json":         `{"name":"shop-web","scripts":{"build":"vite build"},"dependencies":{"react":"18"},"devDependencies":{"vite":"5"}}`,
		"dist/index.html":      "<html></html>",
	} {
		full := filepath.Join(proj, path)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(body), 0o644)
	}
	os.WriteFile(caddyfile, []byte(fmt.Sprintf(`shop.example.com {
	root * %s/dist
	try_files {path} /index.html
	file_server
}

api.example.com {
	reverse_proxy localhost:4000
}

remote.example.com {
	reverse_proxy 10.0.0.9:4000
}

old.example.com {
	redir https://shop.example.com{uri} permanent
}
`, proj)), 0o644)

	// A stand-in ss: a "node" program listens on 4000.
	dir := filepath.Dir(caddyfile)
	os.WriteFile(filepath.Join(dir, "ss"), []byte("#!/bin/sh\necho 'tcp LISTEN 0 511 127.0.0.1:4000 0.0.0.0:* users:((\"node\",pid=4242,fd=3))'\n"), 0o755)

	code, raw := do(t, s.handleSitesScan, "POST", `{"sudoPassword":"secret"}`, nil)
	if code != 200 {
		t.Fatalf("scan: %d %s", code, raw)
	}
	if strings.Contains(raw, "TOPSECRET") || strings.Contains(raw, "ci-bot") {
		t.Fatalf("a credential from the git remote reached the response:\n%s", raw)
	}
	var out scannedSites
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Sites) != 4 {
		t.Fatalf("found %d sites, want 4: %s", len(out.Sites), raw)
	}
	by := map[string]int{}
	for i, st := range out.Sites {
		by[st.Addresses[0]] = i
	}

	shop := out.Sites[by["shop.example.com"]]
	if shop.Kind != "frontend" || len(shop.Projects) != 1 {
		t.Fatalf("shop = %+v", shop)
	}
	p := shop.Projects[0]
	if p.Framework != "React (Vite)" || p.OutputDir != "dist" || !p.HasIndex || p.Branch != "main" ||
		p.RepoWebURL != "https://github.com/acme/shop-web" || p.Commit != "0123456789abcdef0123456789abcdef01234567" {
		t.Errorf("frontend project = %+v", p)
	}

	api := out.Sites[by["api.example.com"]]
	if api.Kind != "backend" || len(api.Upstreams) != 1 {
		t.Fatalf("api = %+v", api)
	}
	if u := api.Upstreams[0]; !u.Local || !u.Found || u.Port != 4000 || u.Process != "node" {
		t.Errorf("backend listener = %+v", u)
	}

	remote := out.Sites[by["remote.example.com"]]
	if u := remote.Upstreams[0]; u.Local || u.Found {
		t.Errorf("a proxy to another machine must not be matched to a local process: %+v", u)
	}
	if out.Sites[by["old.example.com"]].Kind != "redirect" {
		t.Errorf("old = %+v", out.Sites[by["old.example.com"]])
	}
}

func TestSitesPageMarksTheSitesDeployhelperPublishedItself(t *testing.T) {
	s, _ := siteServer(t)
	app := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	s.DB.Exec(`UPDATE apps SET port = 5100 WHERE id = ?`, app.ID)
	if code, raw := putSite(t, s, app.ID, `{"mode":"proxy","domains":["shop.example.com"]}`); code != 200 {
		t.Fatalf("publish: %d %s", code, raw)
	}
	code, raw := do(t, s.handleSitesScan, "POST", `{"sudoPassword":"secret"}`, nil)
	if code != 200 {
		t.Fatalf("scan: %d %s", code, raw)
	}
	var out scannedSites
	json.Unmarshal([]byte(raw), &out)
	found := false
	for _, st := range out.Sites {
		if st.Managed && st.App == "shop" {
			found = true
		}
	}
	if !found {
		t.Errorf("the app's own site should be marked as deployhelper's: %s", raw)
	}
}
