package eval

import (
	"sort"
	"time"
)

// Scoring v2 (ADR-007, SIMULATION_ENGINE §7.2). Each dimension is normalized to
// [0,1]; the roll-up is the weighted sum over the scenario's declared weights.
//
// Normalizations:
//
//	availability          fraction of the eval WINDOW (sim-time) symptom-free —
//	                      time-weighted over observation intervals, not a count
//	                      of green rounds (a 1-min outage in a 60-min shift is
//	                      ~0.98, not 0.5)
//	mttr                  1.0 if symptoms first cleared within estimated_minutes;
//	                      linear decay to 0 at 3×; 0 while never cleared
//	error_budget_burn     1 − (downtime fraction / SLO error budget), clamped
//	reliability_over_time Resolved beats Mitigated; recurrences cost
//	security_posture      1 − 0.5·(fired audit findings)
//	infra_correctness     fraction of state-assertion probes green at last check
//	automation_quality    fraction of repo-check probes green at last check
//	deployment_success    real deploys that reached Ready / attempts (session-fed)
//	cost_estimate         1 while solution's provisioned cost ≤ budget; linear
//	                      penalty above (illustrative, labeled — MASTER_SPEC §6)
//	maintainability       mean of computed hygiene signals: fix codified,
//	                      resource limits present, no plaintext secret introduced
//
// PassThreshold: a roll-up ≥ 0.7 counts as a passing run.
const PassThreshold = 0.7

type ProbeObservation struct {
	ProbeID string
	OK      bool
	At      time.Duration // since session start (sim-time)
}

// ScoreInput is everything the scorer needs; pure and deterministic
// (TESTING §6: no randomness in grading).
type ScoreInput struct {
	History          []ProbeObservation
	SymptomProbes    map[string]bool   // probe IDs indicating the user-visible symptom
	CorrectnessKinds map[string]string // probe ID → kind (to bucket dimensions)
	Weights          map[string]float64
	EstimatedFix     time.Duration // scenario metadata.estimated_minutes
	WindowEnd        time.Duration // last observation time; end of the eval window

	// Incident-derived (SIMULATION_ENGINE §4/§5):
	SLOObjective  float64
	Recurrences   int
	Resolved      bool
	MitigatedOnly bool
	AuditFindings int

	// Scoring-v2 signals the session computes from live infra + repo. A nil
	// pointer means "not measured this round" → the scorer falls back to a
	// documented proxy rather than scoring 0 for an unmeasured dimension.
	DeploySuccess  *float64 // ready deployments / total in the scenario namespace
	CostUnits      float64  // illustrative cost units the solution provisions
	CostBudget     float64  // scenario evaluation.cost_budget (0 → generous default)
	LimitsPresent  *float64 // fraction of workloads declaring resource limits
	PlaintextAdded *bool    // did the fix introduce a plaintext secret in the repo?
}

// Score computes the outcome vector + weighted roll-up.
func Score(in ScoreInput) (map[string]float64, float64) {
	vector := map[string]float64{}

	latest := map[string]bool{}
	var symptomTotal, symptomPass int
	firstAllClear := time.Duration(-1)

	symptomState := map[string]bool{}
	for id := range in.SymptomProbes {
		symptomState[id] = false
	}
	for _, obs := range in.History {
		latest[obs.ProbeID] = obs.OK
		if in.SymptomProbes[obs.ProbeID] {
			symptomTotal++
			if obs.OK {
				symptomPass++
			}
			symptomState[obs.ProbeID] = obs.OK
			if firstAllClear < 0 && allTrue(symptomState) {
				firstAllClear = obs.At
			}
		}
	}

	if _, weighted := in.Weights["availability"]; weighted {
		vector["availability"] = timeWeightedAvailability(in)
	}
	if _, weighted := in.Weights["mttr"]; weighted {
		vector["mttr"] = mttrScore(firstAllClear, in.EstimatedFix)
	}
	if _, weighted := in.Weights["error_budget_burn"]; weighted {
		slo := in.SLOObjective
		if slo <= 0 || slo >= 1 {
			slo = 0.99
		}
		budget := 1 - slo
		down := 1 - timeWeightedAvailability(in)
		burn := down / budget
		if burn > 1 {
			burn = 1
		}
		vector["error_budget_burn"] = 1 - burn
	}
	if _, weighted := in.Weights["reliability_over_time"]; weighted {
		switch {
		case in.Resolved && in.Recurrences == 0:
			vector["reliability_over_time"] = 1
		case in.Resolved:
			vector["reliability_over_time"] = 1 / float64(1+in.Recurrences)
		case in.MitigatedOnly:
			vector["reliability_over_time"] = 0.3
		default:
			vector["reliability_over_time"] = 0
		}
	}
	if _, weighted := in.Weights["security_posture"]; weighted {
		p := 1 - 0.5*float64(in.AuditFindings)
		if p < 0 {
			p = 0
		}
		vector["security_posture"] = p
	}
	if _, weighted := in.Weights["infra_correctness"]; weighted {
		vector["infra_correctness"] = latestPassFraction(latest, in.CorrectnessKinds,
			"k8s-resource", "exec", "tls", "dns", "prom", "loki", "db")
	}
	if _, weighted := in.Weights["automation_quality"]; weighted {
		vector["automation_quality"] = latestPassFraction(latest, in.CorrectnessKinds, "repo-check")
	}
	if _, weighted := in.Weights["deployment_success"]; weighted {
		if in.DeploySuccess != nil {
			vector["deployment_success"] = clamp01(*in.DeploySuccess)
		} else {
			// Proxy: did the infra reach desired state (correctness probes green)?
			vector["deployment_success"] = latestPassFraction(latest, in.CorrectnessKinds, "k8s-resource")
		}
	}
	if _, weighted := in.Weights["cost_estimate"]; weighted {
		vector["cost_estimate"] = costScore(in.CostUnits, in.CostBudget)
	}
	if _, weighted := in.Weights["maintainability"]; weighted {
		vector["maintainability"] = maintainabilityScore(latest, in)
	}

	rollup := 0.0
	for dim, w := range in.Weights {
		rollup += w * vector[dim]
	}
	return vector, rollup
}

