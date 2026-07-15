package sim

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
)

// Per TESTING §2.2: assert the REAL mutation (the provider call), not a flag.
func TestCertExpiryController(t *testing.T) {
	wallNow := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	wall := newFakeWall(wallNow)

	initial, err := GenerateCert("payments.default.svc", wallNow.Add(-time.Hour), wallNow.Add(365*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	initialCert, _ := ParseCertPEM(initial.CertPEM)
	fp := Fingerprint(initialCert)

	ctrl, err := newCertExpiry(map[string]any{
		"secret": "payments-tls", "cn": "payments.default.svc",
		"expires_at_sim_h": 2, "initial_fingerprint": fp,
	})
	if err != nil {
		t.Fatal(err)
	}
	ce := ctrl.(*certExpiry)
	ce.nowWall = wall.Now

	// Fake provider serves whatever the "live" secret currently holds.
	live := initial
	fake := &infra.Fake{}
	fake.GetResourceFn = func(ref infra.ResourceRef) (infra.Resource, error) {
		return infra.Resource{JSON: []byte(`{"data":{"tls.crt":"` +
			b64(live.CertPEM) + `","tls.key":"` + b64(live.KeyPEM) + `"}}`)}, nil
	}

	clk := NewClock(wall.Now, 42)
	world := &World{Clock: clk, Infra: fake, Cluster: infra.ClusterRef{Name: "c"}}

	// Before the sim threshold: no mutation.
	clk.Restore(SimTime(1*time.Hour), 1, StateRunning)
	if err := ce.Reconcile(context.Background(), world); err != nil {
		t.Fatal(err)
	}
	if len(fake.ApplyManifestCalls) != 0 {
		t.Fatalf("mutated before threshold: %d calls", len(fake.ApplyManifestCalls))
	}

	// Cross the threshold: exactly one real secret swap, to an expired cert.
	clk.Restore(SimTime(2*time.Hour), 1, StateRunning)
	if err := ce.Reconcile(context.Background(), world); err != nil {
		t.Fatal(err)
	}
	if len(fake.ApplyManifestCalls) != 1 {
		t.Fatalf("apply calls = %d, want 1", len(fake.ApplyManifestCalls))
	}
	swapped := fake.ApplyManifestCalls[0].YAML
	if !strings.Contains(swapped, "kubernetes.io/tls") {
		t.Fatalf("swap yaml missing tls secret:\n%s", swapped)
	}
	// The swapped cert must be genuinely expired.
	crt := extractTLSCrt(t, swapped)
	parsed, err := ParseCertPEM(crt)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.NotAfter.Before(wall.Now()) {
		t.Fatalf("injected cert NotAfter %v is not in the past", parsed.NotAfter)
	}

	// Idempotency: live state now holds the expired cert → no double-apply.
	live = CertPEM{CertPEM: crt, KeyPEM: initial.KeyPEM}
	if err := ce.Reconcile(context.Background(), world); err != nil {
		t.Fatal(err)
	}
	if len(fake.ApplyManifestCalls) != 1 {
		t.Fatalf("apply calls after refault check = %d, want 1", len(fake.ApplyManifestCalls))
	}

	// User rotates to a NEW valid cert → controller must leave it alone forever.
	rotated, _ := GenerateCert("payments.default.svc", wall.Now().Add(-time.Minute), wall.Now().Add(90*24*time.Hour))
	live = rotated
	if err := ce.Reconcile(context.Background(), world); err != nil {
		t.Fatal(err)
	}
	if len(fake.ApplyManifestCalls) != 1 {
		t.Fatalf("controller re-faulted a user-rotated cert: %d calls", len(fake.ApplyManifestCalls))
	}
}

func TestCertExpiryPlannedAtFeedsClamp(t *testing.T) {
	ctrl, err := newCertExpiry(map[string]any{
		"secret": "s", "cn": "c", "expires_at_sim_h": 3.5, "initial_fingerprint": "ff",
	})
	if err != nil {
		t.Fatal(err)
	}
	at := ctrl.(PlannedEvents).PlannedAt()
	if len(at) != 1 || at[0] != SimTime(3*time.Hour+30*time.Minute) {
		t.Fatalf("PlannedAt = %v", at)
	}
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func extractTLSCrt(t *testing.T, yaml string) []byte {
	t.Helper()
	for _, line := range strings.Split(yaml, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "tls.crt:") {
			raw := strings.TrimSpace(strings.TrimPrefix(line, "tls.crt:"))
			dec, err := base64.StdEncoding.DecodeString(raw)
			if err != nil {
				t.Fatal(err)
			}
			return dec
		}
	}
	t.Fatal("no tls.crt in yaml")
	return nil
}
