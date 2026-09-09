package retry

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/loaapp/ice"
)

var ErrExhausted = errors.New("retry: exhausted")

type BackoffFunc func(attempt int, lastErr error) time.Duration

type ShouldRetryFunc func(err error) bool

type Config struct {
	MaxAttempts int
	Backoff     BackoffFunc
	ShouldRetry ShouldRetryFunc
}

func (c *Config) Validate() error {
	if c.MaxAttempts <= 0 {
		return &ice.ConfigError{
			Component: "retry",
			Field:     "maxAttempts",
			Reason:    "must be > 0",
		}
	}
	if c.Backoff == nil {
		return &ice.ConfigError{
			Component: "retry",
			Field:     "backoff",
			Reason:    "required",
		}
	}
	if c.ShouldRetry == nil {
		c.ShouldRetry = func(err error) bool {
			return !(errors.Is(err, context.Canceled) || errors.Is(err, ice.ErrPanic))
		}
	}
	return nil
}

func New[Req, Resp any](config Config) (ice.Middleware[Req, Resp], error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}

	return func(next ice.Operation[Req, Resp]) ice.Operation[Req, Resp] {
		return func(ctx context.Context, req Req) (Resp, error) {
			var zero Resp
			var resp Resp
			var lastErr error
			for i := 0; i < config.MaxAttempts; i++ {
				if i > 0 {
					timeToWait := config.Backoff(i, lastErr)
					select {
					case <-ctx.Done():
						return zero, ctx.Err()
					case <-time.After(timeToWait):
					}
				}

				resp, lastErr = next(ctx, req)

				if lastErr == nil {
					return resp, nil
				} else if !config.ShouldRetry(lastErr) {
					return zero, lastErr
				}
			}

			return zero, fmt.Errorf("%w: %w", ErrExhausted, lastErr)
		}
	}, nil
}
