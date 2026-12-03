package grpcserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"runtime/debug"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc/filters"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/masesmirnov/express-orders/internal/cart"
	"github.com/masesmirnov/express-orders/internal/catalog"
	"github.com/masesmirnov/express-orders/internal/requestid"
)

const (
	maxConnectionAge      = 5 * time.Minute
	maxConnectionAgeGrace = 30 * time.Second
)

// New builds a server that logs, measures and traces every call, turns
// panics and domain errors into status codes and asks clients to reconnect
// every few minutes.
func New(logger *slog.Logger, metrics prometheus.Registerer) *grpc.Server {
	return grpc.NewServer(
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionAge:      maxConnectionAge,
			MaxConnectionAgeGrace: maxConnectionAgeGrace,
		}),
		grpc.StatsHandler(otelgrpc.NewServerHandler(otelgrpc.WithFilter(filters.Not(filters.HealthCheck())))),
		grpc.ChainUnaryInterceptor(
			metricsInterceptor(metrics),
			loggingInterceptor(logger),
			recoveryInterceptor(logger),
			errorInterceptor(logger),
		),
	)
}

// EnableHealth registers the health service. It reports the server as a whole
// and every service registered before the call by name, so a client that has
// reached the wrong server learns it from the answer about its own service.
// The returned health server is passed to Serve.
func EnableHealth(server *grpc.Server) *health.Server {
	checks := health.NewServer()
	for service := range server.GetServiceInfo() {
		checks.SetServingStatus(service, healthv1.HealthCheckResponse_SERVING)
	}
	healthv1.RegisterHealthServer(server, checks)
	return checks
}

// Serve runs the server until ctx is cancelled. Then it reports every service
// as not serving, so clients stop sending new calls, lets active calls finish
// within the timeout and stops. Calls still running after the timeout are
// interrupted and Serve returns an error.
func Serve(ctx context.Context, server *grpc.Server, checks *health.Server, address string, shutdownTimeout time.Duration, logger *slog.Logger) error {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("listen %s: %w", address, err)
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("gRPC server started", slog.String("address", address))
		serveErr <- server.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		return fmt.Errorf("gRPC server: %w", err)
	case <-ctx.Done():
		logger.Info("shutdown signal received, waiting for active calls")
	}

	checks.Shutdown()
	stopped := make(chan struct{})
	go func() {
		server.GracefulStop()
		close(stopped)
	}()

	select {
	case <-stopped:
		logger.Info("gRPC server stopped, all active calls completed")
		return nil
	case <-time.After(shutdownTimeout):
		server.Stop()
		return fmt.Errorf("shutdown gRPC server: %w", context.DeadlineExceeded)
	}
}

func loggingInterceptor(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		var incoming string
		if values := metadata.ValueFromIncomingContext(ctx, requestid.MetadataKey); len(values) > 0 {
			incoming = values[0]
		}
		id := requestid.Accept(incoming)
		ctx = requestid.NewContext(ctx, id)

		response, err := handler(ctx, request)

		level := slog.LevelInfo
		if strings.HasPrefix(info.FullMethod, "/grpc.health.") {
			level = slog.LevelDebug
		}
		logger.Log(ctx, level, "call completed",
			slog.String("method", info.FullMethod),
			slog.String("code", status.Code(err).String()),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.String("request_id", id),
		)
		return response, err
	}
}

func recoveryInterceptor(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (response any, err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.ErrorContext(ctx, "panic recovered",
					slog.Any("panic", recovered),
					slog.String("stack", string(debug.Stack())),
					slog.String("method", info.FullMethod),
					slog.String("request_id", requestid.FromContext(ctx)),
				)
				err = status.Error(codes.Internal, "internal error")
			}
		}()
		return handler(ctx, request)
	}
}

func errorInterceptor(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		response, err := handler(ctx, request)
		if err == nil {
			return response, nil
		}
		if _, ready := status.FromError(err); ready {
			return nil, err
		}

		switch {
		case errors.Is(err, catalog.ErrInvalidItems), errors.Is(err, catalog.ErrInvalidPage),
			errors.Is(err, catalog.ErrInvalidReservation), errors.Is(err, cart.ErrInvalidItem):
			return nil, status.Error(codes.InvalidArgument, err.Error())
		case errors.Is(err, catalog.ErrProductNotFound):
			return nil, status.Error(codes.NotFound, err.Error())
		case errors.Is(err, catalog.ErrOutOfStock):
			return nil, status.Error(codes.FailedPrecondition, err.Error())
		case errors.Is(err, catalog.ErrReservationReleased):
			return nil, status.Error(codes.Aborted, err.Error())
		case errors.Is(err, context.Canceled):
			return nil, status.Error(codes.Canceled, "call was cancelled")
		case errors.Is(err, context.DeadlineExceeded):
			return nil, status.Error(codes.DeadlineExceeded, "call took too long")
		default:
			logger.ErrorContext(ctx, "call failed",
				slog.String("method", info.FullMethod),
				slog.String("error", err.Error()),
				slog.String("request_id", requestid.FromContext(ctx)),
			)
			return nil, status.Error(codes.Internal, "internal error")
		}
	}
}
