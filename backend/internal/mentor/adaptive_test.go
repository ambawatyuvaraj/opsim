package mentor

import (
	"context"
	"strings"
	"testing"
)

func TestAdaptiveDiagnosingWalksList(t *testing.T) {
	a := &Adaptive{Hints: map[string][]string{"inc": {"first", "second", "codify it"}}}
	h, ok, _ := a.NextHint(context.Background(), HintContext{IncidentKey: "inc", Shown: 0, Phase: PhaseDiagnosing})
	if !ok || h != "first" {
		t.Fatalf("diagnosing shown=0 => %q, want 'first'", h)
	}
}

func TestAdaptiveMitigatedJumpsToCodify(t *testing.T) {
	a := &Adaptive{Hints: map[string][]string{"inc": {"first", "second", "commit it to the repo"}}}
	h, ok, _ := a.NextHint(context.Background(), HintContext{IncidentKey: "inc", Shown: 0, Phase: PhaseMitigated})
	if !ok || !strings.Contains(h, "commit it to the repo") {
		t.Fatalf("mitigated => %q, want the codify hint", h)
	}
}

func TestAdaptiveResolvedAcknowledges(t *testing.T) {
	a := &Adaptive{Hints: map[string][]string{"inc": {"first"}}}
	h, ok, _ := a.NextHint(context.Background(), HintContext{IncidentKey: "inc", Phase: PhaseResolved})
	if !ok || !strings.Contains(strings.ToLower(h), "resolved") {
		t.Fatalf("resolved => %q", h)
	}
}
