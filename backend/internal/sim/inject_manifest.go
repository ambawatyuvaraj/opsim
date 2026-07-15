package sim

import (
	"context"
	"fmt"
	"strings"

	"opsim.dev/opsim/backend/internal/infra"
)

func init() {
	RegisterInjector(applyManifest{})
	RegisterInjector(patchImage{})
	RegisterInjector(patchReplicas{})
}

// applyManifest is the universal sim-ification primitive: it applies a manifest
// (inline YAML in the `manifest` param) to the real cluster when its TimedFault
// fires, so a scenario can START HEALTHY and have ANY breaking change LAND on
// the sim-clock (a bad deploy at 14:20). Revert re-applies `revert_manifest` if
// present. Everything is real — kubectl apply against the real API server.
type applyManifest struct{}

func (applyManifest) Name() string { return "ApplyManifest" }

func (applyManifest) Apply(ctx context.Context, w *World, p map[string]any) error {
	y := strv(p, "manifest")
	if y == "" {
		return fmt.Errorf("ApplyManifest: manifest is required")
	}
	if err := w.Infra.ApplyManifest(ctx, w.Cluster, []byte(y)); err != nil {
		return err
	}
	// A ConfigMap/Secret change doesn't reach a RUNNING pod until it restarts.
	// `restart` (comma-sep `deploy` or `ns/deploy`) rollout-restarts them so the
	// fault actually LANDS — the same reason ConfigMap-only faults can't be
	// arrival-driven without this (ADR-019 addendum).
	return rolloutRestart(ctx, w, p)
}

// rolloutRestart bumps a template annotation (what `kubectl rollout restart`
// does) so the Deployment re-rolls its pods. No-op when `restart` is absent.
func rolloutRestart(ctx context.Context, w *World, p map[string]any) error {
	list := strv(p, "restart")
	if list == "" {
		return nil
	}
	stamp := fmt.Sprint(int64(w.Clock.Now())) // changes each fire → triggers a roll
	for _, d := range strings.Split(list, ",") {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		ns := "default"
		if i := strings.IndexByte(d, '/'); i >= 0 {
			ns, d = d[:i], d[i+1:]
		}
		patch := fmt.Sprintf(
			`{"spec":{"template":{"metadata":{"annotations":{"opsim.dev/restartedAt":%q}}}}}`, stamp)
		if err := w.Infra.PatchResource(ctx, w.Cluster, infra.ResourceRef{
			Group: "apps", Version: "v1", Resource: "deployments", Namespace: ns, Name: d,
		}, "strategic", []byte(patch)); err != nil {
			return fmt.Errorf("ApplyManifest restart %s/%s: %w", ns, d, err)
		}
	}
	return nil
}

func (applyManifest) Revert(ctx context.Context, w *World, p map[string]any) error {
	y := strv(p, "revert_manifest")
	if y == "" {
		return nil
	}
	return w.Infra.ApplyManifest(ctx, w.Cluster, []byte(y))
}

// patchImage sets a Deployment's container image (a "bad deploy went out"). The
// most common breaking change, expressible without a whole manifest. Params:
// namespace, deployment, container, image. Revert sets restore_image.
type patchImage struct{}

func (patchImage) Name() string { return "PatchImage" }

func (patchImage) Apply(ctx context.Context, w *World, p map[string]any) error {
	return patchImageTo(ctx, w, p, strv(p, "image"))
}

func (patchImage) Revert(ctx context.Context, w *World, p map[string]any) error {
	return patchImageTo(ctx, w, p, strv(p, "restore_image"))
}

func patchImageTo(ctx context.Context, w *World, p map[string]any, image string) error {
	dep, container := strv(p, "deployment"), strv(p, "container")
	if dep == "" || container == "" || image == "" {
		return fmt.Errorf("PatchImage: deployment, container, image required")
	}
	ns := strv(p, "namespace")
	if ns == "" {
		ns = "default"
	}
	patch := fmt.Sprintf(
		`{"spec":{"template":{"spec":{"containers":[{"name":%q,"image":%q}]}}}}`, container, image)
	return w.Infra.PatchResource(ctx, w.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments", Namespace: ns, Name: dep,
	}, "strategic", []byte(patch))
}

// patchReplicas sets a Deployment's replica count to a specific value (distinct
// from ScaleTo's default 0 — used to drop BELOW a healthy baseline, e.g. HPA
// flapping). Params: namespace, deployment, replicas. Revert: restore_replicas.
type patchReplicas struct{}

func (patchReplicas) Name() string { return "PatchReplicas" }

func (patchReplicas) Apply(ctx context.Context, w *World, p map[string]any) error {
	return scaleDeployment(ctx, w, p, intv(p, "replicas", 1))
}

func (patchReplicas) Revert(ctx context.Context, w *World, p map[string]any) error {
	return scaleDeployment(ctx, w, p, intv(p, "restore_replicas", 2))
}

func scaleDeployment(ctx context.Context, w *World, p map[string]any, n int) error {
	dep := strv(p, "deployment")
	if dep == "" {
		return fmt.Errorf("PatchReplicas: deployment is required")
	}
	ns := strv(p, "namespace")
	if ns == "" {
		ns = "default"
	}
	return w.Infra.PatchResource(ctx, w.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments", Namespace: ns, Name: dep,
	}, "merge", []byte(fmt.Sprintf(`{"spec":{"replicas":%d}}`, n)))
}
