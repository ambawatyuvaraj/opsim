package infra

import (
	"context"
	"sync"
)

// Fake is the no-Docker InfraProvider for unit tests (BACKEND_SPEC §6, TESTING §2.2).
// It records every call so tests assert "the provider was asked to change real
// state" — the honest analogue of the real mutation.
type Fake struct {
	GiteaRunStatusFn func() (string, string, error)
	mu               sync.Mutex

	CreateClusterCalls []ClusterSpec
	DestroyCalls       []ClusterRef
	ApplyManifestCalls []struct {
		Ref  ClusterRef
		YAML string
	}
	DeleteResourceCalls []ResourceRef
	ExecCalls           []struct {
		Target Target
		Cmd    []string
	}
	SeedRepoCalls []RepoSpec
	JumpCalls     []string

	PatchCalls []struct {
		Ref   ResourceRef
		Type  string
		Patch string
	}

	// Programmable responses.
	GetResourceFn func(ResourceRef) (Resource, error)
	ExecFn        func(Target, []string) (ExecResult, error)
}

var _ InfraProvider = (*Fake)(nil)

func (f *Fake) CreateCluster(_ context.Context, s ClusterSpec) (ClusterRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.CreateClusterCalls = append(f.CreateClusterCalls, s)
	return ClusterRef{Name: s.Name, Kubeconfig: "/dev/null"}, nil
}

func (f *Fake) ReattachCluster(_ context.Context, name string) (ClusterRef, error) {
	return ClusterRef{Name: name, Kubeconfig: "/dev/null"}, nil
}

func (f *Fake) DestroyCluster(_ context.Context, r ClusterRef) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.DestroyCalls = append(f.DestroyCalls, r)
	return nil
}

func (f *Fake) ApplyManifest(_ context.Context, r ClusterRef, y []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ApplyManifestCalls = append(f.ApplyManifestCalls, struct {
		Ref  ClusterRef
		YAML string
	}{r, string(y)})
	return nil
}

func (f *Fake) DeleteResource(_ context.Context, _ ClusterRef, res ResourceRef) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.DeleteResourceCalls = append(f.DeleteResourceCalls, res)
	return nil
}

func (f *Fake) GetResource(_ context.Context, _ ClusterRef, res ResourceRef) (Resource, error) {
	if f.GetResourceFn != nil {
		return f.GetResourceFn(res)
	}
	return Resource{JSON: []byte(`{}`)}, nil
}

func (f *Fake) Exec(_ context.Context, t Target, cmd []string) (ExecResult, error) {
	f.mu.Lock()
	f.ExecCalls = append(f.ExecCalls, struct {
		Target Target
		Cmd    []string
	}{t, cmd})
	f.mu.Unlock()
	if f.ExecFn != nil {
		return f.ExecFn(t, cmd)
	}
	return ExecResult{ExitCode: 0}, nil
}

func (f *Fake) PatchResource(_ context.Context, _ ClusterRef, res ResourceRef, t string, patch []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.PatchCalls = append(f.PatchCalls, struct {
		Ref   ResourceRef
		Type  string
		Patch string
	}{res, t, string(patch)})
	return nil
}

func (f *Fake) OpenPTY(context.Context, Target) (PTY, error) { return nil, ErrNotImplemented }

func (f *Fake) RunJob(context.Context, ClusterRef, JobSpec) (JobRef, error) {
	return JobRef{}, nil
}

func (f *Fake) WriteFile(context.Context, Target, string, []byte) error { return nil }
func (f *Fake) SetCgroup(context.Context, Target, CgroupSpec) error     { return nil }
func (f *Fake) NetShape(context.Context, Target, NetSpec) error         { return nil }

func (f *Fake) SeedRepo(_ context.Context, s RepoSpec) (RepoRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.SeedRepoCalls = append(f.SeedRepoCalls, s)
	return RepoRef{Name: s.Name, CloneURL: "fake://" + s.Name}, nil
}

func (f *Fake) PushImage(_ context.Context, s ImageSpec) (ImageRef, error) {
	return ImageRef{Name: s.Name}, nil
}

func (f *Fake) CreateAWSEmulator(_ context.Context, _ ClusterRef, sessionID string) (string, string, error) {
	return "fake-aws-" + sessionID, "http://fake-aws:4566", nil
}

func (f *Fake) CreateHostVM(_ context.Context, sessionID string) (string, error) {
	return "fake-host-" + sessionID, nil
}

func (f *Fake) RunHostScript(context.Context, string, string) (ExecResult, error) {
	return ExecResult{ExitCode: 0}, nil
}

// GiteaRunStatusFn lets tests script CI run outcomes.
func (f *Fake) GiteaRunStatus(_ context.Context, _, _ string) (string, string, error) {
	if f.GiteaRunStatusFn != nil {
		return f.GiteaRunStatusFn()
	}
	return "completed", "success", nil
}

func (f *Fake) CreateJump(_ context.Context, _ ClusterRef, sessionID string, _ ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.JumpCalls = append(f.JumpCalls, sessionID)
	return "fake-jump-" + sessionID, nil
}

func (f *Fake) RemoveContainer(context.Context, string) error { return nil }

func (f *Fake) CloneURLWithAuth(repo string) (string, error) { return "fake://" + repo, nil }

func (f *Fake) RepoTree(context.Context, string, string) ([]RepoEntry, error) {
	return []RepoEntry{}, nil
}

func (f *Fake) RepoFile(context.Context, string, string) ([]byte, string, error) {
	return []byte{}, "sha", nil
}

func (f *Fake) CommitRepoFile(context.Context, string, string, string, []byte) error { return nil }
