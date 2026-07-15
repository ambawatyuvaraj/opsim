package sim

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"time"
)

// Adaptive rates (SIMULATION_ENGINE §2.3, ADR-004).
const (
	RateIncident = 1.0    // ~real-time while an incident is actively worked
	RateOnline   = 60.0   // 1 wall-sec = 1 sim-min at working pace
	RateOffline  = 3600.0 // 1 wall-sec = 1 sim-hour overnight
)

// Event is a planted point in sim-time the scheduler must not skip (§2.4):
// controller thresholds, consequence edges (Phase 3), chaos (Phase 6).
type Event struct {
	At   SimTime
	Kind string
	Key  string
}

// Scheduler drives one session's loop (§2.4): adaptive-rate tick with the
// clamp, fire due events, run every controller once. TickOnce is the
// deterministic test entrypoint (TESTING §2.1).
type Scheduler struct {
	log      *slog.Logger
	world    *World
	interval time.Duration

	mu          sync.Mutex
	controllers []Controller
	pending     []Event // sorted by At; removed once fired

	// Persist is called after each tick with the current clock (sim_clock row).
	Persist func(ctx context.Context, c *Clock) error
	// OnTick streams clock state to the UI (clock.tick frames, BACKEND_SPEC §3).
	OnTick func(sim SimTime, rate float64, state string)
	// OnEvent is called when a planted event fires (→ Redis + WS world.event).
	OnEvent func(ctx context.Context, ev Event)
}

func NewScheduler(log *slog.Logger, w *World, controllers []Controller) *Scheduler {
	s := &Scheduler{log: log, world: w, interval: time.Second, controllers: controllers}
	for _, c := range controllers {
		if p, ok := c.(PlannedEvents); ok {
			for _, at := range p.PlannedAt() {
				s.pending = append(s.pending, Event{At: at, Kind: "controller.threshold", Key: c.Name()})
			}
		}
	}
	sort.Slice(s.pending, func(i, j int) bool { return s.pending[i].At < s.pending[j].At })
	return s
}

// AddEvent plants an additional event (recurrence edges etc., Phase 3).
func (s *Scheduler) AddEvent(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = append(s.pending, ev)
	sort.Slice(s.pending, func(i, j int) bool { return s.pending[i].At < s.pending[j].At })
}

// adaptiveRate implements §2.3 (the clamp is applied in TickOnce via Clock.Tick).
func (s *Scheduler) adaptiveRate() float64 {
	w := s.world
	if w.SlowDuringIncident && w.IncidentActive != nil && w.IncidentActive() &&
		w.UserOnline != nil && w.UserOnline() {
		return RateIncident
	}
	if w.UserOnline != nil && w.UserOnline() {
		return RateOnline
	}
	return RateOffline
}

// TickOnce runs one deterministic scheduler step (§2.4).
func (s *Scheduler) TickOnce(ctx context.Context) error {
	clock := s.world.Clock
	if clock.State() != StatePaused {
		clock.SetRate(s.adaptiveRate())
	}

	// The clamp: never advance past the earliest pending event (§2.3).
	s.mu.Lock()
	var cap SimTime
	hasCap := len(s.pending) > 0
	if hasCap {
		cap = s.pending[0].At
	}
	s.mu.Unlock()

	now, _ := clock.Tick(cap, hasCap)

	// Fire everything due, exactly once, in order.
	s.mu.Lock()
	var due []Event
	for len(s.pending) > 0 && s.pending[0].At <= now {
		due = append(due, s.pending[0])
		s.pending = s.pending[1:]
	}
	s.mu.Unlock()
	for _, ev := range due {
		if s.OnEvent != nil {
			s.OnEvent(ctx, ev)
		}
	}

	// Run every controller once; they gate on sim-time + real state (§3).
	for _, c := range s.controllers {
		if err := c.Reconcile(ctx, s.world); err != nil {
			s.log.Warn("controller reconcile", "controller", c.Name(), "err", err)
		}
	}

	if s.Persist != nil {
		if err := s.Persist(ctx, clock); err != nil {
			s.log.Warn("persist clock", "err", err)
		}
	}
	if s.OnTick != nil {
		s.OnTick(now, clock.Rate(), clock.State())
	}
	return nil
}

// Run drives the loop at reconcileInterval (~1s wall) until ctx ends.
func (s *Scheduler) Run(ctx context.Context) {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.TickOnce(ctx); err != nil {
				s.log.Warn("tick", "err", err)
			}
		}
	}
}
