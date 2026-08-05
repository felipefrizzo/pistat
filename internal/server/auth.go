package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	sessionCookieName = "pistat_session"
	sessionLifetime   = 30 * 24 * time.Hour

	// loginAttemptsPerWindow throttles token guessing. A human typing a token
	// wrong needs a handful of tries; a script needs millions.
	loginAttemptsPerWindow = 5
	loginWindow            = time.Minute
)

var errUnauthorized = errors.New("unauthorized")

// auth guards every endpoint with a single shared token.
//
// The token itself is accepted as a bearer credential, which is what a
// Prometheus scraper sends. Browsers get a session cookie instead, because
// EventSource cannot set request headers and the token would otherwise have to
// live in a query string, where it would be logged by every proxy in between.
type auth struct {
	token   []byte
	secure  bool
	limiter *rateLimiter

	mu       sync.Mutex
	sessions map[string]time.Time
}

func newAuth(token string, secure bool) *auth {
	return &auth{
		token:    []byte(token),
		secure:   secure,
		limiter:  newRateLimiter(loginAttemptsPerWindow, loginWindow),
		sessions: make(map[string]time.Time),
	}
}

// protect rejects requests that carry neither a valid session nor a valid
// bearer token.
func (a *auth) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.authenticated(r) {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *auth) authenticated(r *http.Request) bool {
	if cookie, err := r.Cookie(sessionCookieName); err == nil && a.validSession(cookie.Value) {
		return true
	}

	const prefix = "Bearer "
	header := r.Header.Get("Authorization")
	if len(header) > len(prefix) && header[:len(prefix)] == prefix {
		return a.validToken(header[len(prefix):])
	}

	return false
}

func (a *auth) validToken(candidate string) bool {
	return subtle.ConstantTimeCompare([]byte(candidate), a.token) == 1
}

func (a *auth) validSession(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	expiry, ok := a.sessions[id]
	if !ok {
		return false
	}
	if time.Now().After(expiry) {
		delete(a.sessions, id)
		return false
	}

	return true
}

// startSession issues a session identifier unrelated to the token, so that a
// stolen cookie can be revoked by restarting pistat without rotating the token.
func (a *auth) startSession() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	id := base64.RawURLEncoding.EncodeToString(raw)

	a.mu.Lock()
	defer a.mu.Unlock()

	a.pruneLocked()
	a.sessions[id] = time.Now().Add(sessionLifetime)

	return id, nil
}

func (a *auth) endSession(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, id)
}

// pruneLocked drops expired sessions. Sessions are only created by a
// successful login, so the map cannot be grown by an unauthenticated caller
// and an occasional sweep is enough.
func (a *auth) pruneLocked() {
	now := time.Now()
	for id, expiry := range a.sessions {
		if now.After(expiry) {
			delete(a.sessions, id)
		}
	}
}

type loginRequest struct {
	Token string `json:"token"`
}

func (a *auth) handleLogin(w http.ResponseWriter, r *http.Request) {
	client := clientIP(r)
	if !a.limiter.allow(client) {
		writeError(w, http.StatusTooManyRequests, "too many attempts, wait a minute")
		return
	}

	var request loginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request")
		return
	}

	if !a.validToken(request.Token) {
		writeError(w, http.StatusUnauthorized, "invalid token")
		return
	}

	id, err := a.startSession()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start session")
		return
	}

	a.limiter.reset(client)

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionLifetime.Seconds()),
	})

	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *auth) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		a.endSession(cookie.Value)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})

	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleSession lets the UI discover whether it needs to show a login prompt
// without provoking a 401 on a page load.
func (a *auth) handleSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": a.authenticated(r)})
}

// rateLimiter counts attempts per client within a fixed window.
type rateLimiter struct {
	limit  int
	window time.Duration

	mu       sync.Mutex
	attempts map[string]*attemptWindow
}

type attemptWindow struct {
	count int
	until time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{
		limit:    limit,
		window:   window,
		attempts: make(map[string]*attemptWindow),
	}
}

func (l *rateLimiter) allow(client string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	l.pruneLocked(now)

	window, ok := l.attempts[client]
	if !ok || now.After(window.until) {
		l.attempts[client] = &attemptWindow{count: 1, until: now.Add(l.window)}
		return true
	}

	if window.count >= l.limit {
		return false
	}

	window.count++
	return true
}

func (l *rateLimiter) reset(client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, client)
}

// pruneLocked keeps the map from growing without bound under a spray of
// attempts from forged source addresses.
func (l *rateLimiter) pruneLocked(now time.Time) {
	for client, window := range l.attempts {
		if now.After(window.until) {
			delete(l.attempts, client)
		}
	}
}

// clientIP identifies the caller for rate limiting.
//
// Forwarding headers are deliberately ignored: pistat is reached directly or
// through a proxy the operator controls, and trusting X-Forwarded-For would let
// anyone reset their own attempt counter by inventing a header.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
