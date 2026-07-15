package session

import (
	"context"
	"time"

	"opsim.dev/opsim/backend/internal/scenario"
	"opsim.dev/opsim/backend/internal/sim"
	"opsim.dev/opsim/backend/internal/store"
)

// incidentTracker drives each scenario incident's state machine from REAL
// probe outcomes (SIMULATION_ENGINE §4), persists transitions, emits events,
// and plants recurrence consequence edges (§5) when something is Mitigated
// without its root cause addressed.
type incidentTracker struct {
	sessionID string
	incidents map[string]*trackedIncident
}

type trackedIncident struct {
	def          scenario.Incident
	rowID        string
	state        sim.IncidentState
	mitigatedAt  sim.SimTime
	edgePlanted  bool
	auditPlanted bool
}

func (m *Manager) initIncidents(ctx context.Context, a *Active) (*incidentTracker, error) {
	t := &incidentTracker{sessionID: a.SessionID, incidents: map[string]*trackedIncident{}}
	for _, def := range a.Scenario.Incidents {
		pol := map[string]any{}
		if def.Recurrence.DelaySim != nil {
			pol["delay_sim"] = *def.Recurrence.DelaySim
		}
		id, err := m.store.EnsureIncident(ctx, a.SessionID, def.Key, def.Severity, pol)
		if err != nil {
			return nil, err
		}
		t.incidents[def.Key] = &trackedIncident{def: def, rowID: id, state: sim.Dormant, mitigatedAt: -1}
	}
	return t, nil
}

// observe consumes one evaluation round's probe outcomes and advances every
// incident. Returns whether ANY incident is in a worked state (adaptive clock).
func (m *Manager) observeIncidents(ctx context.Context, a *Active, t *incidentTracker, latestOK map[string]bool) bool {
	if t == nil {
		return false
	}
	anyWorked := false
	online := m.hub.SubscriberCount(a.SessionID) > 0
	now := sim.SimTime(0)
	if a.Clock != nil {
		now = a.Clock.Now()
	}

	for key, ti := range t.incidents {
		in := sim.IncidentInput{
			SymptomsPass: allPass(ti.def.SymptomProbes, latestOK),
			RootPass:     allPass(ti.def.RootCauseProbes, latestOK),
			UserOnline:   online,
		}
		next := sim.Next(ti.state, in)
		if next != ti.state {
			prev := ti.state
			ti.state = next
			if next == sim.Mitigated {
				ti.mitigatedAt = now
			}
			if err := m.store.TransitionIncident(ctx, ti.rowID, string(next), int64(now), in.RootPass); err != nil {
				m.log.Warn("incident transition persist", "incident", key, "err", err)
			}
			kind := "incident-" + string(next)
			if next == sim.Recurred {
				kind = "incident-recurred"
			}
			if err := m.store.InsertSimEvent(ctx, a.SessionID, int64(now), "incidents", kind, key,
				map[string]any{"from": string(prev), "to": string(next)}); err != nil {
				m.log.Warn("incident event persist", "err", err)
			}
			m.hub.Publish(a.SessionID, NewFrame("world.event", map[string]any{
				"event": map[string]any{"kind": kind, "detail": key + ": " + string(prev) + " → " + string(next), "sim_time": int64(now)},
			}))

			// Mitigated-without-resolved schedules its own recurrence edge (§5.2).
			if next == sim.Mitigated && !in.RootPass && ti.def.Recurrence.DelaySim != nil && !ti.edgePlanted {
				m.plantRecurrenceEdge(ctx, a, ti, now)
			}
			// Security incidents: a lazy fix also trips a security audit finding,
			// which drops the security_posture dimension (§7.2). Fires promptly.
			if next == sim.Mitigated && !in.RootPass && ti.def.AuditOnMitigate && !ti.auditPlanted {
				m.plantAuditFinding(ctx, a, ti, now)
				ti.auditPlanted = true
			}
			if next == sim.Resolved {
				ti.auditPlanted = false // a real fix means no audit finding
			}
			if next == sim.Resolved {
				ti.edgePlanted = false // a real fix disarms pending recurrence intent
			}
		}
		if ti.state.Worked() {
			anyWorked = true
		}
	}
	return anyWorked
}

