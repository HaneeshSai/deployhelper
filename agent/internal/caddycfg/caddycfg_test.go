package caddycfg

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"deployhelper/agent/internal/privileged"
)

// The three site shapes below mirror a typical hand-written Caddyfile.
var sample = []Site{
	{App: "backend", Domains: []string{"backend.example.com"}, Mode: ModeProxy, Port: 5005},
	{App: "portfolio", Domains: []string{"portfolio.example.com", "www.portfolio.example.com"}, Mode: ModeStatic,
		Root: "/home/ubuntu/portfolio/dist", SPA: true},
	{App: "shop", Domains: []string{"example.org", "www.example.org"}, Mode: ModeCombined,
		Root: "/home/ubuntu/shop/frontend/web/dist", SPA: true, APIPrefix: "/api", APIPort: 5005},
}

const want = `# BEGIN deployhelper managed sites (generated; edits between these markers are overwritten)
# app: backend
backend.example.com {
    reverse_proxy localhost:5005
}

# app: portfolio
portfolio.example.com, www.portfolio.example.com {
    root * /home/ubuntu/portfolio/dist
    try_files {path} /index.html
    file_server
}

# app: shop
example.org, www.example.org {
    handle /api/* {
        reverse_proxy localhost:5005
    }

    handle {
        root * /home/ubuntu/shop/frontend/web/dist
        try_files {path} /index.html
        file_server
    }
}
# END deployhelper managed sites
`

func TestRenderMatchesYourHandWrittenBlocks(t *testing.T) {
	got, err := Render(sample)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("rendered:\n%s\nwant:\n%s", got, want)
	}
	// Order must not depend on how the apps were listed.
	rev := []Site{sample[2], sample[1], sample[0]}
	if again, _ := Render(rev); again != want {
		t.Error("output must be sorted so re-applying doesn't churn the file")
	}
	if out, err := Render(nil); out != "" || err != nil {
		t.Errorf("no sites should render nothing: %q %v", out, err)
	}
	noSPA := Site{App: "docs", Domains: []string{"docs.example.com"}, Mode: ModeStatic, Root: "/srv/docs"}
	if out, _ := Render([]Site{noSPA}); strings.Contains(out, "try_files") {
		t.Error("a non-SPA static site must not rewrite to index.html")
	}
}

func TestRenderRefusesAnythingThatCouldBreakOrInjectIntoTheCaddyfile(t *testing.T) {
	base := Site{App: "x", Domains: []string{"x.example.com"}, Mode: ModeStatic, Root: "/srv/x", SPA: true}
	bad := map[string]func(*Site){
		"newline in domain":   func(s *Site) { s.Domains = []string{"x.example.com\n}\nevil.com {"} },
		"brace in domain":     func(s *Site) { s.Domains = []string{"x.example.com {"} },
		"space in domain":     func(s *Site) { s.Domains = []string{"a b.example.com"} },
		"wildcard domain":     func(s *Site) { s.Domains = []string{"*.example.com"} },
		"uppercase domain":    func(s *Site) { s.Domains = []string{"X.Example.com"} },
		"no dot":              func(s *Site) { s.Domains = []string{"localhost"} },
		"no domains":          func(s *Site) { s.Domains = nil },
		"space in root":       func(s *Site) { s.Root = "/srv/my site" },
		"newline in root":     func(s *Site) { s.Root = "/srv/x\nfile_server browse" },
		"relative root":       func(s *Site) { s.Root = "dist" },
		"root traversal":      func(s *Site) { s.Root = "/srv/x/../../etc" },
		"unknown mode":        func(s *Site) { s.Mode = "run" },
		"proxy without port":  func(s *Site) { s.Mode, s.Port = ModeProxy, 0 },
		"port out of range":   func(s *Site) { s.Mode, s.Port = ModeProxy, 70000 },
		"bad api prefix":      func(s *Site) { s.Mode, s.APIPrefix, s.APIPort = ModeCombined, "/api }", 5000 },
		"api prefix no slash": func(s *Site) { s.Mode, s.APIPrefix, s.APIPort = ModeCombined, "api", 5000 },
		"combined no port":    func(s *Site) { s.Mode, s.APIPrefix, s.APIPort = ModeCombined, "/api", 0 },
	}
	for name, mutate := range bad {
		s := base
		mutate(&s)
		if out, err := Render([]Site{s}); err == nil {
			t.Errorf("%s was accepted:\n%s", name, out)
		}
	}
}

const handWritten = `portfolio.old.com {
    root * /home/ubuntu/portfolio/dist
    file_server
}

n8n.example.com {
    reverse_proxy localhost:5678
}
`

