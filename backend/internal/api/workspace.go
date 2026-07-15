package api

import (
	"encoding/json"
	"io"
	"net/http"

	"strconv"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
	"opsim.dev/opsim/backend/internal/store"
)

// Phase 4 workspace surface (BACKEND_SPEC §2): incidents, event timeline,
// repo browse/edit (real Gitea commits), and observability passthrough
// (real PromQL/LogQL executed in-cluster).

func (s *Server) handleIncidents(w http.ResponseWriter, r *http.Request) {
	rows, err := s.deps.Store.Incidents(r.Context(), r.PathValue("id"))
	if err != nil {
		writeProblem(w, 500, "incidents", "")
		return
	}
	writeJSON(w, 200, rows)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	rows, err := s.deps.Store.SimEvents(r.Context(), r.PathValue("id"))
	if err != nil {
		writeProblem(w, 500, "events", "")
		return
	}
	writeJSON(w, 200, rows)
}

// handleReview returns the post-shift review bundle (#8): the command
// transcript, the incident timeline, the score, the author's expert notes, and
// any postmortem the user has drafted. The feedback loop that turns practice
// into learning.
// handleGrafanaProxy reverse-proxies to the session's in-cluster Grafana (#4)
// through the kube API-server service proxy, so the dashboards embed in the
// console. Read-only (Grafana runs anonymous Viewer).
func (s *Server) handleGrafanaProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a, ok := s.deps.Manager.Get(id)
	if !ok || a.Cluster.Name == "" {
		writeProblem(w, 404, "no active session cluster", "")
		return
	}
	prov, ok := s.deps.Manager.Provider().(*infra.Provider)
	if !ok {
		writeProblem(w, 501, "proxy unavailable", "")
		return
	}
	proxy, err := prov.ServiceReverseProxy(a.Cluster, "observability", "http", "grafana", "3000",
		"/api/sessions/"+id+"/grafana")
	if err != nil {
		writeProblem(w, 502, "grafana proxy", err.Error())
		return
	}
	proxy.ServeHTTP(w, r)
}

func (s *Server) handleReview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	transcript, _ := s.deps.Store.Transcript(r.Context(), id)
	events, _ := s.deps.Store.SimEvents(r.Context(), id)
	incidents, _ := s.deps.Store.Incidents(r.Context(), id)
	pm, _, _ := s.deps.Store.Postmortem(r.Context(), id)
	vec, rollup, _ := s.deps.Store.Score(r.Context(), id)

	var expert string
	var parMin int
	if row, err := s.deps.Store.GetSession(r.Context(), id); err == nil {
		if sc, ok := s.deps.Manager.Scenario(row.ScenarioID); ok {
			expert = s.deps.Manager.ExpertNotes(sc)
			parMin = sc.Metadata.EstimatedMinutes
		}
	}
	writeJSON(w, 200, map[string]any{
		"transcript":  transcript,
		"events":      events,
		"incidents":   incidents,
		"postmortem":  pm,
		"vector":      vec,
		"rollup":      rollup,
		"expert":      expert,
		"par_minutes": parMin,
	})
}

func (s *Server) handleSavePostmortem(w http.ResponseWriter, r *http.Request) {
	var pm store.Postmortem
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&pm); err != nil {
		writeProblem(w, 400, "bad request", "")
		return
	}
	if err := s.deps.Store.SavePostmortem(r.Context(), r.PathValue("id"), pm); err != nil {
		writeProblem(w, 500, "postmortem", "")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "saved"})
}

func (s *Server) handleComms(w http.ResponseWriter, r *http.Request) {
	rows, err := s.deps.Store.Comms(r.Context(), r.PathValue("id"))
	if err != nil {
		writeProblem(w, 500, "comms", "")
		return
	}
	writeJSON(w, 200, rows)
}

func (s *Server) handleRepoTree(w http.ResponseWriter, r *http.Request) {
	a, ok := s.deps.Manager.Get(r.PathValue("id"))
	if !ok {
		writeProblem(w, 404, "session not active", "")
		return
	}
	_ = a
	entries, err := s.deps.Manager.RepoTree(r.Context(), r.PathValue("repo"), r.URL.Query().Get("dir"))
	if err != nil {
		writeProblem(w, 502, "repo tree", err.Error())
		return
	}
	writeJSON(w, 200, entries)
}

func (s *Server) handleRepoFile(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.deps.Manager.Get(r.PathValue("id")); !ok {
		writeProblem(w, 404, "session not active", "")
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		writeProblem(w, 400, "path required", "")
		return
	}
	content, sha, err := s.deps.Manager.RepoFile(r.Context(), r.PathValue("repo"), path)
	if err != nil {
		writeProblem(w, 404, "file", err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"path": path, "sha": sha, "content": string(content)})
}

// handleRepoSave commits the edited file — a REAL commit on main; repo-check
// probes credit it (SIMULATION_ENGINE §7.4).
func (s *Server) handleRepoSave(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.deps.Manager.Get(r.PathValue("id")); !ok {
		writeProblem(w, 404, "session not active", "")
		return
	}
	var body struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&body); err != nil ||
		body.Path == "" {
		writeProblem(w, 400, "bad request", "path and content required")
		return
	}
	if body.Message == "" {
		body.Message = "workspace: edit " + body.Path
	}
	if err := s.deps.Manager.CommitRepoFile(r.Context(), r.PathValue("repo"), body.Path, body.Message, []byte(body.Content)); err != nil {
		writeProblem(w, 502, "commit failed", err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"status": "committed", "path": body.Path})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	a, ok := s.deps.Manager.Get(r.PathValue("id"))
	if !ok {
		writeProblem(w, 404, "session not active", "")
		return
	}
	q := r.URL.Query().Get("query")
	if q == "" {
		writeProblem(w, 400, "query required", "")
		return
	}
	var raw []byte
	var err error
	if start := r.URL.Query().Get("start"); start != "" {
		raw, err = s.deps.Manager.QueryPromRange(r.Context(), a, q, start,
			r.URL.Query().Get("end"), r.URL.Query().Get("step"))
	} else {
		raw, err = s.deps.Manager.QueryProm(r.Context(), a, q)
	}
	if err != nil {
		writeProblem(w, 502, "prometheus unavailable", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	a, ok := s.deps.Manager.Get(r.PathValue("id"))
	if !ok {
		writeProblem(w, 404, "session not active", "")
		return
	}
	q := r.URL.Query().Get("q")
	if q == "" {
		writeProblem(w, 400, "q (LogQL) required", "")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	raw, err := s.deps.Manager.QueryLoki(r.Context(), a, q, limit)
	if err != nil {
		writeProblem(w, 502, "loki unavailable", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

var _ = time.Second
