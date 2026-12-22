package push

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	grpcCodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/saywich/tripgo/internal/config"
	"github.com/saywich/tripgo/internal/domain/trip"
	api "github.com/saywich/tripgo/internal/generated/push/v1"
	"github.com/saywich/tripgo/internal/infra/resilience"
	"github.com/saywich/tripgo/internal/infra/rpctrace"
)

type Client struct {
	breaker    breaker
	policy     resilience.Policy
	bucket     *resilience.Bucket
	decisions  metric.Int64Counter
	connection *grpc.ClientConn
	push       api.PushServiceClient
	timeout    time.Duration
	tracer     trace.Tracer
	propagator propagation.TextMapPropagator
	duration   metric.Float64Histogram
	logger     *slog.Logger
}

func New(cfg config.Resilience, address string, timeout time.Duration, tracer trace.Tracer, propagator propagation.TextMapPropagator, meter metric.Meter, logger *slog.Logger) (*Client, error) {
	duration, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}

	decisions, err := meter.Int64Counter("tripgo.ratelimit.decisions")
	if err != nil {
		return nil, err
	}
	transitions, err := meter.Int64Counter("tripgo.breaker.transitions")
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
		breaker: breaker{state: closed, threshold: cfg.Failures, required: cfg.Successes, pause: cfg.Pause, transitions: transitions},
		policy:  cfg.Retry, bucket: resilience.NewBucket(cfg.RPS, cfg.Burst), decisions: decisions,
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

	requestID, err := uuid.NewRandom()
	if err != nil {
		return fmt.Errorf("generate push request ID: %w", err)
	}

	req := &api.SendPushRequest{
		RequestId: requestID.String(), RecipientId: t.DriverID.String(),
		Kind: api.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{"trip_id": t.ID.String()},
	}
	return c.policy.Do(ctx, func(ctx context.Context) (bool, time.Duration, error) {
		generation, err := c.breaker.admit(ctx)
		if err != nil {
			return false, -1, err
		}
		if !c.bucket.Allow() {
			c.breaker.finish(ctx, generation, false, false)
			c.decisions.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "rejected")))
			return false, -1, errors.New("push rate limit exceeded")
		}
		c.decisions.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "allowed")))
		retry, delay, err := c.send(ctx, req)
		canRetry := c.breaker.finish(ctx, generation, retry && !errors.Is(ctx.Err(), context.Canceled), err == nil)
		return retry && canRetry, delay, err
	})
}

func (c *Client) send(ctx context.Context, req *api.SendPushRequest) (bool, time.Duration, error) {
	const method = api.PushService_SendPush_FullMethodName
	ctx, span := c.tracer.Start(ctx, method, trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()

	headers, _ := metadata.FromOutgoingContext(ctx)
	if headers == nil {
		headers = metadata.MD{}
	}
	c.propagator.Inject(ctx, rpctrace.Carrier(headers))
	ctx = metadata.NewOutgoingContext(ctx, headers)

	started := time.Now()
	var header, trailer metadata.MD
	_, err := c.push.SendPush(ctx, req, grpc.Header(&header), grpc.Trailer(&trailer))
	code := status.Code(err)
	c.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(
		attribute.String("rpc.method", method), attribute.Int("rpc.grpc.status_code", int(code)),
	))

	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "push request failed")
		c.logger.WarnContext(ctx, "push request failed", "code", code.String(), "trip_id", req.Data["trip_id"], "error", err)
	}

	switch code {
	case grpcCodes.ResourceExhausted:
		return true, retryAfter(metadata.Join(header, trailer)), err
	case grpcCodes.Unavailable, grpcCodes.DeadlineExceeded, grpcCodes.Internal:
		return true, -1, err
	default:
		return false, -1, err
	}
}

func retryAfter(md metadata.MD) time.Duration {
	for _, raw := range md.Get("retry-after") {
		if seconds, err := strconv.ParseUint(raw, 10, 32); err == nil {
			return time.Duration(seconds) * time.Second
		}
		if at, err := http.ParseTime(raw); err == nil {
			return max(0, time.Until(at))
		}
	}
	return -1
}
