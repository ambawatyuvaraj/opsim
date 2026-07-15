package probes

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
	"opsim.dev/opsim/backend/internal/infra"
)

func init() { eval.Register("db", newDB) }

// dbProbe runs a REAL SQL query against a Postgres pod and asserts on the exit
// code and/or the (trimmed) output (PLUGIN_SDK §4 "db"). It is the first-class
// form of the psql-over-exec pattern DATA scenarios used to hand-roll: instead
// of building a `PGPASSWORD=… psql -tAc "…"` command string per scenario, they
// declare {pod_selector, database, sql, output_match}. Everything is real —
// psql executes inside the cluster against the real database.
//
// Params:
//
//	pod_selector  label selector for the Postgres pod   (required)
//	namespace     target namespace (default "default")
//	database      database name    (default "postgres")
//	user          role             (default "postgres")
//	password      PGPASSWORD        (optional)
//	sql           the query to run  (required)
//	expect_status psql exit code    (default 0)
//	output_match  optional RE2 the query output must match
type dbProbe struct {
	id          string
	namespace   string
	podSelector string
	sql         string
	database    string
	user        string
	password    string
	expect      int
	outputMatch *regexp.Regexp
	timeout     time.Duration
	retries     int
}

func newDB(id string, p map[string]any) (eval.Probe, error) {
	d := &dbProbe{
		id:          id,
		namespace:   eval.StrParam(p, "namespace", "default"),
		podSelector: eval.StrParam(p, "pod_selector", ""),
		sql:         eval.StrParam(p, "sql", ""),
		database:    eval.StrParam(p, "database", "postgres"),
		user:        eval.StrParam(p, "user", "postgres"),
		password:    eval.StrParam(p, "password", ""),
		expect:      eval.IntParam(p, "expect_status", 0),
		timeout:     time.Duration(eval.IntParam(p, "timeout_s", 10)) * time.Second,
		retries:     eval.IntParam(p, "retries", 3),
	}
	if d.podSelector == "" {
		return nil, fmt.Errorf("db probe %s: pod_selector is required", id)
	}
	if d.sql == "" {
		return nil, fmt.Errorf("db probe %s: sql is required", id)
	}
	if pat := eval.StrParam(p, "output_match", ""); pat != "" {
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, fmt.Errorf("db probe %s: output_match: %w", id, err)
		}
		d.outputMatch = re
	}
	return d, nil
}

func (d *dbProbe) ID() string   { return d.id }
func (d *dbProbe) Kind() string { return "db" }

func (d *dbProbe) Run(ctx context.Context, env *eval.Env) (eval.Result, error) {
	return eval.RunWithRetries(ctx, d.retries, d.timeout, func(actx context.Context) (eval.Result, error) {
		res, err := env.Provider.GetResource(actx, env.Cluster, infra.ResourceRef{
			Version: "v1", Resource: "pods", Namespace: d.namespace, LabelSelector: d.podSelector,
		})
		if err != nil {
			return eval.Result{OK: false, Detail: err.Error()}, nil
		}
		pod := firstPodNameJSON(res.JSON)
		if pod == "" {
			return eval.Result{OK: false, Detail: "no pod matches " + d.podSelector}, nil
		}
		// -tAc: tuples-only, unaligned, single command — a bare value with no
		// header/padding, so output_match compares against exactly the result.
		psql := "psql -U " + d.user + " -d " + d.database + " -tAc " + shellQuote(d.sql)
		if d.password != "" {
			psql = "PGPASSWORD=" + shellQuote(d.password) + " " + psql
		}
		out, err := env.Provider.Exec(actx, infra.Target{
			Cluster: &env.Cluster, Namespace: d.namespace, Pod: pod,
		}, []string{"sh", "-c", psql})
		if err != nil {
			return eval.Result{OK: false, Detail: err.Error()}, nil
		}
		ok := out.ExitCode == d.expect
		detail := fmt.Sprintf("db %s/%s exit=%d (want %d)", d.database, pod, out.ExitCode, d.expect)
		if ok && d.outputMatch != nil {
			ok = d.outputMatch.Match(bytes.TrimSpace(out.Stdout))
			detail += fmt.Sprintf(" match(%s)=%v", d.outputMatch, ok)
		}
		return eval.Result{OK: ok, Value: float64(out.ExitCode), Detail: detail}, nil
	})
}

// shellQuote single-quotes a value for `sh -c`, escaping embedded single quotes.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
