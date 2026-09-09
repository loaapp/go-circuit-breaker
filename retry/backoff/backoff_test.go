package backoff_test

import (
	"errors"
	"testing"
	"time"

	"github.com/loaapp/ice"
	"github.com/loaapp/ice/retry/backoff"
)

func TestConstant(t *testing.T) {
	tests := []struct {
		name string
		d    time.Duration

		wantErr   bool
		wantField string        // ConfigError.Field if wantErr
		probes    []int         // attempt values to invoke when wantErr is false
		want      time.Duration // expected delay for every probe
	}{
		{
			name:   "valid",
			d:      50 * time.Millisecond,
			probes: []int{1, 2, 5, 10},
			want:   50 * time.Millisecond,
		},
		{
			name:      "zero d rejected",
			d:         0,
			wantErr:   true,
			wantField: "Constant.d",
		},
		{
			name:      "negative d rejected",
			d:         -1 * time.Millisecond,
			wantErr:   true,
			wantField: "Constant.d",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bo, err := backoff.Constant(tt.d)

			assertConfig(t, err, tt.wantErr, tt.wantField)
			if tt.wantErr {
				return
			}
			for _, attempt := range tt.probes {
				got := bo(attempt, nil)
				if got != tt.want {
					t.Errorf("attempt %d: got %v, want %v", attempt, got, tt.want)
				}
			}
		})
	}
}

func TestLinear(t *testing.T) {
	tests := []struct {
		name string
		step time.Duration
		max  time.Duration

		wantErr   bool
		wantField string
		probes    []probe
	}{
		{
			name: "valid grows linearly",
			step: 100 * time.Millisecond,
			max:  1 * time.Second,
			probes: []probe{
				{attempt: 1, want: 100 * time.Millisecond},
				{attempt: 2, want: 200 * time.Millisecond},
				{attempt: 5, want: 500 * time.Millisecond},
			},
		},
		{
			name: "caps at max",
			step: 100 * time.Millisecond,
			max:  1 * time.Second,
			probes: []probe{
				{attempt: 10, want: 1 * time.Second},
				{attempt: 100, want: 1 * time.Second},
			},
		},
		{
			name:      "zero step rejected",
			step:      0,
			max:       1 * time.Second,
			wantErr:   true,
			wantField: "Linear.step",
		},
		{
			name:      "zero max rejected",
			step:      100 * time.Millisecond,
			max:       0,
			wantErr:   true,
			wantField: "Linear.max",
		},
		{
			name:      "step greater than max rejected",
			step:      1 * time.Second,
			max:       100 * time.Millisecond,
			wantErr:   true,
			wantField: "Linear.step",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bo, err := backoff.Linear(tt.step, tt.max)

			assertConfig(t, err, tt.wantErr, tt.wantField)
			if tt.wantErr {
				return
			}
			for _, p := range tt.probes {
				got := bo(p.attempt, nil)
				if got != p.want {
					t.Errorf("attempt %d: got %v, want %v", p.attempt, got, p.want)
				}
			}
		})
	}
}

func TestExponential(t *testing.T) {
	tests := []struct {
		name string
		base time.Duration
		max  time.Duration

		wantErr   bool
		wantField string
		probes    []probe
	}{
		{
			name: "valid doubles each attempt",
			base: 100 * time.Millisecond,
			max:  10 * time.Second,
			probes: []probe{
				{attempt: 1, want: 100 * time.Millisecond},
				{attempt: 2, want: 200 * time.Millisecond},
				{attempt: 3, want: 400 * time.Millisecond},
				{attempt: 4, want: 800 * time.Millisecond},
			},
		},
		{
			name: "caps at max",
			base: 100 * time.Millisecond,
			max:  500 * time.Millisecond,
			probes: []probe{
				{attempt: 4, want: 500 * time.Millisecond}, // 800ms would exceed
				{attempt: 100, want: 500 * time.Millisecond},
			},
		},
		{
			name: "overflow guard at extreme attempt",
			base: 1 * time.Second,
			max:  1 * time.Hour,
			probes: []probe{
				// shift > 62 should clamp to max instead of producing garbage.
				{attempt: 100, want: 1 * time.Hour},
			},
		},
		{
			name:      "zero base rejected",
			base:      0,
			max:       1 * time.Second,
			wantErr:   true,
			wantField: "Exponential.base",
		},
		{
			name:      "zero max rejected",
			base:      100 * time.Millisecond,
			max:       0,
			wantErr:   true,
			wantField: "Exponential.max",
		},
		{
			name:      "base greater than max rejected",
			base:      1 * time.Second,
			max:       100 * time.Millisecond,
			wantErr:   true,
			wantField: "Exponential.base",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bo, err := backoff.Exponential(tt.base, tt.max)

			assertConfig(t, err, tt.wantErr, tt.wantField)
			if tt.wantErr {
				return
			}
			for _, p := range tt.probes {
				got := bo(p.attempt, nil)
				if got != p.want {
					t.Errorf("attempt %d: got %v, want %v", p.attempt, got, p.want)
				}
			}
		})
	}
}

func TestWithJitter(t *testing.T) {
	const baseDelay = 100 * time.Millisecond

	tests := []struct {
		name     string
		fraction float64
		inner    func(int, error) time.Duration

		wantErr   bool
		wantField string
		samples   int
		minBound  time.Duration // inclusive
		maxBound  time.Duration // exclusive
	}{
		{
			name:     "25% jitter stays in range",
			fraction: 0.25,
			inner:    func(int, error) time.Duration { return baseDelay },
			samples:  500,
			minBound: 75 * time.Millisecond,
			maxBound: 125 * time.Millisecond,
		},
		{
			name:     "zero fraction returns base exactly",
			fraction: 0,
			inner:    func(int, error) time.Duration { return baseDelay },
			samples:  10,
			minBound: baseDelay,
			maxBound: baseDelay + 1,
		},
		{
			name:      "negative fraction rejected",
			fraction:  -0.1,
			inner:     func(int, error) time.Duration { return baseDelay },
			wantErr:   true,
			wantField: "WithJitter.fraction",
		},
		{
			name:      "fraction greater than 1 rejected",
			fraction:  1.5,
			inner:     func(int, error) time.Duration { return baseDelay },
			wantErr:   true,
			wantField: "WithJitter.fraction",
		},
		{
			name:      "nil inner rejected",
			fraction:  0.25,
			inner:     nil,
			wantErr:   true,
			wantField: "WithJitter.inner",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bo, err := backoff.WithJitter(tt.fraction, tt.inner)

			assertConfig(t, err, tt.wantErr, tt.wantField)
			if tt.wantErr {
				return
			}
			for i := 0; i < tt.samples; i++ {
				got := bo(1, nil)
				if got < tt.minBound || got >= tt.maxBound {
					t.Errorf("sample %d: got %v, want in [%v, %v)", i, got, tt.minBound, tt.maxBound)
				}
			}
		})
	}
}

type probe struct {
	attempt int
	want    time.Duration
}

func assertConfig(t *testing.T, err error, wantErr bool, wantField string) {
	t.Helper()
	if wantErr {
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
		if ce.Field != wantField {
			t.Errorf("Field = %q, want %q", ce.Field, wantField)
		}
		return
	}
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
