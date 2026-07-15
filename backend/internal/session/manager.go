package session

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"opsim.dev/opsim/backend/internal/events"
	"opsim.dev/opsim/backend/internal/infra"
	"opsim.dev/opsim/backend/internal/scenario"
	"opsim.dev/opsim/backend/internal/sim"
	"opsim.dev/opsim/backend/internal/store"
)

//go:embed addons/*.yaml
var addonsFS embed.FS

// Manager owns active sessions and their category-B infra (SYSTEM_ARCH §2).
type Manager struct {
	log      *slog.Logger
	store    *store.Store
	provider infra.InfraProvider
	hub      *Hub
	bus      *events.Bus // nil in unit tests; Redis event publication is best-effort

	mu      sync.Mutex
	byID    map[string]*Active
	catalog map[string]*scenario.Scenario
}

// Active is the in-memory state of one running session.
type Active struct {
	SessionID string
	Scenario  *scenario.Scenario
	Cluster   infra.ClusterRef
	Jump      string
	StartedAt time.Time
	Step      string // human-readable provisioning progress
	cancel    context.CancelFunc

	// Sim engine handles (Phase 2). Nil until the session activates.
	Clock        *sim.Clock
	Scheduler    *sim.Scheduler
	AWSContainer string // per-session LocalStack (IaC scenarios); "" = none
	Host         string // per-session systemd Linux VM (host scenarios); "" = none
	// symptomFailing: any incident currently in a worked state (drives the
	// adaptive clock's incident rate — SIMULATION_ENGINE §2.3).
	symptomFailing atomic.Bool
	tracker        *incidentTracker
}

func NewManager(log *slog.Logger, st *store.Store, p infra.InfraProvider, hub *Hub, scenarios []*scenario.Scenario) *Manager {
	cat := map[string]*scenario.Scenario{}
	for _, s := range scenarios {
		cat[s.Metadata.ID] = s
	}
	return &Manager{log: log, store: st, provider: p, hub: hub,
		byID: map[string]*Active{}, catalog: cat}
}

// WithBus attaches the Redis bus for sim-event publication (SIM_ENGINE §2.4).
func (m *Manager) WithBus(b *events.Bus) *Manager { m.bus = b; return m }

func (m *Manager) Provider() infra.InfraProvider { return m.provider }

func (m *Manager) Catalog() []*scenario.Scenario {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*scenario.Scenario, 0, len(m.catalog))
	for _, s := range m.catalog {
		out = append(out, s)
	}
	return out
}

func (m *Manager) Scenario(id string) (*scenario.Scenario, bool) {
	s, ok := m.catalog[id]
	return s, ok
}

func (m *Manager) Get(sessionID string) (*Active, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.byID[sessionID]
	return a, ok
}

// Start creates the session record and provisions asynchronously (§4 data flow).
func (m *Manager) Start(ctx context.Context, userID, scenarioID string) (string, error) {
	sc, ok := m.catalog[scenarioID]
	if !ok {
		return "", fmt.Errorf("unknown scenario %q", scenarioID)
	}
	seed := int64(0)
	if sc.TimeModel.Seed != nil {
		seed = *sc.TimeModel.Seed
	} else {
		seed = time.Now().UnixNano() // randomize per session (SCENARIO_SPEC §2)
	}
	id, err := m.store.CreateSession(ctx, userID, scenarioID, seed)
	if err != nil {
		return "", err
	}

	pctx, cancel := context.WithCancel(context.Background())
	a := &Active{SessionID: id, Scenario: sc, StartedAt: time.Now(), Step: "queued", cancel: cancel}
	m.mu.Lock()
	m.byID[id] = a
	m.mu.Unlock()

	go m.provision(pctx, a)
	return id, nil
}

func (m *Manager) step(a *Active, step string) {
	a.Step = step
	m.log.Info("provision", "session", a.SessionID, "step", step)
	m.hub.Publish(a.SessionID, NewFrame("world.event", map[string]any{
		"event": map[string]string{"kind": "provisioning", "detail": step},
	}))
}

