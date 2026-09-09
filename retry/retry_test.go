package retry_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/loaapp/ice"
	"github.com/loaapp/ice/retry"
	"github.com/loaapp/ice/retry/backoff"
)

const successResp = "ok"

var errOperation = errors.New("operation failed")

func TestRetry(t *testing.T) {
	tests := []struct {
		name string

		maxAttempts           int
		failuresBeforeSuccess int

		wantCallCount int
		wantErrIs     error
		wantResp      string
	}{
		{
			name:                  "success on first try",
			maxAttempts:           3,
			failuresBeforeSuccess: 0,
			wantCallCount:         1,
			wantResp:              successResp,
		},
		{
			name:                  "success on second try",
			maxAttempts:           3,
			failuresBeforeSuccess: 1,
			wantCallCount:         2,
			wantResp:              successResp,
		},
		{
			name:                  "success on last try",
			maxAttempts:           3,
			failuresBeforeSuccess: 2,
			wantCallCount:         3,
			wantResp:              successResp,
		},
		{
			name:                  "exhausted after maxAttempts failures",
			maxAttempts:           3,
			failuresBeforeSuccess: 100,
			wantCallCount:         3,
			wantErrIs:             retry.ErrExhausted,
		},
		{
			name:                  "single attempt no retries",
			maxAttempts:           1,
			failuresBeforeSuccess: 100,
			wantCallCount:         1,
			wantErrIs:             retry.ErrExhausted,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bo, err := backoff.Constant(1 * time.Millisecond)
			if err != nil {
				t.Fatalf("backoff.Constant: %v", err)
			}

			r, err := retry.New[string, string](retry.Config{
				MaxAttempts: tt.maxAttempts,
				Backoff:     bo,
			})
			if err != nil {
				t.Fatalf("retry.New: %v", err)
			}

			var callCount int
			op := ice.Chain(func(_ context.Context, _ string) (string, error) {
				callCount++
				if callCount <= tt.failuresBeforeSuccess {
					return "", errOperation
				}
				return successResp, nil
			}, r)

			resp, err := op(context.Background(), "req")

			if callCount != tt.wantCallCount {
				t.Errorf("callCount = %d, want %d", callCount, tt.wantCallCount)
			}
			if tt.wantErrIs == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else if !errors.Is(err, tt.wantErrIs) {
				t.Errorf("error mismatch: got %v, want errors.Is(%v)", err, tt.wantErrIs)
			}
			if resp != tt.wantResp {
				t.Errorf("resp mismatch: got %q, want %q", resp, tt.wantResp)
			}
		})
	}
}

func TestRetry_NonRetryableErrorStopsImmediately(t *testing.T) {
	bo, err := backoff.Constant(1 * time.Millisecond)
	if err != nil {
		t.Fatalf("backoff.Constant: %v", err)
	}

	r, err := retry.New[string, string](retry.Config{
		MaxAttempts: 5,
		Backoff:     bo,
		ShouldRetry: func(error) bool { return false },
	})
	if err != nil {
		t.Fatalf("retry.New: %v", err)
	}

	var callCount int
	op := ice.Chain(func(_ context.Context, _ string) (string, error) {
		callCount++
		return "", errOperation
	}, r)

	_, err = op(context.Background(), "req")

	if callCount != 1 {
		t.Errorf("callCount = %d, want 1 (no retries when ShouldRetry returns false)", callCount)
	}
	if !errors.Is(err, errOperation) {
		t.Errorf("err = %v, want errors.Is(errOperation)", err)
	}
	// Direct non-retryable return path should NOT wrap in ErrExhausted.
	if errors.Is(err, retry.ErrExhausted) {
		t.Errorf("err = %v, should NOT wrap retry.ErrExhausted", err)
	}
}

func TestRetry_ContextCancelledDuringBackoff(t *testing.T) {
	// Long backoff so the cancel fires mid-sleep instead of between attempts.
	bo, err := backoff.Constant(1 * time.Second)
	if err != nil {
		t.Fatalf("backoff.Constant: %v", err)
	}

	r, err := retry.New[string, string](retry.Config{
		MaxAttempts: 3,
		Backoff:     bo,
	})
	if err != nil {
		t.Fatalf("retry.New: %v", err)
	}

	var callCount int
	op := ice.Chain(func(_ context.Context, _ string) (string, error) {
		callCount++
		return "", errOperation
	}, r)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		<-time.After(10 * time.Millisecond)
		cancel()
	}()

	_, err = op(ctx, "req")

	if callCount != 1 {
		t.Errorf("callCount = %d, want 1 (backoff sleep should be interrupted)", callCount)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want errors.Is(context.Canceled)", err)
	}
}

func TestRetry_DefaultShouldRetryRespectsCancellation(t *testing.T) {
	bo, err := backoff.Constant(1 * time.Millisecond)
	if err != nil {
		t.Fatalf("backoff.Constant: %v", err)
	}

	r, err := retry.New[string, string](retry.Config{
		MaxAttempts: 3,
		Backoff:     bo,
	})
	if err != nil {
		t.Fatalf("retry.New: %v", err)
	}

	var callCount int
	op := ice.Chain(func(_ context.Context, _ string) (string, error) {
		callCount++
		return "", context.Canceled
	}, r)

	_, err = op(context.Background(), "req")

	if callCount != 1 {
		t.Errorf("callCount = %d, want 1 (default ShouldRetry should not retry context.Canceled)", callCount)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want errors.Is(context.Canceled)", err)
	}
}

func TestRetry_Validation(t *testing.T) {
	validBackoff, err := backoff.Constant(1 * time.Millisecond)
	if err != nil {
		t.Fatalf("test setup: backoff.Constant: %v", err)
	}

	tests := []struct {
		name      string
		cfg       retry.Config
		wantField string
	}{
		{
			name:      "zero MaxAttempts",
			cfg:       retry.Config{MaxAttempts: 0, Backoff: validBackoff},
			wantField: "maxAttempts",
		},
		{
			name:      "negative MaxAttempts",
			cfg:       retry.Config{MaxAttempts: -1, Backoff: validBackoff},
			wantField: "maxAttempts",
		},
		{
			name:      "nil Backoff",
			cfg:       retry.Config{MaxAttempts: 3, Backoff: nil},
			wantField: "backoff",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := retry.New[string, string](tt.cfg)
			if err == nil {
				t.Fatalf("expected ConfigError, got nil")
			}
			if !errors.Is(err, ice.ErrInvalidConfig) {
				t.Errorf("err = %v, want errors.Is(ice.ErrInvalidConfig)", err)
			}
			var ce *ice.ConfigError
			if !errors.As(err, &ce) {
				t.Fatalf("err = %v, want errors.As(*ice.ConfigError)", err)
			}
			if ce.Field != tt.wantField {
				t.Errorf("Field = %q, want %q", ce.Field, tt.wantField)
			}
		})
	}
}
