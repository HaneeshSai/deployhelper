package dbscan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatchUnit(t *testing.T) {
	for unit, want := range map[string]bool{
		"postgresql.service":                 true,
		"postgresql@16-main.service":         true,
		"mysql.service":                      true,
		"mysqld.service":                     true,
		"mariadb.service":                    true,
		"redis-server.service":               true,
		"redis.service":                      true,
		"mongod.service":                     true,
		"nginx.service":                      false,
		"prometheus-mysqld-exporter.service": false,
		"postgres-backup.service":            false,
	} {
		prefixes := []string{"postgresql", "mysql", "mariadb", "redis", "mongod"}
		if got := matchUnit(unit, prefixes); got != want {
			t.Errorf("matchUnit(%q) = %v, want %v", unit, got, want)
		}
	}
}

func writeSQLite(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, size)
	copy(b, sqliteMagic)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindSQLiteChecksTheHeaderAndSkipsNoise(t *testing.T) {
	root := t.TempDir()
	writeSQLite(t, filepath.Join(root, "shop", "repo", "data", "app.db"), 4096)
	writeSQLite(t, filepath.Join(root, "blog", "db.sqlite3"), 8192)
	// not SQLite despite the name
	os.WriteFile(filepath.Join(root, "shop", "cache.db"), []byte(strings.Repeat("x", 500)), 0o644)
	// dependency and hidden folders are skipped
	writeSQLite(t, filepath.Join(root, "shop", "repo", "node_modules", "pkg", "test.db"), 4096)
	writeSQLite(t, filepath.Join(root, ".hidden", "secret.db"), 4096)
	// too deep
	writeSQLite(t, filepath.Join(root, "a", "b", "c", "d", "e", "f", "deep.db"), 4096)
	// a symlink to a real database is not followed
	os.Symlink(filepath.Join(root, "blog", "db.sqlite3"), filepath.Join(root, "link.db"))

	got := FindSQLite(context.Background(), []string{root, "relative/path"})
	var names []string
	for _, f := range got {
		names = append(names, strings.TrimPrefix(f.Path, root))
	}
	want := []string{"/blog/db.sqlite3", "/shop/repo/data/app.db"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("found %v, want %v", names, want)
	}
	if got[0].Size != 8192 {
		t.Errorf("size = %d", got[0].Size)
	}
}

func TestFindSQLiteStopsWhenAskedTo(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 5; i++ {
		writeSQLite(t, filepath.Join(root, "d", string(rune('a'+i))+".db"), 4096)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := FindSQLite(ctx, []string{root}); len(got) != 0 {
		t.Errorf("a cancelled scan returned %d files", len(got))
	}
}
