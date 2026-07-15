package eval

import (
	"testing"
	"time"
)

func obs(id string, ok bool, at time.Duration) ProbeObservation {
	return ProbeObservation{ProbeID: id, OK: ok, At: at}
}

func input(history []ProbeObservation) ScoreInput {
	return ScoreInput{
		History:       history,
		SymptomProbes: map[string]bool{"http": true, "ready": true},
		CorrectnessKinds: map[string]string{
			"http": "http", "ready": "k8s-resource", "repo": "repo-check",
		},
		Weights: map[string]float64{
			"availability": 0.5, "mttr": 0.2, "infra_correctness": 0.2, "automation_quality": 0.1,
		},
		EstimatedFix: 25 * time.Minute,
	}
}

func TestScoreAllBrokenIsZero(t *testing.T) {
	vec, rollup := Score(input([]ProbeObservation{
		obs("http", false, time.Minute), obs("ready", false, time.Minute),
		obs("repo", false, time.Minute),
	}))
	if rollup != 0 {
		t.Fatalf("rollup = %v, want 0 (vector %v)", rollup, vec)
	}
}

func TestScoreFixedRunPasses(t *testing.T) {
	// Broken for one observation round, fixed at 10min, stays green.
	h := []ProbeObservation{
		obs("http", false, 1*time.Minute), obs("ready", false, 1*time.Minute), obs("repo", false, 1*time.Minute),
		obs("http", true, 10*time.Minute), obs("ready", true, 10*time.Minute), obs("repo", true, 10*time.Minute),
		obs("http", true, 20*time.Minute), obs("ready", true, 20*time.Minute), obs("repo", true, 20*time.Minute),
	}
	vec, rollup := Score(input(h))
	if vec["mttr"] != 1.0 {
		t.Errorf("mttr = %v, want 1.0 (fixed within estimate)", vec["mttr"])
	}
	if vec["automation_quality"] != 1.0 || vec["infra_correctness"] != 1.0 {
		t.Errorf("correctness dims = %v", vec)
	}
	// v2 is TIME-weighted: broken [1m,10m], green [10m,20m] → 10/(10+9) ≈ 0.526.
	// (The old count-fraction gave 4/6 = 0.667; time-weighting is the point of v2.)
	if got := vec["availability"]; got < 0.52 || got > 0.53 {
		t.Errorf("availability = %v, want ≈0.526 (time-weighted)", got)
	}
	if rollup < PassThreshold {
		t.Errorf("rollup = %v, want >= %v", rollup, PassThreshold)
	}
}

func TestScoreLiveFixWithoutCommitScoresLower(t *testing.T) {
	// Symptom cleared but repo-check still failing (hot-patch, not codified).
	h := []ProbeObservation{
		obs("http", true, 5*time.Minute), obs("ready", true, 5*time.Minute),
		obs("repo", false, 5*time.Minute),
	}
	vec, _ := Score(input(h))
	if vec["automation_quality"] != 0 {
		t.Errorf("automation_quality = %v, want 0 for uncommitted fix", vec["automation_quality"])
	}
}

func TestMTTRDecay(t *testing.T) {
	est := 10 * time.Minute
	cases := []struct {
		clear time.Duration
		want  float64
	}{
		{5 * time.Minute, 1}, {10 * time.Minute, 1}, {30 * time.Minute, 0}, {-1, 0},
	}
	for _, c := range cases {
		if got := mttrScore(c.clear, est); got != c.want {
			t.Errorf("mttrScore(%v) = %v, want %v", c.clear, got, c.want)
		}
	}
	if mid := mttrScore(20*time.Minute, est); mid <= 0 || mid >= 1 {
		t.Errorf("mttrScore(2x estimate) = %v, want strictly between 0 and 1", mid)
	}
}

