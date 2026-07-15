package sim

import (
	"sync"
	"time"
)

// fakeWall is the controllable wall-clock for tests (TESTING §2.1).
type fakeWall struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeWall(t0 time.Time) *fakeWall { return &fakeWall{now: t0} }

func (f *fakeWall) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeWall) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}
