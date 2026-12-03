package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	httpSwagger "github.com/swaggo/http-swagger/v2"

	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/events"
	"github.com/masesmirnov/express-orders/internal/grpcclient"
	"github.com/masesmirnov/express-orders/internal/order"
)

const readinessTimeout = 2 * time.Second

type OrderService interface {
	Create(ctx context.Context, actor order.Actor, input order.CreateOrderInput) (order.Order, error)
	Checkout(ctx context.Context, actor order.Actor, idempotencyKey string) (order.Order, error)
	GetByID(ctx context.Context, actor order.Actor, id int64) (order.Order, error)
	List(ctx context.Context, actor order.Actor, filter order.ListFilter) ([]order.Order, error)
	UpdateStatus(ctx context.Context, actor order.Actor, id int64, status order.Status) (order.Order, error)
	History(ctx context.Context, actor order.Actor, id int64) ([]order.StatusChange, error)
}

type Pinger interface {
	Ping(ctx context.Context) error
}

type Dependencies struct {
	Orders         OrderService
	Auth           *auth.Service
	Tokens         *auth.TokenManager
	Storage        Pinger
	Logger         *slog.Logger
	Metrics        prometheus.Registerer
	RequestTimeout time.Duration
}

type Handler struct {
	orders  OrderService
	auth    *auth.Service
	tokens  *auth.TokenManager
	catalog *grpcclient.Catalog
	cart    *grpcclient.Cart
	events  *events.Hub
	storage Pinger
	logger  *slog.Logger
}

func NewRouter(deps Dependencies) http.Handler {
	h := &Handler{
		orders:  deps.Orders,
		auth:    deps.Auth,
		tokens:  deps.Tokens,
		storage: deps.Storage,
		logger:  deps.Logger,
	}
	router := chi.NewRouter()
	router.Use(tracingMiddleware())
	router.Use(newHTTPMetrics(deps.Metrics).middleware)
	router.Use(requestIDMiddleware)
	router.Use(requestLoggingMiddleware(deps.Logger))
	router.Use(recoveryMiddleware(deps.Logger))

	router.NotFound(h.notFound)
	router.MethodNotAllowed(h.methodNotAllowed)
	router.Get("/health", h.health)
	router.Get("/ready", h.ready)
	router.Get("/swagger/*", httpSwagger.WrapHandler)
	router.Route("/api/v1", func(r chi.Router) {
		r.Use(timeoutMiddleware(deps.RequestTimeout))
		r.Post("/auth/register", h.register)
		r.Post("/auth/login", h.login)
		r.Route("/orders", func(r chi.Router) {
			r.Use(h.authenticate)
			r.Post("/", h.createOrder)
			r.Post("/checkout", h.checkoutOrder)
			r.Get("/", h.listOrders)
			r.Get("/{id}", h.getOrder)
			r.Patch("/{id}/status", h.updateOrderStatus)
			r.Get("/{id}/history", h.orderHistory)
		})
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
//	@Description	Проверяет соединение с базой данных, у шлюза ещё и доступность сервисов за ним.
//	@Tags			health
//	@Produce		json
//	@Success		200	{object}	statusResponse
//	@Failure		503	{object}	ErrorResponse	"База данных или сервис за шлюзом недоступны"
//	@Router			/ready [get]
func (h *Handler) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), readinessTimeout)
	defer cancel()

	if err := h.storage.Ping(ctx); err != nil {
		h.logger.WarnContext(r.Context(), "service is not ready", slog.String("error", err.Error()))
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "service is not ready", Code: codeNotReady})
		return
	}
	writeJSON(w, http.StatusOK, statusResponse{Status: "ready"})
}

func (h *Handler) notFound(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "route not found", Code: codeRouteNotFound})
}

func (h *Handler) methodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "method is not allowed for this route", Code: codeMethodNotAllowed})
}
