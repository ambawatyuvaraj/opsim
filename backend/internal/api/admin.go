package api

import (
	"net/http"

	"opsim.dev/opsim/backend/internal/infra"
)

// handleInfraStatus returns counts of running per-session infra (clusters +
// containers) for the console's system control (#infra-buttons).
func (s *Server) handleInfraStatus(w http.ResponseWriter, r *http.Request) {
	prov, ok := s.deps.Manager.Provider().(*infra.Provider)
	if !ok {
		writeJSON(w, 200, map[string]int{"clusters": 0, "containers": 0})
		return
	}
	clusters, containers := prov.InfraStatus(r.Context())
	writeJSON(w, 200, map[string]int{"clusters": clusters, "containers": containers})
}

// handleTeardownAll reaps ALL per-session infra (clusters + jump/aws/host
// containers). The shared act-runner and compose platform are left up. This is
// destructive: every running session's cluster is destroyed.
func (s *Server) handleTeardownAll(w http.ResponseWriter, r *http.Request) {
	prov, ok := s.deps.Manager.Provider().(*infra.Provider)
	if !ok {
		writeProblem(w, 501, "teardown unavailable", "")
		return
	}
	clusters, containers, err := prov.TeardownAllSessions(r.Context())
	if err != nil {
		writeProblem(w, 500, "teardown", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"clusters_removed": clusters, "containers_removed": containers})
}
