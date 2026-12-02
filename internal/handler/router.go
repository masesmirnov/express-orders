package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	httpSwagger "github.com/swaggo/http-swagger/v2"

	"github.com/masesmirnov/express-orders/internal/order"
)

const readinessTimeout = 2 * time.Second

type OrderService interface {
	Create(ctx context.Context, input order.CreateOrderInput) (order.Order, error)
	GetByID(ctx context.Context, id int64) (order.Order, error)
	List(ctx context.Context, filter order.ListFilter) ([]order.Order, error)
	UpdateStatus(ctx context.Context, id int64, status order.Status) (order.Order, error)
	History(ctx context.Context, id int64) ([]order.StatusChange, error)
}

type Pinger interface {
	Ping(ctx context.Context) error
}

type Handler struct {
	service OrderService
	storage Pinger
	logger  *slog.Logger
}

func NewRouter(service OrderService, storage Pinger, logger *slog.Logger, requestTimeout time.Duration) http.Handler {
	h := &Handler{service: service, storage: storage, logger: logger}
	router := chi.NewRouter()
	router.Use(requestIDMiddleware)
	router.Use(requestLoggingMiddleware(logger))
	router.Use(recoveryMiddleware(logger))

	router.Get("/health", h.health)
	router.Get("/ready", h.ready)
	router.Get("/swagger/*", httpSwagger.WrapHandler)
	router.Route("/api/v1/orders", func(r chi.Router) {
		r.Use(timeoutMiddleware(requestTimeout))
		r.Post("/", h.createOrder)
		r.Get("/", h.listOrders)
		r.Get("/{id}", h.getOrder)
		r.Patch("/{id}/status", h.updateOrderStatus)
		r.Get("/{id}/history", h.orderHistory)
	})

	return router
}

type statusResponse struct {
	Status string `json:"status" example:"ok"`
}

// health godoc
//
//	@Summary		Проверка доступности сервиса
//	@Description	Отвечает, пока процесс жив. Зависимости не проверяет.
//	@Tags			health
//	@Produce		json
//	@Success		200	{object}	statusResponse
//	@Router			/health [get]
func (h *Handler) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, statusResponse{Status: "ok"})
}

// ready godoc
//
//	@Summary		Проверка готовности принимать запросы
//	@Description	Проверяет соединение с базой данных.
//	@Tags			health
//	@Produce		json
//	@Success		200	{object}	statusResponse
//	@Failure		503	{object}	ErrorResponse	"База данных недоступна"
//	@Router			/ready [get]
func (h *Handler) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), readinessTimeout)
	defer cancel()

	if err := h.storage.Ping(ctx); err != nil {
		h.logger.WarnContext(r.Context(), "storage is not ready", slog.String("error", err.Error()))
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "storage is unavailable", Code: codeNotReady})
		return
	}
	writeJSON(w, http.StatusOK, statusResponse{Status: "ready"})
}
