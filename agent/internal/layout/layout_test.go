package layout

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureCreatesFoldersWithSafeModes(t *testing.T) {
	root := t.TempDir()
	p, err := New(filepath.Join(root, "data"), filepath.Join(root, "apps"))
	if err != nil {
		t.Fatal(err)
	}
	// A pre-existing, too-open data dir must be tightened, not trusted.
	if err := os.MkdirAll(p.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{p.Data, p.Logs(), p.Keys(), p.SSH(), p.Bin()} {
		fi, err := os.Stat(d)
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: mode %v err %v, want 0700", d, fi.Mode().Perm(), err)
		}
	}
	if fi, err := os.Stat(p.Apps); err != nil || !fi.IsDir() {
		t.Errorf("apps dir missing: %v", err)
	}
}

func TestPathsStaySeparate(t *testing.T) {
	p := Paths{Data: "/var/lib/deployhelper", Apps: "/srv/deployhelper/apps"}
	if got := p.RepoDir("shop"); got != "/srv/deployhelper/apps/shop/repo" {
		t.Errorf("repo dir %s", got)
	}
	if got := p.KeyPath("abc"); got != "/var/lib/deployhelper/keys/abc/id_ed25519" {
		t.Errorf("key path %s", got)
	}
}

func TestAppNameRe(t *testing.T) {
	for _, ok := range []string{"shop", "my-api", "a1", "0day"} {
		if !AppNameRe.MatchString(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "Shop", "../etc", "a/b", "a.b", "-x", "has space", "x_y", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		if AppNameRe.MatchString(bad) {
			t.Errorf("%q should be rejected", bad)
		}
	}
}
