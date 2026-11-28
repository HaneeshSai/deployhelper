package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"deployhelper/agent/internal/wsstream"
)

// fakeJournalctl prints a few lines, then stays open like `journalctl -f`.
func fakeJournalctl(t *testing.T) (pidFile string) {
	t.Helper()
	dir := t.TempDir()
	pidFile = filepath.Join(dir, "pid")
	script := "#!/bin/sh\necho $$ > " + pidFile + "\n" +
		"echo \"args: $*\"\necho '2026-09-24T10:00:00 host app[1]: started'\necho '2026-09-24T10:00:01 host app[1]: ERROR boom'\n" +
		"exec sleep 60\n"
	if err := os.WriteFile(filepath.Join(dir, "journalctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return pidFile
}

func TestLogStreamFollowsAndStopsWhenBrowserLeaves(t *testing.T) {
	pidFile := fakeJournalctl(t)
	s := newDeployServer(t)
	s.logSlots = make(chan struct{}, 2)
	s.termSlots = make(chan struct{}, 1)
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")

	srv := httptest.NewServer(http.HandlerFunc(s.handleLogStream))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "?source=app:" + a.ID + "&lines=50"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	var got []string
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for len(got) < 3 {
		var l wsstream.Line
		if err := conn.ReadJSON(&l); err != nil {
			t.Fatalf("read (have %v): %v", got, err)
		}
		got = append(got, l.Text)
	}
	if !strings.Contains(got[0], "-u deployhelper-shop.service") || !strings.Contains(got[0], "-n 50") || !strings.Contains(got[0], "-f") {
		t.Errorf("journalctl was started with the wrong arguments: %q", got[0])
	}
	if !strings.Contains(got[2], "ERROR boom") {
		t.Errorf("log lines not relayed: %v", got)
	}

	// Closing the browser must stop journalctl rather than leak the process.
	b, _ := os.ReadFile(pidFile)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	conn.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Errorf("journalctl (pid %d) kept running after the browser disconnected", pid)
}

func TestLogSourcesAndUnknownSource(t *testing.T) {
	s := newDeployServer(t)
	s.logSlots = make(chan struct{}, 1)
	a := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")

	code, raw := do(t, s.handleLogSources, "GET", "", nil)
	var got []logSource
	json.Unmarshal([]byte(raw), &got)
	ids := map[string]bool{}
	for _, l := range got {
		ids[l.ID] = true
	}
	if code != 200 || !ids["app:"+a.ID] || !ids["agent"] || !ids["postgresql"] {
		t.Errorf("sources: %d %s", code, raw)
	}

	req := httptest.NewRequest("GET", "/x?source=../../etc/passwd", nil)
	rec := httptest.NewRecorder()
	s.handleLogStream(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("an unknown source must be refused, got %d", rec.Code)
	}
}
