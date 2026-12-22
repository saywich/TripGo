package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/saywich/tripgo/internal/domain/trip"
	"github.com/saywich/tripgo/internal/infra/resilience"
)

const completedType = "trip.completed"

type sender interface {
	Produce(context.Context, *kgo.Record, func(*kgo.Record, error))
}

type Producer struct {
	policy   resilience.Policy
	client   sender
	topic    string
	logger   *slog.Logger
	total    metric.Int64Counter
	duration metric.Float64Histogram
}

type completedEvent struct {
	ID         uuid.UUID `json:"event_id"`
	Type       string    `json:"event_type"`
	TripID     trip.ID   `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

func NewClient(brokers []string) (*kgo.Client, error) {
	return kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.RecordRetries(0), kgo.RecordDeliveryTimeout(3*time.Second))
}

func NewProducer(client sender, topic string, logger *slog.Logger, meter metric.Meter, policy resilience.Policy) (*Producer, error) {
	total, err := meter.Int64Counter("tripgo.events.published")
	if err != nil {
		return nil, err
	}

	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}

	return &Producer{policy: policy, client: client, topic: topic, logger: logger, total: total, duration: duration}, nil
}

func (p *Producer) TripCompleted(ctx context.Context, value trip.Trip) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	started := time.Now()
	ctx, span := otel.Tracer("trip-service/kafka").Start(ctx, "publish",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(attribute.String("messaging.destination.name", p.topic)))
	defer span.End()

	record, err := completedRecord(p.topic, value, started)
	if err == nil {
		otel.GetTextMapPropagator().Inject(ctx, headerCarrier{&record.Headers})
		err = publish(ctx, p.client, p.policy, record)
	}

	result := "ok"
	if err != nil {
		result = "error"
		span.RecordError(err)
		p.logger.ErrorContext(ctx, "publish trip completion", "trip_id", value.ID, "error", err)
	}

	p.total.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", completedType), attribute.String("result", result)))
	p.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attribute.String("messaging.destination.name", p.topic)))
}

func completedRecord(topic string, value trip.Trip, now time.Time) (*kgo.Record, error) {
	if value.FinishedAt == nil {
		return nil, errors.New("completed trip has no finish time")
	}

	id, err := uuid.NewRandom()
	if err != nil {
		return nil, err
	}

	body, err := json.Marshal(completedEvent{
		ID: id, Type: completedType, TripID: value.ID, UserID: value.UserID, DriverID: value.DriverID,
		Price: value.Price, StartedAt: value.StartedAt.UTC(), FinishedAt: value.FinishedAt.UTC(), OccurredAt: now.UTC(),
	})
	if err != nil {
		return nil, err
	}

	return &kgo.Record{
		Topic: topic, Key: []byte(value.ID.String()), Value: body, Headers: []kgo.RecordHeader{
			{Key: "event_type", Value: []byte(completedType)},
			{Key: "event_id", Value: []byte(id.String())},
			{Key: "content-type", Value: []byte("application/json")},
		},
	}, nil
}

type headerCarrier struct {
	headers *[]kgo.RecordHeader
}

func (c headerCarrier) Get(key string) string {
	for _, header := range *c.headers {
		if strings.EqualFold(header.Key, key) {
			return string(header.Value)
		}
	}

	return ""
}

func (c headerCarrier) Set(key, value string) {
	for index, header := range *c.headers {
		if strings.EqualFold(header.Key, key) {
			(*c.headers)[index].Value = []byte(value)
			return
		}
	}

	*c.headers = append(*c.headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
}

func (c headerCarrier) Keys() []string {
	keys := make([]string, 0, len(*c.headers))
	for _, header := range *c.headers {
		keys = append(keys, header.Key)
	}

	return keys
}

func publish(ctx context.Context, client sender, policy resilience.Policy, record *kgo.Record) error {
	return policy.Do(ctx, func(ctx context.Context) (bool, time.Duration, error) {
		copyRecord := *record
		// An in-flight idempotent write can outlive ctx. Let its callback finish
		// without blocking the caller or starting a second write after expiry.
		done := make(chan error, 1)
		client.Produce(ctx, &copyRecord, func(_ *kgo.Record, err error) { done <- err })
		var err error
		select {
		case <-ctx.Done():
			return false, -1, ctx.Err()
		case err = <-done:
		}
		var network net.Error
		retry := kerr.IsRetriable(err) || errors.Is(err, kgo.ErrRecordTimeout) || errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &network) && network.Timeout())
		return retry, -1, err
	})
}
