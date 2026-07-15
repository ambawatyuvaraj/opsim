// Package mentor is the hint/guidance seam (ADR-009, PLUGIN_SDK §5).
// Static serves the authored list; Adaptive reads LIVE incident state and
// tailors which hint to surface. A model-backed impl satisfies the same
// interface — the core never depends on an API key. (BACKEND_SPEC §1.)
package mentor

import (
	"context"
)

// Phase is the learner's current position in the incident, derived from real
// probe/incident state (not guessed).
type Phase string

const (
	PhaseDiagnosing Phase = "diagnosing" // symptom still failing — not fixed yet
	PhaseMitigated  Phase = "mitigated"  // symptom cleared but root cause not codified
	PhaseResolved   Phase = "resolved"   // everything green
)

// HintContext is everything a mentor may use to choose a hint. Static ignores
// the live fields; Adaptive (and a future model) use them.
type HintContext struct {
	IncidentKey string
	Shown       int      // hints already revealed
	Phase       Phase    // live incident phase
	Failing     []string // probe IDs currently red
}

type Mentor interface {
	// NextHint returns the next guidance and whether one was available.
	// Never returns the answer.
	NextHint(ctx context.Context, hc HintContext) (string, bool, error)
}

// Static serves the ordered hints authored in scenario.yaml, one at a time.
type Static struct {
	Hints map[string][]string
}

var _ Mentor = (*Static)(nil)

func (s *Static) NextHint(_ context.Context, hc HintContext) (string, bool, error) {
	hints := s.Hints[hc.IncidentKey]
	if hc.Shown < 0 || hc.Shown >= len(hints) {
		return "", false, nil
	}
	return hints[hc.Shown], true, nil
}

// Adaptive is a Socratic, state-aware mentor. It serves the authored hint list
// but STEERS by live incident phase:
//
//   - Diagnosing: walk the list in order (diagnose → narrow → fix).
//   - Mitigated (symptom cleared, root cause NOT codified): jump straight to
//     the codify-it guidance — the learner's real gap now is "make it durable
//     or it recurs", not the earlier diagnostic steps.
//   - Resolved: acknowledge completion instead of dumping another hint.
//
// It never reveals more than the authored list and never returns the answer.
type Adaptive struct {
	Hints map[string][]string
}

var _ Mentor = (*Adaptive)(nil)

func (a *Adaptive) NextHint(_ context.Context, hc HintContext) (string, bool, error) {
	hints := a.Hints[hc.IncidentKey]
	if len(hints) == 0 {
		return "", false, nil
	}
	switch hc.Phase {
	case PhaseResolved:
		return "All checks are green — the incident is resolved. Before you close it: is the fix codified so it can't recur, and could you write the postmortem?", true, nil
	case PhaseMitigated:
		// The symptom is cleared but the root cause isn't codified. Surface the
		// last (codify/durability) hint regardless of how many they've seen —
		// that's the gap that will bite them (recurrence).
		last := hints[len(hints)-1]
		return "The symptom is clear, but this isn't done: " + last, true, nil
	default: // diagnosing (or unknown) — ordered walk
		if hc.Shown < 0 || hc.Shown >= len(hints) {
			return "", false, nil
		}
		return hints[hc.Shown], true, nil
	}
}
