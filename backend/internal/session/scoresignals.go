package session

import (
	"context"
	"encoding/json"

	"opsim.dev/opsim/backend/internal/infra"
)

// Scoring-v2 signals derived from REAL cluster state (SIMULATION_ENGINE §7.2).
// Each reads deployments in the scenario namespace and computes a defensible
// number — never a guess. Return -1 to mean "could not measure" so the scorer
// falls back to its documented proxy rather than penalising the user.

const scoreNamespace = "default"

func (m *Manager) deployments(ctx context.Context, a *Active) ([]map[string]any, bool) {
	if a.Cluster.Name == "" {
		return nil, false
	}
	res, err := m.provider.GetResource(ctx, a.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments", Namespace: scoreNamespace,
	})
	if err != nil {
		return nil, false
	}
	var doc struct {
		Items []map[string]any `json:"items"`
	}
	if json.Unmarshal(res.JSON, &doc) != nil {
		return nil, false
	}
	return doc.Items, true
}

// deploySuccess: ready deployments / total in the scenario namespace.
func (m *Manager) deploySuccess(ctx context.Context, a *Active) float64 {
	items, ok := m.deployments(ctx, a)
	if !ok || len(items) == 0 {
		return -1
	}
	var ready, total int
	for _, d := range items {
		total++
		desired := jsonPathFloat(d, "spec", "replicas")
		got := jsonPathFloat(d, "status", "readyReplicas")
		if desired > 0 && got >= desired {
			ready++
		}
	}
	if total == 0 {
		return -1
	}
	return float64(ready) / float64(total)
}

// costUnits: illustrative cost = Σ over ready pods of (cpu-milli + memory-Mi)
// across the namespace. Deliberately crude and labeled illustrative
// (MASTER_SPEC §6: cost is estimated, never billed).
func (m *Manager) costUnits(ctx context.Context, a *Active) float64 {
	items, ok := m.deployments(ctx, a)
	if !ok {
		return 0
	}
	var units float64
	for _, d := range items {
		replicas := jsonPathFloat(d, "spec", "replicas")
		if replicas == 0 {
			replicas = 1
		}
		containers := jsonPathSlice(d, "spec", "template", "spec", "containers")
		for _, c := range containers {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			cpu := parseCPU(jsonPathString(cm, "resources", "limits", "cpu"))
			mem := parseMem(jsonPathString(cm, "resources", "limits", "memory"))
			units += replicas * (cpu + mem)
		}
	}
	return units
}

// limitsPresent: fraction of containers declaring BOTH cpu and memory limits.
func (m *Manager) limitsPresent(ctx context.Context, a *Active) float64 {
	items, ok := m.deployments(ctx, a)
	if !ok || len(items) == 0 {
		return -1
	}
	var total, withLimits int
	for _, d := range items {
		for _, c := range jsonPathSlice(d, "spec", "template", "spec", "containers") {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			total++
			if jsonPathString(cm, "resources", "limits", "cpu") != "" &&
				jsonPathString(cm, "resources", "limits", "memory") != "" {
				withLimits++
			}
		}
	}
	if total == 0 {
		return -1
	}
	return float64(withLimits) / float64(total)
}

// jsonPathSlice fetches a []any at a path (nil if absent/not a slice).
func jsonPathSlice(doc map[string]any, path ...string) []any {
	v := jsonPath(doc, path...)
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

// parseCPU turns "200m"/"1" into milli-cores (200 / 1000).
func parseCPU(s string) float64 {
	if s == "" {
		return 0
	}
	if s[len(s)-1] == 'm' {
		return atof(s[:len(s)-1])
	}
	return atof(s) * 1000
}

// parseMem turns "128Mi"/"1Gi" into MiB.
func parseMem(s string) float64 {
	if s == "" {
		return 0
	}
	switch {
	case len(s) > 2 && s[len(s)-2:] == "Mi":
		return atof(s[:len(s)-2])
	case len(s) > 2 && s[len(s)-2:] == "Gi":
		return atof(s[:len(s)-2]) * 1024
	case len(s) > 2 && s[len(s)-2:] == "Ki":
		return atof(s[:len(s)-2]) / 1024
	}
	return atof(s) / (1024 * 1024) // bytes → MiB
}

func atof(s string) float64 {
	var f float64
	var dec float64 = 1
	seenDot := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			if seenDot {
				dec *= 10
				f += float64(r-'0') / dec
			} else {
				f = f*10 + float64(r-'0')
			}
		case r == '.':
			seenDot = true
		default:
			return f
		}
	}
	return f
}
