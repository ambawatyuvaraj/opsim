// Package config is the single place configuration is read (BACKEND_SPEC §5).
// Env-driven (12-factor); defaults suit the local docker-compose stack.
// No other package may read the environment.
package config

import (
	"os"
	"strconv"
	"time"
)

type Config struct {
	APIAddr       string // API_ADDR — listen address for HTTP+WS
	PostgresURL   string // POSTGRES_URL
	RedisURL      string // REDIS_URL
	GiteaURL      string // GITEA_URL
	GiteaToken    string // GITEA_ADMIN_TOKEN — admin token for seeding repos (Phase 1)
	RegistryURL   string // REGISTRY_URL — local OCI registry host:port
	DockerHost    string // DOCKER_HOST — Docker socket; only internal/infra may use it
	ScenariosDir  string // SCENARIOS_DIR — root of scenario content directories
	KindNodeImage string // KIND_NODE_IMAGE — node image for Kind clusters (Phase 1)

	// AI Mentor (Phase 7, ADR-009): optional OpenAI-compatible endpoint (incl.
	// local Ollama/vLLM). All empty = deterministic Static mentor only.
	MentorURL    string        // OPSIM_MENTOR_URL
	MentorKey    string        // OPSIM_MENTOR_KEY (optional; local runtimes need none)
	MentorModel  string        // OPSIM_MENTOR_MODEL
	OllamaURL    string        // OPSIM_OLLAMA_URL — probed for a local LLM when MentorURL is unset
	ReapInterval time.Duration // OPSIM_REAP_INTERVAL_MIN (0 disables the orphan reaper)
}

// Load reads configuration from the environment, applying local defaults.
func Load() Config {
	return Config{
		APIAddr:       getenv("API_ADDR", "127.0.0.1:8080"),
		PostgresURL:   getenv("POSTGRES_URL", "postgres://opsim:opsim@localhost:5432/opsim?sslmode=disable"),
		RedisURL:      getenv("REDIS_URL", "redis://localhost:6379/0"),
		GiteaURL:      getenv("GITEA_URL", "http://localhost:3000"),
		GiteaToken:    getenv("GITEA_ADMIN_TOKEN", ""),
		RegistryURL:   getenv("REGISTRY_URL", "localhost:5000"),
		DockerHost:    getenv("DOCKER_HOST", "unix:///var/run/docker.sock"),
		ScenariosDir:  getenv("SCENARIOS_DIR", "/scenarios"),
		KindNodeImage: getenv("KIND_NODE_IMAGE", "kindest/node:v1.30.0"),
		MentorURL:     getenv("OPSIM_MENTOR_URL", ""),
		MentorKey:     getenv("OPSIM_MENTOR_KEY", ""),
		MentorModel:   getenv("OPSIM_MENTOR_MODEL", ""),
		OllamaURL:     getenv("OPSIM_OLLAMA_URL", "http://host.docker.internal:11434"),
		ReapInterval:  time.Duration(getenvInt("OPSIM_REAP_INTERVAL_MIN", 10)) * time.Minute,
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getenvInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
