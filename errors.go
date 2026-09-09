package ice

import (
	"errors"
	"fmt"
	"runtime/debug"
)

// ErrInvalidConfig is the sentinel returned (via Unwrap) by ConfigError.
// Callers can use errors.Is(err, ice.ErrInvalidConfig) to classify any
// component validation failure.
var ErrInvalidConfig = errors.New("ice: invalid config")

// ConfigError is returned by component constructors when their configuration
// fails validation. Callers can use errors.As to extract Component, Field,
// and Reason for structured handling (e.g. a YAML config loader reporting
// per-field issues).
type ConfigError struct {
	Component string // "bulkhead", "retry", "breaker", ...
	Field     string // "MaxConcurrency", "MaxAttempts", "Window", ...
	Reason    string // "must be > 0", "required", ...
}

func (e *ConfigError) Error() string {
	return fmt.Sprintf("%s.%s: %s", e.Component, e.Field, e.Reason)
}

func (e *ConfigError) Unwrap() error { return ErrInvalidConfig }

// ErrPanic is the sentinel wrapped by errors produced when the Recover
// middleware converts a panic to a normal error. Retry's default ShouldRetry
// and Fallback's default shouldTryNext exclude errors matching this sentinel
// so that a panicking operation (typically a caller-side bug) does not get
// retried or routed to a different candidate.
//
// Callers use errors.Is(err, ice.ErrPanic) to detect a recovered panic.
var ErrPanic = errors.New("ice: recovered panic")

// PanicError is returned by the Recover middleware when it catches a panic
// from the wrapped operation. It carries the recovered value (which can be
// any type) and a formatted stack trace captured at the moment of recovery.
//
// Callers can either match the sentinel with errors.Is(err, ice.ErrPanic),
// or extract the structured fields with errors.As(err, &pe) to get at the
// original value and stack.
type PanicError struct {
	Value any    // the value passed to panic(); may be any type
	Stack []byte // formatted stack trace from runtime/debug.Stack()
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("ice: recovered panic: %v", e.Value)
}

func (e *PanicError) Unwrap() error { return ErrPanic }

// NewPanicError constructs a PanicError with a stack trace captured via
// runtime/debug.Stack(). It is intended to be called from within a deferred
// recover() so the returned stack reflects the panic context.
func NewPanicError(value any) *PanicError {
	return &PanicError{
		Value: value,
		Stack: debug.Stack(),
	}
}
