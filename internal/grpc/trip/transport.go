package trip

import (
	"context"
	"log/slog"
	"runtime/debug"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthapi "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"

	api "github.com/saywich/tripgo/internal/generated/trip/v1"
	"github.com/saywich/tripgo/internal/infra/rpctrace"
)

func Transport(handler *Server, logger *slog.Logger, meter metric.Meter) (*grpc.Server, *health.Server, error) {
	duration, err := meter.Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, nil, err
	}

	server := grpc.NewServer(grpc.ChainUnaryInterceptor(
		traceRequest, logRequest(logger), measure(duration), recoverRequest(logger),
	))
	api.RegisterTripServiceServer(server, handler)

	healthServer := health.NewServer()
	healthServer.SetServingStatus(api.TripService_ServiceDesc.ServiceName, healthapi.HealthCheckResponse_SERVING)
	healthapi.RegisterHealthServer(server, healthServer)
	reflection.Register(server)

	return server, healthServer, nil
}

func traceRequest(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	headers, _ := metadata.FromIncomingContext(ctx)
	ctx = otel.GetTextMapPropagator().Extract(ctx, rpctrace.Carrier(headers))
	ctx, span := otel.Tracer("trip-service/grpc").Start(ctx, info.FullMethod, trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()

	response, err := next(ctx, req)
	if err != nil {
		span.RecordError(err)
	}

	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(status.Code(err))))
	return response, err
}

func logRequest(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		response, err := next(ctx, req)
		logger.InfoContext(ctx, "gRPC request", "method", info.FullMethod, "code", status.Code(err))

		return response, err
	}
}

func measure(duration metric.Float64Histogram) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		started := time.Now()
		response, err := next(ctx, req)
		duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(
			attribute.String("rpc.method", info.FullMethod),
			attribute.Int("rpc.grpc.status_code", int(status.Code(err))),
		))

		return response, err
	}
}

func recoverRequest(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (_ any, err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.ErrorContext(ctx, "gRPC panic", "panic", recovered, "stack", string(debug.Stack()))
				err = status.Error(codes.Internal, "internal error")
			}
		}()

		return next(ctx, req)
	}
}
