package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"

	"deployhelper/agent/internal/runner"
)

const maxTerminals = 5

// termMsg is what the browser sends: t "i" carries keyboard input in d, and
// t "r" carries the new terminal size in c (columns) and r (rows).
type termMsg struct {
	T string `json:"t"`
	D string `json:"d"`
	C uint16 `json:"c"`
	R uint16 `json:"r"`
}

func loginShell() string {
	if sh := os.Getenv("SHELL"); sh != "" {
		if _, err := os.Stat(sh); err == nil {
			return sh
		}
	}
	for _, sh := range []string{"/bin/bash", "/bin/sh"} {
		if _, err := os.Stat(sh); err == nil {
			return sh
		}
	}
	return "/bin/sh"
}

// handleTerminal gives the signed-in user an interactive shell, running as
// whatever user the agent runs as (root on a standard install). It sits
// behind the same session gate and origin check as the rest of the API.
func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	select {
	case s.termSlots <- struct{}{}:
		defer func() { <-s.termSlots }()
	default:
		writeErr(w, http.StatusServiceUnavailable, errors.New("too many terminals are open"))
		return
	}

	conn, err := s.upgrader().Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	defer s.closeWhenSignedOut(r, conn)()

	home, err := os.UserHomeDir()
	if err != nil {
		home = "/"
	}
	cmd := exec.Command(loginShell(), "-l")
	cmd.Dir = home
	cmd.Env = append(runner.BaseEnv(), "TERM=xterm-256color")

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		log.Printf("terminal: start shell: %v", err)
		_ = conn.WriteMessage(websocket.TextMessage, []byte("could not start a shell\r\n"))
		return
	}

	who := "unknown"
	if u := userFrom(r.Context()); u != nil {
		who = u.Email
	}
	log.Printf("terminal opened by %s (pid %d)", who, cmd.Process.Pid)

	defer func() {
		_ = ptmx.Close()
		_ = cmd.Process.Signal(syscall.SIGHUP)
		go func() {
			t := time.AfterFunc(3*time.Second, func() { _ = cmd.Process.Kill() })
			_ = cmd.Wait()
			t.Stop()
		}()
		log.Printf("terminal closed for %s (pid %d)", who, cmd.Process.Pid)
	}()

	// shell output -> browser. This goroutine is the only data writer.
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 8192)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				if conn.WriteMessage(websocket.BinaryMessage, buf[:n]) != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	// The shell exiting ends the read loop below by closing the socket.
	go func() { <-done; conn.Close() }()

	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				_ = conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
			}
		}
	}()

	// browser -> shell
	conn.SetReadLimit(1 << 16)
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var m termMsg
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch m.T {
		case "i":
			if _, err := ptmx.Write([]byte(m.D)); err != nil {
				return
			}
		case "r":
			if m.C > 0 && m.R > 0 {
				_ = pty.Setsize(ptmx, &pty.Winsize{Cols: m.C, Rows: m.R})
			}
		}
	}
}
