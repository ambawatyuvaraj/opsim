package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"opsim.dev/opsim/backend/internal/sim"
	"opsim.dev/opsim/backend/internal/store"
)

// Sim wiring: after a session activates, a per-session scheduler drives the
// logical clock and the scenario's controllers against the REAL cluster
// (SIMULATION_ENGINE §2.4, SYSTEM_ARCHITECTURE §2).

// startSim builds the World + controllers and launches the scheduler.
func (m *Manager) startSim(sessionCtx context.Context, a *Active) error {
	sc := a.Scenario

	controllers := make([]sim.Controller, 0, len(sc.Sim.Controllers)+1)
	for _, c := range sc.Sim.Controllers {
		ctrl, err := sim.NewController(c.Name, c.Params)
		if err != nil {
			return fmt.Errorf("sim: %w", err)
		}
		controllers = append(controllers, ctrl)
	}

	// Sim-arrival: synthesize a TimedFault[ApplyManifest] that re-applies the
	// broken manifests at arrival.at_sim_h (the scenario was healed at t0 in
	// provision). Reuses the existing controller + injector — no new types.
	if a := sc.Infra.Arrival; a != nil {
		broken, err := concatManifests(sc.Dir, sc.Infra.Apply)
		if err != nil {
			return fmt.Errorf("sim arrival: %w", err)
		}
		params := map[string]any{"manifest": broken}
		if len(a.Restart) > 0 {
			params["restart"] = strings.Join(a.Restart, ",")
		}
		ctrl, err := sim.NewController("TimedFault", map[string]any{
			"injector": "ApplyManifest", "at_sim_h": a.AtSimH, "params": params,
		})
		if err != nil {
			return fmt.Errorf("sim arrival: %w", err)
		}
		controllers = append(controllers, ctrl)
	}

	seed := int64(0)
	var persisted *store.ClockRow
	if row, err := m.store.LoadClock(sessionCtx, a.SessionID); err == nil {
		seed = row.Seed
		persisted = &row
	}
	clock := sim.NewClock(time.Now, seed)
	if persisted != nil && persisted.SimAnchorNS > 0 {
		// Resume from persisted sim-time; wall anchor re-pins to now (§2.2).
		clock.Restore(sim.SimTime(persisted.SimAnchorNS), persisted.Rate, persisted.State)
	}

	world := &sim.World{
		SessionID:          a.SessionID,
		Clock:              clock,
		Infra:              m.provider,
		Cluster:            a.Cluster,
		SlowDuringIncident: sc.TimeModel.SlowDuringIncident,
		UserOnline:         func() bool { return m.hub.SubscriberCount(a.SessionID) > 0 },
		IncidentActive:     func() bool { return a.symptomFailing.Load() },
		Emit: func(ctx context.Context, controller, kind, target string, detail map[string]any) {
			simNow := int64(clock.Now())
			if err := m.store.InsertSimEvent(ctx, a.SessionID, simNow, controller, kind, target, detail); err != nil {
				m.log.Warn("sim event persist", "err", err)
			}
			payload := map[string]any{"event": map[string]any{
				"kind": kind, "controller": controller, "target": target,
				"detail": fmt.Sprint(detail), "sim_time": simNow,
			}}
			m.hub.Publish(a.SessionID, NewFrame("world.event", payload))
			if m.bus != nil {
				if err := m.bus.PublishEvent(ctx, a.SessionID, payload); err != nil {
					m.log.Warn("sim event redis publish", "err", err)
				}
			}
		},
	}

	sched := sim.NewScheduler(m.log, world, controllers)
	sched.Persist = func(ctx context.Context, c *sim.Clock) error {
		return m.store.SaveClock(ctx, a.SessionID, int64(c.Now()), c.Rate(), c.State())
	}
	throttle := 0
	sched.OnTick = func(s sim.SimTime, rate float64, state string) {
		throttle++
		if throttle%2 != 0 { // clock.tick at ~0.5Hz is plenty (BACKEND_SPEC §3 "throttled")
			return
		}
		m.hub.Publish(a.SessionID, NewFrame("clock.tick", map[string]any{
			"sim_time": int64(s), "display_time": a.DisplayTime(s), "rate": rate, "state": state,
		}))
	}
	sched.OnEvent = func(ctx context.Context, ev sim.Event) {
		if ev.Kind == "consequence" {
			m.fireConsequence(ctx, a, ev.Key) // exactly-once via the DB flag (§5.3)
		}
		if ev.Kind == "comms" {
			m.deliverComm(ctx, a, ev.Key)
		}
		m.hub.Publish(a.SessionID, NewFrame("world.event", map[string]any{
			"event": map[string]any{"kind": ev.Kind, "detail": ev.Key, "sim_time": int64(ev.At)},
		}))
	}

	// Unfired consequence edges are scheduled events — including after an api
	// restart (SIMULATION_ENGINE §5.2/§5.3, SYSTEM_ARCH §7).
	if edges, err := m.store.UnfiredConsequences(sessionCtx, a.SessionID); err == nil {
		for _, e := range edges {
			if e.FiresAtSim != nil {
				sched.AddEvent(sim.Event{At: sim.SimTime(*e.FiresAtSim), Kind: "consequence", Key: e.ID})
			}
		}
	}

	// Comms arrive at their sim-times (Phase 6; orgstate). Undelivered ones
	// are planted as events; the clamp guarantees none are skipped.
	if delivered, err := m.store.DeliveredCommKeys(sessionCtx, a.SessionID); err == nil {
		for i, cm := range sc.Company.Comms {
			key := fmt.Sprintf("%d", i)
			if !delivered[key] {
				sched.AddEvent(sim.Event{At: sim.SimTime(cm.AtSim), Kind: "comms", Key: key})
			}
		}
	}

	a.Clock = clock
	a.Scheduler = sched
	go sched.Run(sessionCtx)
	m.log.Info("sim scheduler started", "session", a.SessionID, "controllers", len(controllers))
	return nil
}

