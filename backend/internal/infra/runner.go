package infra

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/network"
)

// runnerImage executes Gitea Actions jobs (real CI, #6). Jobs run in their own
// containers via the host Docker socket, so the runner needs it mounted.
const (
	runnerImage = "gitea/act_runner:0.2.11"
	runnerName  = "opsim-act-runner"
)

// EnsureActionsRunner registers + starts a single Gitea Actions runner (idempotent).
// It generates a registration token from the gitea CLI, then starts an act_runner
// container joined to the platform network and registered to the instance. Called
// once at api boot after BootstrapGitea. Real pipelines run on this runner.
func (p *Provider) EnsureActionsRunner(ctx context.Context) error {
	// Recreate idempotently: remove any prior runner, then register fresh (a new
	// token each boot is fine — old registrations are harmless).
	_ = p.RemoveContainer(ctx, runnerName)

	giteaCtr, err := p.findComposeService(ctx, "gitea")
	if err != nil {
		return fmt.Errorf("act_runner: %w", err)
	}
	// Generate a registration token via the real gitea CLI.
	res, err := p.docker.execCapture(ctx, giteaCtr, []string{"su", "git", "-c",
		"gitea actions generate-runner-token"})
	if err != nil {
		return fmt.Errorf("act_runner token: %w", err)
	}
	token := strings.TrimSpace(string(res.Stdout))
	if res.ExitCode != 0 || token == "" {
		return fmt.Errorf("act_runner token: %s%s", res.Stdout, res.Stderr)
	}

	// Pull the runner image if absent (first boot).
	if err := p.ensureImage(ctx, runnerImage); err != nil {
		return fmt.Errorf("act_runner image: %w", err)
	}

	// The runner reaches gitea by its compose service DNS name on the platform net.
	giteaURL := "http://gitea:3000"
	created, err := p.docker.cli.ContainerCreate(ctx,
		&container.Config{
			Image: runnerImage,
			Env: []string{
				"GITEA_INSTANCE_URL=" + giteaURL,
				"GITEA_RUNNER_REGISTRATION_TOKEN=" + token,
				"GITEA_RUNNER_NAME=opsim-runner",
				// Map every job label to the host docker (real job containers).
				"GITEA_RUNNER_LABELS=ubuntu-latest:docker://node:20-bookworm,linux:docker://node:20-bookworm",
			},
		},
		&container.HostConfig{
			Mounts: []mount.Mount{{
				Type:   mount.TypeBind,
				Source: "/var/run/docker.sock",
				Target: "/var/run/docker.sock",
			}},
			RestartPolicy: container.RestartPolicy{Name: "unless-stopped"},
		},
		&network.NetworkingConfig{}, nil, runnerName)
	if err != nil {
		return fmt.Errorf("act_runner create: %w", err)
	}
	if err := p.docker.cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		return fmt.Errorf("act_runner start: %w", err)
	}
	for _, netName := range p.selfNetworks(ctx) {
		_ = p.docker.connectNetwork(ctx, netName, runnerName)
	}
	p.log.Info("act_runner registered + started")
	return nil
}

// GiteaRunStatus returns the conclusion of the latest CI run for a repo via the
// COMMIT-STATUS API — Gitea 1.22 exposes no /actions/runs endpoint, but Actions
// reports each workflow result as a commit status on the branch head, which the
// API does expose. Returns (status, conclusion): conclusion "success"/"failure",
// or ("","") when no run has reported yet (probe treats that as not-yet-green).
func (p *Provider) GiteaRunStatus(ctx context.Context, owner, repo string) (string, string, error) {
	if owner == "" {
		owner = giteaAdminUser
	}
	// Resolve the default branch (seeded repos use "main"; be robust).
	var info struct {
		DefaultBranch string `json:"default_branch"`
	}
	_ = p.gitea.getJSON(ctx, fmt.Sprintf("/repos/%s/%s", owner, repo), &info)
	branch := info.DefaultBranch
	if branch == "" {
		branch = "main"
	}
	var st struct {
		State      string `json:"state"`
		TotalCount int    `json:"total_count"`
	}
	if err := p.gitea.getJSON(ctx,
		fmt.Sprintf("/repos/%s/%s/commits/%s/status", owner, repo, branch), &st); err != nil {
		return "", "", err
	}
	switch st.State {
	case "success":
		return "completed", "success", nil
	case "failure", "error":
		return "completed", "failure", nil
	case "pending":
		if st.TotalCount == 0 {
			return "", "", nil // nothing reported yet
		}
		return "in_progress", "", nil
	default:
		return "", "", nil
	}
}

// WaitGiteaRun polls until the latest run for a repo reaches a terminal
// conclusion or the deadline passes.
func (p *Provider) WaitGiteaRun(ctx context.Context, owner, repo string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for {
		_, concl, err := p.GiteaRunStatus(ctx, owner, repo)
		if err == nil && concl != "" {
			return concl, nil
		}
		if time.Now().After(deadline) {
			return concl, fmt.Errorf("gitea run did not complete in %s", timeout)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// ensureImage pulls an image if it is not present locally.
func (p *Provider) ensureImage(ctx context.Context, ref string) error {
	if _, err := p.docker.cli.ImageInspect(ctx, ref); err == nil {
		return nil
	}
	rc, err := p.docker.cli.ImagePull(ctx, ref, image.PullOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	_, _ = io.Copy(io.Discard, rc) // drain to completion
	return nil
}
