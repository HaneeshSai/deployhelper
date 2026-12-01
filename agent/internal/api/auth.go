package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"deployhelper/agent/internal/authdb"
	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/ownerauth"
)

const (
	sessionCookie = "dh_session"
	sessionTTL    = 30 * 24 * time.Hour
)

// Config holds the settings that come from the environment.
type Config struct {
	AllowedOrigins []string
	AllowSignup    bool
	// Databases and roles the Postgres manager refuses to drop, such as the
	// accounts database this agent itself depends on.
	ProtectedDatabases []string
	ProtectedRoles     []string
	// Where the agent keeps its data and where app checkouts live.
	Paths layout.Paths
	// The port the panel listens on; the firewall never lets it be closed.
	AgentPort int
	// The Caddyfile deployhelper manages a section of, and this server's public
	// IP when it can't be detected (set for unusual networks).
	CaddyfilePath string
	PublicIP      string

	// AuthDisabled turns the login off: every request is treated as the local
	// owner. That is only safe when the panel is reachable by nobody else, so
	// unless AllowPublicNoAuth is set the agent also insists on a loopback
	// address and rejects requests whose Host isn't a loopback name (which
	// blocks DNS-rebinding from web pages).
	AuthDisabled      bool
	AllowPublicNoAuth bool
	AllowedHosts      []string
	Version           string

	// Owner is the single-password login (no Postgres needed). When it is set it
	// replaces the account login. LoopbackOnly says the panel can only be reached
	// from this machine, in which case the first password can be chosen in the
	// browser without a setup code.
	Owner        *ownerauth.Store
	LoopbackOnly bool
}

type ctxKey struct{}

func userFrom(ctx context.Context) *authdb.User {
	u, _ := ctx.Value(ctxKey{}).(*authdb.User)
	return u
}

// ---- middleware ----

func (s *Server) originAllowed(origin string, r *http.Request) bool {
	for _, o := range s.Cfg.AllowedOrigins {
		if o == origin {
			return true
		}
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		switch {
		case origin != "" && s.originAllowed(origin, r):
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Add("Vary", "Origin")
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Content-Type")
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		case origin != "" && r.Method != http.MethodGet && r.Method != http.MethodHead &&
			r.Method != http.MethodOptions && !strings.HasPrefix(r.URL.Path, "/webhooks/"):
			writeErr(w, http.StatusForbidden, errors.New("origin not allowed"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// WithHeaders adds the response headers that keep the console from being framed
// by another site (it has a root terminal), from having its files sniffed, and
// from leaking its address in a Referer. API answers aren't cached. It wraps the
// console's own pages as well as the API: framing happens to the page.
func WithHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		// Reached over HTTPS (directly or through Caddy): tell the browser to keep
		// using it, so the password is never typed on a downgraded connection.
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// The console loads only its own scripts. Inline styles are used by React and the
// terminal, and the fonts come from Google Fonts. connect-src names ws: and wss:
// because some browsers don't count a WebSocket to the same host as 'self'.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; " +
	"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' data: https://fonts.gstatic.com; " +
	"img-src 'self' data: blob:; connect-src 'self' ws: wss:; " +
	"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func isPublicPath(p string) bool {
	switch p {
	case "/api/auth/login", "/api/auth/register", "/api/auth/logout", "/api/auth/status", "/api/auth/setup":
		return true
	}
	// GitHub calls webhooks; they authenticate with an HMAC signature instead.
	return strings.HasPrefix(p, "/webhooks/")
}

// withLoopbackHost refuses requests addressed to anything but this machine.
// A web page can make a browser send requests to a name that resolves to
// 127.0.0.1 (DNS rebinding); without a login the Host header is the only
// thing that tells those apart from a genuine local visit.
func (s *Server) withLoopbackHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// GitHub webhooks arrive under whatever domain reaches this server and are
		// protected by their own signature, so the Host rule doesn't apply to them.
		if !strings.HasPrefix(r.URL.Path, "/webhooks/") && !s.hostAllowed(r.Host) {
			writeErr(w, http.StatusForbidden, errors.New("this address isn't allowed; open the console at http://localhost"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hostAllowed(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	for _, h := range s.Cfg.AllowedHosts {
		if strings.EqualFold(h, host) {
			return true
		}
	}
	return false
}

func (s *Server) withAuth(next http.Handler) http.Handler {
	if s.Cfg.AuthDisabled {
		local := &authdb.User{ID: "local", Email: "local"}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, local)))
		})
	}
	if s.Cfg.Owner != nil {
		owner := &authdb.User{ID: "owner", Email: "owner"}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isPublicPath(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			ok, err := s.ownerSignedIn(r)
			if err != nil {
				log.Printf("session lookup: %v", err)
				writeErr(w, http.StatusInternalServerError, errors.New("auth unavailable"))
				return
			}
			if !ok {
				writeErr(w, http.StatusUnauthorized, errors.New("not signed in"))
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, owner)))
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		u, err := s.sessionUser(r)
		if err != nil {
			log.Printf("session lookup: %v", err)
			writeErr(w, http.StatusInternalServerError, errors.New("auth unavailable"))
			return
		}
		if u == nil {
			writeErr(w, http.StatusUnauthorized, errors.New("not signed in"))
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
	})
}

// ---- sessions ----

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func (s *Server) sessionUser(r *http.Request) (*authdb.User, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	return s.Auth.UserBySession(r.Context(), hashToken(c.Value))
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *authdb.User) error {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().Add(sessionTTL)
	if err := s.Auth.CreateSession(r.Context(), u.ID, hashToken(token), expires); err != nil {
		return err
	}
	_ = s.Auth.PurgeExpiredSessions(r.Context())

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
	return nil
}

// ---- rate limiting ----

type window struct {
	n     int
	reset time.Time
}

type rateLimiter struct {
	mu    sync.Mutex
	hits  map[string]*window
	limit int
	per   time.Duration
}

func newRateLimiter(limit int, per time.Duration) *rateLimiter {
	return &rateLimiter{hits: make(map[string]*window), limit: limit, per: per}
}

func (l *rateLimiter) allow(key string) bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.hits) > 10000 {
		for k, w := range l.hits {
			if now.After(w.reset) {
				delete(l.hits, k)
			}
		}
	}
	w := l.hits[key]
	if w == nil || now.After(w.reset) {
		w = &window{reset: now.Add(l.per)}
		l.hits[key] = w
	}
	w.n++
	return w.n <= l.limit
}

