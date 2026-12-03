package telemetry_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/masesmirnov/express-orders/internal/telemetry"
)

const (
	traceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	traceParent = "00-" + traceID + "-00f067aa0ba902b7-01"
)

func TestTraceParent_SurvivesAStop(t *testing.T) {
	t.Parallel()

	assert.Empty(t, telemetry.TraceParent(context.Background()))

	resumed := telemetry.ContinueTrace(context.Background(), traceParent)

	assert.Equal(t, traceParent, telemetry.TraceParent(resumed))
	assert.Equal(t, traceID, trace.SpanContextFromContext(resumed).TraceID().String())
	assert.Empty(t, telemetry.TraceParent(telemetry.ContinueTrace(context.Background(), "")))
	assert.Empty(t, telemetry.TraceParent(telemetry.ContinueTrace(context.Background(), "not a traceparent")))
}

func TestTraceLogs(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	logger := slog.New(telemetry.TraceLogs(slog.NewJSONHandler(&output, nil))).With(slog.String("service", "orders"))

	logger.InfoContext(telemetry.ContinueTrace(context.Background(), traceParent), "inside a trace")
	logger.InfoContext(context.Background(), "outside a trace")

	decoder := json.NewDecoder(&output)
	var inside, outside map[string]any
	require.NoError(t, decoder.Decode(&inside))
	require.NoError(t, decoder.Decode(&outside))
	assert.Equal(t, traceID, inside["trace_id"])
	assert.Equal(t, "orders", inside["service"])
	assert.NotContains(t, outside, "trace_id")
}

func TestStartTracing_OffWithoutEndpoint(t *testing.T) {
	incoming := http.Header{}
	incoming.Set("traceparent", traceParent)

	stop, err := telemetry.StartTracing(context.Background(), "orders", "", slog.New(slog.NewJSONHandler(io.Discard, nil)))
	require.NoError(t, err)
	defer stop()
	ctx := otel.GetTextMapPropagator().Extract(context.Background(), propagation.HeaderCarrier(incoming))
	ctx, span := otel.Tracer("test").Start(ctx, "handle request")
	defer span.End()
	outgoing := http.Header{}
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(outgoing))

	assert.False(t, span.IsRecording())
	assert.Equal(t, traceID, span.SpanContext().TraceID().String())
	assert.Equal(t, traceParent, outgoing.Get("traceparent"))
	assert.Equal(t, traceParent, telemetry.TraceParent(ctx))
}
