// Package probes implements the v1 probe kinds (PLUGIN_SDK §4, SCENARIO_SPEC §3).
package probes

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
	"opsim.dev/opsim/backend/internal/infra"
)

func init() { eval.Register("http", newHTTP) }

// httpProbe checks a real HTTP endpoint. With in_cluster=true the request is
// executed from INSIDE the scenario cluster by exec'ing curl in the long-lived
// probe pod the platform deploys per session (scenarios/001 probes/README.md —
// ClusterIP services aren't reachable from the api's network namespace).
type httpProbe struct {
	id           string
	url          string
	expectStatus int
	timeout      time.Duration
	retries      int
	inCluster    bool
}

// ProbePodNamespace/Name: the per-session curl pod (deployed at provision time).
const (
	ProbePodNamespace = "opsim-system"
	ProbePodName      = "opsim-probe"
)

func newHTTP(id string, p map[string]any) (eval.Probe, error) {
	u := eval.StrParam(p, "url", "")
	if u == "" {
		return nil, fmt.Errorf("http probe %s: url is required", id)
	}
	return &httpProbe{
		id:           id,
		url:          u,
		expectStatus: eval.IntParam(p, "expect_status", 200),
		timeout:      time.Duration(eval.IntParam(p, "timeout_s", 5)) * time.Second,
		retries:      eval.IntParam(p, "retries", 3),
		inCluster:    eval.BoolParam(p, "in_cluster", false),
	}, nil
}

func (h *httpProbe) ID() string   { return h.id }
func (h *httpProbe) Kind() string { return "http" }

func (h *httpProbe) Run(ctx context.Context, env *eval.Env) (eval.Result, error) {
	return eval.RunWithRetries(ctx, h.retries, h.timeout, func(actx context.Context) (eval.Result, error) {
		if h.inCluster {
			return h.runInCluster(actx, env)
		}
		return h.runDirect(actx)
	})
}

func (h *httpProbe) runDirect(ctx context.Context) (eval.Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.url, nil)
	if err != nil {
		return eval.Result{}, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return eval.Result{OK: false, Detail: err.Error()}, nil
	}
	defer func() { _ = res.Body.Close() }()
	ok := res.StatusCode == h.expectStatus
	return eval.Result{OK: ok, Value: float64(res.StatusCode),
		Detail: fmt.Sprintf("GET %s → %d (want %d)", h.url, res.StatusCode, h.expectStatus)}, nil
}

func (h *httpProbe) runInCluster(ctx context.Context, env *eval.Env) (eval.Result, error) {
	// Real curl from a real pod on the cluster network. -s only; status via -w.
	res, err := env.Provider.Exec(ctx, infra.Target{
		Cluster: &env.Cluster, Namespace: ProbePodNamespace, Pod: ProbePodName,
	}, []string{"curl", "-s", "-o", "/dev/null", "-w", "%{http_code}",
		"--max-time", fmt.Sprint(int(h.timeout.Seconds())), h.url})
	if err != nil {
		return eval.Result{}, err
	}
	code := strings.TrimSpace(string(res.Stdout))
	ok := code == fmt.Sprint(h.expectStatus)
	detail := fmt.Sprintf("in-cluster GET %s → %s (want %d)", h.url, code, h.expectStatus)
	if res.ExitCode != 0 {
		return eval.Result{OK: false, Detail: detail + " [curl exit " + fmt.Sprint(res.ExitCode) + "]"}, nil
	}
	val, _ := strconv.ParseFloat(code, 64)
	return eval.Result{OK: ok, Value: val, Detail: detail}, nil
}