// plantRecurrenceEdge persists the cause→effect edge and registers it with the
// scheduler so the clamp can't skip it (§5.2).
func (m *Manager) plantRecurrenceEdge(ctx context.Context, a *Active, ti *trackedIncident, now sim.SimTime) {
	delay := sim.SimTime(*ti.def.Recurrence.DelaySim)
	fires := int64(now + delay)
	injector, params := recurrenceInjector(a.Scenario, ti.def.Key)
	id, err := m.store.InsertConsequence(ctx, a.SessionID, store.ConsequenceRow{
		CauseKind: "prior_incident", CauseRef: ti.def.Key,
		EffectKind: "trigger_fault", EffectRef: injector,
		FiresAtSim: &fires, Condition: params,
	}, int64(now))
	if err != nil {
		m.log.Warn("plant recurrence edge", "err", err)
		return
	}
	ti.edgePlanted = true
	if a.Scheduler != nil {
		a.Scheduler.AddEvent(sim.Event{At: sim.SimTime(fires), Kind: "consequence", Key: id})
	}
	m.log.Info("recurrence edge planted", "incident", ti.def.Key, "fires_at_sim", fires)
}

// plantAuditFinding schedules an audit_finding edge that fires shortly after a
// security incident is mitigated-but-not-resolved, dropping security_posture
// (§7.2). Reuses the recurrence delay when set, else a short default so it lands
// within the shift.
func (m *Manager) plantAuditFinding(ctx context.Context, a *Active, ti *trackedIncident, now sim.SimTime) {
	// Its own short delay (independent of recurrence, which re-injects a fault) so
	// audit_on_mitigate can be used without also arming a recurrence.
	fires := int64(now + sim.SimTime(6*float64(time.Minute)))
	id, err := m.store.InsertConsequence(ctx, a.SessionID, store.ConsequenceRow{
		CauseKind: "prior_incident", CauseRef: ti.def.Key,
		EffectKind: "audit_finding", EffectRef: "security-audit",
		FiresAtSim: &fires,
	}, int64(now))
	if err != nil {
		m.log.Warn("plant audit finding", "err", err)
		return
	}
	if a.Scheduler != nil {
		a.Scheduler.AddEvent(sim.Event{At: sim.SimTime(fires), Kind: "consequence", Key: id})
	}
	m.log.Info("security audit finding planted (lazy fix)", "incident", ti.def.Key, "fires_at_sim", fires)
}

// recurrenceInjector picks the injector a recurrence re-applies: the fault
// declared for the scenario (sim.faults[0]) or KillPod-of-nothing as inert
// fallback. Scenario authors can name a specific fault per incident later
// (PLUGIN_SDK — extend when a scenario needs it).
func recurrenceInjector(sc *scenario.Scenario, incidentKey string) (string, map[string]any) {
	for _, f := range sc.Sim.Faults {
		if f.Key == incidentKey || len(sc.Sim.Faults) == 1 {
			return f.Injector, f.Params
		}
	}
	return "static-manifest", nil
}

// fireConsequence executes a due edge exactly once (guarded by the DB flag —
// safe across restarts, §5.3).
func (m *Manager) fireConsequence(ctx context.Context, a *Active, edgeID string) {
	edges, err := m.store.UnfiredConsequences(ctx, a.SessionID)
	if err != nil {
		m.log.Warn("load consequences", "err", err)
		return
	}
	for _, e := range edges {
		if e.ID != edgeID {
			continue
		}
		won, err := m.store.MarkConsequenceFired(ctx, e.ID)
		if err != nil || !won {
			return
		}
		now := int64(0)
		if a.Clock != nil {
			now = int64(a.Clock.Now())
		}
		switch e.EffectKind {
		case "trigger_fault":
			inj, err := sim.GetInjector(e.EffectRef)
			if err != nil {
				m.log.Warn("consequence injector", "err", err)
				return
			}
			w := &sim.World{SessionID: a.SessionID, Clock: a.Clock, Infra: m.provider, Cluster: a.Cluster}
			if err := inj.Apply(ctx, w, e.Condition); err != nil {
				m.log.Warn("consequence apply", "injector", e.EffectRef, "err", err)
			}
		case "audit_finding", "slo_breach", "degrade_service", "data_loss":
			// Recorded effects: they land in the outcome vector (§7.2), not infra.
		}
		if err := m.store.InsertSimEvent(ctx, a.SessionID, now, "consequences",
			"consequence-fired", e.CauseRef, map[string]any{
				"effect": e.EffectKind, "ref": e.EffectRef,
			}); err != nil {
			m.log.Warn("consequence event persist", "err", err)
		}
		m.hub.Publish(a.SessionID, NewFrame("world.event", map[string]any{
			"event": map[string]any{"kind": "consequence-fired",
				"detail": e.CauseRef + " → " + e.EffectKind, "sim_time": now},
		}))
		return
	}
}

func allPass(ids []string, latest map[string]bool) bool {
	for _, id := range ids {
		if !latest[id] {
			return false
		}
	}
	return true
}

var _ = time.Now
