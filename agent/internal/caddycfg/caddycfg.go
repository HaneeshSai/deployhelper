// Package caddycfg writes the sites deployhelper manages into the server's
// real Caddyfile, inside a marked section it owns. Everything outside the
// markers (a hand-written Caddyfile) is left exactly as it was. Each change is
// checked with `caddy validate` before it goes live and undone if Caddy
// refuses to reload.
package caddycfg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"deployhelper/agent/internal/privileged"
)

const (
	BeginMarker = "# BEGIN deployhelper managed sites (generated; edits between these markers are overwritten)"
	EndMarker   = "# END deployhelper managed sites"

	ModeProxy    = "proxy"    // reverse_proxy to the app's port
	ModeStatic   = "static"   // serve a folder of built files
	ModeCombined = "combined" // static files, with an API path proxied to a backend
	// ModeWebhook forwards only /webhooks/* to the agent and answers 404 to
	// everything else, so a domain given to git hosts can't reach the console.
	ModeWebhook = "webhook"
)

// Site is one Caddy site block, for one app.
type Site struct {
	// HideSecrets keeps .git and .env files from being served. It is set for a site
	// served straight from its checkout; every other site's block is unchanged.
	HideSecrets bool

	App       string   // the app's name, written as a comment
	Domains   []string // every host name, including www. twins
	Mode      string
	Port      int    // proxy: the port to forward to
	Root      string // static/combined: absolute folder of built files
	SPA       bool   // send unknown paths to /index.html
	APIPrefix string // combined: e.g. /api
	APIPort   int    // combined: the backend's port
}

