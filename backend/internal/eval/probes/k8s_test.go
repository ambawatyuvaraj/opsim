package probes

import (
	"encoding/json"
	"testing"

	"opsim.dev/opsim/backend/internal/eval"
)

func doc(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEvalAssertion(t *testing.T) {
	deployment := doc(t, `{"spec":{"replicas":2},"status":{"readyReplicas":2,"phase":"Running"}}`)
	broken := doc(t, `{"spec":{"replicas":2},"status":{}}`)

	cases := []struct {
		doc    map[string]any
		assert string
		want   bool
	}{
		{deployment, "status.readyReplicas == spec.replicas", true},
		{broken, "status.readyReplicas == spec.replicas", false}, // missing → 0 vs 2
		{deployment, "status.readyReplicas >= 1", true},
		{deployment, "status.phase == Running", true},
		{deployment, "status.phase != Running", false},
		{deployment, "spec.replicas > 5", false},
	}
	for _, c := range cases {
		got, detail, err := evalAssertion(c.doc, c.assert)
		if err != nil {
			t.Fatalf("%s: %v", c.assert, err)
		}
		if got != c.want {
			t.Errorf("%s = %v (%s), want %v", c.assert, got, detail, c.want)
		}
	}
}

func TestParseAssertionRejectsGarbage(t *testing.T) {
	if _, _, _, err := parseAssertion("status.ready"); err == nil {
		t.Fatal("want error for assertion without operator")
	}
}

func TestProbeFactories(t *testing.T) {
	if _, err := newHTTP("p", map[string]any{}); err == nil {
		t.Error("http factory should require url")
	}
	if _, err := newK8sResource("p", map[string]any{"assert": "a b c"}); err == nil {
		t.Error("k8s factory should reject bad assertion")
	}
	if _, err := newRepoCheck("p", map[string]any{"repo": "r"}); err == nil {
		t.Error("repo-check factory should require file + must_match")
	}
	if _, err := newRepoCheck("p", map[string]any{"repo": "r", "file": "f", "must_match": "("}); err == nil {
		t.Error("repo-check factory should reject invalid regex")
	}
}

func TestNewProbeFactories(t *testing.T) {
	cases := []struct {
		kind   string
		params map[string]any
		wantOK bool
	}{
		{"prom", map[string]any{"query": "up", "threshold": 1.0}, true},
		{"prom", map[string]any{"query": "up"}, false}, // no threshold
		{"prom", map[string]any{"query": "up", "threshold": 1.0, "op": "~"}, false},
		{"loki", map[string]any{"query": `{namespace="default"}`}, true},
		{"loki", map[string]any{}, false},
		{"exec", map[string]any{"pod_selector": "app=x", "command": "df -h /"}, true},
		{"exec", map[string]any{"command": "true"}, false}, // no target
		{"exec", map[string]any{"pod_selector": "app=x", "command": "x", "output_match": "("}, false},
		{"dns", map[string]any{"host": "checkout.default.svc"}, true},
		{"dns", map[string]any{}, false},
		{"db", map[string]any{"pod_selector": "app=ordersdb", "sql": "select 1"}, true},
		{"db", map[string]any{"sql": "select 1"}, false},                                        // no pod_selector
		{"db", map[string]any{"pod_selector": "app=x"}, false},                                  // no sql
		{"db", map[string]any{"pod_selector": "app=x", "sql": "x", "output_match": "("}, false}, // bad regex
	}
	for _, c := range cases {
		_, err := eval.New("p", c.kind, c.params)
		if (err == nil) != c.wantOK {
			t.Errorf("%s %v: err=%v, wantOK=%v", c.kind, c.params, err, c.wantOK)
		}
	}
}
