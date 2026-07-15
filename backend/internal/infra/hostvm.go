package infra

import (
	"context"
	"fmt"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
)

// hostImage is the systemd Debian "VM" for host scenarios (built by
// `docker compose --profile images build`). Real systemd/cron/journald so a
// DevOps engineer debugs a real Linux box, not Kubernetes.
const hostImage = "opsim/hostbox:latest"

// CreateHostVM starts the session's Linux host container. It runs privileged
// with a cgroup mount because systemd-in-container requires it (local
// single-user only — same posture as the Docker socket, ADR-002; never
// network-exposed). Returns the container name.
func (p *Provider) CreateHostVM(ctx context.Context, sessionID string) (string, error) {
	name := "opsim-host-" + sessionID
	created, err := p.docker.cli.ContainerCreate(ctx,
		&container.Config{
			Image:    hostImage,
			Hostname: "acme-host",
		},
		&container.HostConfig{
			Privileged:   true,   // systemd needs it (local, non-networked)
			CgroupnsMode: "host", // systemd-in-container needs the host cgroup ns
			Tmpfs: map[string]string{
				"/run":      "",
				"/run/lock": "",
			},
			Binds: []string{"/sys/fs/cgroup:/sys/fs/cgroup:rw"},
		},
		&network.NetworkingConfig{},
		nil, name)
	if err != nil {
		return "", fmt.Errorf("create host vm %s: %w", name, err)
	}
	if err := p.docker.cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		return "", fmt.Errorf("start host vm %s: %w", name, err)
	}
	// Join the platform networks so `git` can reach Gitea.
	for _, netName := range p.selfNetworks(ctx) {
		_ = p.docker.connectNetwork(ctx, netName, name)
	}
	// Wait for systemd to reach a usable state.
	deadline := time.Now().Add(60 * time.Second)
	for {
		res, err := p.docker.execCapture(ctx, name, []string{"systemctl", "is-system-running", "--wait"})
		out := string(res.Stdout) + string(res.Stderr)
		// "running" or "degraded" both mean systemd is up and accepting commands.
		if err == nil && (contains(out, "running") || contains(out, "degraded")) {
			break
		}
		if time.Now().After(deadline) {
			break // proceed anyway; scenario setup will surface real errors
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return name, nil
}

// RunHostScript executes a setup/teardown script inside the host VM via bash.
func (p *Provider) RunHostScript(ctx context.Context, name, script string) (ExecResult, error) {
	return p.docker.execCapture(ctx, name, []string{"bash", "-c", script})
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