// provision stands up REAL infra for the scenario (SYSTEM_ARCHITECTURE §4).
// sessionCtx lives for the whole session (cancelled by Stop); provisioning
// steps run under a bounded child so a hang can't wedge the session forever —
// but the evaluator must NOT inherit that timeout.
func (m *Manager) provision(sessionCtx context.Context, a *Active) {
	ctx, cancelTimeout := context.WithTimeout(sessionCtx, 15*time.Minute)
	defer cancelTimeout()
	sc := a.Scenario

	fail := func(stage string, err error) {
		m.log.Error("provision failed", "session", a.SessionID, "stage", stage, "err", err)
		a.Step = "failed: " + stage
		_ = m.store.SetSessionState(context.Background(), a.SessionID, "failed")
		m.hub.Publish(a.SessionID, NewFrame("world.event", map[string]any{
			"event": map[string]string{"kind": "provision-failed", "detail": stage + ": " + err.Error()},
		}))
		m.teardownInfra(a) // never leak clusters
	}

	// Host scenarios take a different path: a systemd Linux VM, no Kind cluster.
	if sc.Infra.Host {
		m.provisionHost(sessionCtx, ctx, a, fail)
		return
	}

	m.step(a, "creating kind cluster")
	cluster, err := m.provider.CreateCluster(ctx, infra.ClusterSpec{
		Name:       "opsim-" + shortID(a.SessionID),
		Nodes:      sc.Infra.Cluster.Nodes,
		K8sVersion: sc.Infra.Cluster.K8sVersion,
	})
	if err != nil {
		fail("create-cluster", err)
		return
	}
	a.Cluster = cluster

	m.step(a, "deploying platform probe pod")
	if err := m.applyAddon(ctx, a, "addons/00-probe-pod.yaml"); err != nil {
		fail("probe-pod", err)
		return
	}

	m.step(a, "seeding repos into gitea")
	for _, r := range sc.Infra.Repos {
		if _, err := m.provider.SeedRepo(ctx, infra.RepoSpec{
			Name: r.Name, FromDir: filepath.Join(sc.Dir, r.Path),
		}); err != nil {
			fail("seed-repo "+r.Name, err)
			return
		}
	}

	m.step(a, "applying scenario manifests (broken state)")
	for _, rel := range sc.Infra.Apply {
		y, err := os.ReadFile(filepath.Join(sc.Dir, rel))
		if err != nil {
			fail("read-manifest "+rel, err)
			return
		}
		if err := m.provider.ApplyManifest(ctx, cluster, y); err != nil {
			fail("apply "+rel, err)
			return
		}
	}

	// Sim-arrival (infra.arrival): heal at t0 by applying the Healthy manifests
	// on top; startSim then re-breaks it on the sim-clock. The shift starts calm.
	if sc.Infra.Arrival != nil {
		m.step(a, "healing to shift-start baseline")
		for _, rel := range sc.Infra.Arrival.Healthy {
			y, err := os.ReadFile(filepath.Join(sc.Dir, rel))
			if err != nil {
				fail("read-healthy "+rel, err)
				return
			}
			if err := m.provider.ApplyManifest(ctx, cluster, y); err != nil {
				fail("heal "+rel, err)
				return
			}
		}
		// Pods that started with the broken ConfigMap/Secret won't pick up the
		// healthy one until they restart — so heal must restart them too (the
		// mirror of the re-break restart at arrival time).
		for _, d := range sc.Infra.Arrival.Restart {
			if err := m.restartDeploy(ctx, cluster, d); err != nil {
				fail("heal-restart "+d, err)
				return
			}
		}
	}

	if len(sc.Infra.Observability) > 0 {
		// Best-effort and async: real Prometheus/Grafana/Loki, but a slow image
		// pull must not delay the incident going live (SYSTEM_ARCH §5 notes).
		go func() {
			octx, ocancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer ocancel()
			if err := m.applyAddon(octx, a, "addons/10-observability.yaml"); err != nil {
				m.log.Warn("observability deploy failed (session continues)", "session", a.SessionID, "err", err)
			}
		}()
	}

	var jumpEnv []string
	if sc.Infra.AWS {
		m.step(a, "starting cloud sandbox (localstack)")
		awsName, endpoint, err := m.provider.CreateAWSEmulator(ctx, cluster, shortID(a.SessionID))
		if err != nil {
			fail("aws-sandbox", err)
			return
		}
		a.AWSContainer = awsName
		jumpEnv = awsSandboxEnv(endpoint)
	}

	m.step(a, "starting jump container")
	jump, err := m.provider.CreateJump(ctx, cluster, shortID(a.SessionID), jumpEnv...)
	if err != nil {
		fail("jump", err)
		return
	}
	a.Jump = jump

	m.step(a, "planting consequences")
	for _, c := range sc.Sim.Consequences {
		if _, err := m.store.InsertConsequence(ctx, a.SessionID, store.ConsequenceRow{
			CauseKind: c.CauseKind, CauseRef: c.CauseRef,
			EffectKind: c.EffectKind, EffectRef: c.EffectRef,
			FiresAtSim: c.FiresAtSim, Condition: c.Condition,
		}, 0); err != nil {
			fail("consequences", err)
			return
		}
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
		"event": map[string]string{"kind": "session-active", "detail": "infrastructure is live"},
	}))

	// Continuous evaluation until the session ends (SIMULATION_ENGINE §7.3).
	// Runs under sessionCtx — the provisioning timeout above must not kill it.
	go m.evaluateLoop(sessionCtx, a)

	// Incident state machines (Phase 3) before the evaluator's first round.
	if tr, err := m.initIncidents(ctx, a); err != nil {
		m.log.Error("incident init failed", "session", a.SessionID, "err", err)
	} else {
		a.tracker = tr
	}

	// Sim engine: logical clock + controllers against the real cluster (Phase 2).
	if err := m.startSim(sessionCtx, a); err != nil {
		m.log.Error("sim start failed", "session", a.SessionID, "err", err)
	}
}