func TestSpliceNeverTouchesHandWrittenSites(t *testing.T) {
	managed, _ := Render(sample)

	added, err := Splice(handWritten, managed)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(added, handWritten) {
		t.Errorf("hand-written text must stay first and unchanged:\n%s", added)
	}
	if strings.Count(added, BeginMarker) != 1 {
		t.Error("expected exactly one managed section")
	}

	// Replacing is idempotent, and swaps only what is between the markers.
	again, _ := Splice(added, managed)
	if again != added {
		t.Error("applying the same sites twice must not change the file")
	}
	other, _ := Render([]Site{{App: "solo", Domains: []string{"solo.example.com"}, Mode: ModeProxy, Port: 4000}})
	replaced, _ := Splice(added, other)
	if !strings.HasPrefix(replaced, handWritten) || strings.Contains(replaced, "shop") || !strings.Contains(replaced, "solo.example.com") {
		t.Errorf("replacement wrong:\n%s", replaced)
	}

	// Text after the section is preserved too.
	sandwiched := added + "\nafter.example.com {\n    reverse_proxy localhost:1\n}\n"
	out, _ := Splice(sandwiched, other)
	if !strings.Contains(out, "after.example.com") {
		t.Error("content after the managed section was lost")
	}

	// Removing every managed site puts the file back as it was.
	removed, err := Splice(added, "")
	if err != nil || strings.TrimSpace(removed) != strings.TrimSpace(handWritten) {
		t.Errorf("removal: %v\n%s", err, removed)
	}
	if got, _ := Splice("", ""); got != "" {
		t.Errorf("empty stays empty: %q", got)
	}
	if got, _ := Splice("", managed); got != managed {
		t.Error("an empty Caddyfile becomes just the managed section")
	}
}

func TestSpliceRefusesBrokenMarkers(t *testing.T) {
	for name, in := range map[string]string{
		"begin only": handWritten + BeginMarker + "\nfoo\n",
		"end only":   handWritten + EndMarker + "\n",
		"reversed":   EndMarker + "\n" + BeginMarker + "\n",
		"two begins": BeginMarker + "\n" + EndMarker + "\n" + BeginMarker + "\n" + EndMarker + "\n",
	} {
		if _, err := Splice(in, "x\n"); err == nil {
			t.Errorf("%s: a damaged marker pair must be reported, not guessed at", name)
		}
	}
}

// ---- Apply, with stand-ins for caddy and systemctl ----

type fakeEnv struct {
	dir      string
	caddyLog string
	path     string
}

