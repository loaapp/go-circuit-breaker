package timeout_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/loaapp/ice"
	"github.com/loaapp/ice/timeout"
)

// successResp is the fixed payload the test operation returns on its
// non-cancelled path. Decoupling the operation's return from the table's
// expected value keeps the assertion from being self-fulfilling.
const successResp = "ok"

var errOperation = errors.New("operation failed")

func TestTimeout(t *testing.T) {
	tests := []struct {
		name           string
		maxWait        time.Duration
		operationDelay time.Duration
		operationErr   error

		wantErrIs error
		wantResp  string
	}{
		{
			name:           "operation completes before timeout",
			maxWait:        100 * time.Millisecond,
			operationDelay: 10 * time.Millisecond,
			operationErr:   nil,
			wantErrIs:      nil,
			wantResp:       successResp,
		},
		{
			name:           "operation exceeds timeout",
			maxWait:        10 * time.Millisecond,
			operationDelay: 100 * time.Millisecond,
			operationErr:   nil,
			wantErrIs:      context.DeadlineExceeded,
			wantResp:       "",
		},
		{
			name:           "operation error before timeout passes through",
			maxWait:        100 * time.Millisecond,
			operationDelay: 10 * time.Millisecond,
			operationErr:   errOperation,
			wantErrIs:      errOperation,
			wantResp:       successResp,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			to := timeout.New[string, string](tt.maxWait)

			op := ice.Chain(func(ctx context.Context, _ string) (string, error) {
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-time.After(tt.operationDelay):
					return successResp, tt.operationErr
				}
			}, to)

			resp, err := op(context.Background(), "req")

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

func TestTimeout_ParentContextCancellation(t *testing.T) {
	// Long timeout makes it clear the trigger is the parent ctx, not Timeout.
	to := timeout.New[string, string](1 * time.Second)

	parentCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	op := ice.Chain(func(ctx context.Context, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}, to)

	go func() {
		<-time.After(10 * time.Millisecond)
		cancel()
	}()

	resp, err := op(parentCtx, "req")

	if !errors.Is(err, context.Canceled) {
		t.Errorf("got err %v, want errors.Is(context.Canceled)", err)
	}
	if resp != "" {
		t.Errorf("got resp %q, want empty", resp)
	}
}
