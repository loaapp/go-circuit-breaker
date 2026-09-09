package timeout

import (
	"context"
	"time"

	"github.com/loaapp/ice"
)

// New returns a Middleware that wraps the given Operation and adds a timeout.
func New[Req, Resp any](maxWait time.Duration) ice.Middleware[Req, Resp] {
	return func(next ice.Operation[Req, Resp]) ice.Operation[Req, Resp] {
		return func(ctx context.Context, req Req) (Resp, error) {
			ctx, cancel := context.WithTimeout(ctx, maxWait)
			defer cancel()
			return next(ctx, req)
		}
	}
}
