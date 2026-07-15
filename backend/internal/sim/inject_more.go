package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
)

// Additional real fault injectors (SIMULATION_ENGINE §6). Each mutates real
// infra through the provider; nothing is faked.

func init() {
	RegisterInjector(fillDisk{})
	RegisterInjector(cpuStarve{})
	RegisterInjector(dnsBreak{})
	RegisterInjector(scaleTo{})
}

// fillDisk: really appends bytes to a real file in a target pod until a
// threshold, so `df` / `du` really climb and disk-pressure symptoms are real.
// Params: namespace, pod_selector, path (default /data/opsim-fill),
// megabytes (default 64). Revert removes the file.
type fillDisk struct{}

func (fillDisk) Name() string { return "FillDisk" }

func (fillDisk) Apply(ctx context.Context, w *World, p map[string]any) error {
	ns, sel := strv(p, "namespace"), strv(p, "pod_selector")
	if sel == "" {
		return fmt.Errorf("FillDisk: pod_selector is required")
	}
	path := strv(p, "path")
	if path == "" {
		path = "/data/opsim-fill"
	}
	mb := intv(p, "megabytes", 64)
	pod, err := firstPod(ctx, w, ns, sel)
	if err != nil {
		return err
	}
	// Real bytes to a real file. head -c is deterministic and portable.
	_, err = w.Infra.Exec(ctx, infra.Target{Cluster: &w.Cluster, Namespace: ns, Pod: pod},
		[]string{"sh", "-c", fmt.Sprintf("head -c %dm /dev/zero > %s 2>/dev/null || dd if=/dev/zero of=%s bs=1M count=%d 2>/dev/null", mb, shq(path), shq(path), mb)})
	return err
}

func (fillDisk) Revert(ctx context.Context, w *World, p map[string]any) error {
	ns, sel := strv(p, "namespace"), strv(p, "pod_selector")
	path := strv(p, "path")
	if path == "" {
		path = "/data/opsim-fill"
	}
	pod, err := firstPod(ctx, w, ns, sel)
	if err != nil {
		return nil
	}
	_, _ = w.Infra.Exec(ctx, infra.Target{Cluster: &w.Cluster, Namespace: ns, Pod: pod},
		[]string{"sh", "-c", "rm -f " + shq(path)})
	return nil
}

// cpuStarve: really starts CPU-bound loops inside a target pod so real
// Prometheus shows real saturation. Params: namespace, pod_selector,
// workers (default 2). Revert kills them.
type cpuStarve struct{}

func (cpuStarve) Name() string { return "CPUStarve" }

func (cpuStarve) Apply(ctx context.Context, w *World, p map[string]any) error {
	ns, sel := strv(p, "namespace"), strv(p, "pod_selector")
	if sel == "" {
		return fmt.Errorf("CPUStarve: pod_selector is required")
	}
	workers := intv(p, "workers", 2)
	pod, err := firstPod(ctx, w, ns, sel)
	if err != nil {
		return err
	}
	// setsid detaches each worker into its own session so it SURVIVES the exec
	// teardown (a plain `&` child is killed when the kubectl-exec session ends).
	// The loop text lives in argv so `ps`/`pkill -f` can see it (the whole point
	// of a diagnosable CPU-saturation scenario). Marker file gates idempotency.
	// Marker '#opsim_cpuload' rides in each worker's argv so it can be found and
	// killed by pattern WITHOUT the killer matching itself (see Revert's [o]-trick).
	script := fmt.Sprintf(
		"test -f /tmp/opsim-cpu.on && exit 0; "+
			"for i in $(seq 1 %d); do setsid sh -c 'while true; do :; done #opsim_cpuload' </dev/null >/dev/null 2>&1 & done; "+
			"touch /tmp/opsim-cpu.on", workers)
	_, err = w.Infra.Exec(ctx, infra.Target{Cluster: &w.Cluster, Namespace: ns, Pod: pod},
		[]string{"sh", "-c", script})
	return err
}

