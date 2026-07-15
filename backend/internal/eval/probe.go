// Package eval owns probes and the outcome-vector scorer (ADR-007,
// SIMULATION_ENGINE §7). Probes execute REAL checks against real infra —
// an http probe really requests the service, a k8s probe really reads the
// resource. Nothing here may synthesize a result.
package eval

import (
	"context"
	"fmt"
	"sort"
	"time"

	"opsim.dev/opsim/backend/internal/infra"
)

// Env is what probes need to reach real infra. (The full sim.World arrives in
// Phase 2; probes depend only on this narrow surface so they survive that move.)
type Env struct {
	Provider infra.InfraProvider
	Cluster  infra.ClusterRef
	// Jump is the session's bastion container name — exec probes with
	// target:"jump" run there (terraform/aws-cli live in the jump box).
	Jump string
	// RepoCloneURL returns an authenticated clone URL for a seeded repo
	// (platform-side only; used by repo-check — SIMULATION_ENGINE §7.4).
	RepoCloneURL func(repo string) (string, error)
}

type Result struct {
	OK            bool
	Value         float64
	Detail        string
	ObservedAtSim int64
}

type Probe interface {
	ID() string
	Kind() string
	Run(ctx context.Context, env *Env) (Result, error)
}

// Factory builds a probe from its scenario params (PLUGIN_SDK §4).
type Factory func(id string, params map[string]any) (Probe, error)

var registry = map[string]Factory{}

func Register(kind string, f Factory) { registry[kind] = f }

// RegisteredKinds lists implemented probe kinds — the scenario validator is
// wired from this at boot so validation can never drift from reality
// (PLUGIN_SDK §6 fail-fast).
func RegisteredKinds() []string {
	kinds := make([]string, 0, len(registry))
	for k := range registry {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	return kinds
}

// New instantiates a probe by kind. Unknown kinds were already rejected at
// scenario load; this is the second line of defense.
func New(id, kind string, params map[string]any) (Probe, error) {
	f, ok := registry[kind]
	if !ok {
		return nil, fmt.Errorf("eval: unknown probe kind %q", kind)
	}
	return f(id, params)
}

// RunWithRetries applies the shared retry/timeout contract (TESTING §3): honor
// ctx, retry `retries` times spaced by `interval`, never hang, never flake on
// a single jittery observation.
func RunWithRetries(ctx context.Context, retries int, timeout time.Duration,
	attempt func(context.Context) (Result, error)) (Result, error) {
	if retries < 1 {
		retries = 1
	}
	var last Result
	var lastErr error
	for i := 0; i < retries; i++ {
		actx, cancel := context.WithTimeout(ctx, timeout)
		last, lastErr = attempt(actx)
		cancel()
		if lastErr == nil && last.OK {
			return last, nil
		}
		select {
		case <-ctx.Done():
			return last, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	if lastErr != nil {
		return Result{OK: false, Detail: lastErr.Error()}, nil // a failing check is a result, not an engine error
	}
	return last, nil
}

// helpers shared by probe param parsing

func StrParam(p map[string]any, key, def string) string {
	if v, ok := p[key].(string); ok && v != "" {
		return v
	}
	return def
}

func IntParam(p map[string]any, key string, def int) int {
	switch v := p[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return def
}

func BoolParam(p map[string]any, key string, def bool) bool {
	if v, ok := p[key].(bool); ok {
		return v
	}
	return def
}