// applyAddon applies an embedded platform manifest to the session cluster.
func (m *Manager) applyAddon(ctx context.Context, a *Active, name string) error {
	y, err := fs.ReadFile(addonsFS, name)
	if err != nil {
		return err
	}
	// Template Grafana's root URL to this session's proxy path so the embedded
	// dashboards (#4) resolve their assets under the iframe.
	root := fmt.Sprintf("%s/api/sessions/%s/grafana/", m.publicBase(), a.SessionID)
	y = []byte(strings.ReplaceAll(string(y), "__GRAFANA_ROOT_URL__", root))
	return m.provider.ApplyManifest(ctx, a.Cluster, y)
}

// publicBase is the browser-facing origin of the api (for embed root URLs).
func (m *Manager) publicBase() string {
	if v := os.Getenv("OPSIM_PUBLIC_BASE"); v != "" {
		return v
	}
	return "http://127.0.0.1:8081"
}

// Stop tears down category-B infra and ends the session.
func (m *Manager) Stop(ctx context.Context, sessionID string) error {
	m.mu.Lock()
	a, ok := m.byID[sessionID]
	delete(m.byID, sessionID)
	m.mu.Unlock()
	if !ok {
		return store.ErrNotFound
	}
	a.cancel()
	m.teardownInfra(a)
	return m.store.SetSessionState(ctx, sessionID, "ended")
}

// insertTicket writes the scenario's ticket row (shared by cluster + host paths).
func (m *Manager) insertTicket(ctx context.Context, a *Active) error {
	sc := a.Scenario
	t := sc.Company.Ticket
	return m.store.InsertTicket(ctx, a.SessionID, store.TicketRow{
		Key: t.Key, Title: t.Title, Body: t.Body, Priority: t.Priority,
		ProjectKey: sc.Company.Project.Key, ProjectName: sc.Company.Project.Name,
		IssueType: t.IssueType, Labels: t.Labels,
	})
}

