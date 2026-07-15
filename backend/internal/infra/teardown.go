package infra

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/docker/docker/api/types/container"
)

// sessionPrefixes are the per-session container name prefixes the api creates.
// The act-runner (shared) and the compose platform are deliberately NOT touched.
var sessionPrefixes = []string{"opsim-jump-", "opsim-aws-", "opsim-host-"}

// TeardownAllSessions reaps ALL running per-session infra — every opsim Kind
// cluster and every jump/aws/host container — to reclaim resources. Idempotent.
// Returns how many clusters and containers were removed.
func (p *Provider) TeardownAllSessions(ctx context.Context) (clusters, containers int, err error) {
	for _, name := range p.OpsimClusters(ctx) {
		if e := p.DestroyCluster(ctx, ClusterRef{Name: name, Kubeconfig: filepath.Join(p.kubeDir, name+".yaml")}); e == nil {
			clusters++
		}
	}
	for _, name := range p.sessionContainers(ctx) {
		if p.RemoveContainer(ctx, name) == nil {
			containers++
		}
	}
	return clusters, containers, nil
}

// InfraStatus counts running per-session clusters + containers (for the UI).
func (p *Provider) InfraStatus(ctx context.Context) (clusters, containers int) {
	return len(p.OpsimClusters(ctx)), len(p.sessionContainers(ctx))
}

func (p *Provider) OpsimClusters(ctx context.Context) []string {
	out, err := exec.CommandContext(ctx, "kind", "get", "clusters").Output()
	if err != nil {
		return nil
	}
	var names []string
	for _, n := range strings.Fields(string(out)) {
		if strings.HasPrefix(n, "opsim-") {
			names = append(names, n)
		}
	}
	return names
}

func (p *Provider) sessionContainers(ctx context.Context) []string {
	all, err := p.docker.cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return nil
	}
	var names []string
	for _, c := range all {
		if len(c.Names) == 0 {
			continue
		}
		name := strings.TrimPrefix(c.Names[0], "/")
		for _, pre := range sessionPrefixes {
			if strings.HasPrefix(name, pre) {
				names = append(names, name)
			}
		}
	}
	return names
}
