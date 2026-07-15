package session

import (
	"context"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
)

// ResumeSessions restores live sessions after an api restart (SYSTEM_ARCH §7,
// Phase 3): rebuild the in-memory world from Postgres, re-attach the still-
// running cluster + jump, resume the scheduler from persisted sim-time, and
// reload unfired consequence edges. Sessions whose cluster no longer exists
// (host reboot) are ended honestly, with teardown of any remnants.
func (m *Manager) ResumeSessions(ctx context.Context) {
	rows, err := m.store.ActiveSessions(ctx)
	if err != nil {
		m.log.Warn("resume: list sessions", "err", err)
		return
	}
	for _, s := range rows {
		sc, ok := m.catalog[s.ScenarioID]
		if !ok {
			m.log.Warn("resume: scenario missing from catalog; ending", "session", s.ID, "scenario", s.ScenarioID)
			m.reapOne(ctx, s.ID)
			continue
		}
		short := shortID(s.ID)
		cluster, err := m.provider.ReattachCluster(ctx, "opsim-"+short)
		if err != nil {
			m.log.Info("resume: cluster gone; ending session", "session", s.ID, "err", err)
			m.reapOne(ctx, s.ID)
			continue
		}

		sessionCtx, cancel := context.WithCancel(context.Background())
		a := &Active{
			SessionID: s.ID, Scenario: sc, Cluster: cluster,
			Jump: "opsim-jump-" + short, StartedAt: s.CreatedAt,
			Step: "active", cancel: cancel,
		}
		if sc.Infra.AWS {
			a.AWSContainer = "opsim-aws-" + short
		}
		m.mu.Lock()
		m.byID[s.ID] = a
		m.mu.Unlock()

		if tr, err := m.initIncidents(ctx, a); err == nil {
			a.tracker = tr
		}
		go m.evaluateLoop(sessionCtx, a)
		if err := m.startSim(sessionCtx, a); err != nil {
			m.log.Error("resume: sim start", "session", s.ID, "err", err)
		}
		m.log.Info("session resumed", "session", s.ID, "cluster", cluster.Name)
	}
}

func (m *Manager) reapOne(ctx context.Context, sessionID string) {
	short := shortID(sessionID)
	if err := m.provider.RemoveContainer(ctx, "opsim-jump-"+short); err != nil {
		m.log.Warn("reap: jump", "err", err)
	}
	if err := m.provider.RemoveContainer(ctx, "opsim-aws-"+short); err != nil {
		m.log.Warn("reap: aws sandbox", "err", err)
	}
	if err := m.provider.DestroyCluster(ctx, infra.ClusterRef{Name: "opsim-" + short}); err != nil {
		m.log.Warn("reap: cluster", "err", err)
	}
	if err := m.store.SetSessionState(ctx, sessionID, "ended"); err != nil {
		m.log.Warn("reap: state", "err", err)
	}
}

var _ = time.Second
