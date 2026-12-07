package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/service"
)

const readinessTimeout = 2 * time.Second

type Pinger interface {
	Ping(ctx context.Context) error
}

type Dependencies struct {
	Orders         *service.OrderService
	Addresses      *service.AddressService
	Payments       *service.PaymentService
	Auth           *auth.Service
	Tokens         *auth.TokenManager
	Storage        Pinger
	Logger         *slog.Logger
	Metrics        prometheus.Registerer
	RequestTimeout time.Duration
}

type common struct {
	tokens  *auth.TokenManager
	storage Pinger
	logger  *slog.Logger
}

type ordersHandler struct {
	common
	orders    *service.OrderService
	addresses *service.AddressService
	payments  *service.PaymentService
	auth      *auth.Service
}

func NewRouter(deps Dependencies) http.Handler {
	h := &ordersHandler{
		common:    common{tokens: deps.Tokens, storage: deps.Storage, logger: deps.Logger},
		orders:    deps.Orders,
		addresses: deps.Addresses,
		payments:  deps.Payments,
		auth:      deps.Auth,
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
	router.Get("/swagger/index.html", h.apiDocs)
	router.Get("/swagger/doc.json", h.apiSpec)
	router.Route("/api/v1", func(r chi.Router) {
		r.Use(timeoutMiddleware(deps.RequestTimeout))
		r.Post("/auth/register", h.register)
		r.Post("/auth/login", h.login)
		r.Post("/payments/yookassa", h.paymentNotified)
		r.Route("/orders", func(r chi.Router) {
			r.Use(h.authenticate)
			r.Post("/", h.createOrder)
			r.Post("/checkout", h.checkoutOrder)
			r.Get("/", h.listOrders)
			r.Get("/{id}", h.getOrder)
			r.Patch("/{id}/status", h.updateOrderStatus)
			r.Get("/{id}/history", h.orderHistory)
			r.Post("/{id}/payment", h.payOrder)
			r.Get("/{id}/payment", h.orderPayment)
		})
		r.Route("/addresses", func(r chi.Router) {
			r.Use(h.authenticate)
			r.Get("/", h.listAddresses)
			r.Post("/", h.addAddress)
			r.Delete("/{id}", h.deleteAddress)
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
func (h *common) health(w http.ResponseWriter, _ *http.Request) {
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
func (h *common) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), readinessTimeout)
	defer cancel()

	if err := h.storage.Ping(ctx); err != nil {
		h.logger.WarnContext(r.Context(), "service is not ready", slog.String("error", err.Error()))
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "service is not ready", Code: codeNotReady})
		return
	}
	writeJSON(w, http.StatusOK, statusResponse{Status: "ready"})
}

func (h *ordersHandler) notFound(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "route not found", Code: codeRouteNotFound})
}

func (h *common) methodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "method is not allowed for this route", Code: codeMethodNotAllowed})
}
