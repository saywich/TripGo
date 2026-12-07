package kafka

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/saywich/tripgo/internal/domain/trip"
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
