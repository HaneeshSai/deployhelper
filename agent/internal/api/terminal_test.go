package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestTerminalRoundTrip(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("/bin/bash not available")
	}
	t.Setenv("SHELL", "/bin/bash")

	s := &Server{termSlots: make(chan struct{}, 2)}
	srv := httptest.NewServer(http.HandlerFunc(s.handleTerminal))
	defer srv.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	send := func(m termMsg) {
		b, _ := json.Marshal(m)
		if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	send(termMsg{T: "r", C: 100, R: 30})
	// The shell echoes the typed text back, so only the computed result proves it ran.
	send(termMsg{T: "i", D: "echo hello-$((1+2))\n"})

	var out strings.Builder
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for !strings.Contains(out.String(), "hello-3") {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("waiting for output, got %q: %v", out.String(), err)
		}
		out.Write(data)
	}

	send(termMsg{T: "i", D: "exit\n"})
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break // socket closes once the shell exits
		}
	}
}

func TestTerminalLimit(t *testing.T) {
	s := &Server{termSlots: make(chan struct{})}
	rec := httptest.NewRecorder()
	s.handleTerminal(rec, httptest.NewRequest(http.MethodGet, "/api/terminal", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("got %d, want 503 when no slots are free", rec.Code)
	}
}
