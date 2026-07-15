package sim

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"
)

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func onlineWorld(clk *Clock) *World {
	return &World{
		SessionID:          "s1",
		Clock:              clk,
		SlowDuringIncident: true,
		UserOnline:         func() bool { return false }, // offline → RateOffline
		IncidentActive:     func() bool { return false },
	}
}

// The clamp (TESTING §2.4): a fast rate must not skip a planted event.
func TestClampNeverSkipsPlantedEvent(t *testing.T) {
	wall := newFakeWall(time.Unix(0, 0))
	clk := NewClock(wall.Now, 42)
	eventAt := SimTime(5 * time.Minute) // planted at t0+5 sim-min

	fired := []Event{}
	s := NewScheduler(testLogger(), onlineWorld(clk), nil)
	s.AddEvent(Event{At: eventAt, Kind: "test", Key: "planted"})
	s.OnEvent = func(_ context.Context, ev Event) { fired = append(fired, ev) }

	// Offline rate 3600: 10 wall-seconds would be 10 sim-hours — way past the event.
	wall.Advance(10 * time.Second)
	if err := s.TickOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if clk.Now() != eventAt {
		t.Fatalf("clock = %v, want exactly the event time %v (clamped)", clk.Now(), eventAt)
	}
	if len(fired) != 1 || fired[0].Key != "planted" {
		t.Fatalf("fired = %v, want exactly the planted event once", fired)
	}

	// Next tick continues past it; the event never fires again.
	wall.Advance(1 * time.Second)
	_ = s.TickOnce(context.Background())
	if clk.Now() <= eventAt {
		t.Fatalf("clock stuck at %v", clk.Now())
	}
	if len(fired) != 1 {
		t.Fatalf("event fired %d times, want 1", len(fired))
	}
}

func TestAdaptiveRate(t *testing.T) {
	wall := newFakeWall(time.Unix(0, 0))
	clk := NewClock(wall.Now, 1)
	online, incident := false, false
	w := &World{
		Clock: clk, SlowDuringIncident: true,
		UserOnline:     func() bool { return online },
		IncidentActive: func() bool { return incident },
	}
	s := NewScheduler(testLogger(), w, nil)

	if got := s.adaptiveRate(); got != RateOffline {
		t.Errorf("offline rate = %v, want %v", got, RateOffline)
	}
	online = true
	if got := s.adaptiveRate(); got != RateOnline {
		t.Errorf("online rate = %v, want %v", got, RateOnline)
	}
	incident = true
	if got := s.adaptiveRate(); got != RateIncident {
		t.Errorf("incident rate = %v, want %v", got, RateIncident)
	}
}

func TestPauseFreezesSimTime(t *testing.T) {
	wall := newFakeWall(time.Unix(0, 0))
	clk := NewClock(wall.Now, 1)
	s := NewScheduler(testLogger(), onlineWorld(clk), nil)

	wall.Advance(time.Second)
	_ = s.TickOnce(context.Background())
	before := clk.Now()

	clk.Pause()
	wall.Advance(time.Hour)
	_ = s.TickOnce(context.Background())
	if clk.Now() != before {
		t.Fatalf("paused clock advanced: %v → %v", before, clk.Now())
	}

	clk.Resume()
	wall.Advance(time.Second)
	_ = s.TickOnce(context.Background())
	if clk.Now() <= before {
		t.Fatal("clock did not resume")
	}
}

func TestClockRestoreNeverRegresses(t *testing.T) {
	wall := newFakeWall(time.Unix(100, 0))
	clk := NewClock(wall.Now, 1)
	clk.Restore(SimTime(9*time.Hour), 60, StateRunning)
	if clk.Now() != SimTime(9*time.Hour) {
		t.Fatalf("restored sim = %v", clk.Now())
	}
	// Tick after restore continues forward from the persisted point.
	wall.Advance(time.Second)
	now, _ := clk.Tick(0, false)
	if now < SimTime(9*time.Hour) {
		t.Fatalf("sim regressed after restore: %v", now)
	}
}
