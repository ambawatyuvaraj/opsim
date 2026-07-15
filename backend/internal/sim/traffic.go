package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
)

func init() { RegisterController("Traffic", newTraffic) }

// traffic drives a REAL load generator from the business traffic curve
// (SIMULATION_ENGINE §3.3, Phase 6): a Deployment of curl loops inside the
// scenario cluster whose replica count follows the curve at the current
// sim-hour. Latency/errors under load are real consequences of real requests.
//
// Params:
//
//	target           URL the generators hit                       (required)
//	base_rps         requests/second at multiplier 1.0            (default 5)
//	curve            24 hourly multipliers (index = sim-hour % 24) (default flat 1.0)
//	namespace        where the loadgen runs                       (default "opsim-system")
type traffic struct {
	target    string
	baseRPS   float64
	curve     [24]float64
	namespace string
}

// rpsPerReplica: each generator pod issues ~5 rps (curl loop, 200ms sleep).
const rpsPerReplica = 5.0

func newTraffic(p map[string]any) (Controller, error) {
	target, _ := p["target"].(string)
	if target == "" {
		return nil, fmt.Errorf("traffic controller: target is required")
	}
	t := &traffic{target: target, baseRPS: 5, namespace: "opsim-system"}
	for i := range t.curve {
		t.curve[i] = 1
	}
	if v, ok := p["base_rps"].(float64); ok {
		t.baseRPS = v
	} else if v, ok := p["base_rps"].(int); ok {
		t.baseRPS = float64(v)
	}
	if ns, ok := p["namespace"].(string); ok && ns != "" {
		t.namespace = ns
	}
	if raw, ok := p["curve"].([]any); ok {
		for i, v := range raw {
			if i >= 24 {
				break
			}
			switch n := v.(type) {
			case float64:
				t.curve[i] = n
			case int:
				t.curve[i] = float64(n)
			}
		}
	}
	return t, nil
}

func (t *traffic) Name() string { return "Traffic" }

func (t *traffic) desiredReplicas(now SimTime) int {
	hour := int(now.Duration().Hours()) % 24
	if hour < 0 {
		hour += 24
	}
	rps := t.baseRPS * t.curve[hour]
	return int(math.Max(1, math.Ceil(rps/rpsPerReplica)))
}

func (t *traffic) Reconcile(ctx context.Context, w *World) error {
	want := t.desiredReplicas(w.Clock.Now())

	res, err := w.Infra.GetResource(ctx, w.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments",
		Namespace: t.namespace, Name: "opsim-loadgen",
	})
	if err != nil {
		// Not deployed yet: create the real generator at the desired scale.
		return w.Infra.ApplyManifest(ctx, w.Cluster, t.loadgenYAML(want))
	}
	var doc struct {
		Spec struct {
			Replicas int `json:"replicas"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(res.JSON, &doc); err != nil {
		return err
	}
	if doc.Spec.Replicas == want {
		return nil // real state already matches the curve
	}
	patch := fmt.Sprintf(`{"spec":{"replicas":%d}}`, want)
	if err := w.Infra.PatchResource(ctx, w.Cluster, infra.ResourceRef{
		Group: "apps", Version: "v1", Resource: "deployments",
		Namespace: t.namespace, Name: "opsim-loadgen",
	}, "merge", []byte(patch)); err != nil {
		return err
	}
	if w.Emit != nil {
		w.Emit(ctx, t.Name(), "traffic-scaled", "opsim-loadgen", map[string]any{
			"replicas": want, "was": doc.Spec.Replicas,
			"sim_hour": int(w.Clock.Now().Duration().Hours()) % 24,
		})
	}
	return nil
}

func (t *traffic) loadgenYAML(replicas int) []byte {
	return []byte(fmt.Sprintf(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: opsim-loadgen
  namespace: %s
  labels: { app.kubernetes.io/part-of: opsim, app: opsim-loadgen }
spec:
  replicas: %d
  selector:
    matchLabels: { app: opsim-loadgen }
  template:
    metadata:
      labels: { app: opsim-loadgen }
    spec:
      containers:
        - name: gen
          image: curlimages/curl:8.10.1
          command: ["sh", "-c"]
          args:
            - while true; do curl -s -o /dev/null --max-time 2 %q; sleep 0.2; done
          resources:
            requests: { cpu: "10m", memory: "16Mi" }
            limits: { cpu: "100m", memory: "32Mi" }
`, t.namespace, replicas, t.target))
}

var _ = time.Second
