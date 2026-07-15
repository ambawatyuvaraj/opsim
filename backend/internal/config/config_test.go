package config

import "testing"

func TestLoadDefaults(t *testing.T) {
	// Ensure no env leakage from the test runner.
	for _, k := range []string{"API_ADDR", "POSTGRES_URL", "REDIS_URL", "GITEA_URL",
		"GITEA_ADMIN_TOKEN", "REGISTRY_URL", "DOCKER_HOST", "SCENARIOS_DIR", "KIND_NODE_IMAGE"} {
		t.Setenv(k, "")
	}
	c := Load()
	if c.APIAddr != "127.0.0.1:8080" {
		t.Errorf("APIAddr default = %q, want 127.0.0.1:8080", c.APIAddr)
	}
	if c.ScenariosDir != "/scenarios" {
		t.Errorf("ScenariosDir default = %q, want /scenarios", c.ScenariosDir)
	}
	if c.KindNodeImage != "kindest/node:v1.30.0" {
		t.Errorf("KindNodeImage default = %q", c.KindNodeImage)
	}
}

func TestLoadEnvOverrides(t *testing.T) {
	t.Setenv("API_ADDR", "0.0.0.0:9999")
	t.Setenv("POSTGRES_URL", "postgres://u:p@db:5432/x")
	c := Load()
	if c.APIAddr != "0.0.0.0:9999" {
		t.Errorf("APIAddr = %q, want env override", c.APIAddr)
	}
	if c.PostgresURL != "postgres://u:p@db:5432/x" {
		t.Errorf("PostgresURL = %q, want env override", c.PostgresURL)
	}
}
