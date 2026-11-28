package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deployhelper/agent/internal/privileged"
)

func fakeSudoOnPath(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/bash\nwhile [[ $1 == -* ]]; do case $1 in -u|-p) shift 2 ;; --) shift; break ;; *) shift ;; esac; done\n" +
		"IFS= read -r pw\nif [[ $pw != secret ]]; then echo 'Sorry, try again.' >&2; exit 1; fi\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func TestSudoForFlow(t *testing.T) {
	if privileged.IsRoot() {
		t.Skip("root never needs a password")
	}
	fakeSudoOnPath(t)
	s := &Server{sudoLimiter: newRateLimiter(2, time.Minute)}

	call := func(body string) (int, string, bool) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		pw, ok := s.sudoFor(rec, req)
		return rec.Code, pw, ok
	}

	if code, _, ok := call(""); ok || code != http.StatusConflict {
		t.Errorf("no password: got %d ok=%v, want 409", code, ok)
	}
	if code, _, ok := call(`{"sudoPassword":"nope"}`); ok || code != http.StatusForbidden {
		t.Errorf("wrong password: got %d ok=%v, want 403", code, ok)
	}
	if code, _, ok := call(`{"sudoPassword":"nope"}`); ok || code != http.StatusForbidden {
		t.Errorf("second wrong password: got %d ok=%v, want 403", code, ok)
	}
	// Two failures used the allowance: even the right password is held back so a
	// third wrong guess can never reach PAM and lock the account.
	if code, _, ok := call(`{"sudoPassword":"secret"}`); ok || code != http.StatusTooManyRequests {
		t.Errorf("after two failures: got %d ok=%v, want 429", code, ok)
	}
}

func TestSudoForAcceptsRightPassword(t *testing.T) {
	if privileged.IsRoot() {
		t.Skip("root never needs a password")
	}
	fakeSudoOnPath(t)
	s := &Server{sudoLimiter: newRateLimiter(2, time.Minute)}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"sudoPassword":"secret"}`))
	req.RemoteAddr = "127.0.0.1:1234"
	if pw, ok := s.sudoFor(rec, req); !ok || pw != "secret" {
		t.Errorf("right password: ok=%v pw=%q code=%d", ok, pw, rec.Code)
	}
}
