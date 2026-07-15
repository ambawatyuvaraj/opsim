package infra

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
)

// jumpImage is built by `docker compose --profile images build` from ./jump
// (SYSTEM_ARCHITECTURE §1: category-B container with the real tools).
const jumpImage = "opsim/jump:latest"

// CreateJump starts the session's bastion on the cluster's docker network with a
// kubeconfig scoped to THIS cluster only (ADR-006). It also joins the platform
// network so `git` can reach Gitea.
func (p *Provider) CreateJump(ctx context.Context, ref ClusterRef, sessionID string, extraEnv ...string) (string, error) {
	name := "opsim-jump-" + sessionID

	created, err := p.docker.cli.ContainerCreate(ctx,
		&container.Config{
			Image:      jumpImage,
			Hostname:   "jump",
			Cmd:        []string{"sleep", "infinity"},
			Env:        append([]string{"KUBECONFIG=/root/.kube/config"}, extraEnv...),
			WorkingDir: "/work",
		},
		&container.HostConfig{
			// No docker socket, no host mounts: the jump box only sees its cluster.
			ReadonlyRootfs: false,
		},
		&network.NetworkingConfig{},
		nil, name)
	if err != nil {
		return "", fmt.Errorf("create jump %s: %w", name, err)
	}
	if err := p.docker.cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		return "", fmt.Errorf("start jump %s: %w", name, err)
	}

	// Networks: "kind" for the cluster API; the api's own networks for Gitea.
	if err := p.docker.connectNetwork(ctx, "kind", name); err != nil {
		return "", fmt.Errorf("jump: attach kind network: %w", err)
	}
	for _, netName := range p.selfNetworks(ctx) {
		if netName != "kind" {
			_ = p.docker.connectNetwork(ctx, netName, name)
		}
	}

	// Scoped kubeconfig: ALWAYS the cluster-internal endpoint — the jump box is
	// a container on the kind network regardless of where the api runs.
	kc, err := exec.CommandContext(ctx, "kind", "get", "kubeconfig", "--name", ref.Name, "--internal").Output()
	if err != nil {
		return "", fmt.Errorf("jump: internal kubeconfig: %w", err)
	}
	if err := p.copyToContainer(ctx, name, "/root/.kube", "config", kc, 0o600); err != nil {
		return "", fmt.Errorf("jump: install kubeconfig: %w", err)
	}
	return name, nil
}

func (p *Provider) RemoveContainer(ctx context.Context, name string) error {
	return p.docker.removeContainer(ctx, name)
}

// localstackImage: the real AWS API emulator for IaC scenarios (community
// edition — S3/DynamoDB/SQS/IAM/etc. all genuinely functional).
const localstackImage = "localstack/localstack:3.8"

// CreateAWSEmulator starts the session's LocalStack on the kind + platform
// networks. Terraform/aws-cli in the jump box reach it by container name.
func (p *Provider) CreateAWSEmulator(ctx context.Context, ref ClusterRef, sessionID string) (string, string, error) {
	name := "opsim-aws-" + sessionID
	created, err := p.docker.cli.ContainerCreate(ctx,
		&container.Config{
			Image:    localstackImage,
			Hostname: "aws",
			Env: []string{
				"SERVICES=s3,dynamodb,sqs,sns,iam,sts,ssm,secretsmanager,logs,cloudwatch,kinesis,kms",
				"EAGER_SERVICE_LOADING=0",
			},
		},
		&container.HostConfig{},
		&network.NetworkingConfig{},
		nil, name)
	if err != nil {
		return "", "", fmt.Errorf("create localstack %s: %w", name, err)
	}
	if err := p.docker.cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		return "", "", fmt.Errorf("start localstack %s: %w", name, err)
	}
	if err := p.docker.connectNetwork(ctx, "kind", name); err != nil {
		return "", "", fmt.Errorf("localstack: attach kind network: %w", err)
	}
	for _, netName := range p.selfNetworks(ctx) {
		if netName != "kind" {
			_ = p.docker.connectNetwork(ctx, netName, name)
		}
	}
	// Wait until the emulator genuinely answers (health endpoint).
	deadline := time.Now().Add(120 * time.Second)
	for {
		res, err := p.docker.execCapture(ctx, name,
			[]string{"curl", "-fsS", "http://localhost:4566/_localstack/health"})
		if err == nil && res.ExitCode == 0 {
			break
		}
		if time.Now().After(deadline) {
			return "", "", fmt.Errorf("localstack %s never became healthy", name)
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return name, "http://" + name + ":4566", nil
}

// selfNetworks lists the docker networks the api container itself is attached to.
func (p *Provider) selfNetworks(ctx context.Context) []string {
	insp, err := p.docker.cli.ContainerInspect(ctx, p.selfID)
	if err != nil || insp.NetworkSettings == nil {
		return nil
	}
	var names []string
	for n := range insp.NetworkSettings.Networks {
		names = append(names, n)
	}
	return names
}

// copyToContainer writes one file into a container via the docker copy API.
func (p *Provider) copyToContainer(ctx context.Context, containerName, dir, file string, data []byte, mode int64) error {
	if _, err := p.docker.execCapture(ctx, containerName, []string{"mkdir", "-p", dir}); err != nil {
		return err
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: file, Mode: mode, Size: int64(len(data))}); err != nil {
		return err
	}
	if _, err := tw.Write(data); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return p.docker.cli.CopyToContainer(ctx, containerName, dir, &buf, container.CopyToContainerOptions{})
}
