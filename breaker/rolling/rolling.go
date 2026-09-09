// Package rolling provides a breaker.Monitor implementation that trips on
// a rate-based failure threshold over a bucketed rolling window.
//
// The window is divided into a fixed number of fixed-duration buckets
// (e.g. 30s window / 10 buckets = 3s per bucket). Each bucket tracks
// successes and failures that occurred during its time slot. The window
// rotates lazily: buckets are only cleared when an access (Allow, ReportX)
// lands in a stale slot — no background goroutine.
//
// The state machine follows the standard three-state circuit breaker:
// Closed (allowing), Open (denying), HalfOpen (probing).
package rolling

import (
	"math/rand/v2"
	"sync"
	"time"

	"github.com/loaapp/ice"
	"github.com/loaapp/ice/breaker"
)

// state is the internal state machine. Kept private — it's not part of the
// Monitor interface, and exposing state names here would invite coupling.
type state int

const (
	stateClosed state = iota
	stateOpen
	stateHalfOpen
)

// bucket is one slot in the rolling window. StartedAt identifies the start
// of the slot the bucket represents; if it doesn't match the slot being
// accessed, the bucket is stale and its counts are discarded before reuse.
type bucket struct {
	startedAt time.Time
	successes int
	failures  int
}

// Config configures a rolling-window Monitor.
type Config struct {
	// Window is the total observation window (e.g. 30 * time.Second).
	Window time.Duration

	// BucketCount is the number of buckets the window is divided into.
	// Each bucket covers Window / BucketCount.
	BucketCount int

	// MinRequests is the minimum number of in-window requests (Successes +
	// Failures) required before the breaker can trip. Prevents tripping
	// on small samples.
	MinRequests int

	// FailureRate in [0.0, 1.0] is the failure fraction above which the
	// breaker trips (given MinRequests is met).
	FailureRate float64

	// Cooldown is the base duration the breaker stays Open before
	// transitioning to HalfOpen.
	Cooldown time.Duration

	// CooldownJitter in [0.0, 1.0] applies symmetric ±jitter to Cooldown.
	// A jitter of 0.25 produces cooldowns in [0.75*Cooldown, 1.25*Cooldown).
	CooldownJitter float64

	// HalfOpenMax is the number of concurrent probes allowed in the
	// HalfOpen state.
	HalfOpenMax int

	// HalfOpenNeeded is the number of consecutive probe successes required
	// to close the breaker. Must be <= HalfOpenMax.
	HalfOpenNeeded int

	// Now is the clock source. If nil, time.Now is used. Injectable for tests.
	Now func() time.Time
}

// Validate checks the configuration and applies the Now default.
func (c *Config) Validate() error {
	if c.Window <= 0 {
		return &ice.ConfigError{Component: "rolling", Field: "Window", Reason: "must be > 0"}
	}
	if c.BucketCount <= 0 {
		return &ice.ConfigError{Component: "rolling", Field: "BucketCount", Reason: "must be > 0"}
	}
	if c.MinRequests < 1 {
		return &ice.ConfigError{Component: "rolling", Field: "MinRequests", Reason: "must be >= 1"}
	}
	if c.FailureRate < 0 || c.FailureRate > 1 {
		return &ice.ConfigError{Component: "rolling", Field: "FailureRate", Reason: "must be in [0, 1]"}
	}
	if c.Cooldown <= 0 {
		return &ice.ConfigError{Component: "rolling", Field: "Cooldown", Reason: "must be > 0"}
	}
	if c.CooldownJitter < 0 || c.CooldownJitter > 1 {
		return &ice.ConfigError{Component: "rolling", Field: "CooldownJitter", Reason: "must be in [0, 1]"}
	}
	if c.HalfOpenMax < 1 {
		return &ice.ConfigError{Component: "rolling", Field: "HalfOpenMax", Reason: "must be >= 1"}
	}
	if c.HalfOpenNeeded < 1 {
		return &ice.ConfigError{Component: "rolling", Field: "HalfOpenNeeded", Reason: "must be >= 1"}
	}
	if c.HalfOpenNeeded > c.HalfOpenMax {
		return &ice.ConfigError{Component: "rolling", Field: "HalfOpenNeeded", Reason: "must be <= HalfOpenMax"}
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return nil
}

// Monitor is a rolling-window implementation of breaker.Monitor.
type Monitor struct {
	mu              sync.Mutex
	cfg             Config
	bucketDuration  time.Duration
	state           state
	buckets         []bucket
	retryAfter      time.Time
	probesInFlight  int
	probesSucceeded int
}

// Compile-time check that *Monitor satisfies breaker.Monitor.
var _ breaker.Monitor = (*Monitor)(nil)

// New returns a rolling-window Monitor, or a validation error.
func New(cfg Config) (*Monitor, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Monitor{
		cfg:            cfg,
		bucketDuration: cfg.Window / time.Duration(cfg.BucketCount),
		buckets:        make([]bucket, cfg.BucketCount),
	}, nil
}

// Allow implements breaker.Monitor.
func (m *Monitor) Allow() bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.cfg.Now()

	switch m.state {
	case stateClosed:
		return true

	case stateOpen:
		if now.Before(m.retryAfter) {
			return false
		}
		// Cooldown elapsed — transition to HalfOpen and fall through.
		m.state = stateHalfOpen
		m.probesInFlight = 0
		m.probesSucceeded = 0
		fallthrough

	case stateHalfOpen:
		// Probe budget: reserve a slot for each in-flight probe plus every
		// probe that has already succeeded (they count toward HalfOpenMax
		// until the breaker closes).
		if m.probesInFlight+m.probesSucceeded >= m.cfg.HalfOpenMax {
			return false
		}
		m.probesInFlight++
		return true
	}
	return false // unreachable
}

