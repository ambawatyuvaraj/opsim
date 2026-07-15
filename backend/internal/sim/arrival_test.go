package sim

import (
	"context"
	"strings"
	"testing"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
)

// The sim-arrival mechanism (ADR-019) is a synthesized TimedFault[ApplyManifest].
// This tests the WIRING with a fake clock + fake provider (TESTING §2.2: assert
// the real provider call, not a flag) — the fast counterpart to the slow
// acceptance harness, so a refactor of the arrival path can't silently break.
func TestArrivalTimedFaultLandsOnClock(t *testing.T) {
	wall := newFakeWall(time.Date(2026, 7, 7, 9, 0, 0, 0, time.UTC))
	broken := "apiVersion: v1\nkind: ConfigMap\nmetadata: { name: app }\n"

	ctrl, err := newTimedFault(map[string]any{
		"injector": "ApplyManifest", "at_sim_h": 2.0,
		"params": map[string]any{"manifest": broken, "restart": "web, api/svc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	tf := ctrl.(*timedFault)

	fake := &infra.Fake{}
	clk := NewClock(wall.Now, 7)
	world := &World{Clock: clk, Infra: fake, Cluster: infra.ClusterRef{Name: "c"}}

	// Before at_sim_h: the shift is calm, no mutation.
	clk.Restore(SimTime(1*time.Hour), 1, StateRunning)
	if err := tf.Reconcile(context.Background(), world); err != nil {
		t.Fatal(err)
	}
	if len(fake.ApplyManifestCalls) != 0 {
		t.Fatalf("fault landed before its sim-time: %d applies", len(fake.ApplyManifestCalls))
	}

	// Cross at_sim_h: exactly one apply of the broken manifest, plus a
	// rollout-restart of each named deployment so a ConfigMap fault reaches pods.
	clk.Restore(SimTime(2*time.Hour), 1, StateRunning)
	if err := tf.Reconcile(context.Background(), world); err != nil {
		t.Fatal(err)
	}
	if len(fake.ApplyManifestCalls) != 1 || fake.ApplyManifestCalls[0].YAML != broken {
		t.Fatalf("expected 1 apply of the broken manifest, got %+v", fake.ApplyManifestCalls)
	}
	if len(fake.PatchCalls) != 2 {
		t.Fatalf("expected 2 rollout-restart patches (web, api/svc), got %d", len(fake.PatchCalls))
	}
	if fake.PatchCalls[0].Ref.Name != "web" || fake.PatchCalls[0].Ref.Namespace != "default" ||
		fake.PatchCalls[1].Ref.Name != "svc" || fake.PatchCalls[1].Ref.Namespace != "api" {
		t.Fatalf("restart targeted wrong deployments: %+v", fake.PatchCalls)
	}
	if !strings.Contains(fake.PatchCalls[0].Patch, "restartedAt") {
		t.Fatalf("restart patch is not a template-annotation bump: %s", fake.PatchCalls[0].Patch)
	}

	// Idempotent: firing again does not re-apply (exactly-once).
	if err := tf.Reconcile(context.Background(), world); err != nil {
		t.Fatal(err)
	}
	if len(fake.ApplyManifestCalls) != 1 {
		t.Fatalf("fault re-applied on a later tick: %d applies", len(fake.ApplyManifestCalls))
	}
}
