package container

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"

	"github.com/saywich/tripgo/internal/config"
	"github.com/saywich/tripgo/internal/consumer/tripcommands"
	"github.com/saywich/tripgo/internal/gateway/push"
	tripgrpc "github.com/saywich/tripgo/internal/grpc/trip"
	"github.com/saywich/tripgo/internal/http/middleware"
	createhttp "github.com/saywich/tripgo/internal/http/trip/create"
	finishhttp "github.com/saywich/tripgo/internal/http/trip/finish"
	gethttp "github.com/saywich/tripgo/internal/http/trip/get"
	positionshttp "github.com/saywich/tripgo/internal/http/trip/positions"
	"github.com/saywich/tripgo/internal/infra/cache"
	"github.com/saywich/tripgo/internal/infra/kafka"
	"github.com/saywich/tripgo/internal/infra/postgres/transaction"
	"github.com/saywich/tripgo/internal/infra/telemetry"
	repo "github.com/saywich/tripgo/internal/repository/trip"
	createuc "github.com/saywich/tripgo/internal/usecase/trip/create"
	finishuc "github.com/saywich/tripgo/internal/usecase/trip/finish"
	getuc "github.com/saywich/tripgo/internal/usecase/trip/get"
	positionsuc "github.com/saywich/tripgo/internal/usecase/trip/positions"
	"github.com/saywich/tripgo/internal/worker/idempotency"
	"github.com/saywich/tripgo/internal/worker/positions"
)

type Container struct {
	Server     *http.Server
	GRPC       *grpc.Server
	GRPCHealth *health.Server
	Logger     *slog.Logger
	Close      func(context.Context) error
}

