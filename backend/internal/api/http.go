// Package api is the transport layer: HTTP + WebSocket (BACKEND_SPEC §2, §3).
// It calls into session/scenario/eval/store; nothing imports it back
// (MASTER_SPEC §5). Router: stdlib net/http ServeMux (BACKEND_SPEC §1 decisions).
package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"opsim.dev/opsim/backend/internal/mentor"
	"opsim.dev/opsim/backend/internal/session"
	"opsim.dev/opsim/backend/internal/store"
)

// Pinger is the liveness seam for health checks; store.Store and events.Bus satisfy it.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps carries what the transport layer calls into.
type Deps struct {
	PG      Pinger
	Redis   Pinger
	Store   *store.Store
	Manager *session.Manager
	Hub     *session.Hub
	// NewMentor builds the hint provider for a scenario's hint list (ADR-009).
	// Nil → Static.
	NewMentor func(hints map[string][]string) mentor.Mentor
}

type Server struct {
	log  *slog.Logger
	deps Deps
}

func NewServer(log *slog.Logger, deps Deps) *Server {
	return &Server{log: log, deps: deps}
}

// Handler builds the route table (BACKEND_SPEC §2).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/me", s.handleMe)

	mux.HandleFunc("GET /api/scenarios", s.handleScenarios)
	mux.HandleFunc("GET /api/scenarios/{id}", s.handleScenario)

	mux.HandleFunc("POST /api/sessions", s.handleCreateSession)
	mux.HandleFunc("GET /api/sessions/{id}", s.handleGetSession)
	mux.HandleFunc("DELETE /api/sessions/{id}", s.handleDeleteSession)
	mux.HandleFunc("POST /api/sessions/{id}/submit", s.handleSubmit)
	mux.HandleFunc("GET /api/sessions/{id}/clock", s.handleClock)
	mux.HandleFunc("POST /api/sessions/{id}/pause", s.handlePause)
	mux.HandleFunc("POST /api/sessions/{id}/resume", s.handleResume)

	mux.HandleFunc("GET /api/sessions/{id}/tickets", s.handleTickets)
	mux.HandleFunc("GET /api/sessions/{id}/infra", s.handleInfraGraph)
	mux.HandleFunc("GET /api/sessions/{id}/score", s.handleScore)
	mux.HandleFunc("GET /api/sessions/{id}/hints", s.handleHints)
	mux.HandleFunc("GET /api/sessions/{id}/incidents", s.handleIncidents)
	mux.HandleFunc("GET /api/sessions/{id}/events", s.handleEvents)
	mux.HandleFunc("GET /api/sessions/{id}/comms", s.handleComms)
	mux.HandleFunc("GET /api/sessions/{id}/review", s.handleReview)
	mux.HandleFunc("/api/sessions/{id}/grafana/", s.handleGrafanaProxy)
	mux.HandleFunc("GET /api/admin/infra-status", s.handleInfraStatus)
	mux.HandleFunc("POST /api/admin/teardown-all", s.handleTeardownAll)
	mux.HandleFunc("PUT /api/sessions/{id}/postmortem", s.handleSavePostmortem)
	mux.HandleFunc("GET /api/sessions/{id}/repos/{repo}/tree", s.handleRepoTree)
	mux.HandleFunc("GET /api/sessions/{id}/repos/{repo}/file", s.handleRepoFile)
	mux.HandleFunc("PUT /api/sessions/{id}/repos/{repo}/file", s.handleRepoSave)
	mux.HandleFunc("GET /api/sessions/{id}/metrics", s.handleMetrics)
	mux.HandleFunc("GET /api/sessions/{id}/logs", s.handleLogs)

	mux.HandleFunc("GET /api/sessions/{id}/stream", s.handleStream)

	// The WS stream bypasses the logging wrapper: statusRecorder would mask the
	// http.Hijacker interface the websocket handshake requires (and the
	// connection is long-lived — it's logged at accept in handleStream).
	logged := s.withRequestLog(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/stream") {
			mux.ServeHTTP(w, r)
			return
		}
		logged.ServeHTTP(w, r)
	})
}

type healthResponse struct {
	Status string            `json:"status"` // ok | degraded
	Checks map[string]string `json:"checks"` // component → ok | error text
}

// handleHealth pings the real dependencies — it never reports state it didn't observe.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	resp := healthResponse{Status: "ok", Checks: map[string]string{}}
	for name, p := range map[string]Pinger{"postgres": s.deps.PG, "redis": s.deps.Redis} {
		if err := p.Ping(ctx); err != nil {
			resp.Status = "degraded"
			resp.Checks[name] = err.Error()
		} else {
			resp.Checks[name] = "ok"
		}
	}

	code := http.StatusOK
	if resp.Status != "ok" {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, resp)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// withRequestLog logs each request with method, path, status and duration.
// The WS stream endpoint is skipped (long-lived; logged at accept instead).
func (s *Server) withRequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.log.Info("http",
			"method", r.Method, "path", r.URL.Path,
			"status", rec.status, "duration_ms", time.Since(start).Milliseconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}
