//go:build integration

// Scenario 010 acceptance — Phase 2's ✅ criteria (IMPLEMENTATION_PLAN):
// with the sim-clock fast-forwarding (nobody online → offline rate), the
// planted sim-time arrives and the REAL TLS secret is really swapped: real
// handshakes really fail. The user's rotation makes Reconcile a no-op and TLS
// recovers — verified against real infra, plus the sim_event audit trail.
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

func TestScenario010CertExpiryAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("integration")
	}
	scenario.SetKnownControllers(sim.RegisteredControllerNames()...)

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	db, err := store.Connect(ctx, envOr("TEST_POSTGRES_URL",
		"postgres://opsim:opsim@127.0.0.1:5433/opsim?sslmode=disable"))
	if err != nil {
		t.Fatalf("postgres (is the compose stack up?): %v", err)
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
		t.Fatal(err)
	}

	scDir, _ := filepath.Abs("../../../scenarios/010-cert-expiry")
	sc, err := scenario.Load(scDir)
	if err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(log, db, provider, NewHub(), []*scenario.Scenario{sc})
	userID, err := db.EnsureUser(ctx, "acceptance-test")
	if err != nil {
		t.Fatal(err)
	}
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

	// Nobody is "online" (no hub subscriber) → offline rate 3600: the 2-sim-hour
	// threshold crosses within seconds of wall time. The REAL fault must land:
	// the tls-valid probe fails against the real service.
	waitFor(t, ctx, 4*time.Minute, "planted cert expiry to land on real infra", func() bool {
		r := runProbes(ctx, t, mgr, a, probes)
		return !r["payments-tls-valid"]
	})

	// Audit trail: the swap was recorded as a sim_event at a sim-time ≥ planted.
	evs, err := db.SimEvents(ctx, sessID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range evs {
		if e.Kind == "cert-expired" && e.Controller == "CertExpiry" {
			found = true
			if e.SimTime < int64(2*time.Hour) {
				t.Errorf("cert-expired fired at sim %d, before the planted 2h", e.SimTime)
			}
		}
	}
	if !found {
		t.Fatalf("no cert-expired sim_event recorded; events: %+v", evs)
	}

	// The user rotates for real (same commands the runbook gives them).
	rotate := exec.CommandContext(ctx, "sh", filepath.Join(scDir, "solution", "rotate.sh"))
	rotate.Env = append(os.Environ(), "KUBECONFIG="+a.Cluster.Kubeconfig)
	if out, err := rotate.CombinedOutput(); err != nil {
		t.Fatalf("rotate.sh: %v\n%s", err, out)
	}
	// ...and records it in the runbook (real commit — automation_quality).
	appendRunbookEntry(ctx, t, provider)

	// TLS recovers AND the controller must not re-fault a user-rotated cert:
	// hold green across several reconcile ticks.
	waitFor(t, ctx, 3*time.Minute, "TLS recovery after rotation", func() bool {
		r := runProbes(ctx, t, mgr, a, probes)
		return r["payments-tls-valid"] && r["payments-tls-rotated-30d"]
	})
	time.Sleep(8 * time.Second) // ≥8 scheduler ticks
	r := runProbes(ctx, t, mgr, a, probes)
	if !r["payments-tls-valid"] {
		t.Fatal("controller re-faulted a user-rotated cert (idempotency breach)")
	}
	if !r["payments-runbook-updated"] {
		t.Fatal("runbook repo-check did not observe the committed rotation entry")
	}

	for i := 0; i < 4; i++ {
		mgr.EvaluateOnce(ctx, a, probes)
	}
	_, rollup, err := db.Score(ctx, sessID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("roll-up after real rotation: %.2f", rollup)
}

func appendRunbookEntry(ctx context.Context, t *testing.T, provider *infra.Provider) {
	t.Helper()
	url, err := provider.CloneURLWithAuth("payments")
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
	f, err := os.OpenFile(filepath.Join(tmp, "RUNBOOK.md"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("| 2025-11-14 | oncall | +180d |\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	git("add", "-A")
	git("commit", "-m", "ops: rotate payments-tls (expiring today), record in runbook")
	git("push", "origin", "main")
}
