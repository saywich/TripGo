package kafka

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/saywich/tripgo/internal/domain/trip"
	"github.com/saywich/tripgo/internal/infra/resilience"
)

func TestTripCompletedRecord(t *testing.T) {
	now := time.Now().UTC()
	value := trip.Trip{
		ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(),
		Price: 1450, StartedAt: now.Add(-time.Hour), FinishedAt: &now,
	}

	record, err := completedRecord("trip.events.v1", value, now)
	if err != nil {
		t.Fatal(err)
	}

	var event completedEvent
	if err := json.Unmarshal(record.Value, &event); err != nil {
		t.Fatal(err)
	}

	headers := headerCarrier{&record.Headers}
	if record.Topic != "trip.events.v1" || string(record.Key) != value.ID.String() ||
		headers.Get("event_type") != "trip.completed" || headers.Get("event_id") != event.ID.String() ||
		headers.Get("content-type") != "application/json" {
		t.Fatalf("unexpected record: %+v", record)
	}

	if event.ID == uuid.Nil || event.Type != "trip.completed" || event.TripID != value.ID ||
		event.UserID != value.UserID || event.DriverID != value.DriverID || event.Price != value.Price ||
		!event.StartedAt.Equal(value.StartedAt) || !event.FinishedAt.Equal(now) || !event.OccurredAt.Equal(now) {
		t.Fatalf("unexpected event: %+v", event)
	}
}

func TestPublishRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempts := 0
		client := senderFunc(func(_ context.Context, records ...*kgo.Record) kgo.ProduceResults {
			attempts++
			if string(records[0].Value) != "event" {
				t.Fatal("payload changed")
			}
			if attempts == 1 {
				return kgo.ProduceResults{{Err: kerr.RequestTimedOut}}
			}
			return kgo.ProduceResults{{Err: kerr.InvalidTopicException}}
		})
		policy := resilience.Policy{Attempts: 3, Initial: time.Second, Max: time.Second, Multiplier: 2}
		start := time.Now()
		err := publish(t.Context(), client, policy, &kgo.Record{Value: []byte("event")})
		if err != kerr.InvalidTopicException || attempts != 2 || time.Since(start) != time.Second {
			t.Fatal(err, attempts)
		}
	})
}
