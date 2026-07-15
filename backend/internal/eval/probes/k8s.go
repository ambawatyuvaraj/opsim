package probes

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
	"opsim.dev/opsim/backend/internal/infra"
)

func init() { eval.Register("k8s-resource", newK8sResource) }

// k8sResourceProbe reads a REAL live resource and evaluates a tiny assertion
// DSL over its JSON: `<path> <op> <path|literal>` with ops == != >= <= > <.
// Paths are dot-separated fields from the resource root, e.g.
// `status.readyReplicas == spec.replicas` (PLUGIN_SDK §4 — keep it tiny).
type k8sResourceProbe struct {
	id      string
	ref     infra.ResourceRef
	assert  string
	retries int
	timeout time.Duration
}

func newK8sResource(id string, p map[string]any) (eval.Probe, error) {
	assert := eval.StrParam(p, "assert", "")
	if assert == "" {
		return nil, fmt.Errorf("k8s-resource probe %s: assert is required", id)
	}
	if _, _, _, err := parseAssertion(assert); err != nil {
		return nil, fmt.Errorf("k8s-resource probe %s: %w", id, err)
	}
	return &k8sResourceProbe{
		id: id,
		ref: infra.ResourceRef{
			Group:     eval.StrParam(p, "group", ""),
			Version:   eval.StrParam(p, "version", "v1"),
			Resource:  eval.StrParam(p, "resource", ""),
			Namespace: eval.StrParam(p, "namespace", "default"),
			Name:      eval.StrParam(p, "name", ""),
		},
		assert:  assert,
		retries: eval.IntParam(p, "retries", 3),
		timeout: time.Duration(eval.IntParam(p, "timeout_s", 10)) * time.Second,
	}, nil
}

func (k *k8sResourceProbe) ID() string   { return k.id }
func (k *k8sResourceProbe) Kind() string { return "k8s-resource" }

func (k *k8sResourceProbe) Run(ctx context.Context, env *eval.Env) (eval.Result, error) {
	return eval.RunWithRetries(ctx, k.retries, k.timeout, func(actx context.Context) (eval.Result, error) {
		res, err := env.Provider.GetResource(actx, env.Cluster, k.ref)
		if err != nil {
			return eval.Result{OK: false, Detail: err.Error()}, nil
		}
		var doc map[string]any
		if err := json.Unmarshal(res.JSON, &doc); err != nil {
			return eval.Result{}, fmt.Errorf("resource JSON: %w", err)
		}
		ok, detail, err := evalAssertion(doc, k.assert)
		if err != nil {
			return eval.Result{}, err
		}
		return eval.Result{OK: ok, Detail: detail}, nil
	})
}

var ops = []string{"==", "!=", ">=", "<=", ">", "<"}

func parseAssertion(s string) (left, op, right string, err error) {
	for _, o := range ops {
		if i := strings.Index(s, " "+o+" "); i > 0 {
			return strings.TrimSpace(s[:i]), o, strings.TrimSpace(s[i+len(o)+2:]), nil
		}
	}
	return "", "", "", fmt.Errorf("assertion %q: want `<path> <op> <path|literal>` with op in %v", s, ops)
}

func evalAssertion(doc map[string]any, assert string) (bool, string, error) {
	left, op, right, err := parseAssertion(assert)
	if err != nil {
		return false, "", err
	}
	lv, lok := resolve(doc, left)
	rv, rok := resolve(doc, right)
	if !rok { // right side may be a literal
		if f, ferr := strconv.ParseFloat(right, 64); ferr == nil {
			rv = f
		} else {
			rv = strings.Trim(right, `"'`)
		}
	}
	detail := fmt.Sprintf("%s=%v %s %s=%v", left, lv, op, right, rv)
	if !lok {
		// Missing field: absent readyReplicas means 0 ready — treat numerically
		// when compared against a number, else fail honestly.
		if rf, isNum := toFloat(rv); isNum {
			return compareFloats(0, rf, op), detail + " (left missing→0)", nil
		}
		return false, detail + " (left path missing)", nil
	}
	if lf, lok2 := toFloat(lv); lok2 {
		if rf, rok2 := toFloat(rv); rok2 {
			return compareFloats(lf, rf, op), detail, nil
		}
	}
	ls, rs := fmt.Sprint(lv), fmt.Sprint(rv)
	switch op {
	case "==":
		return ls == rs, detail, nil
	case "!=":
		return ls != rs, detail, nil
	default:
		return false, detail, fmt.Errorf("op %s needs numeric operands", op)
	}
}

func resolve(doc map[string]any, path string) (any, bool) {
	cur := any(doc)
	for _, part := range strings.Split(path, ".") {
		switch node := cur.(type) {
		case map[string]any:
			v, ok := node[part]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			// numeric segment indexes arrays: containers.0.resources...
			idx, err := strconv.Atoi(part)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(n, 64)
		return f, err == nil
	}
	return 0, false
}

func compareFloats(a, b float64, op string) bool {
	switch op {
	case "==":
		return a == b
	case "!=":
		return a != b
	case ">=":
		return a >= b
	case "<=":
		return a <= b
	case ">":
		return a > b
	case "<":
		return a < b
	}
	return false
}
