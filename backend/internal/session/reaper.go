package session

import (
	"context"
	"strings"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
)

// ReapLoop periodically destroys orphaned scenario infra — Kind clusters (and
// their jump/aws/host containers) left behind by sessions that crashed without
// ending. Without this, clusters accumulate until someone clicks the console's
// teardown button (the manual path). Interval 0 disables it.
func (m *Manager) ReapLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		return
	}
	// Let boot-time ResumeSessions adopt live clusters first, so we never race
	// it and reap a cluster mid-adoption.
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Minute):
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		m.reapOrphanClusters(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// reapOrphanClusters destroys clusters whose session short-id has no active session
// row. It is conservative: on any DB error it reaps NOTHING (a blind sweep
// could destroy a live session's cluster, including a concurrent test harness's
// sessions on the shared Postgres).
func (m *Manager) reapOrphanClusters(ctx context.Context) {
	prov, ok := m.provider.(*infra.Provider)
	if !ok {
		return
	}
	rows, err := m.store.ActiveSessions(ctx)
	if err != nil {
		m.log.Warn("reap: list sessions (skipping sweep)", "err", err)
		return
	}
	live := make(map[string]bool, len(rows))
	for _, s := range rows {
		live[shortID(s.ID)] = true
	}
	n := 0
	for _, name := range prov.OpsimClusters(ctx) {
		short := strings.TrimPrefix(name, "opsim-")
		if live[short] {
			continue
		}
		m.log.Info("reap: orphaned cluster", "cluster", name)
		_ = prov.DestroyCluster(ctx, infra.ClusterRef{Name: name})
		_ = prov.RemoveContainer(ctx, "opsim-jump-"+short)
		_ = prov.RemoveContainer(ctx, "opsim-aws-"+short)
		_ = prov.RemoveContainer(ctx, "opsim-host-"+short)
		n++
	}
	if n > 0 {
		m.log.Info("reap: orphaned infra removed", "clusters", n)
	}
}

// restartDeploy rollout-restarts one deployment (`name` or `ns/name`) by bumping
// a template annotation — used so an arrival heal picks up a healthy Config/Secret.
func (m *Manager) restartDeploy(ctx context.Context, cluster infra.ClusterRef, d string) error {
	ns, name := "default", d
	if i := strings.IndexByte(d, '/'); i >= 0 {
		ns, name = d[:i], d[i+1:]
	}
	patch := `{"spec":{"template":{"metadata":{"annotations":{"opsim.dev/healedAt":"t0"}}}}}`
	return m.provider.PatchResource(ctx, cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments", Namespace: ns, Name: name,
	}, "strategic", []byte(patch))
}
