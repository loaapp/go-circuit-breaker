package backoff

import (
	"math/rand/v2"
	"time"

	"github.com/loaapp/ice"
	"github.com/loaapp/ice/retry"
)

// Constant always returns d.
//
//	Constant(100ms) → 100ms, 100ms, 100ms, ...
func Constant(d time.Duration) (retry.BackoffFunc, error) {
	if d <= 0 {
		return nil, &ice.ConfigError{
			Component: "backoff",
			Field:     "Constant.d",
			Reason:    "must be > 0",
		}
	}
	return func(attempt int, lastErr error) time.Duration { return d }, nil
}

// Linear grows by step each attempt, capped at max.
//
//	Linear(100ms, 1s) → 100ms, 200ms, 300ms, ..., 1s, 1s, ...
func Linear(step, max time.Duration) (retry.BackoffFunc, error) {
	if step <= 0 {
		return nil, &ice.ConfigError{
			Component: "backoff",
			Field:     "Linear.step",
			Reason:    "must be > 0",
		}
	}
	if max <= 0 {
		return nil, &ice.ConfigError{
			Component: "backoff",
			Field:     "Linear.max",
			Reason:    "must be > 0",
		}
	}
	if step > max {
		return nil, &ice.ConfigError{
			Component: "backoff",
			Field:     "Linear.step",
			Reason:    "must be <= max",
		}
	}
	return func(attempt int, lastErr error) time.Duration {
		return min(time.Duration(attempt)*step, max)
	}, nil
}

// Exponential doubles each attempt, starting at base, capped at max.
//
//	Exponential(100ms, 2s) → 100ms, 200ms, 400ms, 800ms, 1.6s, 2s, 2s, ...
func Exponential(base, max time.Duration) (retry.BackoffFunc, error) {
	if base <= 0 {
		return nil, &ice.ConfigError{
			Component: "backoff",
			Field:     "Exponential.base",
			Reason:    "must be > 0",
		}
	}
	if max <= 0 {
		return nil, &ice.ConfigError{
			Component: "backoff",
			Field:     "Exponential.max",
			Reason:    "must be > 0",
		}
	}
	if base > max {
		return nil, &ice.ConfigError{
			Component: "backoff",
			Field:     "Exponential.base",
			Reason:    "must be <= max",
		}
	}
	return func(attempt int, lastErr error) time.Duration {
		shift := attempt - 1
		if shift > 62 {
			return max // would overflow; clamp early
		}
		return min(base<<shift, max)
	}, nil
}

// WithJitter wraps another backoff with ±fraction symmetric jitter.
//
//	WithJitter(0.25, Exponential(100ms, 2s)) → 100ms±25%, 200ms±25%, ...
func WithJitter(fraction float64, inner retry.BackoffFunc) (retry.BackoffFunc, error) {
	if fraction < 0 || fraction > 1 {
		return nil, &ice.ConfigError{
			Component: "backoff",
			Field:     "WithJitter.fraction",
			Reason:    "0 <= fraction <= 1",
		}
	}
	if inner == nil {
		return nil, &ice.ConfigError{
			Component: "backoff",
			Field:     "WithJitter.inner",
			Reason:    "required",
		}
	}
	return func(attempt int, lastErr error) time.Duration {
		base := inner(attempt, lastErr)
		return base + time.Duration(float64(base)*fraction*(rand.Float64()*2-1))
	}, nil
}
