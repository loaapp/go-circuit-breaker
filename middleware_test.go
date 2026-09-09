package ice_test

import (
	"context"
	"errors"
	"testing"

	"github.com/loaapp/ice"
)

func TestChain_NoMiddlewaresReturnsOperation(t *testing.T) {
	sentinel := errors.New("from operation")
	op := ice.Operation[int, int](func(_ context.Context, req int) (int, error) {
		return req * 2, sentinel
	})

	wrapped := ice.Chain[int, int](op)
	got, err := wrapped(context.Background(), 21)

	if !errors.Is(err, sentinel) {
		t.Fatalf("got err %v, want %v", err, sentinel)
	}
	if got != 42 {
		t.Errorf("got %d, want 42", got)
	}
}

func TestChain_AppliesMiddlewareOutermostFirst(t *testing.T) {
	var order []string

	op := ice.Operation[string, string](func(_ context.Context, req string) (string, error) {
		order = append(order, "operation")
		return req, nil
	})

	record := func(name string) ice.Middleware[string, string] {
		return func(next ice.Operation[string, string]) ice.Operation[string, string] {
			return func(ctx context.Context, req string) (string, error) {
				order = append(order, name+":before")
				resp, err := next(ctx, req)
				order = append(order, name+":after")
				return resp, err
			}
		}
	}

	wrapped := ice.Chain[string, string](op,
		record("outer"),
		record("middle"),
		record("inner"),
	)

	if _, err := wrapped(context.Background(), "ping"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{
		"outer:before",
		"middle:before",
		"inner:before",
		"operation",
		"inner:after",
		"middle:after",
		"outer:after",
	}
	if len(order) != len(want) {
		t.Fatalf("got %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Errorf("step %d: got %q, want %q", i, order[i], want[i])
		}
	}
}

func TestChain_PropagatesErrorAndResponse(t *testing.T) {
	sentinel := errors.New("boom")
	op := ice.Operation[int, int](func(_ context.Context, _ int) (int, error) {
		return 99, sentinel
	})

	passthrough := func(next ice.Operation[int, int]) ice.Operation[int, int] {
		return func(ctx context.Context, req int) (int, error) {
			return next(ctx, req)
		}
	}

	wrapped := ice.Chain[int, int](op, passthrough, passthrough)
	got, err := wrapped(context.Background(), 0)

	if !errors.Is(err, sentinel) {
		t.Errorf("got err %v, want %v", err, sentinel)
	}
	if got != 99 {
		t.Errorf("got %d, want 99", got)
	}
}
