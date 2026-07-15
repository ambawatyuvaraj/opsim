//go:build integration

// Scenario acceptance test for 001-checkout-crashloop — THE canary
// (TESTING.md §4). Shape:
//  1. Provision the scenario (real Kind cluster, seeded repo, broken manifests).
//  2. Assert it starts BROKEN: symptom probes fail against real state.
//  3. Apply solution/ via the same paths a user would (kubectl + git push).
//  4. Assert the outcome vector passes and every probe is green.
//  5. Tear down; assert the cluster is gone.
//
// Requirements (host): Docker socket, kind, kubectl, git; the compose stack up
// (postgres on 127.0.0.1:5433, gitea on 127.0.0.1:3000); opsim/jump:latest built.
package session

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
	_ "opsim.dev/opsim/backend/internal/eval/probes"
	"opsim.dev/opsim/backend/internal/infra"
	"opsim.dev/opsim/backend/internal/scenario"
	"opsim.dev/opsim/backend/internal/store"
)

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func TestScenario001Acceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	db, err := store.Connect(ctx, envOr("TEST_POSTGRES_URL",
		"postgres://opsim:opsim@127.0.0.1:5433/opsim?sslmode=disable"))
	if err != nil {
		t.Fatalf("postgres (is `make dev` running?): %v", err)
	}
	defer db.Close()
	if err := db.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}

	provider, err := infra.NewProvider(log, infra.ProviderConfig{
		DockerHost:    envOr("DOCKER_HOST", "unix:///var/run/docker.sock"),
		KindNodeImage: envOr("KIND_NODE_IMAGE", "kindest/node:v1.30.0"),
		GiteaURL:      envOr("GITEA_URL", "http://127.0.0.1:3000"),
		GiteaToken:    os.Getenv("GITEA_ADMIN_TOKEN"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.BootstrapGitea(ctx); err != nil {
		t.Fatalf("gitea bootstrap (is the compose stack up?): %v", err)
	}

	scDir, err := filepath.Abs("../../../scenarios/001-checkout-crashloop")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := scenario.Load(scDir)
	if err != nil {
		t.Fatal(err)
	}

	hub := NewHub()
	mgr := NewManager(log, db, provider, hub, []*scenario.Scenario{sc})

	userID, err := db.EnsureUser(ctx, "acceptance-test")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Provision.
	sessID, err := mgr.Start(ctx, userID, sc.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		tctx, tcancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer tcancel()
		_ = mgr.Stop(tctx, sessID)
	})

	a, _ := mgr.Get(sessID)
	waitFor(t, ctx, 12*time.Minute, "session active", func() bool {
		row, err := db.GetSession(ctx, sessID)
		if err != nil {
			return false
		}
		if row.State == "failed" {
			t.Fatalf("provisioning failed at step %q", a.Step)
		}
		return row.State == "active"
	})

	probes, err := mgr.BuildProbes(a)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Really broken: symptom probes must FAIL against real state.
	results := runProbes(ctx, t, mgr, a, probes)
	if results["checkout-http-200"] || results["checkout-replicas-ready"] {
		t.Fatalf("scenario must start broken, got %v", results)
	}
	t.Logf("broken state confirmed: %v", results)

	// 3a. Fix the live cluster the way a user would: kubectl apply the solution.
	fixed, err := os.ReadFile(filepath.Join(scDir, "solution", "fixed-deployment.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.ApplyManifest(ctx, a.Cluster, fixed); err != nil {
		t.Fatal(err)
	}

	// 3b. Codify it: commit the same fix to the seeded repo (real git push).
	pushFixToRepo(ctx, t, provider, fixed)

	// Wait for the real rollout to become Ready.
	waitFor(t, ctx, 5*time.Minute, "deployment ready", func() bool {
		r := runProbes(ctx, t, mgr, a, probes)
		return r["checkout-replicas-ready"] && r["checkout-http-200"]
	})

	// 4. Full evaluation: all probes green, roll-up passes. Persist a few green
	// rounds first — availability is a fraction of observations over the session
	// (SIMULATION_ENGINE §7.2), and a single green round right after the fix
	// leaves the roll-up exactly at threshold (flaky canary).
	for i := 0; i < 4; i++ {
		mgr.EvaluateOnce(ctx, a, probes)
	}
	vec, rollup, err := db.Score(ctx, sessID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("outcome vector: %v roll-up: %.2f", vec, rollup)
	final := runProbes(ctx, t, mgr, a, probes)
	for id, ok := range final {
		if !ok {
			t.Errorf("probe %s still failing after fix", id)
		}
	}
	if rollup < eval.PassThreshold {
		t.Errorf("roll-up %.2f below pass threshold %.2f (vector %v)", rollup, eval.PassThreshold, vec)
	}

	// 5. Teardown; the real cluster must be gone.
	clusterName := a.Cluster.Name
	if err := mgr.Stop(ctx, sessID); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.CommandContext(ctx, "kind", "get", "clusters").Output()
	if strings.Contains(string(out), clusterName) {
		t.Errorf("cluster %s still exists after teardown:\n%s", clusterName, out)
	}
}

func runProbes(ctx context.Context, t *testing.T, mgr *Manager, a *Active, probes []eval.Probe) map[string]bool {
	t.Helper()
	env := mgr.evalEnv(a)
	out := map[string]bool{}
	for _, p := range probes {
		res, err := p.Run(ctx, env)
		if err != nil {
			t.Logf("probe %s error: %v", p.ID(), err)
			out[p.ID()] = false
			continue
		}
		out[p.ID()] = res.OK
	}
	return out
}

// pushFixToRepo clones the seeded repo, applies the fixed deployment, commits
// and pushes — the codified-fix path repo-check credits (SIMULATION_ENGINE §7.4).
func pushFixToRepo(ctx context.Context, t *testing.T, provider *infra.Provider, fixed []byte) {
	t.Helper()
	url, err := provider.CloneURLWithAuth("checkout")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=acceptance", "GIT_AUTHOR_EMAIL=t@local",
			"GIT_COMMITTER_NAME=acceptance", "GIT_COMMITTER_EMAIL=t@local")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("clone", url, ".")
	if err := os.WriteFile(filepath.Join(tmp, "k8s", "deployment.yaml"), fixed, 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-m", "fix: point CHECKOUT_MODE at ConfigMap key MODE")
	git("push", "origin", "main")
}

func waitFor(t *testing.T, ctx context.Context, max time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("context done waiting for %s", what)
		case <-time.After(5 * time.Second):
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}
