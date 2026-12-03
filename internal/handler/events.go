package handler

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/masesmirnov/express-orders/internal/order"
)

const (
	eventsStreamPath  = "/api/v1/events/stream"
	heartbeatInterval = 15 * time.Second
)

var errEventsUnavailable = errors.New("event feed is not configured")

// EventStream gives the events that are happening now.
type EventStream interface {
	Subscribe() (<-chan []byte, func())
}

// streamEvents godoc
//
//	@Summary		Живая лента событий о заказах
//	@Description	Поток Server-Sent Events: каждое сообщение это событие заказа из Kafka. Соединение держится открытым, раз в 15 секунд приходит комментарий для проверки связи.
//	@Tags			events
//	@Produce		text/event-stream
//	@Security		BearerAuth
//	@Success		200	{string}	string	"data: {событие}"
//	@Failure		401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure		403	{object}	ErrorResponse	"Лента доступна только оператору"
//	@Failure		503	{object}	ErrorResponse	"Шлюз запущен без Kafka"
//	@Router			/api/v1/events/stream [get]
func (h *Handler) streamEvents(w http.ResponseWriter, r *http.Request) {
	if !actorFrom(r.Context()).Operator {
		h.writeError(w, r, fmt.Errorf("%w: only an operator can watch the event feed", order.ErrForbidden))
		return
	}
	if h.events == nil {
		h.writeError(w, r, errEventsUnavailable)
		return
	}

	stream := http.NewResponseController(w)
	if err := stream.SetWriteDeadline(time.Time{}); err != nil {
		h.writeError(w, r, fmt.Errorf("keep the stream open: %w", err))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = stream.Flush()

	events, cancel := h.events.Subscribe()
	defer cancel()
	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case payload := <-events:
			if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
				return
			}
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
		}
		if err := stream.Flush(); err != nil {
			return
		}
	}
}