func (m *Manager) teardownInfra(a *Active) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if a.Jump != "" {
		if err := m.provider.RemoveContainer(ctx, a.Jump); err != nil {
			m.log.Warn("remove jump", "err", err)
		}
	}
	if a.AWSContainer != "" {
		if err := m.provider.RemoveContainer(ctx, a.AWSContainer); err != nil {
			m.log.Warn("remove aws sandbox", "err", err)
		}
	}
	if a.Host != "" {
		if err := m.provider.RemoveContainer(ctx, a.Host); err != nil {
			m.log.Warn("remove host vm", "err", err)
		}
	}
	if a.Cluster.Name != "" {
		if err := m.provider.DestroyCluster(ctx, a.Cluster); err != nil {
			m.log.Warn("destroy cluster", "err", err)
		}
	}
}

// OpenTerminal opens a real PTY in the session's jump container (ADR-006).
func (m *Manager) OpenTerminal(ctx context.Context, sessionID string) (infra.PTY, error) {
	a, ok := m.Get(sessionID)
	if !ok || a.Jump == "" {
		return nil, fmt.Errorf("session %s has no live jump container", sessionID)
	}
	return m.provider.OpenPTY(ctx, infra.Target{Container: a.Jump})
}

// ReapOrphans handles sessions left live by a previous api process. Phase 1
// behavior (recorded in SYSTEM_ARCHITECTURE §7): tear the infra down and end
// the session rather than lie about a session we no longer manage. True
// resume-across-restart is Phase 3 (IMPLEMENTATION_PLAN).
func (m *Manager) ReapOrphans(ctx context.Context) {
	rows, err := m.store.ActiveSessions(ctx)
	if err != nil {
		m.log.Warn("reap: list sessions", "err", err)
		return
	}
	for _, s := range rows {
		short := shortID(s.ID)
		m.log.Info("reaping orphaned session", "session", s.ID)
		if err := m.provider.RemoveContainer(ctx, "opsim-jump-"+short); err != nil {
			m.log.Warn("reap: jump", "session", s.ID, "err", err)
		}
		if err := m.provider.DestroyCluster(ctx, infra.ClusterRef{Name: "opsim-" + short}); err != nil {
			m.log.Warn("reap: cluster", "session", s.ID, "err", err)
		}
		if err := m.store.SetSessionState(ctx, s.ID, "ended"); err != nil {
			m.log.Warn("reap: state", "session", s.ID, "err", err)
		}
	}
}

// awsSandboxEnv is the standard AWS-SDK/terraform environment pointing at the
// session's LocalStack. Synthetic credentials — LocalStack ignores values but
// the SDKs require presence (SYSTEM_ARCH §8: no real credentials, ever).
func awsSandboxEnv(endpoint string) []string {
	return []string{
		"AWS_ENDPOINT_URL=" + endpoint,
		"AWS_ACCESS_KEY_ID=test",
		"AWS_SECRET_ACCESS_KEY=test",
		"AWS_DEFAULT_REGION=us-east-1",
		"AWS_REGION=us-east-1",
		// terraform aws provider: skip real-AWS validations against the emulator
		"TF_VAR_aws_endpoint=" + endpoint,
	}
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// Workspace repo passthroughs (transport calls these; provider does the work).
func (m *Manager) RepoTree(ctx context.Context, repo, dir string) ([]infra.RepoEntry, error) {
	return m.provider.RepoTree(ctx, repo, dir)
}

func (m *Manager) RepoFile(ctx context.Context, repo, path string) ([]byte, string, error) {
	return m.provider.RepoFile(ctx, repo, path)
}

func (m *Manager) CommitRepoFile(ctx context.Context, repo, path, message string, content []byte) error {
	return m.provider.CommitRepoFile(ctx, repo, path, message, content)
}

// ExpertNotes returns the scenario author's post-shift guidance (solution/
// expert.md if present) — "here's what an expert would have done" (#8). This
// is review-time content, NEVER served before the shift ends.
func (m *Manager) ExpertNotes(sc *scenario.Scenario) string {
	b, err := os.ReadFile(filepath.Join(sc.Dir, "solution", "expert.md"))
	if err != nil {
		return ""
	}
	return string(b)
}