// DisplayTime renders sim-time as the scenario's narrative wall time
// (t0 + sim offset; t0 is display-only — SCENARIO_SPEC §2).
func (a *Active) DisplayTime(s sim.SimTime) string {
	t0, err := time.Parse(time.RFC3339, a.Scenario.TimeModel.T0)
	if err != nil {
		t0 = time.Date(2025, 1, 1, 9, 0, 0, 0, time.UTC)
	}
	return t0.Add(time.Duration(s)).UTC().Format("Mon 15:04:05")
}

// PauseClock / ResumeClock back the API endpoints (BACKEND_SPEC §2).
func (m *Manager) PauseClock(ctx context.Context, sessionID string) error {
	a, ok := m.Get(sessionID)
	if !ok || a.Clock == nil {
		return fmt.Errorf("no live clock for session")
	}
	a.Clock.Pause()
	return m.store.SaveClock(ctx, sessionID, int64(a.Clock.Now()), a.Clock.Rate(), a.Clock.State())
}

func (m *Manager) ResumeClock(ctx context.Context, sessionID string) error {
	a, ok := m.Get(sessionID)
	if !ok || a.Clock == nil {
		return fmt.Errorf("no live clock for session")
	}
	a.Clock.Resume()
	return m.store.SaveClock(ctx, sessionID, int64(a.Clock.Now()), a.Clock.Rate(), a.Clock.State())
}

// markSymptoms lets the evaluator publish whether symptom probes are failing
// (Phase-2 incident-activity approximation — SIMULATION_ENGINE §2.3 note).
func (a *Active) markSymptoms(failing bool) { a.symptomFailing.Store(failing) }

// deliverComm persists + streams one scheduled Slack-style message (Phase 6).
func (m *Manager) deliverComm(ctx context.Context, a *Active, key string) {
	var idx int
	if _, err := fmt.Sscanf(key, "%d", &idx); err != nil || idx < 0 || idx >= len(a.Scenario.Company.Comms) {
		return
	}
	cm := a.Scenario.Company.Comms[idx]
	if err := m.store.InsertComm(ctx, a.SessionID, key, cm.AtSim, cm.Sender, cm.Channel, cm.Body); err != nil {
		m.log.Warn("comm insert", "err", err)
		return
	}
	m.hub.Publish(a.SessionID, NewFrame("world.event", map[string]any{
		"event": map[string]any{"kind": "comms", "detail": cm.Sender + " in #" + cm.Channel + ": " + cm.Body, "sim_time": cm.AtSim},
	}))
}

// concatManifests reads and joins manifest files into one multi-doc YAML for a
// single ApplyManifest — a plain string join, not a manifest AST.
func concatManifests(dir string, rels []string) (string, error) {
	var b strings.Builder
	for i, rel := range rels {
		y, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			return "", err
		}
		if i > 0 {
			b.WriteString("\n---\n")
		}
		b.Write(y)
	}
	return b.String(), nil
}
