package api

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"time"

	"github.com/gorilla/websocket"

	"deployhelper/agent/internal/services"
	"deployhelper/agent/internal/sysunit"
	"deployhelper/agent/internal/wsstream"
)

const maxLogStreams = 8

// systemLogSources are the services whose journals can be followed, keyed by
// the id the UI uses. The value is the journalctl unit pattern.
var systemLogSources = []struct{ ID, Label, Unit string }{
	{"agent", "deployhelper agent", "deployhelper-agent"},
	{"caddy", "Caddy", "caddy"},
	{"postgresql", "PostgreSQL", "postgresql*"},
	{"nginx", "nginx", "nginx"},
}

type logSource struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"` // app | service
}

func (s *Server) handleLogSources(w http.ResponseWriter, r *http.Request) {
	out := []logSource{}
	apps, err := s.DB.ListApps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	for _, a := range apps {
		out = append(out, logSource{ID: "app:" + a.ID, Label: a.Name, Kind: "app"})
	}
	for _, src := range systemLogSources {
		out = append(out, logSource{ID: src.ID, Label: src.Label, Kind: "service"})
	}
	writeJSON(w, http.StatusOK, out)
}

// logUnit maps a source id to a journalctl unit pattern.
func (s *Server) logUnit(source string) (string, bool) {
	for _, src := range systemLogSources {
		if src.ID == source {
			return src.Unit, true
		}
	}
	// Any service on the server (the Services page): unit:<name>.service
	if name, ok := cutPrefix(source, "unit:"); ok && services.ValidUnit(name) {
		return name, true
	}
	if id, ok := cutPrefix(source, "app:"); ok {
		if a, err := s.DB.GetApp(id); err == nil {
			return sysunit.UnitName(a.Name), true
		}
	}
	return "", false
}

func cutPrefix(s, prefix string) (string, bool) {
	if len(s) > len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):], true
	}
	return "", false
}

// handleLogStream follows a service's journal live: the last N lines first,
// then new ones as they arrive, until the browser goes away.
func (s *Server) handleLogStream(w http.ResponseWriter, r *http.Request) {
	unit, ok := s.logUnit(r.URL.Query().Get("source"))
	if !ok {
		writeErr(w, http.StatusNotFound, errors.New("unknown log source"))
		return
	}
	lines, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	if lines <= 0 || lines > 5000 {
		lines = 200
	}

	select {
	case s.logSlots <- struct{}{}:
		defer func() { <-s.logSlots }()
	default:
		writeErr(w, http.StatusServiceUnavailable, errors.New("too many log streams are open"))
		return
	}

	conn, err := s.upgrader().Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	defer s.closeWhenSignedOut(r, conn)()

	send := func(stream, text string) error {
		return conn.WriteJSON(wsstream.Line{Stream: stream, Text: text})
	}

	if _, err := exec.LookPath("journalctl"); err != nil {
		_ = send("system", "journalctl isn't available on this machine, so there are no service logs to show here.")
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, "journalctl", "-u", unit, "-n", strconv.Itoa(lines), "-f", "--no-pager", "-o", "short-iso")
	cmd.WaitDelay = 2 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = send("system", err.Error())
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = send("system", err.Error())
		return
	}
	if err := cmd.Start(); err != nil {
		_ = send("system", "could not read the journal: "+err.Error())
		return
	}
	defer func() { cancel(); _ = cmd.Wait() }()

	// gorilla allows one concurrent writer, so funnel every line through here.
	out := make(chan wsstream.Line, 256)
	pump := func(stream string, rd io.Reader) {
		sc := bufio.NewScanner(rd)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			select {
			case out <- wsstream.Line{Stream: stream, Text: sc.Text()}:
			case <-ctx.Done():
				return
			}
		}
	}
	go pump("stdout", stdout)
	go pump("stderr", stderr)

	// Reading from the browser is how we notice it closed.
	go func() {
		defer cancel()
		conn.SetReadLimit(1 << 12)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case l := <-out:
			if err := conn.WriteJSON(l); err != nil {
				return
			}
		case <-tick.C:
			_ = conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
		}
	}
}
