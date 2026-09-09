package bulkhead_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loaapp/ice"
	"github.com/loaapp/ice/bulkhead"
)

func TestBulkhead_Concurrent(t *testing.T) {
	tests := []struct {
		name               string
		maxConcurrency     int
		concurrentRequests int

		wantSucceeded int
		wantRejected  int
	}{
		{
			name:               "single request below capacity",
			maxConcurrency:     5,
			concurrentRequests: 1,
			wantSucceeded:      1,
			wantRejected:       0,
		},
		{
			name:               "exactly at capacity",
			maxConcurrency:     3,
			concurrentRequests: 3,
			wantSucceeded:      3,
			wantRejected:       0,
		},
		{
			name:               "one over capacity",
			maxConcurrency:     2,
			concurrentRequests: 3,
			wantSucceeded:      2,
			wantRejected:       1,
		},
		{
			name:               "many over capacity",
			maxConcurrency:     2,
			concurrentRequests: 10,
			wantSucceeded:      2,
			wantRejected:       8,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				succeededCount atomic.Int64
				rejectedCount  atomic.Int64
				wg             sync.WaitGroup
			)

			bh, err := bulkhead.New[struct{}, struct{}](tt.maxConcurrency)
			if err != nil {
				t.Fatalf("New: %v", err)
			}

			// Operations block on <-gate so all slot-holders are deterministically
			// parked before the over-capacity callers attempt to acquire.
			gate := make(chan struct{})
			op := ice.Chain(func(_ context.Context, _ struct{}) (struct{}, error) {
				<-gate
				return struct{}{}, nil
			}, bh)

			for i := 0; i < tt.concurrentRequests; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, err := op(context.Background(), struct{}{})
					switch {
					case err == nil:
						succeededCount.Add(1)
					case errors.Is(err, bulkhead.ErrFull):
						rejectedCount.Add(1)
					default:
						t.Errorf("unexpected error: %v", err)
					}
				}()
			}

			// Give the scheduler a beat so all goroutines have attempted acquire.
			select {
			case <-time.After(20 * time.Millisecond):
			case <-t.Context().Done():
				t.Fatalf("test timed out: %v", t.Context().Err())
			}
			close(gate)
			wg.Wait()

			succeeded := int(succeededCount.Load())
			rejected := int(rejectedCount.Load())

			if succeeded != tt.wantSucceeded {
				t.Errorf("succeeded = %d, want %d", succeeded, tt.wantSucceeded)
			}
			if rejected != tt.wantRejected {
				t.Errorf("rejected = %d, want %d", rejected, tt.wantRejected)
			}
			if succeeded+rejected != tt.concurrentRequests {
				t.Errorf("succeeded+rejected = %d, want %d (no calls lost)",
					succeeded+rejected, tt.concurrentRequests)
			}
		})
	}
}

func TestBulkhead_ReleasedSlotAllowsReuse(t *testing.T) {
	bh, err := bulkhead.New[struct{}, struct{}](1)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	op := ice.Chain(func(_ context.Context, _ struct{}) (struct{}, error) {
		return struct{}{}, nil
	}, bh)

	if _, err := op(context.Background(), struct{}{}); err != nil {
		t.Errorf("first call failed: %v", err)
	}
	if _, err := op(context.Background(), struct{}{}); err != nil {
		t.Errorf("second call failed: %v", err)
	}
}

func TestBulkhead_PanicReleasesSlot(t *testing.T) {
	bh, err := bulkhead.New[struct{}, struct{}](1)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	calls := 0
	op := ice.Chain(func(_ context.Context, _ struct{}) (struct{}, error) {
		calls++
		if calls == 1 {
			panic("boom")
		}
		return struct{}{}, nil
	}, bh)

	// First call panics through the bulkhead middleware. Recover here, after
	// the middleware's deferred slot-release has had a chance to fire.
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		op(context.Background(), struct{}{})
	}()

	// Slot must be free again — second call should succeed.
	_, secondErr := op(context.Background(), struct{}{})

	if recovered == nil {
		t.Errorf("expected first call to panic, got nil")
	}
	if secondErr != nil {
		t.Errorf("second call after panic failed: %v", secondErr)
	}
}
