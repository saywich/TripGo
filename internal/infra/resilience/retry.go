package resilience

import (
	"context"
	"math"
	"math/rand/v2"
	"time"
)

type Policy struct {
	Attempts           int
	Initial, Max       time.Duration
	Multiplier, Jitter float64
}

func (p Policy) delay(n int) time.Duration {
	base := min(float64(p.Max), float64(p.Initial)*math.Pow(p.Multiplier, float64(n)))
	factor := 1 + p.Jitter*(2*rand.Float64()-1) //nolint:gosec // Scheduling jitter needs no cryptographic randomness.
	if base*factor >= float64(p.Max) {
		return p.Max
	}
	return time.Duration(base * factor)
}

// Attempt returns whether to retry, an optional delay (negative if absent) and the call error.
type Attempt func(context.Context) (bool, time.Duration, error)

func (p Policy) Do(ctx context.Context, call Attempt) error {
	for n := 0; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		retry, delay, err := call(ctx)
		if err == nil || !retry || n+1 >= p.Attempts {
			return err
		}
		if delay < 0 {
			delay = p.delay(n)
		}
		if end, ok := ctx.Deadline(); ok && delay >= time.Until(end) {
			return err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