func (cpuStarve) Revert(ctx context.Context, w *World, p map[string]any) error {
	ns, sel := strv(p, "namespace"), strv(p, "pod_selector")
	pod, err := firstPod(ctx, w, ns, sel)
	if err != nil {
		return nil
	}
	// [o]-trick: the regex '[o]psim_cpuload' matches the workers' argv but NOT
	// this pkill command's own argv (which contains the literal "[o]psim..."),
	// so the killer never SIGTERMs itself.
	_, _ = w.Infra.Exec(ctx, infra.Target{Cluster: &w.Cluster, Namespace: ns, Pod: pod},
		[]string{"sh", "-c", "pkill -f '[o]psim_cpuload' 2>/dev/null; rm -f /tmp/opsim-cpu.on; true"})
	return nil
}

// dnsBreak: really breaks name resolution by scaling CoreDNS to zero (or a
// requested replica count). Revert restores. Params: replicas (default 0 to
// break; revert scales to restore_replicas or 2).
type dnsBreak struct{}

func (dnsBreak) Name() string { return "DNSBreak" }

func (dnsBreak) Apply(ctx context.Context, w *World, p map[string]any) error {
	return w.Infra.PatchResource(ctx, w.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments",
		Namespace: "kube-system", Name: "coredns",
	}, "merge", []byte(`{"spec":{"replicas":0}}`))
}

func (dnsBreak) Revert(ctx context.Context, w *World, p map[string]any) error {
	r := intv(p, "restore_replicas", 2)
	return w.Infra.PatchResource(ctx, w.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments",
		Namespace: "kube-system", Name: "coredns",
	}, "merge", []byte(fmt.Sprintf(`{"spec":{"replicas":%d}}`, r)))
}

// scaleTo: really scales a deployment (a stand-in for "someone/something
// changed capacity"). Params: namespace, deployment, replicas. Revert scales
// to restore_replicas.
type scaleTo struct{}

func (scaleTo) Name() string { return "ScaleTo" }

func (scaleTo) Apply(ctx context.Context, w *World, p map[string]any) error {
	dep := strv(p, "deployment")
	if dep == "" {
		return fmt.Errorf("ScaleTo: deployment is required")
	}
	ns := strv(p, "namespace")
	if ns == "" {
		ns = "default"
	}
	return w.Infra.PatchResource(ctx, w.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments", Namespace: ns, Name: dep,
	}, "merge", []byte(fmt.Sprintf(`{"spec":{"replicas":%d}}`, intv(p, "replicas", 0))))
}

func (scaleTo) Revert(ctx context.Context, w *World, p map[string]any) error {
	dep := strv(p, "deployment")
	ns := strv(p, "namespace")
	if ns == "" {
		ns = "default"
	}
	return w.Infra.PatchResource(ctx, w.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments", Namespace: ns, Name: dep,
	}, "merge", []byte(fmt.Sprintf(`{"spec":{"replicas":%d}}`, intv(p, "restore_replicas", 2))))
}

// --- shared helpers ---

func strv(p map[string]any, k string) string { s, _ := p[k].(string); return s }

func intv(p map[string]any, k string, def int) int {
	switch v := p[k].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return def
}

// firstPod returns the name of a RUNNING pod matching the selector, briefly
// polling so exec-based injectors don't race pod startup (a pod that merely
// exists but whose container isn't up yet fails `exec` with "container not
// found"). Returns the first running pod, or a non-running one as a last resort.
func firstPod(ctx context.Context, w *World, ns, selector string) (string, error) {
	deadline := time.Now().Add(45 * time.Second)
	var anyPod string
	for {
		res, err := w.Infra.GetResource(ctx, w.Cluster, infra.ResourceRef{
			Version: "v1", Resource: "pods", Namespace: ns, LabelSelector: selector,
		})
		if err == nil {
			if name := firstRunningPodName(res.JSON); name != "" {
				return name, nil
			}
			if a := firstPodName(res.JSON); a != "" {
				anyPod = a
			}
		}
		if time.Now().After(deadline) {
			if anyPod != "" {
				return anyPod, nil // let the caller's exec surface the real error
			}
			return "", fmt.Errorf("no running pod matches %q in %q", selector, ns)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// firstRunningPodName returns the first pod whose phase is Running.
func firstRunningPodName(listJSON []byte) string {
	var doc struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(listJSON, &doc); err != nil {
		return ""
	}
	for _, it := range doc.Items {
		if it.Status.Phase == "Running" {
			return it.Metadata.Name
		}
	}
	return ""
}

func shq(s string) string { return "'" + s + "'" }
