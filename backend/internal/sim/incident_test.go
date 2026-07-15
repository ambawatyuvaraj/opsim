package sim

import "testing"

func step(t *testing.T, cur IncidentState, in IncidentInput, want IncidentState) IncidentState {
	t.Helper()
	got := Next(cur, in)
	if got != want {
		t.Fatalf("Next(%s, %+v) = %s, want %s", cur, in, got, want)
	}
	return got
}

// The §8 lazy path: symptom masked, cause remains, it comes back.
func TestIncidentLazyFixRecurs(t *testing.T) {
	s := Dormant
	s = step(t, s, IncidentInput{SymptomsPass: false}, Triggered)                  // fault lands
	s = step(t, s, IncidentInput{SymptomsPass: false, UserOnline: true}, Detected) // user shows up
	s = step(t, s, IncidentInput{SymptomsPass: false, UserOnline: true}, Investigating)
	s = step(t, s, IncidentInput{SymptomsPass: true, RootPass: false, UserOnline: true}, Mitigated) // pod deleted
	s = step(t, s, IncidentInput{SymptomsPass: false, UserOnline: true}, Recurred)                  // it's back
	s = step(t, s, IncidentInput{SymptomsPass: false, UserOnline: true}, Triggered)                 // live again
	_ = s
}

// The §8 real path: cause addressed → Resolved, stays resolved.
func TestIncidentRealFixResolves(t *testing.T) {
	s := Investigating
	s = step(t, s, IncidentInput{SymptomsPass: true, RootPass: true}, Resolved)
	s = step(t, s, IncidentInput{SymptomsPass: true, RootPass: true}, Resolved)
	_ = s
}

// Mitigated + late codification = Resolved without recurrence (§4.3).
func TestIncidentLateCodification(t *testing.T) {
	s := Mitigated
	s = step(t, s, IncidentInput{SymptomsPass: true, RootPass: true}, Resolved)
	_ = s
}

func TestDormantStaysDormantWhileHealthy(t *testing.T) {
	step(t, Dormant, IncidentInput{SymptomsPass: true, RootPass: false}, Dormant)
}

func TestWorkedStates(t *testing.T) {
	for st, want := range map[IncidentState]bool{
		Dormant: false, Triggered: true, Detected: true, Investigating: true,
		Mitigated: false, Resolved: false, Recurred: true,
	} {
		if st.Worked() != want {
			t.Errorf("%s.Worked() = %v, want %v", st, st.Worked(), want)
		}
	}
}
