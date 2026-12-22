package resilience

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestBackoff(t *testing.T) {
	p := Policy{Attempts: 4, Initial: 100 * time.Millisecond, Multiplier: 2, Max: 300 * time.Millisecond}
	for n, want := range []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 300 * time.Millisecond, 300 * time.Millisecond} {
		if got := p.delay(n); got != want {
			t.Fatalf("delay %d: %v", n, got)
		}
	}
	p.Jitter = .2
	for range 100 {
		if d := p.delay(1); d < 160*time.Millisecond || d > 240*time.Millisecond || p.delay(3) > p.Max {
			t.Fatal(d)
		}
	}
}

func TestAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := Policy{Attempts: 3, Initial: time.Second, Multiplier: 2, Max: 5 * time.Second}
		fail := errors.New("temporary")
		for _, tc := range []struct {
			retry    bool
			override time.Duration
			calls    int
			elapsed  time.Duration
		}{
			{true, -1, 3, 3 * time.Second}, {false, -1, 1, 0}, {true, 4 * time.Second, 3, 8 * time.Second},
		} {
			start := time.Now()
			calls := 0
			err := p.Do(t.Context(), func(context.Context) (bool, time.Duration, error) { calls++; return tc.retry, tc.override, fail })
			if !errors.Is(err, fail) || calls != tc.calls || time.Since(start) != tc.elapsed {
				t.Fatal(err, calls, time.Since(start))
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- p.Do(ctx, func(context.Context) (bool, time.Duration, error) { return true, -1, fail })
		}()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

func TestBucket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := NewBucket(10, 4)
		var allowed atomic.Int32
		var wg sync.WaitGroup
		for range 100 {
			wg.Go(func() {
				if b.Allow() {
					allowed.Add(1)
				}
			})
		}
		wg.Wait()
		if allowed.Load() != 4 {
			t.Fatal(allowed.Load())
		}
		for range 10 {
			<-time.After(100 * time.Millisecond)
			if !b.Allow() || b.Allow() {
				t.Fatal("expected one token")
			}
		}
	})
}
