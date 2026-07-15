// Package infra owns the InfraProvider abstraction and its local Kind/Docker
// implementation (SYSTEM_ARCHITECTURE §5, ADR-002/003/006).
//
// SECURITY: this is the ONLY package allowed to touch the Docker socket and
// kubeconfigs (MASTER_SPEC §5). The socket is root-equivalent on the host —
// deliberate for local single-user use; never expose it to a network.
package infra

import (
	"context"
	"errors"
	"io"
)

// ClusterSpec describes the cluster a scenario wants (SCENARIO_SPEC §2 infra.cluster).
type ClusterSpec struct {
	Name       string // unique per session, e.g. "opsim-<session-id-prefix>"
	Nodes      int
	K8sVersion string // informational; the node image is pinned via config
}

// ClusterRef identifies a provisioned cluster.
type ClusterRef struct {
	Name       string
	Kubeconfig string // path to a kubeconfig reachable from the api process
}

// ResourceRef addresses one Kubernetes resource (or a labeled set when
// LabelSelector is set and Name is empty).
type ResourceRef struct {
	Group         string // "" for core
	Version       string
	Resource      string // plural, e.g. "deployments"
	Namespace     string
	Name          string
	LabelSelector string // e.g. "app=orders"; used when Name == ""
}

// Resource is the raw JSON of a live resource plus convenience access.
type Resource struct {
	JSON []byte
}

// Target addresses where to exec / open a PTY.
type Target struct {
	// Exactly one of Container / Pod is set.
	Container    string // docker container name (e.g. the jump container)
	Cluster      *ClusterRef
	Namespace    string
	Pod          string
	PodContainer string // optional container within the pod
}

type ExecResult struct {
	ExitCode int
	Stdout   []byte
	Stderr   []byte
}

// PTY is a live interactive terminal (ADR-006): a raw byte pipe plus resize.
type PTY interface {
	io.ReadWriteCloser
	Resize(cols, rows uint16) error
}

// RepoSpec seeds a real Git repository into Gitea from a local directory.
type RepoSpec struct {
	Name    string
	FromDir string // directory whose contents become the initial commit
}

type RepoRef struct {
	Name     string
	CloneURL string // reachable from the api / jump containers
}

// ImageSpec pushes a scenario image into the local registry.
type ImageSpec struct {
	Name    string // final name:tag inside the registry
	Context string // build context dir; empty = Name refers to a public image to mirror
}

type ImageRef struct{ Name string }

// JobSpec runs a real workload in the cluster (e.g. a disk-filler; SIMULATION_ENGINE §6).
type JobSpec struct {
	Namespace string
	Manifest  []byte // a batch/v1 Job manifest
}

type JobRef struct {
	Namespace string
	Name      string
}

// CgroupSpec / NetSpec are Phase 2+ fault-injection surfaces (SIMULATION_ENGINE §6).
type CgroupSpec struct {
	CPUMax string // cgroup v2 cpu.max value, e.g. "50000 100000"
	MemMax string // bytes value for memory.max
}

type NetSpec struct {
	DelayMs int
	LossPct float64
	Drop    bool
}

// ErrNotImplemented marks provider surface deferred to a later phase
// (STUB(phase-2): SetCgroup/NetShape — recorded in SYSTEM_ARCHITECTURE §5 Deferred).
var ErrNotImplemented = errors.New("infra: not implemented in this phase")

// InfraProvider is the seam that keeps hosted mode possible (ADR-003).
// Domain logic never knows it's talking to local Kind.
type InfraProvider interface {
	CreateCluster(ctx context.Context, spec ClusterSpec) (ClusterRef, error)
	// ReattachCluster restores access to a surviving cluster after an api
	// restart (SYSTEM_ARCH §7); errors if the cluster is gone.
	ReattachCluster(ctx context.Context, name string) (ClusterRef, error)
	DestroyCluster(ctx context.Context, ref ClusterRef) error
	ApplyManifest(ctx context.Context, ref ClusterRef, yaml []byte) error
	DeleteResource(ctx context.Context, ref ClusterRef, res ResourceRef) error
	GetResource(ctx context.Context, ref ClusterRef, res ResourceRef) (Resource, error)
	// PatchResource applies a real kubectl patch (patchType: json|merge|strategic).
	PatchResource(ctx context.Context, ref ClusterRef, res ResourceRef, patchType string, patch []byte) error
	Exec(ctx context.Context, target Target, cmd []string) (ExecResult, error)
	OpenPTY(ctx context.Context, target Target) (PTY, error)
	RunJob(ctx context.Context, ref ClusterRef, spec JobSpec) (JobRef, error)
	WriteFile(ctx context.Context, target Target, path string, data []byte) error
	SetCgroup(ctx context.Context, target Target, spec CgroupSpec) error
	NetShape(ctx context.Context, target Target, spec NetSpec) error
	SeedRepo(ctx context.Context, spec RepoSpec) (RepoRef, error)
	PushImage(ctx context.Context, spec ImageSpec) (ImageRef, error)

	// CreateJump starts the session's jump/bastion container on the cluster's
	// network with a kubeconfig scoped to that cluster only (SYSTEM_ARCH §3;
	// interface addition recorded in SYSTEM_ARCHITECTURE §5). extraEnv extends
	// the shell environment (e.g. AWS sandbox endpoints for IaC scenarios).
	CreateJump(ctx context.Context, ref ClusterRef, sessionID string, extraEnv ...string) (string, error) // returns container name
	// CreateAWSEmulator starts a per-session LocalStack container (real
	// AWS-compatible APIs for IaC scenarios) on the cluster+platform networks.
	// Returns (containerName, endpointURL reachable from the jump box).
	CreateAWSEmulator(ctx context.Context, ref ClusterRef, sessionID string) (string, string, error)
	// CreateHostVM starts the session's systemd Linux "VM" for host scenarios.
	CreateHostVM(ctx context.Context, sessionID string) (string, error)
	// GiteaRunStatus returns (status, conclusion) of the latest Actions run for
	// a repo — the gitea-action probe's backend (real CI, #6).
	GiteaRunStatus(ctx context.Context, owner, repo string) (string, string, error)
	// RunHostScript runs a bash script inside a container (host setup/teardown).
	RunHostScript(ctx context.Context, name, script string) (ExecResult, error)
	RemoveContainer(ctx context.Context, name string) error

	// CloneURLWithAuth returns an authenticated clone URL for a seeded repo —
	// platform-side only (repo-check probe); never exposed to the user surface.
	CloneURLWithAuth(repo string) (string, error)

	// Workspace editor surface (FRONTEND_SPEC §3 Files): real Gitea contents.
	RepoTree(ctx context.Context, repo, dir string) ([]RepoEntry, error)
	RepoFile(ctx context.Context, repo, path string) (content []byte, sha string, err error)
	CommitRepoFile(ctx context.Context, repo, path, message string, content []byte) error
}
