package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"opsim.dev/opsim/backend/internal/infra"
)

// Fault injectors (SIMULATION_ENGINE §6, PLUGIN_SDK §3): the low-level REAL
// mutations controllers and consequence edges use. Each is idempotent and
// operates only through the InfraProvider.

type Injector interface {
	Name() string
	Apply(ctx context.Context, w *World, params map[string]any) error
	Revert(ctx context.Context, w *World, params map[string]any) error
}

var injectorRegistry = map[string]Injector{}

func RegisterInjector(i Injector) { injectorRegistry[i.Name()] = i }

func GetInjector(name string) (Injector, error) {
	i, ok := injectorRegistry[name]
	if !ok {
		return nil, fmt.Errorf("sim: unknown injector %q", name)
	}
	return i, nil
}

func RegisteredInjectorNames() []string {
	names := make([]string, 0, len(injectorRegistry))
	for n := range injectorRegistry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func init() {
	RegisterInjector(staticManifest{})
	RegisterInjector(killPod{})
	RegisterInjector(oom{})
	RegisterInjector(patchEnv{})
}

// patchEnv: really sets an env var on a Deployment (strategic merge patch →
// real rollout). The recurrence workhorse: "the pipeline redeployed the broken
// config because your fix never reached the repo." Params: namespace,
// deployment, container, key, value.
type patchEnv struct{}

func (patchEnv) Name() string { return "PatchEnv" }

func (patchEnv) Apply(ctx context.Context, w *World, p map[string]any) error {
	get := func(k string) string { s, _ := p[k].(string); return s }
	ns, dep, ctr, key, val := get("namespace"), get("deployment"), get("container"), get("key"), get("value")
	if dep == "" || ctr == "" || key == "" {
		return fmt.Errorf("PatchEnv: deployment, container and key are required")
	}
	if ns == "" {
		ns = "default"
	}
	patch := fmt.Sprintf(
		`{"spec":{"template":{"spec":{"containers":[{"name":%q,"env":[{"name":%q,"value":%q}]}]}}}}`,
		ctr, key, val)
	return w.Infra.PatchResource(ctx, w.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments", Namespace: ns, Name: dep,
	}, "strategic", []byte(patch))
}

func (patchEnv) Revert(context.Context, *World, map[string]any) error { return nil }

// staticManifest: sentinel no-op — "the breakage is in the applied manifests"
// (PLUGIN_SDK §3).
type staticManifest struct{}

func (staticManifest) Name() string                                         { return "static-manifest" }
func (staticManifest) Apply(context.Context, *World, map[string]any) error  { return nil }
func (staticManifest) Revert(context.Context, *World, map[string]any) error { return nil }

// killPod: really deletes pods (kubectl delete via provider). Params:
// namespace, selector (label selector, e.g. "app=orders").
type killPod struct{}

func (killPod) Name() string { return "KillPod" }

func (killPod) Apply(ctx context.Context, w *World, p map[string]any) error {
	ns, _ := p["namespace"].(string)
	sel, _ := p["selector"].(string)
	if sel == "" {
		return fmt.Errorf("KillPod: selector is required")
	}
	return w.Infra.DeleteResource(ctx, w.Cluster, infra.ResourceRef{
		Version: "v1", Resource: "pods", Namespace: ns, LabelSelector: sel,
	})
}

func (killPod) Revert(context.Context, *World, map[string]any) error { return nil } // k8s reschedules

// oom: really drives a container to OOM by running a real allocator inside it
// until the cgroup limit kills it. Params: namespace, pod_selector (label),
// megabytes (default 512 — beyond any sane scenario limit).
type oom struct{}

func (oom) Name() string { return "OOM" }

func (oom) Apply(ctx context.Context, w *World, p map[string]any) error {
	ns, _ := p["namespace"].(string)
	sel, _ := p["pod_selector"].(string)
	if sel == "" {
		return fmt.Errorf("OOM: pod_selector is required")
	}
	mb := 512
	if v, ok := p["megabytes"].(int); ok {
		mb = v
	}
	// Resolve one live pod, then allocate for real inside it.
	res, err := w.Infra.GetResource(ctx, w.Cluster, infra.ResourceRef{
		Version: "v1", Resource: "pods", Namespace: ns, LabelSelector: sel,
	})
	if err != nil {
		return err
	}
	pod := firstPodName(res.JSON)
	if pod == "" {
		return fmt.Errorf("OOM: no pod matches %q", sel)
	}
	// tail holds the buffer; the cgroup OOM-killer does the rest — really.
	_, err = w.Infra.Exec(ctx, infra.Target{Cluster: &w.Cluster, Namespace: ns, Pod: pod},
		[]string{"sh", "-c", fmt.Sprintf("head -c %dm /dev/zero | tail >/dev/null 2>&1 &", mb)})
	return err
}

func (oom) Revert(context.Context, *World, map[string]any) error { return nil }

func firstPodName(listJSON []byte) string {
	var doc struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if err := json.Unmarshal(listJSON, &doc); err != nil || len(doc.Items) == 0 {
		return ""
	}
	return doc.Items[0].Metadata.Name
}
