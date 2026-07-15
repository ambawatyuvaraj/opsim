package probes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
	"opsim.dev/opsim/backend/internal/infra"
)

func init() {
	eval.Register("exec", newExec)
	eval.Register("dns", newDNS)
}

// execProbe runs a REAL command in a pod and asserts on exit code and/or
// output (PLUGIN_SDK §4 "exec", e.g. a df check).
//
// Params:
//
//	target        "jump" → run in the session's jump container (terraform/
//	              aws-cli); default: a pod in the scenario cluster
//	namespace     target namespace (default "default")
//	pod_selector  label selector for the target pod   (required unless pod/target)
//	command       argv list OR single shell string     (required)
//	expect_status exit code (default 0)
//	output_match  optional RE2 the stdout must match
type execProbe struct {
	id           string
	target       string
	namespace    string
	podSelector  string
	pod          string
	argv         []string
	expectStatus int
	outputMatch  *regexp.Regexp
	timeout      time.Duration
	retries      int
}

func newExec(id string, p map[string]any) (eval.Probe, error) {
	e := &execProbe{
		id:           id,
		target:       eval.StrParam(p, "target", ""),
		namespace:    eval.StrParam(p, "namespace", "default"),
		podSelector:  eval.StrParam(p, "pod_selector", ""),
		pod:          eval.StrParam(p, "pod", ""),
		expectStatus: eval.IntParam(p, "expect_status", 0),
		timeout:      time.Duration(eval.IntParam(p, "timeout_s", 10)) * time.Second,
		retries:      eval.IntParam(p, "retries", 3),
	}
	if e.pod == "" && e.podSelector == "" && e.target != "jump" {
		return nil, fmt.Errorf("exec probe %s: pod, pod_selector or target:jump is required", id)
	}
	switch v := p["command"].(type) {
	case string:
		e.argv = []string{"sh", "-c", v}
	case []any:
		for _, a := range v {
			s, ok := a.(string)
			if !ok {
				return nil, fmt.Errorf("exec probe %s: command list must be strings", id)
			}
			e.argv = append(e.argv, s)
		}
	default:
		return nil, fmt.Errorf("exec probe %s: command (string or list) is required", id)
	}
	if pat := eval.StrParam(p, "output_match", ""); pat != "" {
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, fmt.Errorf("exec probe %s: output_match: %w", id, err)
		}
		e.outputMatch = re
	}
	return e, nil
}

func (e *execProbe) ID() string   { return e.id }
func (e *execProbe) Kind() string { return "exec" }

func (e *execProbe) Run(ctx context.Context, env *eval.Env) (eval.Result, error) {
	return eval.RunWithRetries(ctx, e.retries, e.timeout, func(actx context.Context) (eval.Result, error) {
		if e.target == "jump" {
			if env.Jump == "" {
				return eval.Result{OK: false, Detail: "no jump container in session"}, nil
			}
			res, err := env.Provider.Exec(actx, infra.Target{Container: env.Jump}, e.argv)
			if err != nil {
				return eval.Result{OK: false, Detail: err.Error()}, nil
			}
			ok := res.ExitCode == e.expectStatus
			detail := fmt.Sprintf("exec in jump exit=%d (want %d)", res.ExitCode, e.expectStatus)
			if ok && e.outputMatch != nil {
				ok = e.outputMatch.Match(bytes.TrimSpace(res.Stdout))
				detail += fmt.Sprintf(" match(%s)=%v", e.outputMatch, ok)
			}
			return eval.Result{OK: ok, Value: float64(res.ExitCode), Detail: detail}, nil
		}
		pod := e.pod
		if pod == "" {
			res, err := env.Provider.GetResource(actx, env.Cluster, infra.ResourceRef{
				Version: "v1", Resource: "pods", Namespace: e.namespace, LabelSelector: e.podSelector,
			})
			if err != nil {
				return eval.Result{OK: false, Detail: err.Error()}, nil
			}
			pod = firstPodNameJSON(res.JSON)
			if pod == "" {
				return eval.Result{OK: false, Detail: "no pod matches " + e.podSelector}, nil
			}
		}
		res, err := env.Provider.Exec(actx, infra.Target{
			Cluster: &env.Cluster, Namespace: e.namespace, Pod: pod,
		}, e.argv)
		if err != nil {
			return eval.Result{OK: false, Detail: err.Error()}, nil
		}
		ok := res.ExitCode == e.expectStatus
		detail := fmt.Sprintf("exec in %s/%s exit=%d (want %d)", e.namespace, pod, res.ExitCode, e.expectStatus)
		if ok && e.outputMatch != nil {
			ok = e.outputMatch.Match(bytes.TrimSpace(res.Stdout))
			detail += fmt.Sprintf(" match(%s)=%v", e.outputMatch, ok)
		}
		return eval.Result{OK: ok, Value: float64(res.ExitCode), Detail: detail}, nil
	})
}

// dnsProbe performs REAL name resolution from inside the cluster (getent in
// the probe pod), so CoreDNS breakage is genuinely observable.
//
// Params: host (required); expect_fail bool — pass when resolution FAILS
// (for scenarios that assert brokenness).
type dnsProbe struct {
	id         string
	host       string
	expectFail bool
	timeout    time.Duration
	retries    int
}

func newDNS(id string, p map[string]any) (eval.Probe, error) {
	host := eval.StrParam(p, "host", "")
	if host == "" {
		return nil, fmt.Errorf("dns probe %s: host is required", id)
	}
	return &dnsProbe{
		id: id, host: host,
		expectFail: eval.BoolParam(p, "expect_fail", false),
		timeout:    time.Duration(eval.IntParam(p, "timeout_s", 8)) * time.Second,
		retries:    eval.IntParam(p, "retries", 3),
	}, nil
}

func (d *dnsProbe) ID() string   { return d.id }
func (d *dnsProbe) Kind() string { return "dns" }

func (d *dnsProbe) Run(ctx context.Context, env *eval.Env) (eval.Result, error) {
	return eval.RunWithRetries(ctx, d.retries, d.timeout, func(actx context.Context) (eval.Result, error) {
		res, err := env.Provider.Exec(actx, infra.Target{
			Cluster: &env.Cluster, Namespace: ProbePodNamespace, Pod: ProbePodName,
		}, []string{"getent", "hosts", d.host})
		if err != nil {
			return eval.Result{OK: false, Detail: err.Error()}, nil
		}
		resolved := res.ExitCode == 0
		ok := resolved != d.expectFail
		addr := strings.Fields(string(res.Stdout))
		detail := fmt.Sprintf("dns %s resolved=%v", d.host, resolved)
		if len(addr) > 0 {
			detail += " → " + addr[0]
		}
		return eval.Result{OK: ok, Detail: detail}, nil
	})
}

func firstPodNameJSON(listJSON []byte) string {
	var d struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if err := json.Unmarshal(listJSON, &d); err != nil || len(d.Items) == 0 {
		return ""
	}
	return d.Items[0].Metadata.Name
}
