package push

import (
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	"google.golang.org/grpc/metadata"
)

func TestBreaker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		b := breaker{state: closed, threshold: 2, required: 2, pause: time.Second, transitions: noop.Int64Counter{}}
		call := func(failed bool, want string) {
			t.Helper()
			g, err := b.admit(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if b.state == halfOpen {
				if _, err := b.admit(ctx); err == nil {
					t.Fatal("concurrent probe")
				}
			}
			b.finish(ctx, g, failed, !failed)
			if b.state != want {
				t.Fatal(b.state)
			}
		}
		call(true, closed)
		call(true, open)
		if _, err := b.admit(ctx); err == nil {
			t.Fatal("open allowed request")
		}
		<-time.After(time.Second)
		call(true, open)
		<-time.After(time.Second)
		call(false, halfOpen)
		call(false, closed)
	})
}

func TestRetryAfter(t *testing.T) {
	for raw, want := range map[string]time.Duration{"2": 2 * time.Second, "0": 0, "bad": -1} {
		if d := retryAfter(metadata.Pairs("retry-after", raw)); d != want {
			t.Fatal(d)
		}
	}
}
