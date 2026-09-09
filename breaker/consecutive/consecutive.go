package consecutive

import (
	"sync"
	"time"

	"github.com/loaapp/ice"
	"github.com/loaapp/ice/breaker"
)

/*
Simpler v1: consecutive-failure trip

  Replace "rolling failure rate across 10 buckets" with "N failures in a row":

  type Config struct {
      FailureThreshold int           // trip after N consecutive failures
      Cooldown         time.Duration // Open → HalfOpen wait
      HalfOpenMax      int           // probes allowed
      HalfOpenNeeded   int           // successes to close
  }

  type Monitor struct {
      mu                 sync.Mutex
      state              State
      consecutiveFailures int
      retryAfter         time.Time
      probesInFlight     int
      probesSucceeded    int
      now                func() time.Time
  }

  Trip logic becomes one line: if consecutiveFailures >= FailureThreshold { state = Open }. ReportSuccess in Closed just resets
  consecutiveFailures = 0.

  All the interesting complexity (state machine, probe budget, cooldown, jitter) is unchanged — you just ditch the bucket math
  entirely. This is the default algorithm in sony/gobreaker and it's what most real-world breakers use.

  Why this is a legitimate shortcut

  - It exercises every piece of the state machine (Closed ↔ Open ↔ HalfOpen).
  - Same Monitor interface, so a rolling-window implementation later is a drop-in swap.
  - Probe logic, cooldown-with-jitter, concurrency — all identical to what we'd do with buckets.
  - You can write tests for the tricky parts (half-open probe accounting, cooldown expiry, concurrent Allow+Report) without ALSO
  debugging bucket rotation.

  What we "lose"

  - Rate-based tripping (50% failure over 30s) becomes "5 in a row" — crude but practical.
  - Rolling window is better for bursty workloads where e.g. 1 failure sneaks in every 3 seconds.

  These aren't dealbreakers for v1. Most services using sony/gobreaker have been fine with consecutive failures for years.

  Proposed path

  1. breaker/consecutive/ — ship this now. Gets breaker working end-to-end.
  2. breaker/rolling/ — add later when someone needs rate-based tripping (or for the multi-node optionality we talked about).

  Want to go this route? You'd get a working Breaker in maybe 100 lines instead of 300, and the hard parts (state transitions,
  probe logic) stay intact.
*/

type Config struct {
	FailureThreshold int
	Cooldown         time.Duration
	HalfOpenMax      int
	HalfOpenNeeded   int
}

func (c *Config) Validate() error {
	if c.FailureThreshold <= 0 {
		return &ice.ConfigError{
			Component: "consecutive",
			Field:     "FailureThreshold",
			Reason:    "must be > 0",
		}
	}
	if c.Cooldown <= 0 {
		return &ice.ConfigError{
			Component: "consecutive",
			Field:     "Cooldown",
			Reason:    "must be > 0",
		}
	}
	if c.HalfOpenMax <= 0 {
		return &ice.ConfigError{
			Component: "consecutive",
			Field:     "HalfOpenMax",
			Reason:    "must be > 0",
		}
	}
	if c.HalfOpenNeeded <= 0 {
		return &ice.ConfigError{
			Component: "consecutive",
			Field:     "HalfOpenNeeded",
			Reason:    "must be > 0",
		}
	}
	return nil
}

type monitor struct {
	mu                  sync.Mutex
	state               breaker.State
	consecutiveFailures int
	retryAfter          time.Time
	probesInFlight      int
	probesSucceeded     int
	now                 func() time.Time
	config              Config
}

func (m *monitor) Allow() bool {
	//TODO implement me
	panic("implement me")
}

func (m *monitor) ReportSuccess() {
	//TODO implement me
	panic("implement me")
}

func (m *monitor) ReportFailure(err error) {
	//TODO implement me
	panic("implement me")
}

func New(config Config) (breaker.Monitor, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return &monitor{
		config: config,
	}, nil
}
