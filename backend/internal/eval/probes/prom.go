package probes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
	"opsim.dev/opsim/backend/internal/infra"
)

func init() {
	eval.Register("prom", newProm)
	eval.Register("loki", newLoki)
}

// promProbe runs a REAL PromQL instant query against the in-cluster Prometheus
// (via curl in the platform probe pod — same network path as the http probe)
// and asserts the first sample against a threshold (PLUGIN_SDK §4).
//
// Params:
//
//	query        PromQL                                (required)
//	op           == != >= <= > <  (default ">=")
//	threshold    number the sample is compared against (required)
//	empty_ok     bool: no series counts as pass (default false)
type promProbe struct {
	id        string
	query     string
	op        string
	threshold float64
	emptyOK   bool
	timeout   time.Duration
	retries   int
}

func newProm(id string, p map[string]any) (eval.Probe, error) {
	q := eval.StrParam(p, "query", "")
	if q == "" {
		return nil, fmt.Errorf("prom probe %s: query is required", id)
	}
	th, ok := numParam(p, "threshold")
	if !ok {
		return nil, fmt.Errorf("prom probe %s: threshold (number) is required", id)
	}
	op := eval.StrParam(p, "op", ">=")
	if !validOp(op) {
		return nil, fmt.Errorf("prom probe %s: bad op %q", id, op)
	}
	return &promProbe{
		id: id, query: q, op: op, threshold: th,
		emptyOK: eval.BoolParam(p, "empty_ok", false),
		timeout: time.Duration(eval.IntParam(p, "timeout_s", 10)) * time.Second,
		retries: eval.IntParam(p, "retries", 3),
	}, nil
}

func (pr *promProbe) ID() string   { return pr.id }
func (pr *promProbe) Kind() string { return "prom" }

func (pr *promProbe) Run(ctx context.Context, env *eval.Env) (eval.Result, error) {
	return eval.RunWithRetries(ctx, pr.retries, pr.timeout, func(actx context.Context) (eval.Result, error) {
		raw, err := clusterGET(actx, env,
			"http://prometheus.observability.svc:9090/api/v1/query?query="+urlQueryEscape(pr.query))
		if err != nil {
			return eval.Result{OK: false, Detail: "prometheus: " + err.Error()}, nil
		}
		var doc struct {
			Data struct {
				Result []struct {
					Value [2]any `json:"value"`
				} `json:"result"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return eval.Result{}, fmt.Errorf("prom response: %w", err)
		}
		if len(doc.Data.Result) == 0 {
			return eval.Result{OK: pr.emptyOK, Detail: fmt.Sprintf("promql %q: no series", pr.query)}, nil
		}
		s, _ := doc.Data.Result[0].Value[1].(string)
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return eval.Result{}, fmt.Errorf("prom sample %q: %w", s, err)
		}
		ok := compare(v, pr.threshold, pr.op)
		return eval.Result{OK: ok, Value: v,
			Detail: fmt.Sprintf("promql %q → %g %s %g = %v", pr.query, v, pr.op, pr.threshold, ok)}, nil
	})
}

// lokiProbe runs a REAL LogQL range query against the in-cluster Loki and
// asserts on the number of matching lines.
//
// Params:
//
//	query        LogQL stream selector/pipeline        (required)
//	min_lines    pass when matches >= this (default 1) — assert log PRESENCE
//	max_lines    pass when matches <= this (default -1 = no upper bound) —
//	             assert log ABSENCE/low-rate (e.g. "error rate back to baseline")
//	since_m      lookback window minutes (default 10)
type lokiProbe struct {
	id       string
	query    string
	minLines int
	maxLines int
	sinceM   int
	timeout  time.Duration
	retries  int
}

func newLoki(id string, p map[string]any) (eval.Probe, error) {
	q := eval.StrParam(p, "query", "")
	if q == "" {
		return nil, fmt.Errorf("loki probe %s: query is required", id)
	}
	return &lokiProbe{
		id: id, query: q,
		minLines: eval.IntParam(p, "min_lines", 1),
		maxLines: eval.IntParam(p, "max_lines", -1),
		sinceM:   eval.IntParam(p, "since_m", 10),
		timeout:  time.Duration(eval.IntParam(p, "timeout_s", 10)) * time.Second,
		retries:  eval.IntParam(p, "retries", 3),
	}, nil
}

func (lk *lokiProbe) ID() string   { return lk.id }
func (lk *lokiProbe) Kind() string { return "loki" }

func (lk *lokiProbe) Run(ctx context.Context, env *eval.Env) (eval.Result, error) {
	return eval.RunWithRetries(ctx, lk.retries, lk.timeout, func(actx context.Context) (eval.Result, error) {
		u := fmt.Sprintf(
			"http://loki.observability.svc:3100/loki/api/v1/query_range?query=%s&since=%dm&limit=1000",
			urlQueryEscape(lk.query), lk.sinceM)
		raw, err := clusterGET(actx, env, u)
		if err != nil {
			return eval.Result{OK: false, Detail: "loki: " + err.Error()}, nil
		}
		var doc struct {
			Data struct {
				Result []struct {
					Values [][2]string `json:"values"`
				} `json:"result"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return eval.Result{}, fmt.Errorf("loki response: %w", err)
		}
		n := 0
		for _, r := range doc.Data.Result {
			n += len(r.Values)
		}
		ok := n >= lk.minLines && (lk.maxLines < 0 || n <= lk.maxLines)
		return eval.Result{OK: ok, Value: float64(n),
			Detail: fmt.Sprintf("logql %q → %d lines (want ≥%d, ≤%d)", lk.query, n, lk.minLines, lk.maxLines)}, nil
	})
}

// clusterGET fetches a URL from INSIDE the scenario cluster via the probe pod.
func clusterGET(ctx context.Context, env *eval.Env, url string) ([]byte, error) {
	res, err := env.Provider.Exec(ctx, infra.Target{
		Cluster: &env.Cluster, Namespace: ProbePodNamespace, Pod: ProbePodName,
	}, []string{"curl", "-fsS", "--max-time", "8", url})
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, fmt.Errorf("curl exit %d", res.ExitCode)
	}
	return res.Stdout, nil
}

func urlQueryEscape(s string) string { return url.QueryEscape(s) }

func numParam(p map[string]any, key string) (float64, bool) {
	switch v := p[key].(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	}
	return 0, false
}

func validOp(op string) bool {
	switch op {
	case "==", "!=", ">=", "<=", ">", "<":
		return true
	}
	return false
}

func compare(a, b float64, op string) bool {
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
