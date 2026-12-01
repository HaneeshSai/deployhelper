package api

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"deployhelper/agent/internal/ownerauth"
)

// authMode names how this server signs people in: "none" (login turned off),
// "owner" (one password) or "accounts" (Postgres accounts).
func (s *Server) authMode() string {
	switch {
	case s.Cfg.AuthDisabled:
		return "none"
	case s.Cfg.Owner != nil:
		return "owner"
	}
	return "accounts"
}

// localSetupAllowed says whether the first password may be chosen without the
// setup code. Only when the panel listens on loopback AND this request really
// came to a loopback name directly. A page on another site can make a browser
// send requests to a name that resolves to 127.0.0.1 (DNS rebinding), and a
// reverse proxy on this machine makes outside visitors look local; both are
// recognised by a non-loopback Host or by forwarding headers, and both then need
// the code from the agent's log.
func (s *Server) localSetupAllowed(r *http.Request) bool {
	if !s.Cfg.LoopbackOnly {
		return false
	}
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip", "Forwarded"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// guessesUnderAttack is how many wrong passwords one address gets per window once
// many addresses together have been guessing.
const guessesUnderAttack = 2

// tooManyFailures reports whether password guessing has been going on from this
// address. Guessing from many addresses at once lowers what each of them gets, but
// never blocks an address that hasn't failed: otherwise anyone on the internet
// could keep the owner out just by sending wrong passwords.
func (s *Server) tooManyFailures(r *http.Request) bool {
	key := rateKey(r)
	if s.failIP.exhausted(key) {
		return true
	}
	return s.failAll.exhausted("all") && s.failIP.used(key) >= guessesUnderAttack
}

func (s *Server) noteFailure(r *http.Request) {
	s.failIP.allow(rateKey(r))
	s.failAll.allow("all")
}

var errLocked = errors.New("too many wrong attempts; wait a few minutes and try again")

func (s *Server) ownerSignedIn(r *http.Request) (bool, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return false, nil
	}
	return s.Cfg.Owner.ValidSession(r.Context(), c.Value)
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

type passwordReq struct {
	Password        string `json:"password"`
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
	Code            string `json:"code"`
}

func readPasswordReq(w http.ResponseWriter, r *http.Request) (passwordReq, bool) {
	var req passwordReq
	defer limitBodyTime(w, 15*time.Second)()
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("invalid request body"))
		return req, false
	}
	return req, true
}

// handleAuthStatus tells the console which sign-in screen to show. It is public
// because the console asks before anyone has signed in.
func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"mode": s.authMode()}
	switch s.authMode() {
	case "none":
		out["signedIn"] = true
	case "owner":
		configured, err := s.Cfg.Owner.Configured(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, errors.New("auth unavailable"))
			return
		}
		ok, _ := s.ownerSignedIn(r)
		out["configured"] = configured
		out["signedIn"] = ok
		// First-time setup from another machine needs the code from the agent's log.
		out["needsSetupCode"] = !configured && !s.localSetupAllowed(r)
	default:
		u, _ := s.sessionUser(r)
		out["signedIn"] = u != nil
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleOwnerLogin(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow(rateKey(r)) {
		writeErr(w, http.StatusTooManyRequests, errors.New("too many attempts, try again in a minute"))
		return
	}
	if s.tooManyFailures(r) {
		writeErr(w, http.StatusTooManyRequests, errLocked)
		return
	}
	req, ok := readPasswordReq(w, r)
	if !ok {
		return
	}
	switch err := s.Cfg.Owner.Check(r.Context(), req.Password); {
	case errors.Is(err, ownerauth.ErrNotSet):
		writeErr(w, http.StatusConflict, errors.New("no password is set yet; choose one first"))
		return
	case errors.Is(err, ownerauth.ErrBadLogin):
		s.noteFailure(r)
		writeErr(w, http.StatusUnauthorized, errors.New("incorrect password"))
		return
	case err != nil:
		log.Printf("owner login: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("sign-in unavailable"))
		return
	}
	s.startOwnerSession(w, r)
}

func (s *Server) startOwnerSession(w http.ResponseWriter, r *http.Request) {
	token, expires, err := s.Cfg.Owner.NewSession(r.Context())
	if err != nil {
		log.Printf("owner session: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("sign-in unavailable"))
		return
	}
	setSessionCookie(w, r, token, expires)
	writeJSON(w, http.StatusOK, map[string]any{"status": "signed in"})
}

// handleOwnerSetup chooses the very first password. It only works while none
// exists; after that the password is changed from inside, or reset with
// `deployhelperd passwd` on the server.
func (s *Server) handleOwnerSetup(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.Owner == nil {
		writeErr(w, http.StatusNotFound, errors.New("this server doesn't use an owner password"))
		return
	}
	if !s.limiter.allow(rateKey(r)) {
		writeErr(w, http.StatusTooManyRequests, errors.New("too many attempts, try again in a minute"))
		return
	}
	if s.tooManyFailures(r) {
		writeErr(w, http.StatusTooManyRequests, errLocked)
		return
	}
	req, ok := readPasswordReq(w, r)
	if !ok {
		return
	}
	configured, err := s.Cfg.Owner.Configured(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("setup unavailable"))
		return
	}
	if configured {
		writeErr(w, http.StatusConflict, ownerauth.ErrAlreadySet)
		return
	}
	if !s.localSetupAllowed(r) {
		if err := s.Cfg.Owner.CheckSetupCode(r.Context(), req.Code); err != nil {
			s.noteFailure(r)
			writeErr(w, http.StatusForbidden, errors.New("enter the setup code shown in the agent's log (journalctl -u deployhelper-agent) or in the data folder's setup-code file"))
			return
		}
	}
	if err := s.Cfg.Owner.SetIfUnset(r.Context(), req.Password); err != nil {
		if errors.Is(err, ownerauth.ErrWeak) {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if errors.Is(err, ownerauth.ErrAlreadySet) {
			writeErr(w, http.StatusConflict, err)
			return
		}
		log.Printf("owner set password: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("could not save the password"))
		return
	}
	s.startOwnerSession(w, r)
}

// handleOwnerPassword changes the password from inside the console.
func (s *Server) handleOwnerPassword(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.Owner == nil {
		writeErr(w, http.StatusNotFound, errors.New("this server doesn't use an owner password"))
		return
	}
	if !s.limiter.allow(rateKey(r)) {
		writeErr(w, http.StatusTooManyRequests, errors.New("too many attempts, try again in a minute"))
		return
	}
	if s.tooManyFailures(r) {
		writeErr(w, http.StatusTooManyRequests, errLocked)
		return
	}
	req, ok := readPasswordReq(w, r)
	if !ok {
		return
	}
	if err := s.Cfg.Owner.Check(r.Context(), req.CurrentPassword); err != nil {
		s.noteFailure(r)
		writeErr(w, http.StatusUnauthorized, errors.New("the current password is incorrect"))
		return
	}
	if err := s.Cfg.Owner.Set(r.Context(), req.NewPassword); err != nil {
		if errors.Is(err, ownerauth.ErrWeak) {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeErr(w, http.StatusInternalServerError, errors.New("could not save the password"))
		return
	}
	// Set signed everyone out, including this browser; keep this one in.
	s.startOwnerSession(w, r)
}