// fakeTools puts stand-in caddy, systemctl and sudo on PATH. `caddy validate`
// fails when the file contains INVALID; `caddy reload` fails when it contains
// BREAKS_ON_RELOAD. Every call is logged.
func fakeTools(t *testing.T, initial string) fakeEnv {
	t.Helper()
	if privileged.IsRoot() {
		t.Skip("uses the sudo path")
	}
	dir := t.TempDir()
	e := fakeEnv{dir: dir, caddyLog: filepath.Join(dir, "calls.log"), path: filepath.Join(dir, "Caddyfile")}
	os.WriteFile(e.path, []byte(initial), 0o644)

	caddy := "#!/bin/sh\necho \"caddy $*\" >> " + e.caddyLog + "\n" +
		"if [ \"$1\" = validate ]; then cfg=$3; grep -q INVALID \"$cfg\" && { echo 'Error: adapting config: ambiguous site definition: dup.example.com' >&2; exit 1; }; echo 'Valid configuration'; exit 0; fi\n" +
		"if [ \"$1\" = reload ]; then grep -q BREAKS_ON_RELOAD \"$3\" && { echo 'reload failed' >&2; exit 1; }; exit 0; fi\nexit 0\n"
	systemctl := "#!/bin/sh\necho \"systemctl $*\" >> " + e.caddyLog + "\ngrep -q BREAKS_ON_RELOAD " + e.path + " && { echo 'reload failed' >&2; exit 1; }\nexit 0\n"
	sudo := "#!/bin/sh\nwhile [ \"${1#-}\" != \"$1\" ]; do case $1 in -p|-u) shift 2 ;; --) shift; break ;; *) shift ;; esac; done\nIFS= read -r pw\n[ \"$pw\" = secret ] || { echo 'Sorry, try again.' >&2; exit 1; }\nexec \"$@\"\n"
	for name, body := range map[string]string{"caddy": caddy, "systemctl": systemctl, "sudo": sudo} {
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return e
}

func (e fakeEnv) opts() Options {
	return Options{Path: e.path, BackupDir: filepath.Join(e.dir, "bak"), TempDir: filepath.Join(e.dir, "tmp"), SudoPassword: "secret"}
}

func (e fakeEnv) read() string { b, _ := os.ReadFile(e.path); return string(b) }
func (e fakeEnv) log() string  { b, _ := os.ReadFile(e.caddyLog); return string(b) }

func TestApplyWritesValidatesReloadsAndBacksUp(t *testing.T) {
	e := fakeTools(t, handWritten)
	managed, _ := Render(sample)

	res, err := Apply(context.Background(), e.opts(), managed)
	if err != nil || !res.Changed {
		t.Fatalf("apply: %v %+v", err, res)
	}
	if !strings.HasPrefix(e.read(), handWritten) || !strings.Contains(e.read(), "example.org, www.example.org") {
		t.Errorf("file after apply:\n%s", e.read())
	}
	if b, _ := os.ReadFile(res.Backup); string(b) != handWritten {
		t.Error("the previous Caddyfile must be backed up untouched")
	}
	log := e.log()
	if strings.Index(log, "caddy validate") > strings.Index(log, "systemctl reload") || !strings.Contains(log, "systemctl reload caddy") {
		t.Errorf("must validate before reloading:\n%s", log)
	}

	// Nothing to change means no reload and no new backup.
	os.WriteFile(e.caddyLog, nil, 0o644)
	if res, err := Apply(context.Background(), e.opts(), managed); err != nil || res.Changed {
		t.Errorf("no-op apply: %v %+v", err, res)
	}
	if strings.Contains(e.log(), "reload") {
		t.Error("an unchanged file must not trigger a reload")
	}
}

func TestApplyLeavesTheFileAloneWhenCaddyRejectsIt(t *testing.T) {
	e := fakeTools(t, handWritten)
	bad, _ := Render([]Site{{App: "dup", Domains: []string{"dup.example.com"}, Mode: ModeProxy, Port: 1}})
	bad = strings.Replace(bad, "# app: dup", "# app: dup INVALID", 1)

	_, err := Apply(context.Background(), e.opts(), bad)
	if err == nil || !strings.Contains(err.Error(), "ambiguous site definition") {
		t.Fatalf("Caddy's own message should reach the user, got %v", err)
	}
	if e.read() != handWritten {
		t.Error("a rejected config must never be written to the real Caddyfile")
	}
	if strings.Contains(e.log(), "reload") {
		t.Error("nothing should be reloaded after a failed validation")
	}
}

func TestApplyRestoresThePreviousFileWhenReloadFails(t *testing.T) {
	e := fakeTools(t, handWritten)
	site := Site{App: "risky", Domains: []string{"risky.example.com"}, Mode: ModeProxy, Port: 1}
	managed, _ := Render([]Site{site})
	managed = strings.Replace(managed, "# app: risky", "# app: risky BREAKS_ON_RELOAD", 1)

	_, err := Apply(context.Background(), e.opts(), managed)
	if err == nil || !strings.Contains(err.Error(), "previous Caddyfile was restored") {
		t.Fatalf("got %v", err)
	}
	if e.read() != handWritten {
		t.Errorf("the working Caddyfile must be put back:\n%s", e.read())
	}
}

func TestApplyNeedsARightSudoPassword(t *testing.T) {
	e := fakeTools(t, handWritten)
	managed, _ := Render(sample)
	opt := e.opts()
	opt.SudoPassword = "wrong"
	if _, err := Apply(context.Background(), opt, managed); err == nil {
		t.Fatal("a wrong password must fail")
	}
	if e.read() != handWritten {
		t.Error("nothing may be written without privileges")
	}
	opt.SudoPassword = ""
	if _, err := Apply(context.Background(), opt, managed); err == nil {
		t.Fatal("no password must fail off a server")
	}
}

// If a real Caddy is available, check that what we generate is valid Caddy
// syntax, next to blocks in the style of a hand-written file.
func TestRealCaddyAcceptsTheGeneratedConfig(t *testing.T) {
	if _, err := exec.LookPath("caddy"); err != nil {
		t.Skip("caddy not installed")
	}
	if out, _ := exec.Command("caddy", "version").Output(); strings.Contains(string(out), "fake") {
		t.Skip("stand-in caddy on PATH")
	}
	managed, _ := Render(sample)
	full, _ := Splice(handWritten, managed)
	if err := validate(context.Background(), t.TempDir(), full); err != nil {
		t.Fatalf("real Caddy rejected the generated Caddyfile:\n%v\n%s", err, full)
	}

	// A domain that is already served by a hand-written block must be caught.
	clash, _ := Splice("example.org {\n    respond \"hi\"\n}\n", managed)
	if err := validate(context.Background(), t.TempDir(), clash); err == nil {
		t.Error("a duplicate site definition should be rejected by Caddy")
	}
}
