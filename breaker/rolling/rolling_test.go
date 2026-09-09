package rolling_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/loaapp/ice/breaker/rolling"
)

// fakeClock returns a controllable time source for tests. Exposing just a
// function makes the monitor's clock injection trivial.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock(start time.Time) *fakeClock { return &fakeClock{now: start} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// baseConfig returns a standard config used by most tests. Tests override
// just the fields they care about.
func baseConfig(clock *fakeClock) rolling.Config {
	return rolling.Config{
		Window:         1 * time.Second,
		BucketCount:    10, // 100ms buckets
		MinRequests:    4,
		FailureRate:    0.5,
		Cooldown:       500 * time.Millisecond,
		CooldownJitter: 0, // disable jitter for deterministic tests
		HalfOpenMax:    2,
		HalfOpenNeeded: 2,
		Now:            clock.Now,
	}
}

func TestClosedAllowsEverything(t *testing.T) {
	clock := newClock(time.Unix(0, 0))
	m, err := rolling.New(baseConfig(clock))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for i := 0; i < 100; i++ {
		if !m.Allow() {
			t.Fatalf("iteration %d: Allow() = false, want true (breaker starts Closed)", i)
		}
		m.ReportSuccess()
	}
}

func TestTripsWhenFailureRateAndMinRequestsMet(t *testing.T) {
	clock := newClock(time.Unix(0, 0))
	m, err := rolling.New(baseConfig(clock)) // min 4, rate 0.5
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// 2 successes, 2 failures: 50% rate, 4 samples → should trip on the
	// last failure.
	for i := 0; i < 2; i++ {
		if !m.Allow() {
			t.Fatal("Allow() = false, want true while Closed")
		}
		m.ReportSuccess()
	}
	for i := 0; i < 2; i++ {
		if !m.Allow() {
			t.Fatal("Allow() = false, want true while Closed")
		}
		m.ReportFailure(errors.New("boom"))
	}

	if m.Allow() {
		t.Errorf("Allow() = true after trip condition met, want false")
	}
}

func TestDoesNotTripBelowMinRequests(t *testing.T) {
	clock := newClock(time.Unix(0, 0))
	cfg := baseConfig(clock)
	cfg.MinRequests = 10
	m, err := rolling.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// 3 failures, 0 successes: 100% rate but only 3 samples — must not trip.
	for i := 0; i < 3; i++ {
		if !m.Allow() {
			t.Fatal("Allow() = false, want true below MinRequests")
		}
		m.ReportFailure(errors.New("boom"))
	}
	if !m.Allow() {
		t.Errorf("Allow() = false after 3 failures (below MinRequests=10), want true")
	}
}

func TestOpenDeniesUntilCooldownElapses(t *testing.T) {
	clock := newClock(time.Unix(0, 0))
	m, err := rolling.New(baseConfig(clock))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Trip it.
	for i := 0; i < 4; i++ {
		m.Allow()
		m.ReportFailure(errors.New("boom"))
	}
	if m.Allow() {
		t.Fatal("Allow() = true after trip, want false")
	}

	// Before cooldown elapses — still denies.
	clock.Advance(499 * time.Millisecond)
	if m.Allow() {
		t.Errorf("Allow() = true before cooldown elapsed, want false")
	}

	// After cooldown elapses — transitions to HalfOpen and allows a probe.
	clock.Advance(2 * time.Millisecond)
	if !m.Allow() {
		t.Errorf("Allow() = false after cooldown elapsed, want true (first probe)")
	}
}

func TestHalfOpenBudgetLimitsConcurrentProbes(t *testing.T) {
	clock := newClock(time.Unix(0, 0))
	cfg := baseConfig(clock)
	cfg.HalfOpenMax = 2
	m, err := rolling.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Trip, then wait out cooldown.
	for i := 0; i < 4; i++ {
		m.Allow()
		m.ReportFailure(errors.New("boom"))
	}
	clock.Advance(cfg.Cooldown + time.Millisecond)

	// First two probes allowed.
	if !m.Allow() {
		t.Fatal("Allow() = false on first probe, want true")
	}
	if !m.Allow() {
		t.Fatal("Allow() = false on second probe, want true")
	}
	// Budget exhausted — third is denied.
	if m.Allow() {
		t.Errorf("Allow() = true on third probe, want false (HalfOpenMax=2)")
	}
}

func TestHalfOpenClosesAfterEnoughSuccesses(t *testing.T) {
	clock := newClock(time.Unix(0, 0))
	cfg := baseConfig(clock) // HalfOpenNeeded=2
	m, err := rolling.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Trip and cool down.
	for i := 0; i < 4; i++ {
		m.Allow()
		m.ReportFailure(errors.New("boom"))
	}
	clock.Advance(cfg.Cooldown + time.Millisecond)

	// Two successful probes → should close.
	m.Allow()
	m.ReportSuccess()
	m.Allow()
	m.ReportSuccess()

	// Closed breaker allows freely — and window was reset, so old failures
	// don't count against the new history.
	for i := 0; i < 50; i++ {
		if !m.Allow() {
			t.Fatalf("iteration %d: Allow() = false after close, want true", i)
		}
		m.ReportSuccess()
	}
}

func TestHalfOpenFailureReopens(t *testing.T) {
	clock := newClock(time.Unix(0, 0))
	cfg := baseConfig(clock)
	m, err := rolling.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Trip, cool down, enter half-open.
	for i := 0; i < 4; i++ {
		m.Allow()
		m.ReportFailure(errors.New("boom"))
	}
	clock.Advance(cfg.Cooldown + time.Millisecond)

	if !m.Allow() {
		t.Fatal("Allow() = false on first probe, want true")
	}
	// Probe fails → reopen.
	m.ReportFailure(errors.New("still broken"))

	if m.Allow() {
		t.Errorf("Allow() = true after probe failed, want false (should be Open again)")
	}

	// Cooldown should be fresh.
	clock.Advance(cfg.Cooldown + time.Millisecond)
	if !m.Allow() {
		t.Errorf("Allow() = false after fresh cooldown, want true")
	}
}

func TestWindowRotationClearsStaleBuckets(t *testing.T) {
	clock := newClock(time.Unix(0, 0))
	cfg := baseConfig(clock) // 1s window, 100ms buckets, min=4, rate=0.5
	m, err := rolling.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Fill with 3 failures — not enough to trip (below min=4).
	for i := 0; i < 3; i++ {
		m.Allow()
		m.ReportFailure(errors.New("boom"))
	}

	// Advance past the window so those failures are stale.
	clock.Advance(2 * time.Second)

	// Add 2 successes and 1 failure: 33% rate, 3 samples — shouldn't trip,
	// and crucially, the 3 old failures must NOT be counted (they're stale).
	m.Allow()
	m.ReportSuccess()
	m.Allow()
	m.ReportSuccess()
	m.Allow()
	m.ReportFailure(errors.New("boom"))

	if !m.Allow() {
		t.Errorf("Allow() = false, want true — stale buckets should not have tripped the breaker")
	}
}
