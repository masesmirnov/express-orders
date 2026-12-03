package grpcserver

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

var latencyBuckets = []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

func metricsInterceptor(registry prometheus.Registerer) grpc.UnaryServerInterceptor {
	handled := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "grpc_server_handled_total",
		Help: "gRPC calls by method and status code.",
	}, []string{"method", "code"})
	duration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "grpc_server_handling_seconds",
		Help:    "gRPC call duration by method.",
		Buckets: latencyBuckets,
	}, []string{"method"})
	registry.MustRegister(handled, duration)

	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()

		response, err := handler(ctx, request)

		handled.WithLabelValues(info.FullMethod, status.Code(err).String()).Inc()
		duration.WithLabelValues(info.FullMethod).Observe(time.Since(start).Seconds())
		return response, err
	}
}
