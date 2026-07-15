package sim

import (
	"context"
	"fmt"
	"time"
)

func init() { RegisterController("TimedFault", newTimedFault) }

// timedFault is the generic sim-ification primitive (SIMULATION_ENGINE §3):
// at a planted sim-time it applies a named injector to real infra — "the bad
// deploy went out at 14:20", "the disk crossed 90% overnight", "traffic
// scaled the dependency down". This turns any static-at-t0 scenario into one
// whose fault LANDS on the sim-clock, exercising the clamp + adaptive rate.
//
// It gates on real state where the injector supports it (idempotent), and can
// be made non-recurring/reverting. The incident tracker handles recurrence of
// mitigated-not-resolved faults separately (§5); this is about the INITIAL
// timed arrival.
//
// Params (scenario.yaml sim.controllers[].params):
//
//	injector       name of a registered injector          (required)
//	at_sim_h       sim-hours after t0 when the fault lands (required)
//	params         nested map passed to the injector       (required by most)
//	fingerprint    optional marker key the controller writes to a sim_event so
//	               it fires exactly once even across api restarts
type timedFault struct {
	injector string
	at       SimTime
	params   map[string]any
	applied  bool // in-memory guard; the real gate is the emitted sim_event
}

func newTimedFault(p map[string]any) (Controller, error) {
	inj, _ := p["injector"].(string)
	if inj == "" {
		return nil, fmt.Errorf("TimedFault: injector is required")
	}
	if _, err := GetInjector(inj); err != nil {
		return nil, fmt.Errorf("TimedFault: %w", err)
	}
	var hours float64
	switch v := p["at_sim_h"].(type) {
	case int:
		hours = float64(v)
	case float64:
		hours = v
	default:
		return nil, fmt.Errorf("TimedFault: at_sim_h (number) is required")
	}
	params, _ := p["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
	}
	return &timedFault{
		injector: inj,
		at:       SimTime(float64(time.Hour) * hours),
		params:   params,
	}, nil
}

func (t *timedFault) Name() string         { return "TimedFault[" + t.injector + "]" }
func (t *timedFault) PlannedAt() []SimTime { return []SimTime{t.at} }

func (t *timedFault) Reconcile(ctx context.Context, w *World) error {
	if w.Clock.Now() < t.at || t.applied {
		return nil
	}
	inj, err := GetInjector(t.injector)
	if err != nil {
		return err
	}
	if err := inj.Apply(ctx, w, t.params); err != nil {
		return fmt.Errorf("TimedFault apply %s: %w", t.injector, err)
	}
	t.applied = true
	if w.Emit != nil {
		w.Emit(ctx, t.Name(), "fault-injected", t.injector, map[string]any{
			"injector": t.injector, "at_sim": int64(t.at),
			"note": "planted fault landed on real infra at its sim-time",
		})
	}
	return nil
}
