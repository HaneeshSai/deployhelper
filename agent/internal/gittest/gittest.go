// Package gittest starts real git servers for tests: an HTTP server that
// demands a token, and an sshd that only accepts one deploy key. Tests skip
// themselves when the needed binaries aren't installed.
package gittest

import (
	"fmt"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func execPath(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("git not available")
	}
	return strings.TrimSpace(string(out))
}

// BareRepo creates <root>/repo.git with a README commit on branch main.
func BareRepo(t *testing.T, root string) string {
	t.Helper()
	execPath(t)
	bare := filepath.Join(root, "repo.git")
	work := filepath.Join(root, "work")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	os.MkdirAll(work, 0o755)
	git(root, "init", "-q", "--bare", "-b", "main", bare)
	git(work, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(work, "README"), []byte("hello"), 0o644)
	git(work, "add", ".")
	git(work, "commit", "-q", "-m", "init")
	git(work, "push", "-q", bare, "main")
	return bare
}

// TokenServer serves every repo under root over HTTP, requiring basic auth with
// the given username and token. Clone <server.URL>/repo.git.
func TokenServer(t *testing.T, root, username, token string) *httptest.Server {
	t.Helper()
	backend := filepath.Join(execPath(t), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend not available")
	}
	h := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, pw, ok := r.BasicAuth(); !ok || u != username || pw != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// SSHD starts a real sshd (as the current user, no root needed) that accepts
// only publicKey, restricted like a GitHub deploy key to fetching bare. It
// returns the ssh:// URL of the repository.
func SSHD(t *testing.T, dir, bare, publicKey string) (repoURL string, log func() string) {
	t.Helper()
	sshd, err := exec.LookPath("sshd")
	if err != nil {
		t.Skip("sshd not available")
	}
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not available")
	}
	me, err := user.Current()
	if err != nil {
		t.Skip("cannot determine the current user")
	}
	uploadPack := filepath.Join(execPath(t), "git-upload-pack")

	hostKey := filepath.Join(dir, "host_key")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", hostKey).CombinedOutput(); err != nil {
		t.Skipf("ssh-keygen: %v %s", err, out)
	}
	authorized := filepath.Join(dir, "authorized_keys")
	os.WriteFile(authorized, []byte(fmt.Sprintf("restrict,command=\"%s '%s'\" %s\n", uploadPack, bare, publicKey)), 0o600)

	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cfg := filepath.Join(dir, "sshd_config")
	os.WriteFile(cfg, []byte(fmt.Sprintf(`Port %d
ListenAddress 127.0.0.1
HostKey %s
PidFile %s
AuthorizedKeysFile %s
PubkeyAuthentication yes
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM no
StrictModes no
`, port, hostKey, filepath.Join(dir, "sshd.pid"), authorized)), 0o600)

	daemon := exec.Command(sshd, "-D", "-e", "-f", cfg)
	var logbuf strings.Builder
	daemon.Stderr = &logbuf
	if err := daemon.Start(); err != nil {
		t.Skipf("cannot start sshd: %v", err)
	}
	t.Cleanup(func() { daemon.Process.Kill(); daemon.Wait() })
	for i := 0; i < 30; i++ {
		if c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			c.Close()
			return fmt.Sprintf("ssh://%s@127.0.0.1:%d/repo.git", me.Username, port), logbuf.String
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Skipf("sshd did not come up:\n%s", logbuf.String())
	return "", nil
}
