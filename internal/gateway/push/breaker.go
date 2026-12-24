package push

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const (
	closed   = "closed"
	open     = "open"
	halfOpen = "half-open"
)

var errOpen = errors.New("push circuit open")

type breaker struct {
	mu                  sync.Mutex
	state               string
	generation          uint64
	failures, successes int
	threshold, required int
	pause               time.Duration
	until               time.Time
	probing             bool
	transitions         metric.Int64Counter
}

func (b *breaker) transition(ctx context.Context, state string) {
	b.transitions.Add(ctx, 1, metric.WithAttributes(attribute.String("from", b.state), attribute.String("to", state)))
	b.state = state
	b.generation++
	b.failures, b.successes = 0, 0
	if state == open {
		b.until = time.Now().Add(b.pause)
	}
}

func (b *breaker) admit(ctx context.Context) (uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == open {
		if time.Now().Before(b.until) {
			return 0, errOpen
		}
		b.transition(ctx, halfOpen)
	}
	if b.probing {
		return 0, errOpen
	}
	b.probing = b.state == halfOpen
	return b.generation, nil
}

// Ignore late responses from requests admitted before the last transition.
func (b *breaker) finish(ctx context.Context, generation uint64, failed, success bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if generation != b.generation {
		return false
	}
	b.probing = false
	switch {
	case failed:
		b.failures++
		if b.state == halfOpen || b.failures >= b.threshold {
			b.transition(ctx, open)
			return false
		}
	case success:
		b.failures = 0
		if b.state == halfOpen {
			b.successes++
			if b.successes >= b.required {
				b.transition(ctx, closed)
			}
		}
	}
	return true
}
