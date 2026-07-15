package infra

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Provider is the local Kind/Docker implementation of InfraProvider (ADR-002/003).
// Kind clusters are created through the kind CLI (which drives the same Docker
// daemon the api mounts); kubectl runs against the cluster-internal endpoint —
// the api container attaches itself to the "kind" docker network to reach it.
type Provider struct {
	log         *slog.Logger
	docker      *dockerClient
	gitea       *giteaClient
	nodeImg     string
	kubeDir     string // where per-cluster kubeconfigs are written
	selfID      string // this container's id (hostname) for network attach
	inContainer bool   // see inContainer()
}

type ProviderConfig struct {
	DockerHost    string
	KindNodeImage string
	GiteaURL      string
	GiteaToken    string
	RegistryURL   string
}

func NewProvider(log *slog.Logger, cfg ProviderConfig) (*Provider, error) {
	d, err := newDockerClient(cfg.DockerHost)
	if err != nil {
		return nil, err
	}
	kubeDir := filepath.Join(os.TempDir(), "opsim-kubeconfigs")
	if err := os.MkdirAll(kubeDir, 0o700); err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	return &Provider{
		log:         log,
		docker:      d,
		gitea:       newGiteaClient(cfg.GiteaURL, cfg.GiteaToken),
		nodeImg:     cfg.KindNodeImage,
		kubeDir:     kubeDir,
		selfID:      host,
		inContainer: inContainer(),
	}, nil
}

// inContainer reports whether this process runs inside a container. In-container
// (the normal compose deployment) we must use the cluster-INTERNAL endpoint and
// join the kind docker network; on the host (integration tests, TESTING §1) the
// standard host-published endpoint is the reachable one.
func inContainer() bool {
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

// kindConfig renders the kind cluster config for the requested node count.
func kindConfig(nodes int) string {
	var b strings.Builder
	b.WriteString("kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnodes:\n")
	b.WriteString("  - role: control-plane\n")
	for i := 1; i < nodes; i++ {
		b.WriteString("  - role: worker\n")
	}
	return b.String()
}

func (p *Provider) CreateCluster(ctx context.Context, spec ClusterSpec) (ClusterRef, error) {
	args := []string{"create", "cluster", "--name", spec.Name, "--wait", "120s", "--config", "-"}
	if p.nodeImg != "" {
		args = append(args, "--image", p.nodeImg)
	}
	cmd := exec.CommandContext(ctx, "kind", args...)
	cmd.Stdin = strings.NewReader(kindConfig(spec.Nodes))
	if out, err := cmd.CombinedOutput(); err != nil {
		return ClusterRef{}, fmt.Errorf("kind create cluster %s: %w\n%s", spec.Name, err, out)
	}

	// In-container: the internal kubeconfig points at
	// https://<name>-control-plane:6443, valid on the "kind" docker network —
	// attach ourselves to that network so kubectl/probes reach it. On the host
	// (integration tests): use the host-published endpoint kind sets up.
	kcArgs := []string{"get", "kubeconfig", "--name", spec.Name}
	if p.inContainer {
		kcArgs = append(kcArgs, "--internal")
	}
	kc, err := exec.CommandContext(ctx, "kind", kcArgs...).Output()
	if err != nil {
		return ClusterRef{}, fmt.Errorf("kind get kubeconfig %s: %w", spec.Name, err)
	}
	path := filepath.Join(p.kubeDir, spec.Name+".yaml")
	if err := os.WriteFile(path, kc, 0o600); err != nil {
		return ClusterRef{}, err
	}
	if p.inContainer {
		if err := p.docker.connectNetwork(ctx, "kind", p.selfID); err != nil {
			p.log.Warn("attach api to kind network (kubectl may not reach cluster)", "err", err)
		}
	}

	ref := ClusterRef{Name: spec.Name, Kubeconfig: path}
	// Sanity: the API server answers through the internal endpoint.
	if out, err := p.kubectl(ctx, ref, nil, "cluster-info"); err != nil {
		return ClusterRef{}, fmt.Errorf("cluster up but unreachable via internal endpoint: %w\n%s", err, out)
	}
	return ref, nil
}

// ReattachCluster rebuilds a ClusterRef for a still-running kind cluster after
// an api restart (SYSTEM_ARCH §7): regenerate the kubeconfig, re-join the kind
// network, verify reachability.
func (p *Provider) ReattachCluster(ctx context.Context, name string) (ClusterRef, error) {
	out, err := exec.CommandContext(ctx, "kind", "get", "clusters").Output()
	if err != nil {
		return ClusterRef{}, fmt.Errorf("kind get clusters: %w", err)
	}
	found := false
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.TrimSpace(line) == name {
			found = true
		}
	}
	if !found {
		return ClusterRef{}, fmt.Errorf("cluster %s no longer exists", name)
	}
	kcArgs := []string{"get", "kubeconfig", "--name", name}
	if p.inContainer {
		kcArgs = append(kcArgs, "--internal")
	}
	kc, err := exec.CommandContext(ctx, "kind", kcArgs...).Output()
	if err != nil {
		return ClusterRef{}, err
	}
	path := filepath.Join(p.kubeDir, name+".yaml")
	if err := os.WriteFile(path, kc, 0o600); err != nil {
		return ClusterRef{}, err
	}
	if p.inContainer {
		_ = p.docker.connectNetwork(ctx, "kind", p.selfID)
	}
	ref := ClusterRef{Name: name, Kubeconfig: path}
	if _, err := p.kubectl(ctx, ref, nil, "cluster-info"); err != nil {
		return ClusterRef{}, fmt.Errorf("cluster %s unreachable: %w", name, err)
	}
	return ref, nil
}

