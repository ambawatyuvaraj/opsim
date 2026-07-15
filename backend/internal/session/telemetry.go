package session

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"opsim.dev/opsim/backend/internal/eval/probes"
	"opsim.dev/opsim/backend/internal/infra"
)

// Observability passthrough (BACKEND_SPEC §2): PromQL/LogQL run against the
// REAL in-cluster Prometheus/Loki. ClusterIP services aren't routable from the
// api's network namespace, so queries execute as real curl calls from the
// platform probe pod — the same mechanism the http probe uses.

func (m *Manager) QueryProm(ctx context.Context, a *Active, promql string) ([]byte, error) {
	u := "http://prometheus.observability.svc:9090/api/v1/query?query=" + url.QueryEscape(promql)
	return m.clusterCurl(ctx, a, u)
}

func (m *Manager) QueryPromRange(ctx context.Context, a *Active, promql, start, end, step string) ([]byte, error) {
	u := fmt.Sprintf("http://prometheus.observability.svc:9090/api/v1/query_range?query=%s&start=%s&end=%s&step=%s",
		url.QueryEscape(promql), url.QueryEscape(start), url.QueryEscape(end), url.QueryEscape(step))
	return m.clusterCurl(ctx, a, u)
}

func (m *Manager) QueryLoki(ctx context.Context, a *Active, logql string, limit int) ([]byte, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	u := fmt.Sprintf("http://loki.observability.svc:3100/loki/api/v1/query_range?query=%s&limit=%d",
		url.QueryEscape(logql), limit)
	return m.clusterCurl(ctx, a, u)
}

func (m *Manager) clusterCurl(ctx context.Context, a *Active, rawURL string) ([]byte, error) {
	if a.Cluster.Name == "" {
		return nil, fmt.Errorf("cluster not ready")
	}
	res, err := m.provider.Exec(ctx, infra.Target{
		Cluster: &a.Cluster, Namespace: probes.ProbePodNamespace, Pod: probes.ProbePodName,
	}, []string{"curl", "-fsS", "--max-time", "10", rawURL})
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, fmt.Errorf("telemetry backend: %s", strings.TrimSpace(string(res.Stderr)))
	}
	return res.Stdout, nil
}
