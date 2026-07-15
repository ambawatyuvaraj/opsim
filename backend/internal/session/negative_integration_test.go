//go:build integration

package session

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
	_ "opsim.dev/opsim/backend/internal/eval/probes"
	"opsim.dev/opsim/backend/internal/infra"
	"opsim.dev/opsim/backend/internal/scenario"
	"opsim.dev/opsim/backend/internal/sim"
	"opsim.dev/opsim/backend/internal/store"
)

// TestLazyFixScoresLow proves the scorer DISCRIMINATES: applying only the
// in-cluster mitigation (roll the image back) WITHOUT codifying it in the repo
// must NOT pass — the root-cause repo-check stays red (automation_quality 0)
// and the roll-up falls below the pass threshold.
func TestLazyFixScoresLow(t *testing.T) {
	if testing.Short() {
		t.Skip("integration")
	}
	scenario.SetKnownControllers(sim.RegisteredControllerNames()...)
	scenario.SetKnownInjectors(sim.RegisteredInjectorNames()...)

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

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

	root, _ := filepath.Abs("../../../scenarios")
	all, err := scenario.LoadAll(root)
	if err != nil {
		t.Fatal(err)
	}
	var sc *scenario.Scenario
	for _, s := range all {
		if s.Metadata.ID == "500-timed-bad-image" {
			sc = s
		}
	}
	if sc == nil {
		t.Skip("500-timed-bad-image not present")
	}

	hub := NewHub()
	mgr := NewManager(log, db, provider, hub, []*scenario.Scenario{sc})
	userID, _ := db.EnsureUser(ctx, "negative-test")
	sessID, err := mgr.Start(ctx, userID, sc.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, unsub := hub.Subscribe(sessID)
	t.Cleanup(unsub)
	t.Cleanup(func() {
		tctx, tcancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer tcancel()
		_ = mgr.Stop(tctx, sessID)
	})

	a, _ := mgr.Get(sessID)
	waitFor(t, ctx, 12*time.Minute, "active", func() bool {
		row, err := db.GetSession(ctx, sessID)
		return err == nil && row.State == "active"
	})
	probes, err := mgr.BuildProbes(a)
	if err != nil {
		t.Fatal(err)
	}

	symptoms := map[string]bool{}
	for _, inc := range sc.Incidents {
		for _, id := range inc.SymptomProbes {
			symptoms[id] = true
		}
	}
	waitFor(t, ctx, 4*time.Minute, "fault landed", func() bool {
		for id, ok := range runProbes(ctx, t, mgr, a, probes) {
			if symptoms[id] && !ok {
				return true
			}
		}
		return false
	})

	// LAZY fix: apply ONLY the in-cluster rollback yaml. Do NOT commit repo-fix.
	full := filepath.Join(sc.Dir, "solution", "00-rollback.yaml")
	y, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	cmdDel := exec.CommandContext(ctx, "kubectl", "--kubeconfig", a.Cluster.Kubeconfig,
		"delete", "--ignore-not-found", "-f", full)
	_ = cmdDel.Run()
	if err := provider.ApplyManifest(ctx, a.Cluster, y); err != nil {
		t.Fatalf("apply rollback: %v", err)
	}

	waitFor(t, ctx, 5*time.Minute, "symptom mitigated", func() bool {
		r := runProbes(ctx, t, mgr, a, probes)
		for id := range symptoms {
			if !r[id] {
				return false
			}
		}
		return true
	})
	for i := 0; i < 3; i++ {
		mgr.EvaluateOnce(ctx, a, probes)
	}

	vec, rollup, err := mgr.CurrentScore(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("LAZY fix vector=%v rollup=%.2f", vec, rollup)
	if vec["automation_quality"] != 0 {
		t.Errorf("automation_quality = %v, want 0 (fix NOT codified)", vec["automation_quality"])
	}
	if rollup >= eval.PassThreshold {
		t.Errorf("lazy fix roll-up %.2f must be < %.2f — scorer failed to discriminate",
			rollup, eval.PassThreshold)
	}
}