// used is how many hits key has in the current window.
func (l *rateLimiter) used(key string) int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.hits[key]; w != nil && time.Now().Before(w.reset) {
		return w.n
	}
	return 0
}

// exhausted reports whether key has already used up its allowance in the
// current window, without counting another hit.
func (l *rateLimiter) exhausted(key string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.hits[key]
	return w != nil && time.Now().Before(w.reset) && w.n >= l.limit
}

// rateKey is clientIP for rate limits. One IPv6 customer usually holds a whole /64,
// so counting single IPv6 addresses would let them start over as often as they like.
func rateKey(r *http.Request) string {
	host := clientIP(r)
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() != nil {
		return host
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// limitBodyTime bounds how long a client may take to send its request body, and
// returns a function that lifts the limit again once the body has been read.
func limitBodyTime(w http.ResponseWriter, d time.Duration) func() {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(d)) // not supported by test recorders; fine
	return func() { _ = rc.SetReadDeadline(time.Time{}) }
}

// clientIP is who is really on the other end, for rate limits and logs. Behind
// Caddy on this machine every connection arrives from 127.0.0.1 and the visitor
// is in X-Forwarded-For (Caddy writes it); without this, all visitors would share
// one limit and a single attacker's wrong guesses would lock the owner out too.
// The header is believed only when the connection itself comes from this machine,
// so nobody on the network can fake it, and only its last entry (the one the
// nearest proxy added) is used.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if last := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(last) != nil {
				return last
			}
		}
	}
	return host
}

// ---- handlers ----

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func readCredentials(w http.ResponseWriter, r *http.Request) (credentials, bool) {
	var c credentials
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&c); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("invalid request body"))
		return c, false
	}
	c.Email = strings.ToLower(strings.TrimSpace(c.Email))
	return c, true
}

func validEmail(email string) bool {
	if email == "" || len(email) > 254 {
		return false
	}
	addr, err := mail.ParseAddress(email)
	return err == nil && addr.Address == email
}

var errNoAccounts = errors.New("sign-in is turned off on this server")

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.Owner != nil {
		writeErr(w, http.StatusNotFound, errors.New("this server uses a single owner password; open the console and set it there"))
		return
	}
	if s.Auth == nil {
		writeErr(w, http.StatusNotFound, errNoAccounts)
		return
	}
	if !s.limiter.allow(rateKey(r)) {
		writeErr(w, http.StatusTooManyRequests, errors.New("too many attempts, try again in a minute"))
		return
	}
	var req registerReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	u, err := validateRegistration(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		log.Printf("hash password: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("could not create account"))
		return
	}
	u.PasswordHash = string(hash)

	err = s.Auth.CreateUser(r.Context(), u, s.Cfg.AllowSignup)
	switch {
	case errors.Is(err, authdb.ErrSignupClosed):
		writeErr(w, http.StatusForbidden, errors.New("sign-ups are closed; ask the server owner for an account"))
		return
	case errors.Is(err, authdb.ErrEmailTaken):
		writeErr(w, http.StatusConflict, errors.New("an account with that email already exists"))
		return
	case err != nil:
		log.Printf("create user: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("could not create account"))
		return
	}

	if err := s.startSession(w, r, u); err != nil {
		log.Printf("start session: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("account created but sign-in failed; try signing in"))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.Owner != nil {
		s.handleOwnerLogin(w, r)
		return
	}
	if s.Auth == nil {
		writeErr(w, http.StatusNotFound, errNoAccounts)
		return
	}
	if !s.limiter.allow(rateKey(r)) {
		writeErr(w, http.StatusTooManyRequests, errors.New("too many attempts, try again in a minute"))
		return
	}
	c, ok := readCredentials(w, r)
	if !ok {
		return
	}

	invalid := errors.New("invalid email or password")
	u, err := s.Auth.UserByEmail(r.Context(), c.Email)
	if err != nil {
		log.Printf("lookup user: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("sign-in unavailable"))
		return
	}
	// Compare against a dummy hash when the account doesn't exist so response
	// time doesn't reveal which emails are registered.
	hash := s.dummyHash
	if u != nil {
		hash = []byte(u.PasswordHash)
	}
	cmpErr := bcrypt.CompareHashAndPassword(hash, []byte(c.Password))
	if u == nil || cmpErr != nil {
		writeErr(w, http.StatusUnauthorized, invalid)
		return
	}

	if err := s.startSession(w, r, u); err != nil {
		log.Printf("start session: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("sign-in unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.Owner != nil {
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			_ = s.Cfg.Owner.EndSession(r.Context(), c.Value)
		}
		clearSessionCookie(w)
		writeJSON(w, http.StatusOK, map[string]string{"status": "signed out"})
		return
	}
	if s.Auth == nil {
		writeJSON(w, http.StatusOK, map[string]string{"status": "signed out"})
		return
	}
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if err := s.Auth.DeleteSession(r.Context(), hashToken(c.Value)); err != nil {
			log.Printf("delete session: %v", err)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "signed out"})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user": userFrom(r.Context())})
}
