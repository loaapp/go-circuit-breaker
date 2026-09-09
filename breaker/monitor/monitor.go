package monitor

import (
	"sync"
	"time"

	"github.com/loaapp/ice"
	"github.com/loaapp/ice/breaker"
)

type bucket struct {
	StartedAt time.Time
	Successes int
	Failures  int
}

type inMemoryMonitor struct {
	buckets        []bucket
	bucketDuration time.Duration
	state          breaker.State
	retryAfter     time.Time
	mutex          sync.Mutex

	probesInFlight  int
	probesSucceeded int
	halfOpenMax     int
	halfOpenNeeded  int // what the hell is this about
}

func (m *inMemoryMonitor) currentBucket(now time.Time) *bucket {
	slotStart := now.Truncate(m.bucketDuration)
	i := int(slotStart.UnixNano()/m.bucketDuration.Nanoseconds()) % len(m.buckets)
	b := &m.buckets[i]
	if !b.StartedAt.Equal(slotStart) {
		b.StartedAt = slotStart
		b.Successes = 0
		b.Failures = 0
	}
	return b
}

func (m *inMemoryMonitor) Allow() bool {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	switch m.state {
	case breaker.Closed:
		return true
	case breaker.HalfOpen:
		if (m.probesInFlight + m.probesSucceeded) < m.halfOpenMax {
			m.probesInFlight++
			return true
		}
		break
	case breaker.Open:
		if time.Now().After(m.retryAfter) {
			m.state = breaker.HalfOpen
			m.probesInFlight = 1
			m.probesSucceeded = 0
			return true
		}
		break
	}

	return false
}

func (m *inMemoryMonitor) ReportSuccess() {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	b := m.currentBucket(time.Now())

	switch m.state {
	case breaker.Open:
		return
	case breaker.HalfOpen:
		m.probesInFlight--
		m.probesSucceeded++
		b.Successes++
		if m.probesSucceeded > m.halfOpenNeeded {
			m.state = breaker.Closed

		}
	case breaker.Closed:
		b.Successes++
	}
}

func (m *inMemoryMonitor) ReportFailure(err error) {
	switch m.state {
	case breaker.Open:
	case breaker.HalfOpen:

	case breaker.Closed:
	}
}

type inMemoryMonitorConfig struct {
	Buckets int
	Window  time.Duration
}

func (m *inMemoryMonitorConfig) Validate() error {
	if m.Buckets <= 0 {
		return &ice.ConfigError{
			Component: "monitor",
			Field:     "inMemoryMonitor.Buckets",
			Reason:    "buckets <= 0",
		}
	}
	if m.Window <= 0 {
		return &ice.ConfigError{
			Component: "monitor",
			Field:     "inMemoryMonitor.Window",
			Reason:    "window <= 0",
		}
	}
	return nil
}

func NewInMemoryMonitor(config inMemoryMonitorConfig) (breaker.Monitor, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return &inMemoryMonitor{
		buckets:        make([]bucket, config.Buckets),
		bucketDuration: config.Window / time.Duration(config.Buckets),
	}, nil
}
