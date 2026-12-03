package handler

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/trace"
)

var latencyBuckets = []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

type httpMetrics struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

func newHTTPMetrics(registry prometheus.Registerer) *httpMetrics {
	metrics := &httpMetrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "HTTP requests by method, route and response status.",
		}, []string{"method", "route", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request duration by method and route.",
			Buckets: latencyBuckets,
		}, []string{"method", "route"}),
	}
	registry.MustRegister(metrics.requests, metrics.duration)
	return metrics
}

// middleware counts a request under the route pattern, not under the path:
// /api/v1/orders/{id} stays one series however many orders there are. The
// span of the request gets the same name, and the duration keeps the trace id
// as an exemplar: a slow point on a chart leads to the trace of that request.
func (m *httpMetrics) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

		next.ServeHTTP(recorder, r)

		method := methodLabel(r.Method)
		route := chi.RouteContext(r.Context()).RoutePattern()
		if route == "" {
			route = "other"
		} else {
			trace.SpanFromContext(r.Context()).SetName(method + " " + route)
		}
		m.requests.WithLabelValues(method, route, strconv.Itoa(recorder.status)).Inc()

		elapsed := time.Since(start).Seconds()
		duration := m.duration.WithLabelValues(method, route)
		if span := trace.SpanContextFromContext(r.Context()); span.IsSampled() {
			duration.(prometheus.ExemplarObserver).ObserveWithExemplar(elapsed, prometheus.Labels{"trace_id": span.TraceID().String()})
		} else {
			duration.Observe(elapsed)
		}
	})
}

// tracingMiddleware starts a span for every API request. Probes arrive every
// few seconds and say nothing about customers, pages are static files, and
// the event feed stays open for as long as the operator watches it.
func tracingMiddleware() func(http.Handler) http.Handler {
	return otelhttp.NewMiddleware("http",
		otelhttp.WithFilter(func(r *http.Request) bool {
			switch {
			case r.URL.Path == "/health", r.URL.Path == "/ready", r.URL.Path == "/", r.URL.Path == eventsStreamPath:
				return false
			case strings.HasPrefix(r.URL.Path, "/assets/"):
				return false
			}
			return true
		}),
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return methodLabel(r.Method) + " " + r.URL.Path
		}),
	)
}

func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions:
		return method
	}
	return "OTHER"
}