// SIMULATION_ENGINE §8: the lazy path scores measurably worse than the real
// path on reliability_over_time and error_budget_burn.
func TestLazyVsRealFixVectorDifference(t *testing.T) {
	weights := map[string]float64{
		"availability": 0.2, "mttr": 0.1, "error_budget_burn": 0.15,
		"reliability_over_time": 0.25, "infra_correctness": 0.1, "automation_quality": 0.2,
	}
	base := ScoreInput{
		History: []ProbeObservation{
			obs("http", false, 1*time.Minute), obs("http", true, 5*time.Minute),
			obs("ready", true, 5*time.Minute), obs("repo", true, 5*time.Minute),
		},
		SymptomProbes:    map[string]bool{"http": true},
		CorrectnessKinds: map[string]string{"http": "http", "ready": "k8s-resource", "repo": "repo-check"},
		Weights:          weights,
		EstimatedFix:     25 * time.Minute,
	}

	lazy := base
	lazy.MitigatedOnly, lazy.Resolved, lazy.Recurrences = true, false, 2
	lazy.History = append([]ProbeObservation{}, base.History...)
	lazy.History[2] = obs("ready", true, 5*time.Minute)
	lazy.History[3] = obs("repo", false, 5*time.Minute) // never codified
	lazyVec, lazyRoll := Score(lazy)

	real := base
	real.Resolved, real.Recurrences = true, 0
	realVec, realRoll := Score(real)

	if lazyVec["reliability_over_time"] >= realVec["reliability_over_time"] {
		t.Errorf("lazy reliability %v should be < real %v",
			lazyVec["reliability_over_time"], realVec["reliability_over_time"])
	}
	if lazyRoll >= realRoll {
		t.Errorf("lazy roll-up %v should be < real %v", lazyRoll, realRoll)
	}
	if realVec["reliability_over_time"] != 1 {
		t.Errorf("real reliability = %v, want 1", realVec["reliability_over_time"])
	}
	if lazyVec["reliability_over_time"] != 0.3 {
		t.Errorf("lazy (mitigated-only) reliability = %v, want 0.3", lazyVec["reliability_over_time"])
	}
}

func TestErrorBudgetBurn(t *testing.T) {
	in := ScoreInput{
		History: []ProbeObservation{
			obs("http", false, time.Minute), obs("http", true, 2*time.Minute),
			obs("http", true, 3*time.Minute), obs("http", true, 4*time.Minute),
		},
		SymptomProbes: map[string]bool{"http": true},
		Weights:       map[string]float64{"error_budget_burn": 1},
		SLOObjective:  0.99,
	}
	vec, _ := Score(in)
	// 25% downtime vs 1% budget → fully burned.
	if vec["error_budget_burn"] != 0 {
		t.Errorf("burn score = %v, want 0 (budget exhausted)", vec["error_budget_burn"])
	}
}

func ptrF(f float64) *float64 { return &f }
func ptrB(b bool) *bool       { return &b }

func TestTimeWeightedAvailabilityShortOutage(t *testing.T) {
	in := ScoreInput{
		History: []ProbeObservation{
			obs("http", false, 0),
			obs("http", true, 1*time.Minute),
		},
		SymptomProbes: map[string]bool{"http": true},
		Weights:       map[string]float64{"availability": 1},
		WindowEnd:     60 * time.Minute,
	}
	vec, _ := Score(in)
	if a := vec["availability"]; a < 0.97 || a > 0.99 {
		t.Errorf("availability = %v, want ≈0.983 (1m down in 60m)", a)
	}
}

func TestDeploymentSuccessComputed(t *testing.T) {
	in := ScoreInput{
		History:          []ProbeObservation{obs("ready", true, time.Minute)},
		CorrectnessKinds: map[string]string{"ready": "k8s-resource"},
		Weights:          map[string]float64{"deployment_success": 1},
		DeploySuccess:    ptrF(0.5),
	}
	vec, _ := Score(in)
	if vec["deployment_success"] != 0.5 {
		t.Errorf("deployment_success = %v, want 0.5 (session-fed)", vec["deployment_success"])
	}
}

// The session-fed path is covered above; this proves the PROXY path
// discriminates — a deploy that never reached desired state (k8s-resource red)
// scores low, a healthy one scores high, with no session-fed override.
func TestDeploymentSuccessProxyDiscriminates(t *testing.T) {
	base := ScoreInput{
		CorrectnessKinds: map[string]string{"ready": "k8s-resource"},
		Weights:          map[string]float64{"deployment_success": 1},
	}
	broken := base
	broken.History = []ProbeObservation{obs("ready", false, time.Minute)}
	good := base
	good.History = []ProbeObservation{obs("ready", true, time.Minute)}
	bv, _ := Score(broken)
	gv, _ := Score(good)
	if bv["deployment_success"] >= gv["deployment_success"] {
		t.Errorf("broken deploy %v should be < healthy %v",
			bv["deployment_success"], gv["deployment_success"])
	}
	if gv["deployment_success"] != 1 || bv["deployment_success"] != 0 {
		t.Errorf("proxy deployment_success = broken:%v good:%v, want 0 and 1",
			bv["deployment_success"], gv["deployment_success"])
	}
}

