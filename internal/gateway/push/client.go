package push

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/saywich/tripgo/internal/domain/trip"
	api "github.com/saywich/tripgo/internal/generated/push/v1"
	"github.com/saywich/tripgo/internal/infra/rpctrace"
)

type Client struct {
	connection *grpc.ClientConn
	push       api.PushServiceClient
	timeout    time.Duration
	tracer     trace.Tracer
	propagator propagation.TextMapPropagator
	duration   metric.Float64Histogram
	logger     *slog.Logger
}

func New(address string, timeout time.Duration, tracer trace.Tracer, propagator propagation.TextMapPropagator, meter metric.Meter, logger *slog.Logger) (*Client, error) {
	duration, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}

	connection, err := grpc.NewClient(address,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDisableServiceConfig(),
	)
	if err != nil {
		return nil, fmt.Errorf("create push connection: %w", err)
	}

	return &Client{
		connection: connection, push: api.NewPushServiceClient(connection), timeout: timeout,
		tracer: tracer, propagator: propagator, duration: duration, logger: logger,
	}, nil
}

func (c *Client) Close() error {
	return c.connection.Close()
}

func (c *Client) RequestPosition(ctx context.Context, t trip.StaleTrip) (err error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	const method = api.PushService_SendPush_FullMethodName
	ctx, span := c.tracer.Start(ctx, method, trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()

	headers, _ := metadata.FromOutgoingContext(ctx)
	if headers == nil {
		headers = metadata.MD{}
	}
	c.propagator.Inject(ctx, rpctrace.Carrier(headers))
	ctx = metadata.NewOutgoingContext(ctx, headers)

	requestID, err := uuid.NewRandom()
	if err != nil {
		return fmt.Errorf("generate push request ID: %w", err)
	}

	started := time.Now()
	_, err = c.push.SendPush(ctx, &api.SendPushRequest{
		RequestId: requestID.String(), RecipientId: t.DriverID.String(),
		Kind: api.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{"trip_id": t.ID.String()},
	})

	code := status.Code(err)
	c.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(
		attribute.String("rpc.method", method), attribute.Int("rpc.grpc.status_code", int(code)),
	))

	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "push request failed")
		c.logger.WarnContext(ctx, "push request failed", "code", code.String(), "trip_id", t.ID, "error", err)
	}

	return err
}
