package probes

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
)

func init() { eval.Register("repo-check", newRepoCheck) }

// repoCheckProbe decides whether the fix is CODIFIED (SIMULATION_ENGINE §7.4):
// it clones the REAL Gitea repo at HEAD and asserts file content. Params
// (defined here per PLUGIN_SDK §4 as the assertion set grows):
//
//	repo:       repo name seeded via infra.repos              (required)
//	file:       path within the repo to inspect               (required)
//	must_match: RE2 regex the file content must match         (required)
type repoCheckProbe struct {
	id        string
	repo      string
	file      string
	mustMatch *regexp.Regexp
	timeout   time.Duration
}

func newRepoCheck(id string, p map[string]any) (eval.Probe, error) {
	repo := eval.StrParam(p, "repo", "")
	file := eval.StrParam(p, "file", "")
	pattern := eval.StrParam(p, "must_match", "")
	if repo == "" || file == "" || pattern == "" {
		return nil, fmt.Errorf("repo-check probe %s: repo, file and must_match are required", id)
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("repo-check probe %s: must_match: %w", id, err)
	}
	return &repoCheckProbe{id: id, repo: repo, file: file, mustMatch: re,
		timeout: time.Duration(eval.IntParam(p, "timeout_s", 20)) * time.Second}, nil
}

func (r *repoCheckProbe) ID() string   { return r.id }
func (r *repoCheckProbe) Kind() string { return "repo-check" }

func (r *repoCheckProbe) Run(ctx context.Context, env *eval.Env) (eval.Result, error) {
	if env.RepoCloneURL == nil {
		return eval.Result{}, fmt.Errorf("repo-check: no RepoCloneURL in env")
	}
	url, err := env.RepoCloneURL(r.repo)
	if err != nil {
		return eval.Result{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	tmp, err := os.MkdirTemp("", "opsim-repocheck-*")
	if err != nil {
		return eval.Result{}, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	// Real shallow clone of the repo the user pushed to — HEAD is what counts.
	cmd := exec.CommandContext(cctx, "git", "clone", "--depth", "1", url, tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		return eval.Result{OK: false, Detail: "clone failed: " + string(out)}, nil
	}
	data, err := os.ReadFile(filepath.Join(tmp, r.file))
	if err != nil {
		return eval.Result{OK: false, Detail: fmt.Sprintf("%s not in repo HEAD", r.file)}, nil
	}
	ok := r.mustMatch.Match(data)
	return eval.Result{OK: ok,
		Detail: fmt.Sprintf("%s in %s HEAD: match(%s)=%v", r.file, r.repo, r.mustMatch, ok)}, nil
}
