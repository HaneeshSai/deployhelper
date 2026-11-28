package api

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gittest"
)

const mb = 1 << 20

func TestBuildHeapSizing(t *testing.T) {
	cases := []struct {
		name      string
		mem, swap uint64
		want      int
	}{
		// The server from the field: 936 MB and a 2 GB swap file.
		{"small server with swap", 936 * mb, 2048 * mb, 2584},
		{"small server, no swap", 936 * mb, 0, 536},
		{"tiny server never goes below a workable floor", 512 * mb, 0, 512},
		{"2 GB server", 2048 * mb, 0, 1648},
		{"big server is capped", 32768 * mb, 0, 4096},
	}
	for _, c := range cases {
		if got := buildHeapMB(c.mem, c.swap); got != c.want {
			t.Errorf("%s: got %d MB, want %d", c.name, got, c.want)
		}
	}
}

func TestNodeOptionsRespectTheUsersOwn(t *testing.T) {
	mem, swap := uint64(936*mb), uint64(2048*mb)
	cases := map[string]string{
		"":                                "--max-old-space-size=2584",
		"--trace-warnings":                "--trace-warnings --max-old-space-size=2584",
		"--max-old-space-size=900":        "--max-old-space-size=900", // an explicit choice wins
		"--foo --max-old-space-size=4096": "--foo --max-old-space-size=4096",
	}
	for in, want := range cases {
		if got := nodeOptionsFor(in, mem, swap); got != want {
			t.Errorf("nodeOptionsFor(%q) = %q, want %q", in, got, want)
		}
	}
	if got := nodeOptionsFor("", 0, 0); got != "" {
		t.Errorf("without memory information nothing should be invented: %q", got)
	}
}

func TestDeployEnvAddsTheHeapLimitAndKeepsUserVariables(t *testing.T) {
	a := &db.App{Env: map[string]string{"VITE_API_URL": "https://api.example.com"}}
	env := strings.Join(deployEnv(a), "\n")
	if !strings.Contains(env, "VITE_API_URL=https://api.example.com") {
		t.Errorf("user variable lost:\n%s", env)
	}
	if !strings.Contains(env, "NODE_OPTIONS=--max-old-space-size=") {
		t.Errorf("no heap limit was added:\n%s", env)
	}
	if _, ok := a.Env["NODE_OPTIONS"]; ok {
		t.Error("deployEnv must not modify the saved app settings")
	}
}

func TestDeployScriptMakesTheBuildTheOOMVictim(t *testing.T) {
	script := deployScript(&db.App{Name: "x", Workdir: "/srv/x", Branch: "main", RepoURL: "https://h/o/r.git", AccessMethod: "none"})
	first := strings.Split(script, "\n")
	if first[0] != "set -e" || !strings.Contains(first[1], "oom_score_adj") {
		t.Errorf("the script should lower the build's priority first:\n%s", script)
	}
}

// End to end: the process that runs the build really sees the limit, and its
// OOM score is raised so it is killed before the agent.
func TestBuildProcessSeesTheHeapLimitAndOOMScore(t *testing.T) {
	s := newDeployServer(t)
	bare := gittest.BareRepo(t, t.TempDir())
	a := newApp(t, s, "web", bare, "none", "", "")
	s.DB.Exec(`UPDATE apps SET install_cmd = ? WHERE id = ?`,
		`printf '%s|%s' "$NODE_OPTIONS" "$(cat /proc/self/oom_score_adj 2>/dev/null)" > seen.txt`, a.ID)
	a, _ = s.DB.GetApp(a.ID)

	if status, out := deployAndWait(t, s, a); status != "success" {
		t.Fatalf("deploy failed:\n%s", out)
	}
	b, _ := os.ReadFile(filepath.Join(a.Workdir, "seen.txt"))
	opts, score, _ := strings.Cut(string(b), "|")
	if !strings.HasPrefix(opts, "--max-old-space-size=") {
		t.Errorf("the build saw NODE_OPTIONS=%q", opts)
	}
	if n, err := strconv.Atoi(strings.TrimSpace(score)); err == nil && n < 500 {
		t.Errorf("the build's oom_score_adj is %d, want 500", n)
	}
}
