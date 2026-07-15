package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
)

func init() { RegisterController("MemoryLeak", newMemoryLeak) }

// memoryLeak (SIMULATION_ENGINE §3.3, §8): at starts_at the controller REALLY
// deploys the leaking build — a JSON patch adds LEAK=on to the target
// Deployment, Kubernetes rolls it out, and the app genuinely allocates until
// the cgroup OOM-kills it. Restarting the pod restores nothing: the deployed
// build still leaks, so the symptom recurs naturally — the honest §8 mechanic.
//
// The user's real fix ships a changed spec (LEAK off / higher limit) from the
// repo; the controller only ever adds the env var when it is ABSENT, so a
// user-authored value (on/off/anything) is never overwritten.
//
// Params: namespace (default "default"), deployment, container,
// starts_at_sim_h (number, required).
type memoryLeak struct {
	namespace  string
	deployment string
	container  string
	startsAt   SimTime
}

func newMemoryLeak(p map[string]any) (Controller, error) {
	get := func(k string) string { s, _ := p[k].(string); return s }
	dep, ctr := get("deployment"), get("container")
	if dep == "" || ctr == "" {
		return nil, fmt.Errorf("MemoryLeak: deployment and container are required")
	}
	var hours float64
	switch v := p["starts_at_sim_h"].(type) {
	case int:
		hours = float64(v)
	case float64:
		hours = v
	default:
		return nil, fmt.Errorf("MemoryLeak: starts_at_sim_h (number) is required")
	}
	ns := get("namespace")
	if ns == "" {
		ns = "default"
	}
	return &memoryLeak{namespace: ns, deployment: dep, container: ctr,
		startsAt: SimTime(float64(time.Hour) * hours)}, nil
}

func (m *memoryLeak) Name() string         { return "MemoryLeak" }
func (m *memoryLeak) PlannedAt() []SimTime { return []SimTime{m.startsAt} }

func (m *memoryLeak) Reconcile(ctx context.Context, w *World) error {
	if w.Clock.Now() < m.startsAt {
		return nil
	}
	res, err := w.Infra.GetResource(ctx, w.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments",
		Namespace: m.namespace, Name: m.deployment,
	})
	if err != nil {
		return fmt.Errorf("MemoryLeak: read deployment: %w", err)
	}
	idx, present := containerEnvState(res.JSON, m.container, "LEAK")
	if idx < 0 {
		return fmt.Errorf("MemoryLeak: container %q not found in %s", m.container, m.deployment)
	}
	if present {
		return nil // real state already decided (by us or by the user's fix)
	}

	patch := fmt.Sprintf(
		`[{"op":"add","path":"/spec/template/spec/containers/%d/env/-","value":{"name":"LEAK","value":"on"}}]`, idx)
	if err := w.Infra.PatchResource(ctx, w.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments",
		Namespace: m.namespace, Name: m.deployment,
	}, "json", []byte(patch)); err != nil {
		return fmt.Errorf("MemoryLeak: patch: %w", err)
	}
	if w.Emit != nil {
		w.Emit(ctx, m.Name(), "leaky-build-deployed", m.namespace+"/"+m.deployment, map[string]any{
			"container": m.container, "env": "LEAK=on",
			"note": "night-shift rollout: the new build leaks memory",
		})
	}
	return nil
}

// containerEnvState returns the container's index and whether env `key` exists.
func containerEnvState(deploymentJSON []byte, container, key string) (int, bool) {
	var doc struct {
		Spec struct {
			Template struct {
				Spec struct {
					Containers []struct {
						Name string `json:"name"`
						Env  []struct {
							Name string `json:"name"`
						} `json:"env"`
					} `json:"containers"`
				} `json:"spec"`
			} `json:"template"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(deploymentJSON, &doc); err != nil {
		return -1, false
	}
	for i, c := range doc.Spec.Template.Spec.Containers {
		if c.Name != container {
			continue
		}
		for _, e := range c.Env {
			if e.Name == key {
				return i, true
			}
		}
		return i, false
	}
	return -1, false
}
