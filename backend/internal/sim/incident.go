package sim

// Incident state machine (SIMULATION_ENGINE §4): pure transition logic, driven
// each evaluation round by REAL probe outcomes. Symptom vs root-cause is the
// key mechanic (§4.3): symptoms gone + cause unaddressed = Mitigated, and
// Mitigated things come back.

type IncidentState string

const (
	Dormant       IncidentState = "dormant"
	Triggered     IncidentState = "triggered"
	Detected      IncidentState = "detected"
	Investigating IncidentState = "investigating"
	Mitigated     IncidentState = "mitigated"
	Resolved      IncidentState = "resolved"
	Recurred      IncidentState = "recurred"
)

// Worked reports whether the state counts as "actively being worked" for the
// adaptive clock (§2.3).
func (s IncidentState) Worked() bool {
	return s == Detected || s == Investigating || s == Recurred || s == Triggered
}

type IncidentInput struct {
	SymptomsPass bool // ALL symptom probes pass (real observations)
	RootPass     bool // ALL root-cause probes pass
	UserOnline   bool
}

// Next computes one transition step. It is called once per evaluation round;
// multi-step progressions (e.g. Recurred→Triggered) settle over rounds.
func Next(cur IncidentState, in IncidentInput) IncidentState {
	switch cur {
	case Dormant:
		if !in.SymptomsPass {
			return Triggered // the fault is REALLY live (observed, not scripted)
		}
		return Dormant
	case Triggered:
		if in.SymptomsPass {
			return resolveOrMitigate(in)
		}
		if in.UserOnline {
			return Detected
		}
		return Triggered
	case Detected:
		if in.SymptomsPass {
			return resolveOrMitigate(in)
		}
		return Investigating
	case Investigating:
		if in.SymptomsPass {
			return resolveOrMitigate(in)
		}
		return Investigating
	case Mitigated:
		if !in.SymptomsPass {
			return Recurred // it came back — really
		}
		if in.RootPass {
			return Resolved // late codification still counts (§4.3)
		}
		return Mitigated
	case Resolved:
		if !in.SymptomsPass {
			return Recurred
		}
		return Resolved
	case Recurred:
		// One observable round in Recurred, then it is a live incident again.
		if in.SymptomsPass {
			return resolveOrMitigate(in)
		}
		return Triggered
	}
	return cur
}

func resolveOrMitigate(in IncidentInput) IncidentState {
	if in.RootPass {
		return Resolved
	}
	return Mitigated
}
