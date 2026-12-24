package cache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/goleak"

	"github.com/saywich/tripgo/internal/domain/trip"
)

func TestCache(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		var calls int
		c, err := New(1, 2, time.Second, func(_ context.Context, id trip.ID) (trip.Trip, error) {
			calls++
			return trip.Trip{ID: id, Price: int64(calls)}, nil
		}, noop.Meter{})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go c.Run(ctx)
		synctest.Wait()
		check := func(id byte, want int64) {
			t.Helper()
			v, err := c.SearchByID(ctx, trip.ID{id})
			if err != nil || v.Price != want {
				t.Fatal(v, err)
			}
		}
		check(1, 1)
		check(2, 2)
		check(1, 1)
		check(3, 3)
		check(2, 4)
		c.Invalidate(ctx, trip.ID{2})
		check(2, 5)
		<-time.After(time.Second)
		synctest.Wait()
		if len(c.shards[0].items) != 0 {
			t.Fatal("expired entries retained")
		}
		check(2, 6)
	})
}

func TestConcurrentMiss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int64
		release := make(chan struct{})
		c, err := New(4, 8, time.Minute, func(context.Context, trip.ID) (trip.Trip, error) {
			n := calls.Add(1)
			if n == 1 {
				<-release
			}
			return trip.Trip{Price: n}, nil
		}, noop.Meter{})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		check := func(want int64) {
			v, err := c.SearchByID(t.Context(), trip.ID{})
			if err != nil || v.Price != want {
				t.Error(v, err)
			}
		}
		for range 100 {
			wg.Go(func() { check(1) })
		}
		synctest.Wait()
		if calls.Load() != 1 {
			t.Errorf("loads: %d", calls.Load())
		}
		// A commit while the first read is blocked must detach the old flight.
		c.Invalidate(t.Context(), trip.ID{})
		check(2)
		close(release)
		wg.Wait()
		check(2)
	})
}
