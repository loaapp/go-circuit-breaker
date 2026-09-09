package ice_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/loaapp/ice"
)

func TestConfigError_FormatsMessage(t *testing.T) {
	err := &ice.ConfigError{
		Component: "bulkhead",
		Field:     "MaxConcurrency",
		Reason:    "must be > 0",
	}
	want := "bulkhead.MaxConcurrency: must be > 0"
	if got := err.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestConfigError_IsErrInvalidConfig(t *testing.T) {
	err := &ice.ConfigError{Component: "x", Field: "y", Reason: "z"}
	if !errors.Is(err, ice.ErrInvalidConfig) {
		t.Errorf("errors.Is(err, ErrInvalidConfig) = false, want true")
	}
}

func TestPanicError_FormatsMessage(t *testing.T) {
	pe := &ice.PanicError{Value: "boom", Stack: []byte("stack")}
	want := "ice: recovered panic: boom"
	if got := pe.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestPanicError_IsErrPanic(t *testing.T) {
	pe := &ice.PanicError{Value: "boom"}
	if !errors.Is(pe, ice.ErrPanic) {
		t.Errorf("errors.Is(err, ErrPanic) = false, want true")
	}
}

func TestPanicError_AsExtractsFields(t *testing.T) {
	original := &ice.PanicError{Value: "boom", Stack: []byte("trace")}
	var got *ice.PanicError
	if !errors.As(error(original), &got) {
		t.Fatalf("errors.As returned false")
	}
	if got.Value != "boom" {
		t.Errorf("Value = %v, want %q", got.Value, "boom")
	}
	if string(got.Stack) != "trace" {
		t.Errorf("Stack = %q, want %q", got.Stack, "trace")
	}
}

func TestNewPanicError_CapturesStack(t *testing.T) {
	pe := ice.NewPanicError("test")
	if pe.Value != "test" {
		t.Errorf("Value = %v, want %q", pe.Value, "test")
	}
	if len(pe.Stack) == 0 {
		t.Fatalf("Stack is empty; want captured trace")
	}
	// Sanity: stack should mention the test function it was called from.
	if !bytes.Contains(pe.Stack, []byte("TestNewPanicError_CapturesStack")) {
		t.Errorf("Stack does not reference the calling test:\n%s", pe.Stack)
	}
}

func TestConfigError_AsExtractsFields(t *testing.T) {
	original := &ice.ConfigError{
		Component: "retry",
		Field:     "MaxAttempts",
		Reason:    "must be >= 1",
	}

	var got *ice.ConfigError
	if !errors.As(error(original), &got) {
		t.Fatalf("errors.As returned false")
	}
	if got.Component != "retry" {
		t.Errorf("Component = %q, want %q", got.Component, "retry")
	}
	if got.Field != "MaxAttempts" {
		t.Errorf("Field = %q, want %q", got.Field, "MaxAttempts")
	}
	if got.Reason != "must be >= 1" {
		t.Errorf("Reason = %q, want %q", got.Reason, "must be >= 1")
	}
}