var (
	domainRe = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{1,62}$`)
	rootRe   = regexp.MustCompile(`^/[A-Za-z0-9._@+/-]+$`)
	prefixRe = regexp.MustCompile(`^/[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*$`)
)

// ValidDomain accepts plain lowercase host names. Wildcards are refused
// because they need a DNS challenge; anything with spaces or braces could
// otherwise be smuggled into the Caddyfile.
func ValidDomain(d string) bool { return len(d) <= 253 && domainRe.MatchString(d) }

func ValidRoot(p string) bool {
	return rootRe.MatchString(p) && !strings.Contains(p, "/../") && !strings.HasSuffix(p, "/..")
}

func ValidPrefix(p string) bool { return prefixRe.MatchString(p) }

func (s Site) validate() error {
	if len(s.Domains) == 0 {
		return fmt.Errorf("%s: add at least one domain", s.App)
	}
	for _, d := range s.Domains {
		if !ValidDomain(d) {
			return fmt.Errorf("%q isn't a valid domain (use lowercase names like app.example.com)", d)
		}
	}
	checkPort := func(what string, p int) error {
		if p < 1 || p > 65535 {
			return fmt.Errorf("%s: %s needs a port between 1 and 65535", s.App, what)
		}
		return nil
	}
	switch s.Mode {
	case ModeProxy, ModeWebhook:
		return checkPort("the app", s.Port)
	case ModeStatic:
		if !ValidRoot(s.Root) {
			return fmt.Errorf("%s: the folder of built files must be an absolute path without spaces", s.App)
		}
	case ModeCombined:
		if !ValidRoot(s.Root) {
			return fmt.Errorf("%s: the folder of built files must be an absolute path without spaces", s.App)
		}
		if !ValidPrefix(s.APIPrefix) {
			return fmt.Errorf("%s: the API path must look like /api", s.App)
		}
		return checkPort("the API backend", s.APIPort)
	default:
		return fmt.Errorf("%s: unknown site type %q", s.App, s.Mode)
	}
	return nil
}

func (s Site) block() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# app: %s\n", s.App)
	fmt.Fprintf(&b, "%s {\n", strings.Join(s.Domains, ", "))

	static := func(indent string) {
		fmt.Fprintf(&b, "%sroot * %s\n", indent, s.Root)
		if s.SPA {
			fmt.Fprintf(&b, "%stry_files {path} /index.html\n", indent)
		}
		if s.HideSecrets {
			fmt.Fprintf(&b, "%sfile_server {\n%s    hide .git .env .env.*\n%s}\n", indent, indent, indent)
		} else {
			fmt.Fprintf(&b, "%sfile_server\n", indent)
		}
	}
	switch s.Mode {
	case ModeProxy:
		fmt.Fprintf(&b, "    reverse_proxy localhost:%d\n", s.Port)
	case ModeWebhook:
		fmt.Fprintf(&b, "    handle /webhooks/* {\n        reverse_proxy localhost:%d\n    }\n\n", s.Port)
		b.WriteString("    handle {\n        respond \"not found\" 404\n    }\n")
	case ModeStatic:
		static("    ")
	case ModeCombined:
		fmt.Fprintf(&b, "    handle %s/* {\n        reverse_proxy localhost:%d\n    }\n\n", s.APIPrefix, s.APIPort)
		b.WriteString("    handle {\n")
		static("        ")
		b.WriteString("    }\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// Block renders one site's block on its own (no markers), for previews.
func Block(s Site) (string, error) {
	if err := s.validate(); err != nil {
		return "", err
	}
	return s.block(), nil
}

// Render produces the managed section (markers included) for the given sites,
// ordered by app name so the output is stable. It returns "" for no sites.
func Render(sites []Site) (string, error) {
	if len(sites) == 0 {
		return "", nil
	}
	sorted := append([]Site(nil), sites...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].App < sorted[j].App })

	var b strings.Builder
	b.WriteString(BeginMarker + "\n")
	for i, s := range sorted {
		if err := s.validate(); err != nil {
			return "", err
		}
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(s.block())
	}
	b.WriteString(EndMarker + "\n")
	return b.String(), nil
}

// Splice puts managed into existing, replacing a previous managed section or
// appending one. An empty managed removes the section. Text outside the
// markers is never modified.
func Splice(existing, managed string) (string, error) {
	lines := strings.SplitAfter(existing, "\n")
	begin, end := -1, -1
	for i, l := range lines {
		switch strings.TrimSpace(l) {
		case BeginMarker:
			if begin >= 0 {
				return "", errors.New("the Caddyfile has two deployhelper BEGIN markers; remove the extra one")
			}
			begin = i
		case EndMarker:
			end = i
		}
	}
	if (begin >= 0) != (end >= 0) || (begin >= 0 && end < begin) {
		return "", errors.New("the Caddyfile has an unmatched deployhelper marker; fix or remove the BEGIN/END comment lines")
	}

	if begin >= 0 {
		head := strings.Join(lines[:begin], "")
		tail := strings.Join(lines[end+1:], "")
		if managed == "" {
			return strings.TrimRight(head, "\n") + tailJoin(head, tail), nil
		}
		return head + managed + tail, nil
	}
	if managed == "" {
		return existing, nil
	}
	if existing == "" {
		return managed, nil
	}
	return strings.TrimRight(existing, "\n") + "\n\n" + managed, nil
}

// tailJoin re-attaches whatever followed a removed section, keeping one blank
// line between it and the text before.
func tailJoin(head, tail string) string {
	tail = strings.TrimLeft(tail, "\n")
	switch {
	case tail == "" && strings.TrimSpace(head) == "":
		return ""
	case tail == "":
		return "\n"
	}
	return "\n\n" + tail
}

// ---- applying ----

type Options struct {
	Path         string // the Caddyfile, normally /etc/caddy/Caddyfile
	BackupDir    string // where the previous version is kept
	TempDir      string // where the candidate file is validated
	SudoPassword string // only needed when the agent isn't root
}

func Installed() bool {
	_, err := exec.LookPath("caddy")
	return err == nil
}

func run(ctx context.Context, opt privileged.Options, stdin string, name string, args ...string) (string, error) {
	cmd, err := privileged.Command(ctx, opt, strings.NewReader(stdin), name, args...)
	if err != nil {
		return "", err
	}
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if privileged.IsBadPassword(text) {
			return text, privileged.ErrBadPassword
		}
		return text, fmt.Errorf("%s: %s", name, text)
	}
	return text, nil
}

// validate asks Caddy to parse and check the candidate config without loading it.
func validate(ctx context.Context, tempDir, content string) error {
	if err := os.MkdirAll(tempDir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(tempDir, "Caddyfile-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return err
	}
	f.Close()

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "caddy", "validate", "--config", f.Name(), "--adapter", "caddyfile")
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("Caddy rejected the configuration: %s", tidyCaddyError(string(out), f.Name()))
	}
	return nil
}

// tidyCaddyError trims Caddy's log-style output down to the message that matters.
func tidyCaddyError(out, tmpPath string) string {
	out = strings.ReplaceAll(out, tmpPath, "Caddyfile")
	var keep []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.Contains(l, `"level":"info"`) || strings.Contains(l, `"level":"warn"`) || strings.HasPrefix(l, "Valid configuration") {
			continue
		}
		keep = append(keep, l)
	}
	if len(keep) == 0 {
		return "unknown error"
	}
	if s := strings.Join(keep, " | "); len(s) < 600 {
		return s
	}
	return keep[len(keep)-1]
}

func backup(dir, content string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(dir, "Caddyfile-"+time.Now().UTC().Format("20060102-150405.000"))
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		return "", err
	}
	// Keep the ten newest.
	entries, _ := filepath.Glob(filepath.Join(dir, "Caddyfile-*"))
	sort.Strings(entries)
	for len(entries) > 10 {
		_ = os.Remove(entries[0])
		entries = entries[1:]
	}
	return p, nil
}

func reload(ctx context.Context, priv privileged.Options, path string) error {
	if _, err := exec.LookPath("systemctl"); err == nil {
		if _, err := run(ctx, priv, "", "systemctl", "reload", "caddy"); err == nil {
			return nil
		} else if errors.Is(err, privileged.ErrBadPassword) {
			return err
		}
	}
	_, err := run(ctx, priv, "", "caddy", "reload", "--config", path, "--adapter", "caddyfile")
	return err
}

type Result struct {
	Changed bool   `json:"changed"`
	Backup  string `json:"backup,omitempty"`
}

// Apply installs managed as the section of the Caddyfile and reloads Caddy.
// If validation or the reload fails, the previous Caddyfile is put back.
func Apply(ctx context.Context, opt Options, managed string) (*Result, error) {
	if !Installed() {
		return nil, errors.New("Caddy isn't installed on this server; install it from the System page first")
	}
	cur, err := os.ReadFile(opt.Path)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s: %w", opt.Path, err)
	}
	next, err := Splice(string(cur), managed)
	if err != nil {
		return nil, err
	}
	return ApplyContent(ctx, opt, string(cur), next)
}

// ApplyContent replaces the whole Caddyfile (currently cur) with next, with the
// same safety net as Apply: Caddy validates it first, the old file is backed up,
// and if the reload fails the old file is put back.
func ApplyContent(ctx context.Context, opt Options, cur, next string) (*Result, error) {
	if !Installed() {
		return nil, errors.New("Caddy isn't installed on this server; install it from the System page first")
	}
	if next == cur {
		return &Result{}, nil
	}
	if err := validate(ctx, opt.TempDir, next); err != nil {
		return nil, err
	}

	priv := privileged.Options{Password: opt.SudoPassword}
	bak, err := backup(opt.BackupDir, cur)
	if err != nil {
		return nil, fmt.Errorf("could not back up the Caddyfile: %w", err)
	}
	if _, err := run(ctx, priv, next, "tee", opt.Path); err != nil {
		return nil, fmt.Errorf("could not write %s: %w", opt.Path, err)
	}
	if err := reload(ctx, priv, opt.Path); err != nil {
		// Put the working file back so the site keeps serving.
		if _, rerr := run(ctx, priv, cur, "tee", opt.Path); rerr == nil {
			_ = reload(ctx, priv, opt.Path)
		}
		if errors.Is(err, privileged.ErrBadPassword) {
			return nil, err
		}
		return nil, fmt.Errorf("Caddy failed to reload, so the previous Caddyfile was restored: %w", err)
	}
	return &Result{Changed: true, Backup: bak}, nil
}

// Validate checks content with `caddy validate` without touching the real file.
func Validate(ctx context.Context, tempDir, content string) error {
	if !Installed() {
		return errors.New("Caddy isn't installed on this server")
	}
	return validate(ctx, tempDir, content)
}

// Read returns the Caddyfile. A missing file reads as empty. When the file isn't
// readable by the agent's user, the sudo password (if given) is used to read it.
func Read(ctx context.Context, path, sudoPassword string) (string, error) {
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		return string(b), nil
	case os.IsNotExist(err):
		return "", nil
	case !os.IsPermission(err):
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	out, err := run(ctx, privileged.Options{Password: sudoPassword}, "", "cat", path)
	if err != nil {
		return "", err
	}
	return out + "\n", nil
}

// Backup is one saved earlier version of the Caddyfile.
type Backup struct {
	Name string `json:"name"`
	Time string `json:"time"`
	Size int64  `json:"size"`
}

// Backups lists the saved versions, newest first.
func Backups(dir string) []Backup {
	entries, _ := filepath.Glob(filepath.Join(dir, "Caddyfile-*"))
	sort.Sort(sort.Reverse(sort.StringSlice(entries)))
	var out []Backup
	for _, e := range entries {
		fi, err := os.Stat(e)
		if err != nil {
			continue
		}
		name := filepath.Base(e)
		out = append(out, Backup{Name: name, Time: strings.TrimPrefix(name, "Caddyfile-"), Size: fi.Size()})
	}
	return out
}

// ReadBackup returns a saved version by name; the name must be one of Backups'.
func ReadBackup(dir, name string) (string, error) {
	if filepath.Base(name) != name || !strings.HasPrefix(name, "Caddyfile-") {
		return "", errors.New("unknown backup")
	}
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "", errors.New("unknown backup")
	}
	return string(b), nil
}
