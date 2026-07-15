package scenario

import (
	"os"
	"testing"
)

// The api registers real controller names at boot (cmd/api). Unit tests mirror
// that here so catalog fixtures referencing controllers validate.
func TestMain(m *testing.M) {
	SetKnownControllers("CertExpiry", "MemoryLeak", "Traffic", "TimedFault")
	SetKnownInjectors("KillPod", "OOM", "PatchEnv", "FillDisk", "CPUStarve", "DNSBreak", "ScaleTo", "ApplyManifest", "PatchImage", "PatchReplicas", "static-manifest")
	SetKnownProbeKinds("http", "k8s-resource", "prom", "loki", "tls", "dns", "exec", "repo-check", "gitea-action", "db")
	os.Exit(m.Run())
}
