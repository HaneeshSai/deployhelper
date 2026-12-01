package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// A terminal opened before a password change must not outlive it, and one whose
// session is still good must be left alone.
func TestOpenSocketsCloseWhenTheirSessionEnds(t *testing.T) {
	old := sessionRecheck
	sessionRecheck = 30 * time.Millisecond
	t.Setenv("SHELL", "/bin/sh")
	s, owner := ownerServer(t, true)
	if err := owner.Set(t.Context(), "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler)
	t.Cleanup(func() { srv.Close(); time.Sleep(100 * time.Millisecond); sessionRecheck = old })

	for _, path := range []string{"/api/terminal", "/ws?job=none"} {
		token, _, err := owner.NewSession(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+path,
			http.Header{"Cookie": {sessionCookie + "=" + token}})
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		defer conn.Close()
		gone := make(chan struct{})
		go func() {
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					close(gone)
					return
				}
			}
		}()
		select {
		case <-gone:
			t.Fatalf("%s closed while its session was still good", path)
		case <-time.After(300 * time.Millisecond):
		}
		if err := owner.Set(t.Context(), "another long password"); err != nil {
			t.Fatal(err)
		}
		select {
		case <-gone:
		case <-time.After(5 * time.Second):
			t.Errorf("%s stayed open after the password changed", path)
		}
	}
}
