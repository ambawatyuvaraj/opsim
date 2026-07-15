package probes

import (
	"context"
	"fmt"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
	"opsim.dev/opsim/backend/internal/infra"
)

func init() { eval.Register("tls", newTLS) }

// tlsProbe performs a REAL TLS handshake from inside the cluster (openssl in
// the platform probe pod) and asserts the served certificate is valid for at
// least `min_valid_s` more seconds (PLUGIN_SDK §4; SCENARIO_SPEC §3 "tls").
//
// Params:
//
//	host         service DNS name (SNI + connect target)   (required)
//	port         default 443
//	min_valid_s  seconds of remaining validity required; 0 = just "not expired"
//	timeout_s / retries as usual
type tlsProbe struct {
	id       string
	host     string
	port     int
	minValid int
	timeout  time.Duration
	retries  int
}

func newTLS(id string, p map[string]any) (eval.Probe, error) {
	host := eval.StrParam(p, "host", "")
	if host == "" {
		return nil, fmt.Errorf("tls probe %s: host is required", id)
	}
	return &tlsProbe{
		id:       id,
		host:     host,
		port:     eval.IntParam(p, "port", 443),
		minValid: eval.IntParam(p, "min_valid_s", 0),
		timeout:  time.Duration(eval.IntParam(p, "timeout_s", 10)) * time.Second,
		retries:  eval.IntParam(p, "retries", 3),
	}, nil
}

func (t *tlsProbe) ID() string   { return t.id }
func (t *tlsProbe) Kind() string { return "tls" }

func (t *tlsProbe) Run(ctx context.Context, env *eval.Env) (eval.Result, error) {
	return eval.RunWithRetries(ctx, t.retries, t.timeout, func(actx context.Context) (eval.Result, error) {
		// Real openssl handshake + real expiry check, from the cluster network.
		script := fmt.Sprintf(
			`echo | openssl s_client -connect %s:%d -servername %s 2>/dev/null | openssl x509 -noout -checkend %d`,
			t.host, t.port, t.host, t.minValid)
		res, err := env.Provider.Exec(actx, infra.Target{
			Cluster: &env.Cluster, Namespace: ProbePodNamespace, Pod: ProbePodName,
		}, []string{"sh", "-c", script})
		if err != nil {
			return eval.Result{}, err
		}
		ok := res.ExitCode == 0
		detail := fmt.Sprintf("tls %s:%d valid≥%ds: %v", t.host, t.port, t.minValid, ok)
		return eval.Result{OK: ok, Detail: detail}, nil
	})
}