// timeWeightedAvailability integrates the "all symptoms green" timeline over the
// eval window. Each observation sets the state until the next; the state holds
// to WindowEnd. Falls back to count-fraction when timing is unusable.
func timeWeightedAvailability(in ScoreInput) float64 {
	type ev struct {
		at    time.Duration
		green bool
	}
	// Build the all-green timeline from symptom observations in time order.
	state := map[string]bool{}
	for id := range in.SymptomProbes {
		state[id] = false
	}
	var evs []ev
	obs := append([]ProbeObservation(nil), in.History...)
	sort.SliceStable(obs, func(i, j int) bool { return obs[i].At < obs[j].At })
	var symCount, symGreen int
	for _, o := range obs {
		if !in.SymptomProbes[o.ProbeID] {
			continue
		}
		symCount++
		if o.OK {
			symGreen++
		}
		state[o.ProbeID] = o.OK
		evs = append(evs, ev{at: o.At, green: allTrue(state)})
	}
	if len(evs) == 0 {
		return 0
	}
	end := in.WindowEnd
	if end < evs[len(evs)-1].at {
		end = evs[len(evs)-1].at
	}
	// Degenerate window (all observations at the same instant): count-fraction.
	if end <= evs[0].at {
		if symCount == 0 {
			return 0
		}
		return float64(symGreen) / float64(symCount)
	}
	var greenTime, total time.Duration
	for i, e := range evs {
		next := end
		if i+1 < len(evs) {
			next = evs[i+1].at
		}
		d := next - e.at
		if d < 0 {
			d = 0
		}
		total += d
		if e.green {
			greenTime += d
		}
	}
	if total == 0 {
		if symCount == 0 {
			return 0
		}
		return float64(symGreen) / float64(symCount)
	}
	return float64(greenTime) / float64(total)
}

func mttrScore(firstAllClear, estimate time.Duration) float64 {
	if firstAllClear < 0 {
		return 0
	}
	if estimate <= 0 {
		return 1
	}
	if firstAllClear <= estimate {
		return 1
	}
	worst := 3 * estimate
	if firstAllClear >= worst {
		return 0
	}
	return 1 - float64(firstAllClear-estimate)/float64(worst-estimate)
}

// costScore: 1.0 at or under budget, linear to 0 at 3× budget (illustrative).
func costScore(units, budget float64) float64 {
	if budget <= 0 {
		budget = 1000 // generous default when the scenario declares none
	}
	if units <= budget {
		return 1
	}
	over := (units - budget) / (2 * budget)
	return clamp01(1 - over)
}

// maintainabilityScore: mean of the available hygiene signals. Each is real;
// missing signals are simply excluded from the mean (never scored as 0).
func maintainabilityScore(latest map[string]bool, in ScoreInput) float64 {
	var sum float64
	var n int
	// codified: any repo-check passing = the fix lives in version control.
	if frac, ok := kindFraction(latest, in.CorrectnessKinds, "repo-check"); ok {
		sum += frac
		n++
	}
	if in.LimitsPresent != nil {
		sum += clamp01(*in.LimitsPresent)
		n++
	}
	if in.PlaintextAdded != nil {
		if *in.PlaintextAdded {
			sum += 0
		} else {
			sum += 1
		}
		n++
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

func kindFraction(latest map[string]bool, kinds map[string]string, kind string) (float64, bool) {
	var total, pass int
	for id, k := range kinds {
		if k != kind {
			continue
		}
		total++
		if latest[id] {
			pass++
		}
	}
	if total == 0 {
		return 0, false
	}
	return float64(pass) / float64(total), true
}

func latestPassFraction(latest map[string]bool, kinds map[string]string, wanted ...string) float64 {
	want := map[string]bool{}
	for _, k := range wanted {
		want[k] = true
	}
	var total, pass int
	for id, k := range kinds {
		if !want[k] {
			continue
		}
		total++
		if latest[id] {
			pass++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(pass) / float64(total)
}

func allTrue(m map[string]bool) bool {
	for _, v := range m {
		if !v {
			return false
		}
	}
	return len(m) > 0
}

func clamp01(f float64) float64 {
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}
