package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/masesmirnov/express-orders/internal/outbox"
)

// RegisterPoolMetrics reports how busy the connection pool is.
func RegisterPoolMetrics(registry prometheus.Registerer, pool *pgxpool.Pool) {
	registry.MustRegister(
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "db_pool_max_connections",
			Help: "Upper limit of the connection pool.",
		}, func() float64 { return float64(pool.Stat().MaxConns()) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "db_pool_acquired_connections",
			Help: "Connections that queries hold right now.",
		}, func() float64 { return float64(pool.Stat().AcquiredConns()) }),
		prometheus.NewCounterFunc(prometheus.CounterOpts{
			Name: "db_pool_waited_acquires_total",
			Help: "Acquires that had to wait because every connection was busy.",
		}, func() float64 { return float64(pool.Stat().EmptyAcquireCount()) }),
		prometheus.NewCounterFunc(prometheus.CounterOpts{
			Name: "db_pool_acquire_wait_seconds_total",
			Help: "Total time queries spent waiting for a connection.",
		}, func() float64 { return pool.Stat().AcquireDuration().Seconds() }),
	)
}

const outboxMetricsTimeout = 2 * time.Second

var (
	outboxMessages = prometheus.NewDesc("outbox_messages",
		"Messages in the outbox by kind and state: scheduled for later, due now, retrying after a failure.",
		[]string{"kind", "state"}, nil)
	outboxOldestDue = prometheus.NewDesc("outbox_oldest_due_message_age_seconds",
		"How long the oldest due message has been waiting for the worker.",
		[]string{"kind"}, nil)
	outboxMaxAttempts = prometheus.NewDesc("outbox_max_attempts",
		"The largest number of delivery attempts among messages of the kind, zero for an empty queue.",
		[]string{"kind"}, nil)
)

type outboxCollector struct {
	pool *pgxpool.Pool
}

// RegisterOutboxMetrics reports the size and the lag of the outbox. The
// numbers are read from the table on every scrape.
func RegisterOutboxMetrics(registry prometheus.Registerer, pool *pgxpool.Pool) {
	registry.MustRegister(outboxCollector{pool: pool})
}

func (c outboxCollector) Describe(descriptions chan<- *prometheus.Desc) {
	descriptions <- outboxMessages
	descriptions <- outboxOldestDue
	descriptions <- outboxMaxAttempts
}

func (c outboxCollector) Collect(metrics chan<- prometheus.Metric) {
	type queue struct {
		scheduled, due, retrying, maxAttempts int64
		oldestDue                             float64
	}
	queues := map[string]queue{
		outbox.KindReleaseReservation: {},
		outbox.KindRemoveFromCart:     {},
		outbox.KindOrderEvent:         {},
	}

	ctx, cancel := context.WithTimeout(context.Background(), outboxMetricsTimeout)
	defer cancel()

	rows, err := c.pool.Query(ctx,
		`SELECT kind,
		        count(*) FILTER (WHERE attempts = 0 AND available_at > now()),
		        count(*) FILTER (WHERE attempts = 0 AND available_at <= now()),
		        count(*) FILTER (WHERE attempts > 0),
		        COALESCE(extract(epoch FROM now() - min(available_at) FILTER (WHERE attempts = 0 AND available_at <= now())), 0)::float8,
		        max(attempts)
		 FROM outbox
		 GROUP BY kind`,
	)
	if err != nil {
		metrics <- prometheus.NewInvalidMetric(outboxMessages, err)
		return
	}
	defer rows.Close()

	for rows.Next() {
		var kind string
		var found queue
		if err := rows.Scan(&kind, &found.scheduled, &found.due, &found.retrying, &found.oldestDue, &found.maxAttempts); err != nil {
			metrics <- prometheus.NewInvalidMetric(outboxMessages, err)
			return
		}
		queues[kind] = found
	}
	if err := rows.Err(); err != nil {
		metrics <- prometheus.NewInvalidMetric(outboxMessages, err)
		return
	}

	for kind, found := range queues {
		metrics <- prometheus.MustNewConstMetric(outboxMessages, prometheus.GaugeValue, float64(found.scheduled), kind, "scheduled")
		metrics <- prometheus.MustNewConstMetric(outboxMessages, prometheus.GaugeValue, float64(found.due), kind, "due")
		metrics <- prometheus.MustNewConstMetric(outboxMessages, prometheus.GaugeValue, float64(found.retrying), kind, "retrying")
		metrics <- prometheus.MustNewConstMetric(outboxOldestDue, prometheus.GaugeValue, found.oldestDue, kind)
		metrics <- prometheus.MustNewConstMetric(outboxMaxAttempts, prometheus.GaugeValue, float64(found.maxAttempts), kind)
	}
}
