package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
)

const (
	flushTimeout      = 3 * time.Second
	traceParentHeader = "traceparent"
)

// StartTracing makes the service send spans to the OTLP collector at endpoint
// and pass the trace context on in every outgoing call. With an empty
// endpoint nothing is recorded, but the context of an incoming request still
// travels further. The returned function sends the spans that are still
// buffered.
//
// The exporter does not ask DNS for a gRPC service config: where DNS does not
// answer such queries, the first export would wait for that lookup longer
// than a stopping service is ready to wait, and its last spans would be lost.
func StartTracing(ctx context.Context, service, endpoint string, logger *slog.Logger) (func(), error) {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Warn("telemetry error", slog.String("error", err.Error()))
	}))
	if endpoint == "" {
		return func() {}, nil
	}

	exporter, err := otlptracegrpc.New(ctx,
		otlptracegrpc.WithEndpointURL(endpoint),
		otlptracegrpc.WithDialOption(grpc.WithDisableServiceConfig()),
	)
	if err != nil {
		return nil, fmt.Errorf("create trace exporter: %w", err)
	}
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(resource.NewSchemaless(semconv.ServiceName(service))),
	)
	otel.SetTracerProvider(provider)

	return func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), flushTimeout)
		defer cancel()

		if err := provider.Shutdown(flushCtx); err != nil {
			logger.Warn("buffered spans were not sent", slog.String("error", err.Error()))
		}
	}, nil
}

// TraceParent returns the W3C traceparent of the span in ctx, or an empty
// string when there is none. It lets a trace survive a stop in a database
// table or in a message.
func TraceParent(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	return carrier.Get(traceParentHeader)
}

// ContinueTrace returns a context whose spans join the trace named by
// traceparent.
func ContinueTrace(ctx context.Context, traceparent string) context.Context {
	return propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{traceParentHeader: traceparent})
}

// TraceLogs adds the trace id of the current span to every log record, so a
// log line leads to its trace.
func TraceLogs(handler slog.Handler) slog.Handler {
	return traceLogs{handler}
}

type traceLogs struct {
	slog.Handler
}

func (h traceLogs) Handle(ctx context.Context, record slog.Record) error {
	if span := trace.SpanContextFromContext(ctx); span.IsValid() {
		record.AddAttrs(slog.String("trace_id", span.TraceID().String()))
	}
	return h.Handler.Handle(ctx, record)
}

func (h traceLogs) WithAttrs(attrs []slog.Attr) slog.Handler {
	return traceLogs{h.Handler.WithAttrs(attrs)}
}

func (h traceLogs) WithGroup(name string) slog.Handler {
	return traceLogs{h.Handler.WithGroup(name)}
}
