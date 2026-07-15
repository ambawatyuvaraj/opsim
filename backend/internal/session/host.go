package session

import (
	"context"
	"os"
	"path/filepath"

	"opsim.dev/opsim/backend/internal/infra"
)

// Host-scenario provisioning (#5/#6): a real systemd Linux VM instead of a Kind
// cluster. The workspace terminal attaches to the VM (a.Jump), and host
// scenarios establish their broken state by running a real setup script inside
// it (infra.host_setup) rather than applying Kubernetes manifests. Exec probes
// with target:"jump" run against the VM.
func (m *Manager) provisionHost(sessionCtx, ctx context.Context, a *Active, fail func(string, error)) {
	sc := a.Scenario

	m.step(a, "starting linux host (systemd)")
	host, err := m.provider.CreateHostVM(ctx, shortID(a.SessionID))
	if err != nil {
		fail("host-vm", err)
		return
	}
	a.Host = host
	a.Jump = host // the terminal + jump-target exec probes land in the VM

	if len(sc.Infra.Repos) > 0 {
		m.step(a, "seeding repos into gitea")
		for _, r := range sc.Infra.Repos {
			if _, err := m.provider.SeedRepo(ctx, infra.RepoSpec{
				Name: r.Name, FromDir: filepath.Join(sc.Dir, r.Path),
			}); err != nil {
				fail("seed-repo "+r.Name, err)
				return
			}
		}
	}

	m.step(a, "establishing host state")
	setup, err := os.ReadFile(filepath.Join(sc.Dir, sc.Infra.HostSetup))
	if err != nil {
		fail("read-host-setup", err)
		return
	}
	if res, err := m.provider.RunHostScript(ctx, host, string(setup)); err != nil {
		fail("host-setup", err)
		return
	} else if res.ExitCode != 0 {
		fail("host-setup", &execErr{code: res.ExitCode, out: string(res.Stdout) + string(res.Stderr)})
		return
	}

	m.step(a, "opening ticket")
	if err := m.insertTicket(ctx, a); err != nil {
		fail("ticket", err)
		return
	}

	if err := m.store.SetSessionState(ctx, a.SessionID, "active"); err != nil {
		fail("activate", err)
		return
	}
	a.Step = "active"
	m.hub.Publish(a.SessionID, NewFrame("world.event", map[string]any{
		"event": map[string]string{"kind": "session-active", "detail": "linux host is live"},
	}))

	if tr, err := m.initIncidents(ctx, a); err == nil {
		a.tracker = tr
	}
	go m.evaluateLoop(sessionCtx, a)
	// Host scenarios have no controllers today, but start the clock so sim-time
	// and the adaptive rate behave consistently with cluster scenarios.
	if err := m.startSim(sessionCtx, a); err != nil {
		m.log.Warn("host sim start", "err", err)
	}
}

type execErr struct {
	code int
	out  string
}

func (e *execErr) Error() string { return e.out }
