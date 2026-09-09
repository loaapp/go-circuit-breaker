package bulkhead

import (
	"context"
	"errors"

	"github.com/loaapp/ice"
)

var ErrFull = errors.New("bulkhead: full")

func New[Req, Resp any](maxConcurrency int) (ice.Middleware[Req, Resp], error) {
	if maxConcurrency <= 0 {
		return nil, &ice.ConfigError{
			Component: "bulkhead",
			Field:     "maxConcurrency",
			Reason:    "must be > 0",
		}
	}
	sem := make(chan struct{}, maxConcurrency)
	return func(next ice.Operation[Req, Resp]) ice.Operation[Req, Resp] {
		return func(ctx context.Context, req Req) (Resp, error) {
			var zero Resp

			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return zero, ctx.Err()
			default:
				return zero, ErrFull
			}

			return next(ctx, req)
		}
	}, nil
}
