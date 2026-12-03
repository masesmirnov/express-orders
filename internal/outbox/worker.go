package outbox

import (
	"context"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	deliveryTimeout = 3 * time.Second
	cleanupTimeout  = time.Second
)

type Worker struct {
	store      Store
	handlers   map[string]Handler
	interval   time.Duration
	logger     *slog.Logger
	deliveries *prometheus.CounterVec
}

func NewWorker(store Store, handlers map[string]Handler, interval time.Duration, logger *slog.Logger, metrics prometheus.Registerer) *Worker {
	deliveries := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "outbox_deliveries_total",
		Help: "Delivery attempts of outbox messages by kind and result.",
	}, []string{"kind", "result"})
	metrics.MustRegister(deliveries)

	return &Worker{store: store, handlers: handlers, interval: interval, logger: logger, deliveries: deliveries}
}

// Run delivers due messages until ctx is cancelled. The message that is being
// delivered at that moment is finished first.
func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		w.drain(ctx)

		select {
		case <-ctx.Done():
			w.logger.Info("outbox worker stopped")
			return
		case <-ticker.C:
		}
	}
}

func (w *Worker) drain(ctx context.Context) {
	for ctx.Err() == nil {
		message, found, err := w.store.Claim(ctx)
		if err != nil {
			if ctx.Err() == nil {
				w.logger.ErrorContext(ctx, "outbox message was not claimed", slog.String("error", err.Error()))
			}
			return
		}
		if !found {
			return
		}
		w.deliver(ctx, message)
	}
}

func (w *Worker) deliver(ctx context.Context, message Message) {
	logger := w.logger.With(
		slog.Int64("message_id", message.ID),
		slog.String("kind", message.Kind),
		slog.String("key", message.Key),
		slog.Int("attempt", message.Attempts),
	)

	handle, known := w.handlers[message.Kind]
	if !known {
		logger.ErrorContext(ctx, "outbox message has no handler")
		return
	}

	deliveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deliveryTimeout)
	defer cancel()

	if err := handle(deliveryCtx, message); err != nil {
		w.deliveries.WithLabelValues(message.Kind, "failed").Inc()
		logger.WarnContext(ctx, "outbox message was not delivered and will be retried", slog.String("error", err.Error()))
		return
	}
	w.deliveries.WithLabelValues(message.Kind, "delivered").Inc()

	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()

	if err := w.store.Delete(cleanupCtx, message.ID); err != nil {
		logger.ErrorContext(ctx, "delivered outbox message was not deleted and will be delivered again", slog.String("error", err.Error()))
		return
	}
	logger.InfoContext(ctx, "outbox message delivered")
}
