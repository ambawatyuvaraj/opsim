package infra

import (
	"context"
	"fmt"
	"io"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
)

// dockerClient wraps the Docker SDK. All socket use in the codebase funnels here.
type dockerClient struct {
	cli *client.Client
}

func newDockerClient(host string) (*dockerClient, error) {
	cli, err := client.NewClientWithOpts(
		client.WithHost(host),
		client.WithAPIVersionNegotiation(),
	)
	if err != nil {
		return nil, fmt.Errorf("docker client: %w", err)
	}
	return &dockerClient{cli: cli}, nil
}

// execPTY starts an interactive TTY exec in a container and returns it as a PTY
// (ADR-006: the terminal is a real shell; we only move bytes).
func (d *dockerClient) execPTY(ctx context.Context, containerName string, cmd []string) (PTY, error) {
	exec, err := d.cli.ContainerExecCreate(ctx, containerName, container.ExecOptions{
		Cmd:          cmd,
		Tty:          true,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		Env:          []string{"TERM=xterm-256color"},
	})
	if err != nil {
		return nil, fmt.Errorf("exec create in %s: %w", containerName, err)
	}
	att, err := d.cli.ContainerExecAttach(ctx, exec.ID, container.ExecAttachOptions{Tty: true})
	if err != nil {
		return nil, fmt.Errorf("exec attach: %w", err)
	}
	return &dockerPTY{d: d, execID: exec.ID, conn: att.Conn, reader: att.Reader}, nil
}

type dockerPTY struct {
	d      *dockerClient
	execID string
	conn   io.WriteCloser
	reader io.Reader
}

func (p *dockerPTY) Read(b []byte) (int, error)  { return p.reader.Read(b) }
func (p *dockerPTY) Write(b []byte) (int, error) { return p.conn.Write(b) }
func (p *dockerPTY) Close() error                { return p.conn.Close() }

func (p *dockerPTY) Resize(cols, rows uint16) error {
	return p.d.cli.ContainerExecResize(context.Background(), p.execID,
		container.ResizeOptions{Width: uint(cols), Height: uint(rows)})
}

// execCapture runs a non-interactive exec and captures output.
func (d *dockerClient) execCapture(ctx context.Context, containerName string, cmd []string) (ExecResult, error) {
	exec, err := d.cli.ContainerExecCreate(ctx, containerName, container.ExecOptions{
		Cmd:          cmd,
		AttachStdout: true,
		AttachStderr: true,
	})
	if err != nil {
		return ExecResult{}, fmt.Errorf("exec create in %s: %w", containerName, err)
	}
	att, err := d.cli.ContainerExecAttach(ctx, exec.ID, container.ExecAttachOptions{})
	if err != nil {
		return ExecResult{}, fmt.Errorf("exec attach: %w", err)
	}
	defer att.Close()

	// Non-TTY exec output is multiplexed with 8-byte stream headers.
	var stdout, stderr strings.Builder
	if err := demuxDockerStream(att.Reader, &stdout, &stderr); err != nil {
		return ExecResult{}, err
	}
	insp, err := d.cli.ContainerExecInspect(ctx, exec.ID)
	if err != nil {
		return ExecResult{}, err
	}
	return ExecResult{ExitCode: insp.ExitCode, Stdout: []byte(stdout.String()), Stderr: []byte(stderr.String())}, nil
}

// demuxDockerStream splits Docker's multiplexed attach stream into stdout/stderr.
func demuxDockerStream(r io.Reader, stdout, stderr io.Writer) error {
	header := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, header); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}
		size := int(uint32(header[4])<<24 | uint32(header[5])<<16 | uint32(header[6])<<8 | uint32(header[7]))
		dst := stdout
		if header[0] == 2 {
			dst = stderr
		}
		if _, err := io.CopyN(dst, r, int64(size)); err != nil {
			return err
		}
	}
}

// connectNetwork attaches a container to a docker network (idempotent).
// Used to put the api container itself onto the "kind" network so probes and
// kubectl reach the cluster's internal endpoint.
func (d *dockerClient) connectNetwork(ctx context.Context, networkName, containerName string) error {
	err := d.cli.NetworkConnect(ctx, networkName, containerName, &network.EndpointSettings{})
	if err != nil && strings.Contains(err.Error(), "already exists") {
		return nil
	}
	return err
}

// listByLabel returns names of running containers matching a label filter.
func (d *dockerClient) listByLabel(ctx context.Context, label string) ([]string, error) {
	ctrs, err := d.cli.ContainerList(ctx, container.ListOptions{
		Filters: filters.NewArgs(filters.Arg("label", label)),
	})
	if err != nil {
		return nil, err
	}
	var names []string
	for _, c := range ctrs {
		if len(c.Names) > 0 {
			names = append(names, strings.TrimPrefix(c.Names[0], "/"))
		}
	}
	return names, nil
}

func (d *dockerClient) removeContainer(ctx context.Context, name string) error {
	err := d.cli.ContainerRemove(ctx, name, container.RemoveOptions{Force: true})
	if err != nil && cerrdefs.IsNotFound(err) {
		return nil // idempotent teardown
	}
	return err
}