func New(ctx context.Context, c *config.Config) (*Container, error) {
	logger, shutdown, err := telemetry.New(ctx, c.LogLevel)
	if err != nil {
		return nil, err
	}

	pc, err := pgxpool.ParseConfig(c.DatabaseURL)
	if err != nil {
		_ = shutdown(ctx)

		return nil, err
	}

	pc.MaxConns = int32(c.DatabaseMaxConns) //nolint:gosec // Config validates the value fits int32.
	pc.MinConns = int32(c.DatabaseMinConns) //nolint:gosec // Config validates min <= max <= MaxInt32.
	pc.MaxConnLifetime = c.DatabaseMaxConnLifetime
	pc.ConnConfig.ConnectTimeout = c.DatabaseConnectTimeout
	tracer, err := telemetry.NewQueryTracer(otel.Meter("trip-service/postgres"))
	if err != nil {
		_ = shutdown(ctx)

		return nil, err
	}

	pc.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		_ = shutdown(ctx)

		return nil, err
	}

	closeAll := func(ctx context.Context) error { pool.Close(); return shutdown(ctx) }
	pingCtx, cancelPing := context.WithTimeout(ctx, c.DatabaseConnectTimeout)
	defer cancelPing()

	if err := pool.Ping(pingCtx); err != nil {
		_ = closeAll(ctx)

		return nil, err
	}

	tx := transaction.NewManager(pool)
	trips := repo.NewRepository(pool, c.DatabaseQueryTimeout)
	history := repo.NewStatusHistoryRepository(pool, c.DatabaseQueryTimeout)
	idem := repo.NewIdempotencyRepository(pool, c.DatabaseQueryTimeout, c.IdempotencyKeyRetention)
	meter := otel.Meter("trip-service")
	created, err := meter.Int64Counter("tripgo.trips.created")
	if err != nil {
		_ = closeAll(ctx)

		return nil, err
	}

	completed, err := meter.Int64Counter("tripgo.trips.completed")
	if err != nil {
		_ = closeAll(ctx)

		return nil, err
	}

	broker, err := kafka.NewClient(c.Events.Brokers)
	if err != nil {
		_ = closeAll(ctx)
		return nil, err
	}

	closeDatabaseAndTelemetry := closeAll
	closeAll = func(ctx context.Context) error {
		broker.Close()
		return closeDatabaseAndTelemetry(ctx)
	}

	cfg := c.Resilience
	cached, err := cache.New(cfg.Shards, cfg.Entries, cfg.TTL, trips.SearchByID, meter)
	if err != nil {
		_ = closeAll(ctx)
		return nil, err
	}
	trips.OnChange(cached.Invalidate)
	producer, err := kafka.NewProducer(broker, c.Events.EventsTopic, logger, meter, cfg.Retry)
	if err != nil {
		_ = closeAll(ctx)
		return nil, err
	}

	createTrip := createuc.New(trips, tx, history, logger, created)
	getTrip := getuc.New(cached)
	finishTrip := finishuc.New(trips, tx, history, logger, completed, producer)
	commandConsumer, err := kafka.NewConsumer(c.Events.Brokers, c.Events.CommandsTopic, c.Events.DeadLetterTopic,
		c.Events.ConsumerGroup, broker, tripcommands.New(createTrip, tx, trips), logger, meter, cfg.Retry)
	if err != nil {
		_ = closeAll(ctx)
		return nil, err
	}

	router := chi.NewRouter()
	router.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
	router.Get("/ready", func(w http.ResponseWriter, r *http.Request) {
		status := "ok"
		w.Header().Set("Content-Type", "application/json; charset=utf-8")

		if pool.Ping(r.Context()) != nil {
			status = "unavailable"
			w.WriteHeader(503)
		}

		_ = json.NewEncoder(w).Encode(map[string]string{"status": status})
	})
	router.Method(
		"POST",
		"/api/v1/trips",
		middleware.NewIdempotencyMiddleware(tx, idem).
			Wrap(createhttp.New(createTrip)),
	)
	router.Method("GET", "/api/v1/trips/{tripID}", gethttp.New(getTrip))
	router.Method(
		"POST",
		"/api/v1/trips/{tripID}/finish",
		finishhttp.New(finishTrip))

	positionConfig := c.Positions
	positionTracer := otel.Tracer("trip-service/positions")

	saved, err := meter.Int64Counter("tripgo.positions.saved")
	if err != nil {
		_ = closeAll(ctx)
		return nil, err
	}

	pushClient, err := push.New(cfg, positionConfig.PushAddress, positionConfig.RequestTimeout, positionTracer, otel.GetTextMapPropagator(), meter, logger)
	if err != nil {
		_ = closeAll(ctx)
		return nil, err
	}

	positionPool, err := positions.New(trips, pushClient, positions.Config{
		StaleAfter:     positionConfig.StaleAfter,
		RequestTimeout: positionConfig.RequestTimeout,
		Workers:        positionConfig.Workers,
		Capacity:       positionConfig.QueueSize,
		BatchSize:      positionConfig.BatchSize,
		Priority:       positionConfig.Priority,
	}, logger, positionTracer, meter)
	if err != nil {
		_ = pushClient.Close()
		_ = closeAll(ctx)
		return nil, err
	}

	positionUsecase := positionsuc.New(trips, tx, positionPool, saved, time.Now)
	positionsHandler := positionshttp.New(positionUsecase, logger)
	const positionsRoute = "/api/v1/trips/{tripID}/positions"
	router.Get(positionsRoute, positionsHandler.List)
	router.Post(positionsRoute, positionsHandler.Save)

	grpcServer, grpcHealth, err := tripgrpc.Transport(tripgrpc.New(createTrip, getTrip, finishTrip, positionUsecase), logger, meter)
	if err != nil {
		_ = pushClient.Close()
		_ = closeAll(ctx)
		return nil, err
	}

	handler, err := middleware.Wrap(router, logger, meter)
	if err != nil {
		_ = pushClient.Close()
		_ = closeAll(ctx)

		return nil, err
	}

	matched := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := chi.NewRouteContext()
		router.Match(rc, r.Method, r.URL.Path)
		r = r.WithContext(middleware.WithRoute(r.Context(), rc.RoutePattern()))
		handler.ServeHTTP(w, r)
	})

	stopConsumer := commandConsumer.Start(ctx)

	lifetime := context.WithoutCancel(ctx)
	stopPositions := positionPool.Start(lifetime, positions.ClockTicker{Ticker: time.NewTicker(positionConfig.CheckInterval)})
	idemCtx, stopIdempotency := context.WithCancel(lifetime)
	cacheDone := make(chan struct{})
	go func() { defer close(cacheDone); cached.Run(idemCtx) }()
	idemDone := make(chan struct{})

	go func() {
		defer close(idemDone)
		idempotency.New(idem, logger).Run(idemCtx)
	}()

	return &Container{
		Server: &http.Server{
			Addr:              c.HTTPAddress,
			Handler:           matched,
			ReadTimeout:       c.HTTPReadTimeout,
			ReadHeaderTimeout: c.HTTPReadHeaderTimeout,
			WriteTimeout:      c.HTTPWriteTimeout,
			IdleTimeout:       c.HTTPIdleTimeout,
		},
		GRPC:       grpcServer,
		GRPCHealth: grpcHealth,
		Logger:     logger,
		Close: func(ctx context.Context) error {
			stopIdempotency()
			err := stopPositions(ctx)
			<-idemDone
			<-cacheDone

			consumerErr := stopConsumer(ctx)

			return errors.Join(err, consumerErr, pushClient.Close(), closeAll(ctx))
		},
	}, nil
}