// security_posture drops as insecure-remediation audit findings fire. A clean
// fix (no findings) scores 1.0; two findings halve twice to 0.
func TestSecurityPostureDiscriminates(t *testing.T) {
	base := ScoreInput{Weights: map[string]float64{"security_posture": 1}}
	clean := base
	if v, _ := Score(clean); v["security_posture"] != 1 {
		t.Errorf("clean posture = %v, want 1", v["security_posture"])
	}
	one := base
	one.AuditFindings = 1
	if v, _ := Score(one); v["security_posture"] != 0.5 {
		t.Errorf("1 finding = %v, want 0.5", v["security_posture"])
	}
	many := base
	many.AuditFindings = 3
	if v, _ := Score(many); v["security_posture"] != 0 {
		t.Errorf("3 findings = %v, want 0 (clamped)", v["security_posture"])
	}
}

func TestCostEstimate(t *testing.T) {
	base := ScoreInput{Weights: map[string]float64{"cost_estimate": 1}, CostBudget: 1000}
	under := base
	under.CostUnits = 800
	if v, _ := Score(under); v["cost_estimate"] != 1 {
		t.Errorf("under budget = %v, want 1", v["cost_estimate"])
	}
	over := base
	over.CostUnits = 3000
	if v, _ := Score(over); v["cost_estimate"] != 0 {
		t.Errorf("2x over budget = %v, want 0", v["cost_estimate"])
	}
}

func TestMaintainabilityMeanOfSignals(t *testing.T) {
	in := ScoreInput{
		History:          []ProbeObservation{obs("repo", true, time.Minute)},
		CorrectnessKinds: map[string]string{"repo": "repo-check"},
		Weights:          map[string]float64{"maintainability": 1},
		LimitsPresent:    ptrF(1.0),
		PlaintextAdded:   ptrB(false),
	}
	if v, _ := Score(in); v["maintainability"] != 1 {
		t.Errorf("maintainability = %v, want 1", v["maintainability"])
	}
	in.PlaintextAdded = ptrB(true)
	if v, _ := Score(in); v["maintainability"] > 0.7 {
		t.Errorf("maintainability with plaintext = %v, want ≈0.67", v["maintainability"])
	}
}

// Negative/discrimination tests: a lazy or wrong fix MUST score materially lower
// than a proper one (the outcome vector is only meaningful if it distinguishes).

func TestMitigateOnlyScoresLowerThanResolved(t *testing.T) {
	base := ScoreInput{
		History:          []ProbeObservation{obs("sym", true, time.Minute), obs("repo", false, time.Minute)},
		SymptomProbes:    map[string]bool{"sym": true},
		CorrectnessKinds: map[string]string{"sym": "http", "repo": "repo-check"},
		Weights:          map[string]float64{"reliability_over_time": 0.5, "automation_quality": 0.5},
		EstimatedFix:     10 * time.Minute,
	}
	// Lazy: symptom cleared, root cause NOT codified (repo-check red), mitigated.
	lazy := base
	lazy.MitigatedOnly = true
	lazyVec, lazyRoll := Score(lazy)

	// Proper: resolved, repo-check green.
	proper := base
	proper.Resolved = true
	proper.History = []ProbeObservation{obs("sym", true, time.Minute), obs("repo", true, time.Minute)}
	properVec, properRoll := Score(proper)

	if lazyVec["automation_quality"] != 0 {
		t.Errorf("lazy automation_quality = %v, want 0 (fix not codified)", lazyVec["automation_quality"])
	}
	if properVec["automation_quality"] != 1 {
		t.Errorf("proper automation_quality = %v, want 1", properVec["automation_quality"])
	}
	if lazyVec["reliability_over_time"] >= properVec["reliability_over_time"] {
		t.Errorf("mitigate-only reliability (%v) should be < resolved (%v)",
			lazyVec["reliability_over_time"], properVec["reliability_over_time"])
	}
	if lazyRoll >= properRoll {
		t.Errorf("lazy roll-up (%.2f) must be < proper roll-up (%.2f)", lazyRoll, properRoll)
	}
	if lazyRoll >= PassThreshold {
		t.Errorf("lazy fix roll-up %.2f should NOT pass (>= %.2f)", lazyRoll, PassThreshold)
	}
}

func TestRecurrenceDragsReliability(t *testing.T) {
	in := ScoreInput{
		Weights:     map[string]float64{"reliability_over_time": 1},
		Resolved:    true,
		Recurrences: 2, // it came back twice before finally sticking
	}
	vec, _ := Score(in)
	if vec["reliability_over_time"] >= 1 {
		t.Errorf("2 recurrences should drag reliability below 1, got %v", vec["reliability_over_time"])
	}
}