// ReportSuccess implements breaker.Monitor.
func (m *Monitor) ReportSuccess() {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.cfg.Now()

	switch m.state {
	case stateClosed:
		m.currentBucketLocked(now).successes++

	case stateHalfOpen:
		m.probesInFlight--
		m.probesSucceeded++
		if m.probesSucceeded >= m.cfg.HalfOpenNeeded {
			m.closeLocked()
		}

	case stateOpen:
		// Shouldn't happen (Allow returned false). Ignore defensively.
	}
}

// ReportFailure implements breaker.Monitor.
func (m *Monitor) ReportFailure(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.cfg.Now()

	switch m.state {
	case stateClosed:
		m.currentBucketLocked(now).failures++

		// Evaluate the trip condition: enough samples, high-enough rate.
		successes, failures := m.totalCountsLocked(now)
		total := successes + failures
		if total >= m.cfg.MinRequests && float64(failures)/float64(total) >= m.cfg.FailureRate {
			m.tripLocked(now)
		}

	case stateHalfOpen:
		// Any failure during recovery reopens immediately with fresh cooldown.
		m.probesInFlight--
		m.tripLocked(now)

	case stateOpen:
		// Shouldn't happen. Ignore defensively.
	}
}

// currentBucketLocked returns the bucket for the current slot, clearing it
// first if it holds stale data from a previous cycle. Lock must be held.
func (m *Monitor) currentBucketLocked(now time.Time) *bucket {
	slotStart := now.Truncate(m.bucketDuration)
	idx := int(slotStart.UnixNano()/m.bucketDuration.Nanoseconds()) % m.cfg.BucketCount
	if idx < 0 {
		// Defensive against pre-epoch times (shouldn't happen in practice).
		idx += m.cfg.BucketCount
	}
	b := &m.buckets[idx]
	if !b.startedAt.Equal(slotStart) {
		b.startedAt = slotStart
		b.successes = 0
		b.failures = 0
	}
	return b
}

// totalCountsLocked sums successes and failures across all buckets that
// fall inside the current window. Lock must be held.
func (m *Monitor) totalCountsLocked(now time.Time) (successes, failures int) {
	cutoff := now.Add(-m.cfg.Window)
	for _, b := range m.buckets {
		if b.startedAt.After(cutoff) {
			successes += b.successes
			failures += b.failures
		}
	}
	return
}

// tripLocked transitions to Open with a jittered cooldown. Lock must be held.
func (m *Monitor) tripLocked(now time.Time) {
	m.state = stateOpen
	jitter := 1.0 + m.cfg.CooldownJitter*(rand.Float64()*2-1)
	m.retryAfter = now.Add(time.Duration(float64(m.cfg.Cooldown) * jitter))
	m.probesInFlight = 0
	m.probesSucceeded = 0
}

// closeLocked transitions to Closed and clears history for a fresh start.
// Lock must be held.
func (m *Monitor) closeLocked() {
	m.state = stateClosed
	m.probesInFlight = 0
	m.probesSucceeded = 0
	for i := range m.buckets {
		m.buckets[i] = bucket{}
	}
}
