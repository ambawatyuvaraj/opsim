// Package sim is layer 4: the logical clock, scheduler, controllers and (from
// Phase 3) incidents + the consequence graph (SIMULATION_ENGINE.md). Nothing
// here fakes a symptom — controllers mutate REAL infra via the InfraProvider
// when sim-time crosses thresholds (ADR-001).
package sim

import (
	"sync"
	"time"
)

// SimTime is logical time: nanoseconds since scenario t0 (SIMULATION_ENGINE
// §2.1). Stored as bigint in Postgres; never a wall timestamp.
type SimTime int64

func (t SimTime) Duration() time.Duration { return time.Duration(t) }

// Clock advances logical time in discrete scheduler ticks (§2.4). Sim-time is
// defined at ticks: Now() returns the value set by the last Advance. The wall
// clock is injectable so tests drive time deterministically (BACKEND_SPEC §6,
// TESTING §2.1).
type Clock struct {
	mu      sync.Mutex
	nowWall func() time.Time

	simNow   SimTime
	lastWall time.Time
	rate     float64 // sim-seconds per wall-second (ADR-004)
	state    string  // running | paused
	seed     int64
}

func NewClock(nowWall func() time.Time, seed int64) *Clock {
	return &Clock{
		nowWall:  nowWall,
		lastWall: nowWall(),
		rate:     1.0,
		state:    StateRunning,
		seed:     seed,
	}
}

const (
	StateRunning = "running"
	StatePaused  = "paused"
)

func (c *Clock) Now() SimTime {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.simNow
}

func (c *Clock) Seed() int64 { return c.seed }

func (c *Clock) Rate() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rate
}

func (c *Clock) State() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// SetRate applies a new adaptive rate (§2.3). It does NOT re-pin the wall
// anchor — Tick owns the anchor; re-pinning here would silently discard the
// wall time elapsed since the previous tick. The new rate applies to the whole
// inter-tick interval (≤1s wall), an acceptable approximation.
func (c *Clock) SetRate(r float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rate = r
}

// Pause freezes sim-time; Resume re-pins the anchor so time never jumps (§2.1).
func (c *Clock) Pause() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state = StatePaused
}

func (c *Clock) Resume() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastWall = c.nowWall()
	c.state = StateRunning
}

// Tick advances sim-time by wall-elapsed × rate, capped so it never passes
// `cap` (the clamp input, §2.3). Returns the new sim-time and whether the cap
// was hit. No-op while paused. Sim-time never regresses (§2.2).
func (c *Clock) Tick(cap SimTime, hasCap bool) (SimTime, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.nowWall()
	if c.state == StatePaused {
		c.lastWall = now
		return c.simNow, false
	}
	elapsed := now.Sub(c.lastWall)
	c.lastWall = now
	if elapsed < 0 {
		elapsed = 0
	}
	next := c.simNow + SimTime(float64(elapsed)*c.rate)
	capped := false
	if hasCap && next > cap {
		next = cap
		capped = true
	}
	if next < c.simNow {
		next = c.simNow
	}
	c.simNow = next
	return c.simNow, capped
}

// Restore rebuilds the clock from persisted state on api start (§2.2):
// keep simAnchor, re-pin wallAnchor = now.
func (c *Clock) Restore(simNow SimTime, rate float64, state string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.simNow = simNow
	c.rate = rate
	c.state = state
	c.lastWall = c.nowWall()
}
