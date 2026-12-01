// Package dbscan finds the databases already on the server: the engines that are
// installed or running (PostgreSQL, MySQL/MariaDB, Redis, MongoDB) and SQLite
// files sitting in app folders. It only looks; it never reads table contents.
package dbscan

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"deployhelper/agent/internal/firewall"
	"deployhelper/agent/internal/services"
)

// Engine is one kind of database server.
type Engine struct {
	ID        string   `json:"id"`   // postgres | mysql | redis | mongodb
	Name      string   `json:"name"` // PostgreSQL, MySQL / MariaDB, ...
	Installed bool     `json:"installed"`
	Running   bool     `json:"running"`
	Version   string   `json:"version"`
	Binary    string   `json:"binary"`
	Port      int      `json:"port"`     // 0 when nothing is listening
	Exposure  string   `json:"exposure"` // public | local | ""
	Units     []string `json:"units"`    // systemd units that run it
	Process   string   `json:"process"`
	// Managed is filled in by the API: PostgreSQL is connected to the built-in manager.
	Managed bool `json:"managed"`
}

type engineSpec struct {
	id, name  string
	binaries  []string // any of these on PATH means it is installed
	versionOf string   // binary to ask for --version
	verArgs   []string
	ports     []int
	procs     []string // process names that mean this engine
	units     []string // unit-name prefixes
}

var specs = []engineSpec{
	{id: "postgres", name: "PostgreSQL", binaries: []string{"psql", "postgres", "pg_ctl", "pg_ctlcluster"}, versionOf: "psql", verArgs: []string{"--version"},
		ports: []int{5432, 5433, 5434}, procs: []string{"postgres", "postmaster"}, units: []string{"postgresql"}},
	{id: "mysql", name: "MySQL / MariaDB", binaries: []string{"mysqld", "mariadbd", "mysql", "mariadb"}, versionOf: "mysqld", verArgs: []string{"--version"},
		ports: []int{3306}, procs: []string{"mysqld", "mariadbd"}, units: []string{"mysql", "mysqld", "mariadb"}},
	{id: "redis", name: "Redis", binaries: []string{"redis-server", "redis-cli", "valkey-server"}, versionOf: "redis-server", verArgs: []string{"--version"},
		ports: []int{6379}, procs: []string{"redis-server", "valkey-server", "redis-rdb-bgsave"}, units: []string{"redis", "valkey"}},
	{id: "mongodb", name: "MongoDB", binaries: []string{"mongod", "mongosh"}, versionOf: "mongod", verArgs: []string{"--version"},
		ports: []int{27017}, procs: []string{"mongod"}, units: []string{"mongod", "mongodb"}},
}

func lookPathAny(names []string) string {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func versionLine(ctx context.Context, bin string, args []string) string {
	p, err := exec.LookPath(bin)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, p, args...).CombinedOutput()
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(line)
}

// matchUnit reports whether unit (postgresql@16-main.service, mysql.service)
// belongs to a family prefix such as "postgresql".
func matchUnit(unit string, prefixes []string) bool {
	name := strings.TrimSuffix(unit, ".service")
	for _, p := range prefixes {
		if name == p || name == p+"d" || strings.HasPrefix(name, p+"@") || strings.HasPrefix(name, p+"-") {
			return true
		}
	}
	return false
}

// Engines reports which database servers exist and are running.
func Engines(ctx context.Context) []Engine {
	ports, _ := firewall.Listening(ctx)
	var units []services.Service
	if services.Available() {
		units, _ = services.List(ctx)
	}

	out := make([]Engine, 0, len(specs))
	for _, sp := range specs {
		e := Engine{ID: sp.id, Name: sp.name, Units: []string{}}
		e.Binary = lookPathAny(sp.binaries)
		e.Installed = e.Binary != ""

		for _, u := range units {
			if u.Load == "loaded" && matchUnit(u.Unit, sp.units) {
				e.Installed = true
				e.Units = append(e.Units, u.Unit)
				if u.Active == "active" {
					e.Running = true
				}
			}
		}
		// A listener on the engine's port, or a process with its name, means it is running
		// even when it wasn't started by a unit we recognise (a container, a manual start).
		for _, p := range ports {
			if p.Proto != "tcp" {
				continue
			}
			byName := false
			for _, pn := range sp.procs {
				if p.Process == pn {
					byName = true
				}
			}
			byPort := false
			for _, sport := range sp.ports {
				if p.Port == sport {
					byPort = true
				}
			}
			if byName || (byPort && p.Process == "") {
				if e.Port == 0 || p.Port == sp.ports[0] {
					e.Port, e.Exposure, e.Process = p.Port, p.Exposure, p.Process
				}
				e.Running, e.Installed = true, true
			}
		}
		if e.Installed {
			e.Version = versionLine(ctx, sp.versionOf, sp.verArgs)
		}
		out = append(out, e)
	}
	return out
}

// ---- SQLite files ----

// SQLiteFile is a SQLite database found on disk.
type SQLiteFile struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Root     string `json:"root"` // the scanned folder it was found under
}

var sqliteMagic = []byte("SQLite format 3\x00")

var skipDirs = map[string]bool{
	"node_modules": true, ".git": true, "vendor": true, ".cache": true, "target": true,
	"__pycache__": true, ".venv": true, "venv": true, "dist": true, "build": true, ".next": true,
}

func looksLikeSQLiteName(n string) bool {
	n = strings.ToLower(n)
	for _, ext := range []string{".db", ".sqlite", ".sqlite3", ".db3"} {
		if strings.HasSuffix(n, ext) {
			return true
		}
	}
	return false
}

func isSQLite(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, len(sqliteMagic))
	if _, err := io.ReadFull(f, head); err != nil {
		return false
	}
	return bytes.Equal(head, sqliteMagic)
}

const (
	maxDepth = 5
	maxFiles = 200
)

// FindSQLite looks for SQLite database files under the given folders. The file
// header is checked, so a stray .db that isn't SQLite is not listed. Hidden
// folders, dependency folders and symlinks are skipped.
func FindSQLite(ctx context.Context, roots []string) []SQLiteFile {
	seen := map[string]bool{}
	var found []SQLiteFile
	for _, root := range roots {
		root = filepath.Clean(root)
		if !filepath.IsAbs(root) {
			continue
		}
		base := strings.Count(root, string(filepath.Separator))
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil || len(found) >= maxFiles {
				return filepath.SkipAll
			}
			if err != nil {
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if p != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
					return filepath.SkipDir
				}
				if strings.Count(p, string(filepath.Separator))-base >= maxDepth {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 || !looksLikeSQLiteName(d.Name()) || seen[p] {
				return nil
			}
			info, err := d.Info()
			if err != nil || info.Size() < 100 || !isSQLite(p) {
				return nil
			}
			seen[p] = true
			found = append(found, SQLiteFile{Path: p, Size: info.Size(), Modified: info.ModTime().UTC().Format(time.RFC3339), Root: root})
			return nil
		})
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Path < found[j].Path })
	return found
}
