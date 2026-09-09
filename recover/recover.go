package recover

import (
	"context"

	"github.com/loaapp/ice"
)

// New returns a middleware that recovers panics from the wrapped operation
// and converts them to *ice.PanicError (which wraps ice.ErrPanic and carries
// the panic value plus a captured stack trace).
//
// It must be composed as the innermost middleware in the chain. Panics from
// anything inside (the terminal operation or inner middleware) are caught;
// panics originating outside New are not.
func New[Req, Resp any]() ice.Middleware[Req, Resp] {
	return func(next ice.Operation[Req, Resp]) ice.Operation[Req, Resp] {
		return func(ctx context.Context, req Req) (resp Resp, err error) {
			defer func() {
				if r := recover(); r != nil {
					var zero Resp
					resp = zero
					err = ice.NewPanicError(r)
				}
			}()
			return next(ctx, req)
		}
	}
}
