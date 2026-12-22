package kafka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/errgroup"

	"github.com/saywich/tripgo/internal/domain/trip"
	"github.com/saywich/tripgo/internal/infra/resilience"
)

type commandHandler interface {
	Handle(context.Context, []byte) (duplicate bool, err error)
}

type Consumer struct {
	policy  resilience.Policy
	brokers []string
	topic   string
	dlq     string
	group   string
	client  sender
	handler commandHandler
	logger  *slog.Logger
	total   metric.Int64Counter
	lag     metric.Int64Gauge
	admin   *kadm.Client
}

func NewConsumer(brokers []string, topic, dlq, group string, client *kgo.Client, handler commandHandler, logger *slog.Logger, meter metric.Meter, policy resilience.Policy) (*Consumer, error) {
	total, err := meter.Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, err
	}

	lag, err := meter.Int64Gauge("tripgo.consumer.lag")
	if err != nil {
		return nil, err
	}

	return &Consumer{
		brokers: brokers, topic: topic, dlq: dlq, group: group, policy: policy, client: client, handler: handler,
		logger: logger, total: total, lag: lag, admin: kadm.NewClient(client),
	}, nil
}

func (c *Consumer) Start(ctx context.Context) func(context.Context) error {
	pollCtx, stopPoll := context.WithCancel(ctx)
	workCtx, cancelWork := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})

	go func() {
		defer close(done)
		defer cancelWork()

		var workers sync.WaitGroup
		workers.Go(func() { c.monitorLag(pollCtx) })
		c.run(pollCtx, workCtx)
		workers.Wait()
	}()

	return func(shutdown context.Context) error {
		stopPoll()

		select {
		case <-done:
			return nil
		case <-shutdown.Done():
			cancelWork()
			<-done
			return shutdown.Err()
		}
	}
}

func (c *Consumer) run(pollCtx, workCtx context.Context) {
	c.logger.InfoContext(pollCtx, "trip command consumer started")
	defer c.logger.InfoContext(pollCtx, "trip command consumer stopped")

	for pollCtx.Err() == nil {
		err := c.consume(pollCtx, workCtx)
		if pollCtx.Err() != nil {
			return
		}

		c.logger.ErrorContext(pollCtx, "restart trip command consumer", "error", err)

		select {
		case <-pollCtx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (c *Consumer) consume(pollCtx, workCtx context.Context) error {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(c.brokers...),
		kgo.ConsumerGroup(c.group),
		kgo.ConsumeTopics(c.topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
	)
	if err != nil {
		return err
	}
	defer client.CloseAllowingRebalance()

	for pollCtx.Err() == nil {
		fetches := client.PollRecords(pollCtx, 16)
		if pollCtx.Err() != nil {
			break
		}

		for _, fetchErr := range fetches.Errors() {
			c.logger.WarnContext(pollCtx, "fetch trip commands", "topic", fetchErr.Topic, "partition", fetchErr.Partition, "error", fetchErr.Err)
		}

		err := c.processBatch(pollCtx, workCtx, client, fetches)
		client.AllowRebalance()
		if err != nil {
			return err
		}
	}

	return pollCtx.Err()
}

func (c *Consumer) processBatch(pollCtx, workCtx context.Context, client *kgo.Client, fetches kgo.Fetches) error {
	var group errgroup.Group
	group.SetLimit(4)

	var mu sync.Mutex
	var offsets []*kgo.Record
	fetches.EachPartition(func(partition kgo.FetchTopicPartition) {
		group.Go(func() error {
			last, err := c.processPartition(pollCtx, workCtx, partition.Records)
			if last != nil {
				mu.Lock()
				offsets = append(offsets, last)
				mu.Unlock()
			}

			return err
		})
	})

	processErr := group.Wait()
	if len(offsets) == 0 {
		return processErr
	}

	ctx, cancel := context.WithTimeout(workCtx, 5*time.Second)
	defer cancel()

	if err := client.CommitRecords(ctx, offsets...); err != nil {
		return errors.Join(processErr, fmt.Errorf("commit command offsets: %w", err))
	}

	return processErr
}

func (c *Consumer) processPartition(pollCtx, workCtx context.Context, records []*kgo.Record) (*kgo.Record, error) {
	var last *kgo.Record
	for _, record := range records {
		if pollCtx.Err() != nil {
			break
		}

		if err := c.process(workCtx, record); err != nil {
			return last, err
		}

		last = record
	}

	return last, nil
}

func (c *Consumer) process(ctx context.Context, record *kgo.Record) error {
	ctx = otel.GetTextMapPropagator().Extract(ctx, headerCarrier{&record.Headers})
	ctx, span := otel.Tracer("trip-service/kafka").Start(ctx, "consume", trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(attribute.String("messaging.destination.name", record.Topic)))
	defer span.End()

	result := "ok"
	handleCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	duplicate, err := c.handler.Handle(handleCtx, record.Value)
	cancel()
	if err != nil {
		span.RecordError(err)

		dlq := deadLetter(c.dlq, record, err, time.Now())
		otel.GetTextMapPropagator().Inject(ctx, headerCarrier{&dlq.Headers})
		publishCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		publishErr := publish(publishCtx, c.client, c.policy, dlq)
		cancel()
		if publishErr != nil {
			return fmt.Errorf("publish command to DLQ: %w", publishErr)
		}

		c.logger.ErrorContext(ctx, "trip command sent to DLQ", "topic", record.Topic,
			"partition", record.Partition, "offset", record.Offset, "error", err)
		result = "dlq"
	} else if duplicate {
		result = "duplicate"
	}

	c.total.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	return nil
}

func deadLetter(topic string, original *kgo.Record, err error, occurredAt time.Time) *kgo.Record {
	reason := "processing_error"
	var validation *trip.ValidationError

	switch {
	case errors.As(err, &validation):
		reason = "invalid_command"
	case errors.Is(err, trip.ErrDriverBusy):
		reason = "driver_busy"
	}

	headers := append([]kgo.RecordHeader(nil), original.Headers...)
	headers = append(headers,
		kgo.RecordHeader{Key: "dlq.reason", Value: []byte(reason)},
		kgo.RecordHeader{Key: "dlq.error", Value: []byte(err.Error())},
		kgo.RecordHeader{Key: "dlq.original_topic", Value: []byte(original.Topic)},
		kgo.RecordHeader{Key: "dlq.original_partition", Value: []byte(strconv.FormatInt(int64(original.Partition), 10))},
		kgo.RecordHeader{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(original.Offset, 10))},
		kgo.RecordHeader{Key: "dlq.occurred_at", Value: []byte(occurredAt.UTC().Format(time.RFC3339Nano))},
	)

	return &kgo.Record{Topic: topic, Key: original.Key, Value: original.Value, Headers: headers}
}

func (c *Consumer) monitorLag(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		requestCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		groups, err := c.admin.Lag(requestCtx, c.group)
		cancel()

		if err == nil {
			group, exists := groups[c.group]
			if exists && group.Error() == nil {
				c.lag.Record(ctx, group.Lag.Total())
			}
		}
	}
}
