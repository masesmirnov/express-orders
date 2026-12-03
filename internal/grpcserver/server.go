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
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/masesmirnov/express-orders/internal/cart"
	"github.com/masesmirnov/express-orders/internal/catalog"
	"github.com/masesmirnov/express-orders/internal/requestid"
)

func New(logger *slog.Logger, metrics prometheus.Registerer) *grpc.Server {
	server := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler(otelgrpc.WithFilter(filters.Not(filters.HealthCheck())))),
		grpc.ChainUnaryInterceptor(
			metricsInterceptor(metrics),
			loggingInterceptor(logger),
			recoveryInterceptor(logger),
			errorInterceptor(logger),
		),
	)
	healthv1.RegisterHealthServer(server, health.NewServer())
	return server
}

// Serve runs the server until ctx is cancelled, then lets active calls finish
// within the timeout and stops.
func Serve(ctx context.Context, server *grpc.Server, address string, shutdownTimeout time.Duration, logger *slog.Logger) error {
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

	stopped := make(chan struct{})
	go func() {
		server.GracefulStop()
		close(stopped)
	}()

	select {
	case <-stopped:
		logger.Info("gRPC server stopped, all active calls completed")
	case <-time.After(shutdownTimeout):
		server.Stop()
		logger.Warn("gRPC server stopped by timeout, active calls were interrupted")
	}
	return nil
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
			slog.String("duration", time.Since(start).String()),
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
			)
			return nil, status.Error(codes.Internal, "internal error")
		}
	}
}
