package sim

import (
	"context"
	"strings"
	"testing"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
)

func TestInjectorsRegistered(t *testing.T) {
	for _, n := range []string{"FillDisk", "CPUStarve", "DNSBreak", "ScaleTo"} {
		if _, err := GetInjector(n); err != nil {
			t.Errorf("injector %s not registered: %v", n, err)
		}
	}
}

func TestFillDiskExecsRealBytes(t *testing.T) {
	fake := &infra.Fake{}
	fake.GetResourceFn = func(infra.ResourceRef) (infra.Resource, error) {
		return infra.Resource{JSON: []byte(`{"items":[{"metadata":{"name":"orders-abc"}}]}`)}, nil
	}
	w := &World{Infra: fake, Cluster: infra.ClusterRef{Name: "c"}}
	if err := (fillDisk{}).Apply(context.Background(), w,
		map[string]any{"pod_selector": "app=orders", "megabytes": 128}); err != nil {
		t.Fatal(err)
	}
	if len(fake.ExecCalls) != 1 {
		t.Fatalf("exec calls = %d, want 1", len(fake.ExecCalls))
	}
	cmd := strings.Join(fake.ExecCalls[0].Cmd, " ")
	if !strings.Contains(cmd, "128m") && !strings.Contains(cmd, "count=128") {
		t.Errorf("fill command doesn't write 128MiB: %s", cmd)
	}
}

func TestDNSBreakScalesCoreDNS(t *testing.T) {
	fake := &infra.Fake{}
	w := &World{Infra: fake, Cluster: infra.ClusterRef{Name: "c"}}
	if err := (dnsBreak{}).Apply(context.Background(), w, nil); err != nil {
		t.Fatal(err)
	}
	if len(fake.PatchCalls) != 1 || fake.PatchCalls[0].Ref.Name != "coredns" ||
		!strings.Contains(fake.PatchCalls[0].Patch, `"replicas":0`) {
		t.Fatalf("DNSBreak didn't scale coredns to 0: %+v", fake.PatchCalls)
	}
}

func TestTimedFaultFiresAtSimTime(t *testing.T) {
	ctrl, err := newTimedFault(map[string]any{
		"injector": "ScaleTo", "at_sim_h": 2,
		"params": map[string]any{"deployment": "pricing", "replicas": 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	tf := ctrl.(*timedFault)
	if got := tf.PlannedAt(); len(got) != 1 || got[0] != SimTime(2*time.Hour) {
		t.Fatalf("PlannedAt = %v", got)
	}
	wall := func() time.Time { return time.Unix(0, 0) }
	clk := NewClock(wall, 1)
	fake := &infra.Fake{}
	w := &World{Clock: clk, Infra: fake, Cluster: infra.ClusterRef{Name: "c"}}

	// Before the threshold: no mutation.
	clk.Restore(SimTime(time.Hour), 1, StateRunning)
	if err := tf.Reconcile(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	if len(fake.PatchCalls) != 0 {
		t.Fatalf("fired early: %d patches", len(fake.PatchCalls))
	}
	// At the threshold: exactly one real scale.
	clk.Restore(SimTime(2*time.Hour), 1, StateRunning)
	if err := tf.Reconcile(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	if len(fake.PatchCalls) != 1 {
		t.Fatalf("patches = %d, want 1", len(fake.PatchCalls))
	}
	// Idempotent: no double-fire.
	_ = tf.Reconcile(context.Background(), w)
	if len(fake.PatchCalls) != 1 {
		t.Fatalf("re-fired: %d patches", len(fake.PatchCalls))
	}
}

func TestTimedFaultRejectsUnknownInjector(t *testing.T) {
	if _, err := newTimedFault(map[string]any{"injector": "Nope", "at_sim_h": 1}); err == nil {
		t.Fatal("want error for unknown injector")
	}
}
