package sim

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
)

func init() { RegisterController("CertExpiry", newCertExpiry) }

// certExpiry is the first sim→real bridge (SIMULATION_ENGINE §3.3): when
// sim-time crosses expires_at, it swaps the REAL TLS secret for a REAL expired
// certificate so real handshakes really fail. When the user rotates the secret
// to a new valid cert, Reconcile becomes a no-op — that is how the fix ends
// the fault (§3.4 "reversible").
//
// Params (scenario.yaml sim.controllers[].params):
//
//	namespace            secret namespace                     (default "default")
//	secret               TLS secret name                      (required)
//	cn                   certificate CommonName / SNI host    (required)
//	expires_at_sim_h     sim-hours after t0 when the cert dies (required)
//	initial_fingerprint  hex SHA-256 of the planted cert — the controller only
//	                     ever faults THIS cert; anything else means the user
//	                     rotated and the controller must leave it alone (required)
type certExpiry struct {
	namespace string
	secret    string
	cn        string
	expiresAt SimTime
	initialFP string
	nowWall   func() time.Time // injectable for tests
}

func newCertExpiry(p map[string]any) (Controller, error) {
	get := func(k string) string { s, _ := p[k].(string); return s }
	secret, cn, fp := get("secret"), get("cn"), get("initial_fingerprint")
	if secret == "" || cn == "" || fp == "" {
		return nil, fmt.Errorf("CertExpiry: secret, cn and initial_fingerprint are required")
	}
	var hours float64
	switch v := p["expires_at_sim_h"].(type) {
	case int:
		hours = float64(v)
	case float64:
		hours = v
	default:
		return nil, fmt.Errorf("CertExpiry: expires_at_sim_h (number) is required")
	}
	ns := get("namespace")
	if ns == "" {
		ns = "default"
	}
	return &certExpiry{
		namespace: ns, secret: secret, cn: cn,
		expiresAt: SimTime(float64(time.Hour) * hours),
		initialFP: fp,
		nowWall:   time.Now,
	}, nil
}

func (c *certExpiry) Name() string { return "CertExpiry" }

// PlannedAt feeds the scheduler clamp so a fast rate can't skip the expiry.
func (c *certExpiry) PlannedAt() []SimTime { return []SimTime{c.expiresAt} }

func (c *certExpiry) Reconcile(ctx context.Context, w *World) error {
	if w.Clock.Now() < c.expiresAt {
		return nil // sim-time gate: cert hasn't "aged out" yet
	}

	// Gate on REAL state (PLUGIN_SDK §2): read the live secret's actual cert.
	res, err := w.Infra.GetResource(ctx, w.Cluster, infra.ResourceRef{
		Version: "v1", Resource: "secrets", Namespace: c.namespace, Name: c.secret,
	})
	if err != nil {
		return fmt.Errorf("CertExpiry: read secret: %w", err)
	}
	certPEM, err := tlsCrtFromSecretJSON(res.JSON)
	if err != nil {
		return fmt.Errorf("CertExpiry: %w", err)
	}
	cert, err := ParseCertPEM(certPEM)
	if err != nil {
		return fmt.Errorf("CertExpiry: parse live cert: %w", err)
	}

	switch {
	case cert.NotAfter.Before(c.nowWall()):
		return nil // already really expired — fault holds, idempotent no-op
	case Fingerprint(cert) != c.initialFP:
		return nil // user rotated to their own cert — healthy state achieved, leave it
	}

	// Cross the threshold for real: swap in a genuinely expired certificate.
	expired, err := GenerateCert(c.cn, c.nowWall().Add(-365*24*time.Hour), c.nowWall().Add(-24*time.Hour))
	if err != nil {
		return err
	}
	if err := w.Infra.ApplyManifest(ctx, w.Cluster, tlsSecretYAML(c.namespace, c.secret, expired)); err != nil {
		return fmt.Errorf("CertExpiry: swap secret: %w", err)
	}
	if w.Emit != nil {
		w.Emit(ctx, c.Name(), "cert-expired", c.namespace+"/"+c.secret, map[string]any{
			"cn": c.cn, "expired_not_after": c.nowWall().Add(-24 * time.Hour).UTC().Format(time.RFC3339),
		})
	}
	return nil
}

func tlsCrtFromSecretJSON(raw []byte) ([]byte, error) {
	var doc struct {
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	b64, ok := doc.Data["tls.crt"]
	if !ok {
		return nil, fmt.Errorf("secret has no tls.crt")
	}
	return base64.StdEncoding.DecodeString(b64)
}

func tlsSecretYAML(ns, name string, c CertPEM) []byte {
	return []byte(fmt.Sprintf(`apiVersion: v1
kind: Secret
metadata:
  name: %s
  namespace: %s
type: kubernetes.io/tls
data:
  tls.crt: %s
  tls.key: %s
`, name, ns,
		base64.StdEncoding.EncodeToString(c.CertPEM),
		base64.StdEncoding.EncodeToString(c.KeyPEM)))
}
