package session

import (
	"context"
	"encoding/json"
	"fmt"

	"opsim.dev/opsim/backend/internal/infra"
)

// InfraGraph is the diagram model (FRONTEND_SPEC §4). Health is derived from
// REAL live resources read via the provider — never guessed. Missing data
// renders as "unknown", not green (FRONTEND_SPEC §7).
type InfraGraph struct {
	Nodes []InfraNode `json:"nodes"`
	Edges []InfraEdge `json:"edges"`
}

type InfraNode struct {
	ID     string            `json:"id"`
	Label  string            `json:"label"`
	Kind   string            `json:"kind"`
	Health string            `json:"health"` // healthy|degraded|down|unknown
	Meta   map[string]string `json:"meta,omitempty"`
}

type InfraEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Label string `json:"label,omitempty"`
}

// BuildInfraGraph reads deployments and services in the default namespace of
// the session's real cluster and derives topology + health.
func (m *Manager) BuildInfraGraph(ctx context.Context, a *Active) (InfraGraph, error) {
	g := InfraGraph{Nodes: []InfraNode{}, Edges: []InfraEdge{}}
	if a.Cluster.Name == "" {
		return g, nil // still provisioning
	}

	deps, err := m.listResource(ctx, a.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments", Namespace: "default"})
	if err != nil {
		return g, err
	}
	// selector app label → deployment node id, for service edges
	selectorIndex := map[string]string{}

	for _, d := range deps {
		name := jsonPathString(d, "metadata", "name")
		desired := jsonPathFloat(d, "spec", "replicas")
		ready := jsonPathFloat(d, "status", "readyReplicas")
		health := "unknown"
		switch {
		case desired > 0 && ready >= desired:
			health = "healthy"
		case ready > 0:
			health = "degraded"
		case desired > 0:
			health = "down"
		}
		id := "deployment/" + name
		g.Nodes = append(g.Nodes, InfraNode{
			ID: id, Label: name, Kind: "deployment", Health: health,
			Meta: map[string]string{"replicas": fmt.Sprintf("%.0f/%.0f", ready, desired)},
		})
		if app := jsonPathString(d, "spec", "selector", "matchLabels", "app"); app != "" {
			selectorIndex[app] = id
		}
	}

	svcs, err := m.listResource(ctx, a.Cluster, infra.ResourceRef{
		Version: "v1", Resource: "services", Namespace: "default"})
	if err != nil {
		return g, err
	}
	for _, s := range svcs {
		name := jsonPathString(s, "metadata", "name")
		if name == "kubernetes" {
			continue
		}
		id := "service/" + name
		g.Nodes = append(g.Nodes, InfraNode{ID: id, Label: name, Kind: "service", Health: "unknown"})
		if app := jsonPathString(s, "spec", "selector", "app"); app != "" {
			if to, ok := selectorIndex[app]; ok {
				g.Edges = append(g.Edges, InfraEdge{From: id, To: to, Label: "routes to"})
			}
		}
	}
	return g, nil
}

// listResource fetches a resource list and returns .items.
func (m *Manager) listResource(ctx context.Context, cluster infra.ClusterRef, ref infra.ResourceRef) ([]map[string]any, error) {
	res, err := m.provider.GetResource(ctx, cluster, ref)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(res.JSON, &doc); err != nil {
		return nil, err
	}
	return doc.Items, nil
}

func jsonPathString(doc map[string]any, path ...string) string {
	v := jsonPath(doc, path...)
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func jsonPathFloat(doc map[string]any, path ...string) float64 {
	v := jsonPath(doc, path...)
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}

func jsonPath(doc map[string]any, path ...string) any {
	cur := any(doc)
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	return cur
}
