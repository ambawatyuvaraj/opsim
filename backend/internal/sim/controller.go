package sim

import (
	"context"
	"fmt"
	"sort"

	"opsim.dev/opsim/backend/internal/infra"
)

// World is what controllers see (SIMULATION_ENGINE §3.1): the clock, the real
// infra handle, and Emit for recording real mutations as sim_events (§3.4).
// It grows incidents + the consequence graph in Phase 3.
type World struct {
	SessionID string
	Clock     *Clock
	Infra     infra.InfraProvider
	Cluster   infra.ClusterRef

	// SlowDuringIncident mirrors scenario time_model (ADR-004).
	SlowDuringIncident bool
	// UserOnline: any live workspace connection for this session.
	UserOnline func() bool
	// IncidentActive: an incident is being worked. Phase-2 approximation:
	// symptom probes currently failing (replaced by the incident state machine
	// in Phase 3 — recorded in SIMULATION_ENGINE §2.3).
	IncidentActive func() bool

	// Emit persists a sim_event (real mutation record) and streams it (§3.4).
	Emit func(ctx context.Context, controller, kind, target string, detail map[string]any)
}

// Controller bridges sim-time to real infrastructure (§3.1). Idempotent; safe
// to run every tick; gates on REAL state, never on "have I run before".
type Controller interface {
	Name() string
	Reconcile(ctx context.Context, w *World) error
}

// PlannedEvent lets a controller declare the sim-times it will act at, so the
// scheduler's clamp can guarantee they're not skipped (§2.3, §2.4).
type PlannedEvents interface {
	PlannedAt() []SimTime
}

// ControllerFactory builds a controller from scenario params (PLUGIN_SDK §2).
type ControllerFactory func(params map[string]any) (Controller, error)

var controllerRegistry = map[string]ControllerFactory{}

// RegisterController is called in init() of each controller file (PLUGIN_SDK §6).
func RegisterController(name string, f ControllerFactory) {
	controllerRegistry[name] = f
}

func NewController(name string, params map[string]any) (Controller, error) {
	f, ok := controllerRegistry[name]
	if !ok {
		return nil, fmt.Errorf("sim: unknown controller %q", name)
	}
	return f(params)
}

// RegisteredControllerNames feeds scenario load-time validation
// (scenario.SetKnownControllers — wired in cmd/api).
func RegisteredControllerNames() []string {
	names := make([]string, 0, len(controllerRegistry))
	for n := range controllerRegistry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
