package sim

import (
	"context"
	"strings"
	"testing"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
)

func TestTrafficFollowsCurve(t *testing.T) {
	curve := make([]any, 24)
	for i := range curve {
		curve[i] = 1.0
	}
	curve[10] = 10.0 // 10:00 sim: 10× traffic

	ctrl, err := newTraffic(map[string]any{
		"target": "http://checkout.default.svc/", "base_rps": 10, "curve": curve,
	})
	if err != nil {
		t.Fatal(err)
	}
	tr := ctrl.(*traffic)

	if got := tr.desiredReplicas(SimTime(2 * time.Hour)); got != 2 {
		t.Errorf("replicas @2h = %d, want 2 (10 rps / 5)", got)
	}
	if got := tr.desiredReplicas(SimTime(10 * time.Hour)); got != 20 {
		t.Errorf("replicas @10h = %d, want 20 (100 rps / 5)", got)
	}
}

func TestTrafficReconcileIsIdempotent(t *testing.T) {
	ctrl, _ := newTraffic(map[string]any{"target": "http://x/"})
	tr := ctrl.(*traffic)

	fake := &infra.Fake{}
	fake.GetResourceFn = func(infra.ResourceRef) (infra.Resource, error) {
		return infra.Resource{JSON: []byte(`{"spec":{"replicas":1}}`)}, nil
	}
	clk := NewClock(func() time.Time { return time.Unix(0, 0) }, 1)
	w := &World{Clock: clk, Infra: fake, Cluster: infra.ClusterRef{Name: "c"}}

	// Desired == actual (flat curve → 1 replica): no mutation.
	if err := tr.Reconcile(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	if len(fake.PatchCalls) != 0 || len(fake.ApplyManifestCalls) != 0 {
		t.Fatalf("mutated real state when already at desired scale")
	}
}

func TestTrafficCreatesGeneratorWhenAbsent(t *testing.T) {
	ctrl, _ := newTraffic(map[string]any{"target": "http://checkout.default.svc/"})
	tr := ctrl.(*traffic)
	fake := &infra.Fake{}
	fake.GetResourceFn = func(infra.ResourceRef) (infra.Resource, error) {
		return infra.Resource{}, context.DeadlineExceeded // "not found"
	}
	clk := NewClock(func() time.Time { return time.Unix(0, 0) }, 1)
	w := &World{Clock: clk, Infra: fake, Cluster: infra.ClusterRef{Name: "c"}}
	if err := tr.Reconcile(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	if len(fake.ApplyManifestCalls) != 1 ||
		!strings.Contains(fake.ApplyManifestCalls[0].YAML, "opsim-loadgen") {
		t.Fatalf("expected real loadgen deployment to be applied")
	}
}
