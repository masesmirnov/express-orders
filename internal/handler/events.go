package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/masesmirnov/express-orders/internal/order"
)

const (
	eventsStreamPath   = "/api/v1/events/stream"
	heartbeatInterval  = 15 * time.Second
	streamWriteTimeout = 2 * heartbeatInterval
)

var errEventsUnavailable = errors.New("event feed is not configured")

// streamEvents godoc
//
//	@Summary		Живая лента событий о заказах
//	@Description	Поток Server-Sent Events: каждое сообщение это событие заказа из Kafka. Оператор видит события всех заказов, покупатель только своих. Соединение держится открытым, раз в 15 секунд приходит комментарий для проверки связи.
//	@Tags			events
//	@Produce		text/event-stream
//	@Security		BearerAuth
//	@Success		200	{string}	string	"data: {событие}"
//	@Failure		401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure		503	{object}	ErrorResponse	"Шлюз запущен без Kafka"
//	@Router			/api/v1/events/stream [get]
func (h *gatewayHandler) streamEvents(w http.ResponseWriter, r *http.Request) {
	actor := actorFrom(r.Context())
	if h.events == nil {
		h.writeError(w, r, errEventsUnavailable)
		return
	}

	events, cancel := h.events.Subscribe()
	defer cancel()

	stream := http.NewResponseController(w)
	if err := stream.SetWriteDeadline(time.Now().Add(streamWriteTimeout)); err != nil {
		h.writeError(w, r, fmt.Errorf("limit the stream write time: %w", err))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = stream.Flush()

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	for {
		var message string
		select {
		case <-r.Context().Done():
			return
		case payload, open := <-events:
			if !open {
				return
			}
			if !actor.Operator {
				var event order.Event
				if err := json.Unmarshal(payload, &event); err != nil || event.CustomerID != actor.UserID {
					continue
				}
			}
			message = fmt.Sprintf("data: %s\n\n", payload)
		case <-heartbeat.C:
			message = ": ping\n\n"
		}
		if err := stream.SetWriteDeadline(time.Now().Add(streamWriteTimeout)); err != nil {
			return
		}
		if _, err := io.WriteString(w, message); err != nil {
			return
		}
		if err := stream.Flush(); err != nil {
			return
		}
	}
}
