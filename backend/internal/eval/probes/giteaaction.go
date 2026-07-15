package probes

import (
	"context"
	"fmt"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
)

func init() { eval.Register("gitea-action", newGiteaAction) }

// giteaActionProbe asserts the outcome of a REAL Gitea Actions pipeline run
// (#6): the user fixes a broken workflow, pushes, the act_runner executes it,
// and this probe checks the latest run's conclusion. Params:
//
//	repo:         repo name seeded via infra.repos          (required)
//	owner:        repo owner (default: admin user)          (optional)
//	expect:       required conclusion (default "success")   (optional)
type giteaActionProbe struct {
	id      string
	repo    string
	owner   string
	expect  string
	timeout time.Duration
}

func newGiteaAction(id string, p map[string]any) (eval.Probe, error) {
	repo := eval.StrParam(p, "repo", "")
	if repo == "" {
		return nil, fmt.Errorf("gitea-action probe %s: repo is required", id)
	}
	expect := eval.StrParam(p, "expect", "success")
	return &giteaActionProbe{
		id: id, repo: repo,
		owner:   eval.StrParam(p, "owner", ""),
		expect:  expect,
		timeout: time.Duration(eval.IntParam(p, "timeout_s", 20)) * time.Second,
	}, nil
}

func (g *giteaActionProbe) ID() string   { return g.id }
func (g *giteaActionProbe) Kind() string { return "gitea-action" }

func (g *giteaActionProbe) Run(ctx context.Context, env *eval.Env) (eval.Result, error) {
	runner, ok := env.Provider.(interface {
		GiteaRunStatus(ctx context.Context, owner, repo string) (string, string, error)
	})
	if !ok {
		return eval.Result{}, fmt.Errorf("gitea-action: provider has no GiteaRunStatus")
	}
	cctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()

	status, conclusion, err := runner.GiteaRunStatus(cctx, g.owner, g.repo)
	if err != nil {
		return eval.Result{OK: false, Detail: "query runs: " + err.Error()}, nil
	}
	if status == "" {
		return eval.Result{OK: false, Detail: "no workflow runs yet"}, nil
	}
	if conclusion == "" {
		return eval.Result{OK: false, Detail: "run in progress (" + status + ")"}, nil
	}
	if conclusion != g.expect {
		return eval.Result{OK: false, Detail: "conclusion=" + conclusion + " want=" + g.expect}, nil
	}
	return eval.Result{OK: true, Detail: "run " + conclusion}, nil
}
