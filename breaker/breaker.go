package breaker

import (
	"context"
	"errors"

	"github.com/loaapp/ice"
)

var ErrOpen = errors.New("breaker: open")

type State int

const (
	Closed State = iota
	Open
	HalfOpen
)

type Monitor interface {
	Allow() bool
	ReportSuccess()
	ReportFailure(err error)
}

type Config struct {
	Monitor Monitor
}

func (c *Config) Validate() error {
	if c.Monitor == nil {
		return &ice.ConfigError{
			Component: "breaker",
			Field:     "monitor",
			Reason:    "required",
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
			if !config.Monitor.Allow() {
				return zero, ErrOpen
			}
			resp, err := next(ctx, req)
			if err != nil {
				config.Monitor.ReportFailure(err)
			} else {
				config.Monitor.ReportSuccess()
			}
			return resp, err
		}
	}, nil
}
