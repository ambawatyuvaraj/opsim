//go:build integration

// Scenario 020 acceptance — Phase 3's ✅ criteria (IMPLEMENTATION_PLAN):
// lazy fix → Mitigated → recurrence edge fires at the planted sim-delay with a
// REAL re-applied fault → Recurred; real fix → Resolved, no recurrence; scores
// distinguish the two. Plus resume-across-restart: a fresh Manager picks the
// session up from persisted state (SYSTEM_ARCH §7).
package session

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	_ "opsim.dev/opsim/backend/internal/eval/probes"
	"opsim.dev/opsim/backend/internal/infra"
	"opsim.dev/opsim/backend/internal/scenario"
	"opsim.dev/opsim/backend/internal/sim"
	"opsim.dev/opsim/backend/internal/store"
)

func TestScenario020MemoryLeakAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("integration")
	}
	scenario.SetKnownControllers(sim.RegisteredControllerNames()...)
	scenario.SetKnownInjectors(sim.RegisteredInjectorNames()...)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	db, err := store.Connect(ctx, envOr("TEST_POSTGRES_URL",
		"postgres://opsim:opsim@127.0.0.1:5433/opsim?sslmode=disable"))
	if err != nil {
		t.Fatalf("postgres: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	provider, err := infra.NewProvider(log, infra.ProviderConfig{
		DockerHost:    envOr("DOCKER_HOST", "unix:///var/run/docker.sock"),
		KindNodeImage: envOr("KIND_NODE_IMAGE", "kindest/node:v1.30.0"),
		GiteaURL:      envOr("GITEA_URL", "http://127.0.0.1:3000"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.BootstrapGitea(ctx); err != nil {
		t.Fatal(err)
	}

	scDir, _ := filepath.Abs("../../../scenarios/020-memory-leak")
	sc, err := scenario.Load(scDir)
	if err != nil {
		t.Fatal(err)
	}

	hub := NewHub()
	mgr := NewManager(log, db, provider, hub, []*scenario.Scenario{sc})
	userID, _ := db.EnsureUser(ctx, "acceptance-test")
	sessID, err := mgr.Start(ctx, userID, sc.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, unsub := hub.Subscribe(sessID)
	defer unsub()
	finalMgr := mgr
	t.Cleanup(func() {
		tctx, tcancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer tcancel()
		_ = finalMgr.Stop(tctx, sessID)
	})

	a, _ := mgr.Get(sessID)
	waitFor(t, ctx, 12*time.Minute, "session active", func() bool {
		row, err := db.GetSession(ctx, sessID)
		if err != nil {
			return false
		}
		if row.State == "failed" {
			t.Fatalf("provisioning failed at %q", a.Step)
		}
		return row.State == "active"
	})
	probes, err := mgr.BuildProbes(a)
	if err != nil {
		t.Fatal(err)
	}

	// 1. The leaky build lands at the planted sim-time and REALLY breaks things.
	waitFor(t, ctx, 5*time.Minute, "leak deployed + incident triggered", func() bool {
		mgr.EvaluateOnce(ctx, a, probes)
		st := incidentState(ctx, t, db, sessID)
		return st == "triggered" || st == "detected" || st == "investigating"
	})
	evs, _ := db.SimEvents(ctx, sessID)
	hasLeak := false
	for _, e := range evs {
		if e.Kind == "leaky-build-deployed" {
			hasLeak = true
		}
	}
	if !hasLeak {
		t.Fatal("MemoryLeak controller did not record the real rollout")
	}

	// 2. LAZY fix: hot-patch the flag off, live only. Symptom really clears.
	patch := exec.CommandContext(ctx, "kubectl", "--kubeconfig", a.Cluster.Kubeconfig,
		"set", "env", "deploy/orders", "LEAK=off")
	if out, err := patch.CombinedOutput(); err != nil {
		t.Fatalf("lazy patch: %v\n%s", err, out)
	}
	waitFor(t, ctx, 5*time.Minute, "Mitigated after lazy fix", func() bool {
		mgr.EvaluateOnce(ctx, a, probes)
		return incidentState(ctx, t, db, sessID) == "mitigated"
	})

	// 3. The recurrence edge fires at mitigated+2 sim-hours (seconds of wall
	//    time offline) and RE-APPLIES the real fault: OOM in the live pod.
	waitFor(t, ctx, 5*time.Minute, "consequence fired + Recurred", func() bool {
		mgr.EvaluateOnce(ctx, a, probes)
		st := incidentState(ctx, t, db, sessID)
		return st == "recurred" || st == "triggered" || st == "investigating"
	})
	rows, _ := db.Incidents(ctx, sessID)
	if len(rows) != 1 || rows[0].Recurrences < 1 {
		t.Fatalf("expected ≥1 recurrence, got %+v", rows)
	}

	// 4. REAL fix: commit the patched spec and apply it from the repo.
	fixed, err := os.ReadFile(filepath.Join(scDir, "solution", "fixed-orders.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	pushOrdersFix(ctx, t, provider, fixed)
	apply := exec.CommandContext(ctx, "kubectl", "--kubeconfig", a.Cluster.Kubeconfig,
		"apply", "-f", filepath.Join(scDir, "solution", "fixed-orders.yaml"))
	if out, err := apply.CombinedOutput(); err != nil {
		t.Fatalf("apply real fix: %v\n%s", err, out)
	}
	waitFor(t, ctx, 6*time.Minute, "Resolved after real fix", func() bool {
		mgr.EvaluateOnce(ctx, a, probes)
		return incidentState(ctx, t, db, sessID) == "resolved"
	})

	// 5. Scores distinguish lazy from real (SIM_ENGINE §8): recurrence cost is
	//    visible, codification credited.
	for i := 0; i < 3; i++ {
		mgr.EvaluateOnce(ctx, a, probes)
	}
	vec, rollup, err := db.Score(ctx, sessID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("final vector: %v roll-up %.2f", vec, rollup)
	if vec["reliability_over_time"] > 0.51 || vec["reliability_over_time"] <= 0 {
		t.Errorf("reliability_over_time = %v, want ≈0.5 (resolved after 1 recurrence)", vec["reliability_over_time"])
	}
	if vec["automation_quality"] != 1 {
		t.Errorf("automation_quality = %v, want 1 (fix codified)", vec["automation_quality"])
	}

	// 6. Restart-resume (SYSTEM_ARCH §7): kill the in-memory world, bring up a
	//    fresh Manager, and verify it resumes from persisted sim-time.
	persisted, err := db.LoadClock(ctx, sessID)
	if err != nil {
		t.Fatal(err)
	}
	a.cancel() // simulate api death: scheduler + evaluator stop
	mgr2 := NewManager(log, db, provider, NewHub(), []*scenario.Scenario{sc})
	mgr2.ResumeSessions(ctx)
	a2, ok := mgr2.Get(sessID)
	if !ok {
		t.Fatal("resumed manager does not know the session")
	}
	finalMgr = mgr2
	waitFor(t, ctx, 2*time.Minute, "resumed clock advancing from persisted point", func() bool {
		return a2.Clock != nil && int64(a2.Clock.Now()) > persisted.SimAnchorNS
	})
	if int64(a2.Clock.Now()) < persisted.SimAnchorNS {
		t.Fatalf("sim-time regressed on resume: %d < %d", a2.Clock.Now(), persisted.SimAnchorNS)
	}
}

func incidentState(ctx context.Context, t *testing.T, db *store.Store, sessID string) string {
	t.Helper()
	rows, err := db.Incidents(ctx, sessID)
	if err != nil || len(rows) == 0 {
		return ""
	}
	return rows[0].State
}

func pushOrdersFix(ctx context.Context, t *testing.T, provider *infra.Provider, fixed []byte) {
	t.Helper()
	url, err := provider.CloneURLWithAuth("orders")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=oncall", "GIT_AUTHOR_EMAIL=oncall@acme.local",
			"GIT_COMMITTER_NAME=oncall", "GIT_COMMITTER_EMAIL=oncall@acme.local")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("clone", url, ".")
	if err := os.WriteFile(filepath.Join(tmp, "k8s", "orders.yaml"), fixed, 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-m", "fix: pin LEAK=off in source and size memory limit for the new build")
	git("push", "origin", "main")
}
