package kafka

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
)

type handleFunc func(context.Context, []byte) (bool, error)

func (f handleFunc) Handle(ctx context.Context, body []byte) (bool, error) {
	return f(ctx, body)
}

type senderFunc func(context.Context, ...*kgo.Record) kgo.ProduceResults

func (f senderFunc) Produce(ctx context.Context, record *kgo.Record, callback func(*kgo.Record, error)) {
	callback(record, f(ctx, record).FirstErr())
}

func TestPartitionMovesPastDeadLetter(t *testing.T) {
	var seen []string
	var published *kgo.Record
	meter := noop.NewMeterProvider().Meter("test")
	total, err := meter.Int64Counter("tripgo.commands.consumed")
	if err != nil {
		t.Fatal(err)
	}

	c := &Consumer{
		dlq: "trip.commands.v1.dlq", logger: slog.New(slog.NewTextHandler(io.Discard, nil)), total: total,
		handler: handleFunc(func(_ context.Context, raw []byte) (bool, error) {
			seen = append(seen, string(raw))
			if string(raw) == "broken" {
				return false, errors.New("bad payload")
			}

			return string(raw) == "duplicate", nil
		}),
		client: senderFunc(func(_ context.Context, records ...*kgo.Record) kgo.ProduceResults {
			published = records[0]
			return kgo.ProduceResults{{Record: published}}
		}),
	}

	records := []*kgo.Record{
		{Value: []byte("valid")},
		{Value: []byte("duplicate")},
		{Value: []byte("broken"), Key: []byte("driver"), Topic: "trip.commands.v1", Partition: 2, Offset: 9},
		{Value: []byte("next")},
	}
	last, err := c.processPartition(context.Background(), context.Background(), records)
	if err != nil || last != records[3] || !reflect.DeepEqual(seen, []string{"valid", "duplicate", "broken", "next"}) {
		t.Fatalf("processing stopped: seen=%v, last=%v, err=%v", seen, last, err)
	}

	if published == nil || published.Topic != c.dlq || string(published.Key) != "driver" || string(published.Value) != "broken" {
		t.Fatalf("unexpected DLQ message: %+v", published)
	}

	headers := headerCarrier{&published.Headers}
	for key, expected := range map[string]string{
		"dlq.reason": "processing_error", "dlq.error": "bad payload", "dlq.original_topic": "trip.commands.v1",
		"dlq.original_partition": "2", "dlq.original_offset": "9",
	} {
		if got := headers.Get(key); got != expected {
			t.Errorf("%s = %q, want %q", key, got, expected)
		}
	}

	if headers.Get("dlq.occurred_at") == "" {
		t.Error("missing DLQ timestamp")
	}
}
