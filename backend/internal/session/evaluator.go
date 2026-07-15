package session

import (
	"context"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
	"opsim.dev/opsim/backend/internal/store"
)

const evalInterval = 15 * time.Second

// evaluateLoop runs the scenario's declared probes against REAL infra on a
// cadence, persists results, recomputes the outcome vector, and streams
// eval.update frames (SIMULATION_ENGINE §7.3: continuous + on submit).
func (m *Manager) evaluateLoop(ctx context.Context, a *Active) {
	probes, err := m.BuildProbes(a)
	if err != nil {
		m.log.Error("eval: build probes", "session", a.SessionID, "err", err)
		return
	}
	ticker := time.NewTicker(evalInterval)
	defer ticker.Stop()
	for {
		m.EvaluateOnce(ctx, a, probes)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) BuildProbes(a *Active) ([]eval.Probe, error) {
	var out []eval.Probe
	for _, def := range a.Scenario.Evaluation.Probes {
		p, err := eval.New(def.ID, def.Kind, def.Params)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (m *Manager) evalEnv(a *Active) *eval.Env {
	return &eval.Env{
		Provider:     m.provider,
		Cluster:      a.Cluster,
		Jump:         a.Jump,
		RepoCloneURL: m.provider.CloneURLWithAuth,
	}
}

// EvaluateOnce runs every probe once and refreshes the persisted score.
// Exported so "submit" can force a fresh evaluation (BACKEND_SPEC §2).
func (m *Manager) EvaluateOnce(ctx context.Context, a *Active, probes []eval.Probe) {
	env := m.evalEnv(a)
	at := time.Since(a.StartedAt) // Phase 1: sim-time == wall-time since start
	if a.Clock != nil {
		at = a.Clock.Now().Duration() // Phase 2+: observations are stamped in sim-time
	}

	latestOK := map[string]bool{}
	for _, p := range probes {
		res, err := p.Run(ctx, env)
		if err != nil {
			m.log.Warn("probe error", "probe", p.ID(), "err", err)
			res = eval.Result{OK: false, Detail: "probe error: " + err.Error()}
		}
		latestOK[p.ID()] = res.OK
		if err := m.store.InsertProbeResult(ctx, a.SessionID, store.ProbeResultRow{
			ProbeID: p.ID(), OK: res.OK, Value: res.Value, Detail: res.Detail,
			ObservedAtSim: at.Nanoseconds(),
		}); err != nil {
			m.log.Warn("persist probe result", "err", err)
		}
	}

	// Incident state machines advance on real observations (SIM_ENGINE §4);
	// "worked" incidents slow the adaptive clock (§2.3).
	worked := m.observeIncidents(ctx, a, a.tracker, latestOK)
	a.markSymptoms(worked)

	vector, rollup, err := m.CurrentScore(ctx, a)
	if err != nil {
		m.log.Warn("score", "err", err)
		return
	}
	m.hub.Publish(a.SessionID, NewFrame("eval.update", map[string]any{
		"vector": vector, "rollup": rollup,
	}))
}

// CurrentScore recomputes the outcome vector from the full persisted probe
// history (deterministic — TESTING §6) and upserts it.
func (m *Manager) CurrentScore(ctx context.Context, a *Active) (map[string]float64, float64, error) {
	history, err := m.store.ProbeHistory(ctx, a.SessionID)
	if err != nil {
		return nil, 0, err
	}

	symptoms := map[string]bool{}
	for _, inc := range a.Scenario.Incidents {
		for _, id := range inc.SymptomProbes {
			symptoms[id] = true
		}
	}
	kinds := map[string]string{}
	for _, def := range a.Scenario.Evaluation.Probes {
		kinds[def.ID] = def.Kind
	}

	obs := make([]eval.ProbeObservation, len(history))
	var windowEnd time.Duration
	for i, h := range history {
		obs[i] = eval.ProbeObservation{ProbeID: h.ProbeID, OK: h.OK, At: time.Duration(h.ObservedAtSim)}
		if d := time.Duration(h.ObservedAtSim); d > windowEnd {
			windowEnd = d
		}
	}

	estFix := time.Duration(a.Scenario.Metadata.EstimatedMinutes) * time.Minute
	// Availability is measured over the EXPECTED SHIFT: the last observed state
	// projects forward to at least estimated_minutes. A fix at sim-minute 2 of a
	// 25-minute shift that then holds green scores ~0.92 — rewarding a fast fix
	// while still integrating the diagnosis downtime. (Without this, the tiny
	// acceptance-test window would score any fix as mostly-down.)
	if estFix > windowEnd {
		windowEnd = estFix
	}
	in := eval.ScoreInput{
		History:          obs,
		SymptomProbes:    symptoms,
		CorrectnessKinds: kinds,
		Weights:          a.Scenario.Evaluation.Weights,
		EstimatedFix:     estFix,
		WindowEnd:        windowEnd,
		SLOObjective:     a.Scenario.Evaluation.SLOObjective,
		CostBudget:       a.Scenario.Evaluation.CostBudget,
	}
	// Scoring-v2 signals computed from live infra — only when the scenario
	// weights the dimension, to avoid needless cluster reads every round.
	w := a.Scenario.Evaluation.Weights
	if _, ok := w["deployment_success"]; ok {
		if v := m.deploySuccess(ctx, a); v >= 0 {
			in.DeploySuccess = &v
		}
	}
	if _, ok := w["cost_estimate"]; ok {
		in.CostUnits = m.costUnits(ctx, a)
	}
	if _, ok := w["maintainability"]; ok {
		if v := m.limitsPresent(ctx, a); v >= 0 {
			in.LimitsPresent = &v
		}
	}
	if rows, err := m.store.Incidents(ctx, a.SessionID); err == nil && len(rows) > 0 {
		in.Resolved, in.MitigatedOnly = true, false
		for _, r := range rows {
			in.Recurrences += r.Recurrences
			if r.State != "resolved" {
				in.Resolved = false
			}
			if r.State == "mitigated" {
				in.MitigatedOnly = true
			}
		}
	}
	if n, err := m.store.FiredAuditFindings(ctx, a.SessionID); err == nil {
		in.AuditFindings = n
	}
	vector, rollup := eval.Score(in)
	at := time.Since(a.StartedAt).Nanoseconds()
	if err := m.store.UpsertScore(ctx, a.SessionID, vector, rollup, at); err != nil {
		return nil, 0, err
	}
	return vector, rollup, nil
}
