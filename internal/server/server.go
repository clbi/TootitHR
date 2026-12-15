// Package server wires TootitHR's HTTP routes: health checks, the API and the
// embedded frontend.
package server

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"time"

	"github.com/clbi/tootithr/internal/apispec"
	"github.com/clbi/tootithr/internal/buildinfo"
	"github.com/clbi/tootithr/internal/httpx"
)

// Deps are what the server needs from the rest of the binary.
type Deps struct {
	Log *slog.Logger
	// Ready reports whether the server can take traffic, for example by
	// pinging the database. Nil means always ready.
	Ready func(context.Context) error
	// Frontend serves the single-page app for every path the server does
	// not handle itself.
	Frontend http.Handler
	// Authenticate identifies the user of API and sign-in requests (the
	// auth service's middleware). Nil leaves every request anonymous.
	Authenticate func(http.Handler) http.Handler
}

// Server is TootitHR's HTTP handler.
type Server struct {
	deps     Deps
	mux      *http.ServeMux
	api      *http.ServeMux
	routes   []string
	handler  http.Handler
	draining atomic.Bool
	started  time.Time
}

// New builds the server and its routes.
func New(deps Deps) *Server {
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	if deps.Frontend == nil {
		deps.Frontend = http.NotFoundHandler()
	}
	if deps.Authenticate == nil {
		deps.Authenticate = func(h http.Handler) http.Handler { return h }
	}
	s := &Server{deps: deps, mux: http.NewServeMux(), api: http.NewServeMux(), started: time.Now().UTC()}
	s.mux.HandleFunc("GET /healthz", s.healthz)
	s.mux.HandleFunc("GET /readyz", s.readyz)
	s.mux.Handle("/api/", deps.Authenticate(http.HandlerFunc(s.serveAPI)))
	s.mux.Handle("/", deps.Frontend)

	// API routes, as described in internal/apispec/openapi.yaml.
	s.HandleAPI("GET /api/v1/meta", s.getMeta)
	s.HandleAPI("GET /api/v1/openapi.yaml", s.getOpenAPI)

	s.handler = httpx.RequestIDs(recoverer(deps.Log, accessLog(deps.Log, securityHeaders(s.mux))))
	return s
}

// HandleAPI registers an API route on the server, for example
// "GET /api/v1/teams". Packages that own a part of the API add their
// routes through it.
func (s *Server) HandleAPI(pattern string, h http.HandlerFunc) {
	s.api.HandleFunc(pattern, h)
	s.routes = append(s.routes, pattern)
}

// Handle registers a browser route outside the API, such as the sign-in
// redirects under /auth/. It runs behind Authenticate like the API.
func (s *Server) Handle(pattern string, h http.Handler) {
	s.mux.Handle(pattern, s.deps.Authenticate(h))
}

// HandlePublic registers a route that does not use the session cookie at
// all, such as the OAuth token endpoint and the MCP server, which
// authenticate with bearer tokens.
func (s *Server) HandlePublic(pattern string, h http.Handler) {
	s.mux.Handle(pattern, h)
}

// serveAPI dispatches /api/ requests and turns the mux's plain-text 404 and
// 405 answers into the API's JSON error body.
func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request) {
	h, pattern := s.api.Handler(r)
	if pattern != "" {
		// ServeHTTP, not h: only the mux sets the request's path values.
		s.api.ServeHTTP(w, r)
		return
	}
	probe := httptest.NewRecorder()
	h.ServeHTTP(probe, r)
	if probe.Code == http.StatusMethodNotAllowed {
		w.Header().Set("Allow", probe.Header().Get("Allow"))
		httpx.WriteError(w, r, http.StatusMethodNotAllowed, httpx.CodeMethodNotAllowed, "method not allowed")
		return
	}
	httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such endpoint")
}

func (s *Server) getMeta(w http.ResponseWriter, r *http.Request) {
	b := buildinfo.Get()
	httpx.WriteJSON(w, http.StatusOK, map[string]string{
		"name": "TootitHR", "version": b.Version, "commit": b.Commit, "buildTime": b.BuildTime,
		"startedAt": s.started.Format(time.RFC3339),
	})
}

func (s *Server) getOpenAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(apispec.OpenAPI)
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// Drain makes /readyz fail so load balancers stop sending new traffic while
// the process shuts down.
func (s *Server) Drain() { s.draining.Store(true) }

// healthz is the liveness check: the process is up and serving HTTP.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "build": buildinfo.Get()})
}

// readyz is the readiness check: the server can serve real requests.
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	if s.draining.Load() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "draining"})
		return
	}
	if s.deps.Ready != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := s.deps.Ready(ctx); err != nil {
			s.deps.Log.Warn("not ready", "error", err)
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func writeJSON(w http.ResponseWriter, status int, v any) { httpx.WriteJSON(w, status, v) }
