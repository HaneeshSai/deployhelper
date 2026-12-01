package api

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// How often an open WebSocket checks that its session still exists.
var sessionRecheck = 5 * time.Second

// sessionGone reports whether the session a request came with has ended. An error
// (a busy database) doesn't count: a hiccup must not cut off a working terminal.
func (s *Server) sessionGone(r *http.Request) bool {
	switch {
	case s.Cfg.AuthDisabled:
		return false
	case s.Cfg.Owner != nil:
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			return true
		}
		ok, err := s.Cfg.Owner.ValidSession(context.Background(), c.Value)
		return err == nil && !ok
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return true
	}
	u, err := s.Auth.UserBySession(context.Background(), hashToken(c.Value))
	return err == nil && u == nil
}

// closeWhenSignedOut ends a WebSocket soon after its session does: signing out,
// changing the password (here or with `deployhelperd passwd`, which is another
// process) or expiry. Otherwise a root terminal opened by an intruder would outlive
// the password change meant to throw them out. The returned function stops watching.
func (s *Server) closeWhenSignedOut(r *http.Request, conn *websocket.Conn) func() {
	if s.Cfg.AuthDisabled || (s.Cfg.Owner == nil && s.Auth == nil) {
		return func() {}
	}
	stop := make(chan struct{})
	var once sync.Once
	go func() {
		t := time.NewTicker(sessionRecheck)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if s.sessionGone(r) {
					log.Printf("closing a live connection (%s): its session ended", r.URL.Path)
					_ = conn.WriteControl(websocket.CloseMessage,
						websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "signed out"), time.Now().Add(time.Second))
					conn.Close()
					return
				}
			}
		}
	}()
	return func() { once.Do(func() { close(stop) }) }
}
