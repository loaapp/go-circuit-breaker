package ice

import "context"

// Operation is the unit of work being protected: a function that takes a
// request and returns a response or an error. ice middlewares wrap an
// Operation with resilience behavior (timeout, retry, breaker, etc.).
type Operation[Req, Resp any] func(ctx context.Context, req Req) (Resp, error)

// Middleware wraps an Operation, returning a new Operation with additional
// behavior. Each ice component (Timeout, Bulkhead, Retry, Breaker, Fallback)
// exposes a constructor that returns a Middleware.
type Middleware[Req, Resp any] func(next Operation[Req, Resp]) Operation[Req, Resp]

// Chain composes an Operation with zero or more middlewares. The first
// middleware in the list becomes the outermost wrapper; the operation is the
// innermost call.
//
//	op := ice.Chain(httpCall,
//	    fallback.New(...),  // outermost
//	    retry.New(...),
//	    bulkhead.New(...),
//	    breaker.New(...),
//	    timeout.New(...),   // innermost wrapper, directly around httpCall
//	)
//	resp, err := op(ctx, req)
func Chain[Req, Resp any](op Operation[Req, Resp], mws ...Middleware[Req, Resp]) Operation[Req, Resp] {
	for i := len(mws) - 1; i >= 0; i-- {
		op = mws[i](op)
	}
	return op
}
