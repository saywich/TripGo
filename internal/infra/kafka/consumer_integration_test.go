//go:build integration

package kafka_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/saywich/tripgo/internal/consumer/tripcommands"
	"github.com/saywich/tripgo/internal/infra/kafka"
	"github.com/saywich/tripgo/internal/infra/postgres/transaction"
	"github.com/saywich/tripgo/internal/infra/resilience"
	repository "github.com/saywich/tripgo/internal/repository/trip"
	"github.com/saywich/tripgo/internal/usecase/trip/create"
)

func TestConsumeTripCommand(t *testing.T) {
	brokers := os.Getenv("BROKER_BROKERS")
	db := os.Getenv("DATABASE_URL")
	commands := os.Getenv("TRIP_COMMANDS_TOPIC")
	dlq := os.Getenv("TRIP_COMMANDS_DLQ_TOPIC")
	group := os.Getenv("CONSUMER_GROUP")
	if brokers == "" || db == "" || commands == "" || dlq == "" || group == "" {
		t.Fatal("expected PostgreSQL and Kafka settings from tripgoctl connect")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	client, err := kafka.NewClient(strings.Split(brokers, ","))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	driverID := uuid.New()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		if _, err := pool.Exec(cleanup, "DELETE FROM trips WHERE driver_id = $1", driverID); err != nil {
			t.Error(err)
		}
	}()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	meter := noop.NewMeterProvider().Meter("test")
	created, err := meter.Int64Counter("tripgo.trips.created")
	if err != nil {
		t.Fatal(err)
	}

	tx := transaction.NewManager(pool)
	trips := repository.NewRepository(pool, 3*time.Second)
	history := repository.NewStatusHistoryRepository(pool, 3*time.Second)
	createTrip := create.New(trips, tx, history, logger, created)
	handler := tripcommands.New(createTrip, tx, trips)

	consumer, err := kafka.NewConsumer(strings.Split(brokers, ","), commands, dlq, group, client, handler, logger, meter, resilience.Policy{Attempts: 3})
	if err != nil {
		t.Fatal(err)
	}

	stop := consumer.Start(ctx)
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := stop(shutdown); err != nil {
			t.Error(err)
		}
	}()

	id := uuid.New()
	payload, err := json.Marshal(map[string]any{
		"command_id": id, "user_id": uuid.New(), "driver_id": driverID, "price": 25,
		"start_point": map[string]int{"latitude": 0, "longitude": 0},
		"end_point":   map[string]int{"latitude": 1, "longitude": 1},
		"issued_at":   time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}

	key := []byte(driverID.String())
	reader, err := kgo.NewClient(kgo.SeedBrokers(strings.Split(brokers, ",")...), kgo.ConsumeTopics(dlq),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	first := &kgo.Record{Topic: commands, Key: key, Value: payload}
	second := &kgo.Record{Topic: commands, Key: key, Value: payload}
	broken := &kgo.Record{Topic: commands, Key: key, Value: []byte("{broken")}
	if err := client.ProduceSync(ctx, first, second, broken).FirstErr(); err != nil {
		t.Fatal(err)
	}

	admin := kadm.NewClient(client)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		offsets, err := admin.FetchOffsets(ctx, group)
		if offset, ok := offsets.Lookup(commands, broken.Partition); err == nil && ok && offset.Err == nil && offset.At > broken.Offset {
			break
		}

		select {
		case <-ctx.Done():
			t.Fatalf("command offsets were not committed: %v", ctx.Err())
		case <-ticker.C:
		}
	}

	for {
		fetches := reader.PollRecords(ctx, 32)
		if ctx.Err() != nil {
			t.Fatal("broken command was not delivered to DLQ")
		}

		found := false
		fetches.EachRecord(func(record *kgo.Record) {
			if string(record.Key) != string(key) {
				return
			}

			if string(record.Value) != string(broken.Value) {
				t.Fatalf("unexpected DLQ message for duplicate command: %s", record.Value)
			}

			found = true
		})
		if found {
			break
		}
	}

	var inboxCount, tripCount int
	err = pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM processed_commands c JOIN trips t ON c.trip_id = t.id
			 WHERE c.command_id = $1 AND t.driver_id = $2),
			(SELECT count(*) FROM trips WHERE driver_id = $2)
	`, id, driverID).Scan(&inboxCount, &tripCount)
	if err != nil || inboxCount != 1 || tripCount != 1 {
		t.Fatalf("trip count %d, inbox count %d, query error %v", tripCount, inboxCount, err)
	}
}
