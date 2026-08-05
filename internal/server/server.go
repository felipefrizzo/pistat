// Package server exposes the collected metrics over HTTP and serves the UI.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/felipefrizzo/pistat/internal/process"
	"github.com/felipefrizzo/pistat/internal/store"
)

// Options configures a Server.
type Options struct {
	Addr    string
	Token   string
	TLSCert string
	TLSKey  string

	Ring      *store.Ring
	Hub       *Hub
	Processes *process.Sampler

	// UI is the built front-end, served at the root.
	UI fs.FS

	Log *slog.Logger
}

// Server owns the HTTP listener.
type Server struct {
	options   Options
	auth      *auth
	hub       *Hub
	ring      *store.Ring
	processes *process.Sampler
	http      *http.Server
	log       *slog.Logger
}

// Timeouts. There is deliberately no write timeout: the event stream is a
// long-lived response and any write deadline would sever it.
const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 5 * time.Second
)

func New(options Options) *Server {
	s := &Server{
		options:   options,
		auth:      newAuth(options.Token, options.TLSCert != "" && options.TLSKey != ""),
		hub:       options.Hub,
		ring:      options.Ring,
		processes: options.Processes,
		log:       options.Log,
	}

	s.http = &http.Server{
		Addr:              options.Addr,
		Handler:           s.routes(),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}

	return s
}

// Handler exposes the routed handler so it can be driven directly by tests
// without binding a port.
func (s *Server) Handler() http.Handler { return s.http.Handler }

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/login", s.auth.handleLogin)
	mux.HandleFunc("POST /api/logout", s.auth.handleLogout)
	mux.HandleFunc("GET /api/session", s.auth.handleSession)

	mux.Handle("GET /api/history", s.auth.protect(http.HandlerFunc(s.handleHistory)))
	mux.Handle("GET /api/stream", s.auth.protect(http.HandlerFunc(s.handleStream)))
	mux.Handle("GET /api/processes", s.auth.protect(http.HandlerFunc(s.handleProcesses)))
	mux.Handle("GET /metrics", s.auth.protect(http.HandlerFunc(s.handleMetrics)))

	// The UI itself is unauthenticated: it is a static bundle that reveals
	// nothing, and it needs to load in order to ask for the token.
	mux.Handle("GET /", http.FileServerFS(s.options.UI))

	return securityHeaders(mux)
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	tier := store.Tier(r.URL.Query().Get("tier"))
	if tier == "" {
		tier = store.TierLive
	}

	if tier != store.TierLive && tier != store.TierHistory {
		writeError(w, http.StatusBadRequest, "tier must be live or history")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	if err := s.ring.WriteSnapshot(w, tier); err != nil {
		s.log.Error("write snapshot", "error", err)
	}
}

func (s *Server) handleProcesses(w http.ResponseWriter, r *http.Request) {
	if s.processes == nil {
		writeError(w, http.StatusNotFound, "process sampler disabled")
		return
	}

	writeJSON(w, http.StatusOK, s.processes.Snapshot())
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")

	if err := s.ring.WritePrometheus(w); err != nil {
		s.log.Error("write prometheus exposition", "error", err)
	}
}

// ListenAndServe blocks until ctx is cancelled or the listener fails.
func (s *Server) ListenAndServe(ctx context.Context) error {
	errs := make(chan error, 1)

	go func() {
		if s.options.TLSCert != "" && s.options.TLSKey != "" {
			errs <- s.http.ListenAndServeTLS(s.options.TLSCert, s.options.TLSKey)
			return
		}
		errs <- s.http.ListenAndServe()
	}()

	select {
	case err := <-errs:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err

	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return s.http.Shutdown(shutdownCtx)
	}
}

// securityHeaders applies a policy tight enough for a bundle that loads no
// third-party resources and makes no cross-origin requests.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy",
			"default-src 'none'; script-src 'self'; style-src 'self'; "+
				"connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("X-Frame-Options", "DENY")

		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