func (p *Provider) DestroyCluster(ctx context.Context, ref ClusterRef) error {
	if out, err := exec.CommandContext(ctx, "kind", "delete", "cluster", "--name", ref.Name).CombinedOutput(); err != nil {
		return fmt.Errorf("kind delete cluster %s: %w\n%s", ref.Name, err, out)
	}
	_ = os.Remove(ref.Kubeconfig)
	return nil
}

// kubectl runs kubectl against the cluster with optional stdin.
func (p *Provider) kubectl(ctx context.Context, ref ClusterRef, stdin []byte, args ...string) ([]byte, error) {
	full := append([]string{"--kubeconfig", ref.Kubeconfig}, args...)
	cmd := exec.CommandContext(ctx, "kubectl", full...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("kubectl %s: %w: %s", strings.Join(args, " "), err, errb.String())
	}
	return out.Bytes(), nil
}

func (p *Provider) ApplyManifest(ctx context.Context, ref ClusterRef, yaml []byte) error {
	_, err := p.kubectl(ctx, ref, yaml, "apply", "-f", "-")
	return err
}

func (p *Provider) DeleteResource(ctx context.Context, ref ClusterRef, res ResourceRef) error {
	kind := res.Resource
	if res.Group != "" {
		kind = res.Resource + "." + res.Version + "." + res.Group
	}
	args := []string{"delete", kind}
	if res.Name != "" {
		args = append(args, res.Name)
	} else if res.LabelSelector != "" {
		args = append(args, "-l", res.LabelSelector)
	}
	args = append(args, "-n", ns(res.Namespace), "--ignore-not-found", "--wait=false")
	_, err := p.kubectl(ctx, ref, nil, args...)
	return err
}

// PatchResource applies a real kubectl patch (SIMULATION_ENGINE §3 real mutations).
func (p *Provider) PatchResource(ctx context.Context, ref ClusterRef, res ResourceRef, patchType string, patch []byte) error {
	kind := res.Resource
	if res.Group != "" {
		kind = res.Resource + "." + res.Version + "." + res.Group
	}
	_, err := p.kubectl(ctx, ref, nil, "patch", kind, res.Name, "-n", ns(res.Namespace),
		"--type", patchType, "-p", string(patch))
	return err
}

func (p *Provider) GetResource(ctx context.Context, ref ClusterRef, res ResourceRef) (Resource, error) {
	kind := res.Resource
	if res.Group != "" {
		kind = res.Resource + "." + res.Version + "." + res.Group
	}
	args := []string{"get", kind}
	if res.Name != "" {
		args = append(args, res.Name)
	} else if res.LabelSelector != "" {
		args = append(args, "-l", res.LabelSelector)
	}
	args = append(args, "-n", ns(res.Namespace), "-o", "json")
	out, err := p.kubectl(ctx, ref, nil, args...)
	if err != nil {
		return Resource{}, err
	}
	return Resource{JSON: out}, nil
}

func (p *Provider) Exec(ctx context.Context, t Target, cmd []string) (ExecResult, error) {
	switch {
	case t.Container != "":
		return p.docker.execCapture(ctx, t.Container, cmd)
	case t.Pod != "" && t.Cluster != nil:
		args := []string{"exec", t.Pod, "-n", ns(t.Namespace)}
		if t.PodContainer != "" {
			args = append(args, "-c", t.PodContainer)
		}
		args = append(args, "--")
		args = append(args, cmd...)
		out, err := p.kubectl(ctx, *t.Cluster, nil, args...)
		if err != nil {
			return ExecResult{ExitCode: 1, Stdout: out, Stderr: []byte(err.Error())}, nil
		}
		return ExecResult{ExitCode: 0, Stdout: out}, nil
	default:
		return ExecResult{}, fmt.Errorf("infra.Exec: target needs Container or Cluster+Pod")
	}
}

func (p *Provider) OpenPTY(ctx context.Context, t Target) (PTY, error) {
	if t.Container == "" {
		return nil, fmt.Errorf("infra.OpenPTY: only container targets in Phase 1 (jump)")
	}
	return p.docker.execPTY(ctx, t.Container, []string{"/bin/bash", "-l"})
}

func (p *Provider) RunJob(ctx context.Context, ref ClusterRef, spec JobSpec) (JobRef, error) {
	if err := p.ApplyManifest(ctx, ref, spec.Manifest); err != nil {
		return JobRef{}, err
	}
	return JobRef{Namespace: spec.Namespace}, nil
}

func (p *Provider) WriteFile(context.Context, Target, string, []byte) error {
	return ErrNotImplemented // STUB(phase-2): needed by DiskFill/controllers, not Phase 1
}

// STUB(phase-2): cgroup + network shaping land with the fault injectors
// (SIMULATION_ENGINE §6); recorded in SYSTEM_ARCHITECTURE §5 Deferred.
func (p *Provider) SetCgroup(context.Context, Target, CgroupSpec) error { return ErrNotImplemented }
func (p *Provider) NetShape(context.Context, Target, NetSpec) error     { return ErrNotImplemented }

func (p *Provider) PushImage(ctx context.Context, spec ImageSpec) (ImageRef, error) {
	return ImageRef{}, ErrNotImplemented // STUB(phase-5): no scenario ships images yet
}

func ns(n string) string {
	if n == "" {
		return "default"
	}
	return n
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
