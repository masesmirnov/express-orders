package postgres

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type queryTracer struct {
	tracer trace.Tracer
}

func newQueryTracer() queryTracer {
	return queryTracer{tracer: otel.Tracer("postgres")}
}

func (t queryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if !sampled(ctx) {
		return ctx
	}
	name := strings.TrimLeftFunc(data.SQL, unicode.IsSpace)
	if end := strings.IndexFunc(name, unicode.IsSpace); end >= 0 {
		name = name[:end]
	}
	if name == "" {
		name = "QUERY"
	}
	return t.start(ctx, strings.ToUpper(name), data.SQL)
}

func (t queryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	finish(ctx, data.Err)
}

func (t queryTracer) TraceBatchStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchStartData) context.Context {
	if !sampled(ctx) {
		return ctx
	}
	return t.start(ctx, "BATCH", fmt.Sprintf("%d statements", data.Batch.Len()))
}

func (t queryTracer) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}

func (t queryTracer) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchEndData) {
	finish(ctx, data.Err)
}

func sampled(ctx context.Context) bool {
	return trace.SpanContextFromContext(ctx).IsSampled()
}

func (t queryTracer) start(ctx context.Context, name, statement string) context.Context {
	ctx, _ = t.tracer.Start(ctx, "SQL "+name,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("db.system.name", "postgresql"),
			attribute.String("db.query.text", statement),
		),
	)
	return ctx
}

func finish(ctx context.Context, err error) {
	span := trace.SpanFromContext(ctx)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}
