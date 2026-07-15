package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"opsim.dev/opsim/backend/internal/mentor"
	"opsim.dev/opsim/backend/internal/scenario"
	"opsim.dev/opsim/backend/internal/session"
	"opsim.dev/opsim/backend/internal/store"
)

// Session/catalog surface (BACKEND_SPEC §2). Transport only: parse → call
// session manager / store → serialize. Errors are RFC-7807-ish and never leak
// Docker/socket internals (SYSTEM_ARCH §8).

type problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
}

func writeProblem(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem{Type: "about:blank", Title: title, Status: status, Detail: detail})
}

// localUser is the auto-login single-user default (BACKEND_SPEC §2 auth seam).
const localUser = "player"

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	id, err := s.deps.Store.EnsureUser(r.Context(), localUser)
	if err != nil {
		writeProblem(w, 500, "user", "could not ensure local user")
		return
	}
	writeJSON(w, 200, map[string]string{"id": id, "username": localUser})
}

func (s *Server) handleScenarios(w http.ResponseWriter, r *http.Request) {
	type row struct {
		ID          string   `json:"id"`
		Title       string   `json:"title"`
		Level       string   `json:"level"`
		Roles       []string `json:"roles"`
		Summary     string   `json:"summary"`
		EstMinutes  int      `json:"estimated_minutes"`
		Tags        []string `json:"tags"`
		ProjectKey  string   `json:"project_key"`
		ProjectName string   `json:"project_name"`
		IssueType   string   `json:"issue_type"`
		IssueKey    string   `json:"issue_key"`
		Labels      []string `json:"labels"`
		Priority    string   `json:"priority"`
	}
	out := []row{}
	for _, sc := range s.deps.Manager.Catalog() {
		out = append(out, row{
			ID: sc.Metadata.ID, Title: sc.Metadata.Title, Level: sc.Metadata.Level,
			Roles: sc.Metadata.Roles, Summary: sc.Metadata.Summary,
			EstMinutes: sc.Metadata.EstimatedMinutes, Tags: sc.Metadata.Tags,
			ProjectKey: sc.Company.Project.Key, ProjectName: sc.Company.Project.Name,
			IssueType: sc.Company.Ticket.IssueType, IssueKey: sc.Company.Ticket.Key,
			Labels: sc.Company.Ticket.Labels, Priority: sc.Company.Ticket.Priority,
		})
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleScenario(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.deps.Manager.Scenario(r.PathValue("id"))
	if !ok {
		writeProblem(w, 404, "scenario not found", "")
		return
	}
	writeJSON(w, 200, scenarioDetail(sc))
}

// scenarioDetail exposes metadata + framing. NEVER the solution or the full
// hint texts (hints are served one at a time via the mentor — ADR-009).
func scenarioDetail(sc *scenario.Scenario) map[string]any {
	return map[string]any{
		"id": sc.Metadata.ID, "title": sc.Metadata.Title, "level": sc.Metadata.Level,
		"roles": sc.Metadata.Roles, "summary": sc.Metadata.Summary,
		"estimated_minutes": sc.Metadata.EstimatedMinutes, "tags": sc.Metadata.Tags,
		"company": sc.Company.Name,
		"project": map[string]string{"key": sc.Company.Project.Key, "name": sc.Company.Project.Name},
		"ticket": map[string]any{
			"key": sc.Company.Ticket.Key, "priority": sc.Company.Ticket.Priority,
			"issue_type": sc.Company.Ticket.IssueType, "title": sc.Company.Ticket.Title,
			"labels": sc.Company.Ticket.Labels, "body": sc.Company.Ticket.Body,
			"reported_by": sc.Company.Ticket.ReportedBy,
		},
		"hints_available": len(sc.Hints),
	}
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ScenarioID string `json:"scenario_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ScenarioID == "" {
		writeProblem(w, 400, "bad request", "scenario_id is required")
		return
	}
	userID, err := s.deps.Store.EnsureUser(r.Context(), localUser)
	if err != nil {
		writeProblem(w, 500, "user", "")
		return
	}
	id, err := s.deps.Manager.Start(r.Context(), userID, body.ScenarioID)
	if err != nil {
		writeProblem(w, 400, "could not start session", err.Error())
		return
	}
	writeJSON(w, 201, map[string]string{"id": id, "state": "provisioning"})
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	row, err := s.deps.Store.GetSession(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, 404, "session not found", "")
		return
	}
	if err != nil {
		writeProblem(w, 500, "session", "")
		return
	}
	out := map[string]any{
		"id": row.ID, "scenario_id": row.ScenarioID, "state": row.State,
		"created_at": row.CreatedAt.Format(time.RFC3339),
	}
	if sc, ok := s.deps.Manager.Scenario(row.ScenarioID); ok && len(sc.Infra.Repos) > 0 {
		out["repo"] = sc.Infra.Repos[0].Name
	}
	if a, ok := s.deps.Manager.Get(id); ok {
		out["step"] = a.Step
		out["cluster"] = a.Cluster.Name
		out["started_at"] = a.StartedAt.Format(time.RFC3339)
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	err := s.deps.Manager.Stop(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, 404, "session not found", "")
		return
	}
	if err != nil {
		writeProblem(w, 500, "teardown failed", err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"state": "ended"})
}

func (s *Server) handleTickets(w http.ResponseWriter, r *http.Request) {
	rows, err := s.deps.Store.Tickets(r.Context(), r.PathValue("id"))
	if err != nil {
		writeProblem(w, 500, "tickets", "")
		return
	}
	writeJSON(w, 200, rows)
}

func (s *Server) handleInfraGraph(w http.ResponseWriter, r *http.Request) {
	a, ok := s.deps.Manager.Get(r.PathValue("id"))
	if !ok {
		writeProblem(w, 404, "session not active", "")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	g, err := s.deps.Manager.BuildInfraGraph(ctx, a)
	if err != nil {
		writeProblem(w, 502, "infra graph unavailable", err.Error())
		return
	}
	writeJSON(w, 200, g)
}

func (s *Server) handleScore(w http.ResponseWriter, r *http.Request) {
	vec, rollup, err := s.deps.Store.Score(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, 200, map[string]any{"vector": map[string]float64{}, "rollup": 0.0, "evaluated": false})
		return
	}
	if err != nil {
		writeProblem(w, 500, "score", "")
		return
	}
	writeJSON(w, 200, map[string]any{"vector": vec, "rollup": rollup, "evaluated": true})
}

// handleSubmit forces a full evaluation pass and returns the fresh vector
// (BACKEND_SPEC §2 POST /sessions/{id}/submit).
func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	a, ok := s.deps.Manager.Get(r.PathValue("id"))
	if !ok {
		writeProblem(w, 404, "session not active", "")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	probes, err := s.deps.Manager.BuildProbes(a)
	if err != nil {
		writeProblem(w, 500, "probes", err.Error())
		return
	}
	s.deps.Manager.EvaluateOnce(ctx, a, probes)
	vec, rollup, err := s.deps.Store.Score(ctx, a.SessionID)
	if err != nil {
		writeProblem(w, 500, "score", "")
		return
	}
	writeJSON(w, 200, map[string]any{"vector": vec, "rollup": rollup})
}

// Clock endpoints (BACKEND_SPEC §2; SIMULATION_ENGINE §2). The UI reflects the
// clock; it never drives the rate (FRONTEND_SPEC §6).
func (s *Server) handleClock(w http.ResponseWriter, r *http.Request) {
	a, ok := s.deps.Manager.Get(r.PathValue("id"))
	if !ok || a.Clock == nil {
		writeJSON(w, 200, map[string]any{"state": "none"})
		return
	}
	writeJSON(w, 200, map[string]any{
		"sim_time":     int64(a.Clock.Now()),
		"display_time": a.DisplayTime(a.Clock.Now()),
		"rate":         a.Clock.Rate(),
		"state":        a.Clock.State(),
	})
}

func (s *Server) handlePause(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Manager.PauseClock(r.Context(), r.PathValue("id")); err != nil {
		writeProblem(w, 404, "no live clock", err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"state": "paused"})
}

func (s *Server) handleResume(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Manager.ResumeClock(r.Context(), r.PathValue("id")); err != nil {
		writeProblem(w, 404, "no live clock", err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"state": "running"})
}

// handleHints serves progressive hints one at a time (ADR-009).
func (s *Server) handleHints(w http.ResponseWriter, r *http.Request) {
	a, ok := s.deps.Manager.Get(r.PathValue("id"))
	if !ok {
		writeProblem(w, 404, "session not active", "")
		return
	}
	shown := 0
	if v := r.URL.Query().Get("shown"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeProblem(w, 400, "bad shown param", "")
			return
		}
		shown = n
	}
	incident := r.URL.Query().Get("incident")
	if incident == "" && len(a.Scenario.Incidents) > 0 {
		incident = a.Scenario.Incidents[0].Key
	}
	hints := map[string][]string{incident: a.Scenario.Hints}
	var m mentor.Mentor = &mentor.Adaptive{Hints: hints}
	if s.deps.NewMentor != nil {
		m = s.deps.NewMentor(hints)
	}
	phase, failing := s.incidentPhase(r.Context(), a)
	hint, ok2, err := m.NextHint(r.Context(), mentor.HintContext{
		IncidentKey: incident, Shown: shown, Phase: phase, Failing: failing,
	})
	if err != nil {
		writeProblem(w, 500, "mentor", "")
		return
	}
	writeJSON(w, 200, map[string]any{"hint": hint, "available": ok2, "shown": shown, "phase": phase})
}

// incidentPhase derives the learner's live phase from the latest persisted
// probe results + incident state: diagnosing (symptom red), mitigated (symptom
// green but root cause not codified), or resolved (all green).
func (s *Server) incidentPhase(ctx context.Context, a *session.Active) (mentor.Phase, []string) {
	latest := map[string]bool{}
	if hist, err := s.deps.Store.ProbeHistory(ctx, a.SessionID); err == nil {
		for _, h := range hist {
			latest[h.ProbeID] = h.OK // history is time-ordered; last write wins
		}
	}
	var failing []string
	symptomGreen, rootGreen := true, true
	for _, inc := range a.Scenario.Incidents {
		for _, id := range inc.SymptomProbes {
			if v, ok := latest[id]; ok && !v {
				symptomGreen = false
				failing = append(failing, id)
			}
		}
		for _, id := range inc.RootCauseProbes {
			if v, ok := latest[id]; ok && !v {
				rootGreen = false
				failing = append(failing, id)
			}
		}
	}
	switch {
	case symptomGreen && rootGreen:
		return mentor.PhaseResolved, failing
	case symptomGreen:
		return mentor.PhaseMitigated, failing
	default:
		return mentor.PhaseDiagnosing, failing
	}
}
