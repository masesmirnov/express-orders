package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/cart"
	"github.com/masesmirnov/express-orders/internal/catalog"
	"github.com/masesmirnov/express-orders/internal/events"
	"github.com/masesmirnov/express-orders/internal/grpcclient"
	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/requestid"
)

const proxyIdleConnsPerHost = 100

var errProductNotFound = errors.New("product not found")

type GatewayDependencies struct {
	Catalog        *grpcclient.Catalog
	Cart           *grpcclient.Cart
	Tokens         *auth.TokenManager
	Orders         http.Handler
	Pages          http.Handler
	Events         *events.Hub
	Backends       Pinger
	Logger         *slog.Logger
	Metrics        prometheus.Registerer
	RequestTimeout time.Duration
}

type gatewayHandler struct {
	common
	catalog *grpcclient.Catalog
	cart    *grpcclient.Cart
	events  *events.Hub
}

// Pingers checks several backends in order and stops at the first failure.
type Pingers []Pinger

func (p Pingers) Ping(ctx context.Context) error {
	for _, backend := range p {
		if err := backend.Ping(ctx); err != nil {
			return err
		}
	}
	return nil
}

// NewGatewayRouter builds the public entry point. Catalog and cart routes are
// translated into gRPC calls, the pages of the storefront and the event feed
// are served by the gateway itself, everything else goes to the order
// service. Events may be nil: then the feed answers that it is not configured.
func NewGatewayRouter(deps GatewayDependencies) http.Handler {
	h := &gatewayHandler{
		common:  common{tokens: deps.Tokens, storage: deps.Backends, logger: deps.Logger},
		catalog: deps.Catalog,
		cart:    deps.Cart,
		events:  deps.Events,
	}
	router := chi.NewRouter()
	router.Use(tracingMiddleware())
	router.Use(newHTTPMetrics(deps.Metrics).middleware)
	router.Use(requestIDMiddleware)
	router.Use(requestLoggingMiddleware(deps.Logger))
	router.Use(recoveryMiddleware(deps.Logger))

	router.Get("/health", h.health)
	router.Get("/ready", h.ready)
	router.Get("/", deps.Pages.ServeHTTP)
	router.Get("/console/", deps.Pages.ServeHTTP)
	router.Get("/assets/*", deps.Pages.ServeHTTP)
	router.With(h.authenticate).Get(eventsStreamPath, h.streamEvents)
	router.Group(func(r chi.Router) {
		r.Use(timeoutMiddleware(deps.RequestTimeout))
		r.Get("/api/v1/catalog/products", h.listProducts)
		r.Group(func(r chi.Router) {
			r.Use(h.authenticate)
			r.Get("/api/v1/cart", h.getCart)
			r.Delete("/api/v1/cart", h.clearCart)
			r.Put("/api/v1/cart/items/{product_id}", h.setCartItem)
			r.Delete("/api/v1/cart/items/{product_id}", h.removeCartItem)
		})
	})
	router.NotFound(timeoutMiddleware(deps.RequestTimeout)(deps.Orders).ServeHTTP)
	router.MethodNotAllowed(h.methodNotAllowed)

	return router
}

// NewOrdersProxy forwards requests to the order service and keeps the request
// id and the trace.
func NewOrdersProxy(target *url.URL, logger *slog.Logger) http.Handler {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = proxyIdleConnsPerHost

	return &httputil.ReverseProxy{
		Transport: otelhttp.NewTransport(transport),
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(target)
			request.SetXForwarded()
			request.Out.Header.Set(requestid.Header, requestid.FromContext(request.In.Context()))
		},
		ModifyResponse: func(response *http.Response) error {
			response.Header.Del(requestid.Header)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			attrs := []any{
				slog.String("error", err.Error()),
				slog.String("request_id", requestid.FromContext(r.Context())),
			}
			switch {
			case errors.Is(err, context.Canceled):
				logger.InfoContext(r.Context(), "request cancelled by client", attrs...)
				writeJSON(w, statusClientClosedRequest, ErrorResponse{Error: "request was cancelled", Code: codeRequestCancelled})
			case errors.Is(err, context.DeadlineExceeded):
				logger.WarnContext(r.Context(), "order service did not answer in time", attrs...)
				writeJSON(w, http.StatusGatewayTimeout, ErrorResponse{Error: "request took too long", Code: codeTimeout})
			default:
				logger.WarnContext(r.Context(), "order service is unavailable", attrs...)
				writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "order service is unavailable", Code: codeServiceUnavailable})
			}
		},
	}
}

type productResponse struct {
	ID       int64  `json:"id" example:"1"`
	Name     string `json:"name" example:"Молоко 3,2%"`
	Price    int64  `json:"price" example:"8990"`
	Stock    int32  `json:"stock" example:"40"`
	Category string `json:"category" example:"dairy"`
	Image    string `json:"image" example:"milk"`
	Weight   string `json:"weight" example:"930 мл"`
}

type cartItemResponse struct {
	ProductID int64  `json:"product_id" example:"1"`
	Name      string `json:"name" example:"Молоко 3,2%"`
	Image     string `json:"image" example:"milk"`
	Weight    string `json:"weight" example:"930 мл"`
	Price     int64  `json:"price" example:"8990"`
	Quantity  int    `json:"quantity" example:"2"`
	Subtotal  int64  `json:"subtotal" example:"17980"`
	Available bool   `json:"available" example:"true"`
}

type cartResponse struct {
	Items            []cartItemResponse `json:"items"`
	TotalPrice       int64              `json:"total_price" example:"17980"`
	DeliveryPrice    int64              `json:"delivery_price" example:"9900"`
	FreeDeliveryFrom int64              `json:"free_delivery_from" example:"150000"`
}

type cartQuantityRequest struct {
	Quantity int `json:"quantity" example:"2"`
}

// listProducts godoc
//
//	@Summary		Получить товары магазина
//	@Description	Товары идут по возрастанию идентификатора. Цена в копейках, stock показывает остаток.
//	@Tags			catalog
//	@Produce		json
//	@Param			limit	query		int	false	"Размер страницы, от 1 до 200"	default(50)
//	@Param			offset	query		int	false	"Сколько товаров пропустить"	default(0)
//	@Success		200		{array}		productResponse
//	@Failure		400		{object}	ErrorResponse	"Некорректные параметры списка"
//	@Failure		503		{object}	ErrorResponse	"Каталог недоступен"
//	@Failure		504		{object}	ErrorResponse	"Запрос не уложился в срок"
//	@Router			/api/v1/catalog/products [get]
func (h *gatewayHandler) listProducts(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := pageFromQuery(r, catalog.MaxListLimit)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	products, err := h.catalog.List(r.Context(), limit, offset)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	response := make([]productResponse, 0, len(products))
	for _, product := range products {
		response = append(response, productResponse(product))
	}
	writeJSON(w, http.StatusOK, response)
}

// getCart godoc
//
//	@Summary	Получить корзину
//	@Tags		cart
//	@Produce	json
//	@Security	BearerAuth
//	@Success	200	{object}	cartResponse
//	@Failure	401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure	503	{object}	ErrorResponse	"Корзина или каталог недоступны"
//	@Failure	504	{object}	ErrorResponse	"Запрос не уложился в срок"
//	@Router		/api/v1/cart [get]
func (h *gatewayHandler) getCart(w http.ResponseWriter, r *http.Request) {
	items, err := h.cart.Items(r.Context(), actorFrom(r.Context()).UserID)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	h.writeCart(w, r, items)
}

// setCartItem godoc
//
//	@Summary		Положить товар в корзину или изменить количество
//	@Description	Количество от 1 до 99. Ноль убирает товар из корзины.
//	@Tags			cart
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			product_id	path		int					true	"Идентификатор товара"
//	@Param			request		body		cartQuantityRequest	true	"Количество"
//	@Success		200			{object}	cartResponse
//	@Failure		400			{object}	ErrorResponse	"Некорректный JSON, идентификатор или количество"
//	@Failure		401			{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure		404			{object}	ErrorResponse	"Такого товара нет"
//	@Failure		413			{object}	ErrorResponse	"Тело запроса больше 1 МБ"
//	@Failure		503			{object}	ErrorResponse	"Корзина или каталог недоступны"
//	@Failure		504			{object}	ErrorResponse	"Запрос не уложился в срок"
//	@Router			/api/v1/cart/items/{product_id} [put]
func (h *gatewayHandler) setCartItem(w http.ResponseWriter, r *http.Request) {
	productID, err := productID(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	var input cartQuantityRequest
	if err := decodeJSON(w, r, &input); err != nil {
		h.writeError(w, r, err)
		return
	}

	if input.Quantity < 0 || input.Quantity > cart.MaxQuantity {
		h.writeError(w, r, errInvalidQuantity)
		return
	}
	if input.Quantity > 0 {
		products, err := h.catalog.Get(r.Context(), []int64{productID})
		if err != nil {
			h.writeError(w, r, err)
			return
		}
		if len(products) == 0 {
			h.writeError(w, r, errProductNotFound)
			return
		}
	}

	items, err := h.cart.SetItem(r.Context(), actorFrom(r.Context()).UserID, productID, input.Quantity)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	h.writeCart(w, r, items)
}

// removeCartItem godoc
//
//	@Summary	Убрать товар из корзины
//	@Tags		cart
//	@Produce	json
//	@Security	BearerAuth
//	@Param		product_id	path		int	true	"Идентификатор товара"
//	@Success	200			{object}	cartResponse
//	@Failure	400			{object}	ErrorResponse	"Некорректный идентификатор"
//	@Failure	401			{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure	503			{object}	ErrorResponse	"Корзина или каталог недоступны"
//	@Failure	504			{object}	ErrorResponse	"Запрос не уложился в срок"
//	@Router		/api/v1/cart/items/{product_id} [delete]
func (h *gatewayHandler) removeCartItem(w http.ResponseWriter, r *http.Request) {
	productID, err := productID(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	items, err := h.cart.SetItem(r.Context(), actorFrom(r.Context()).UserID, productID, 0)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	h.writeCart(w, r, items)
}

// clearCart godoc
//
//	@Summary	Очистить корзину
//	@Tags		cart
//	@Security	BearerAuth
//	@Success	204
//	@Failure	401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure	503	{object}	ErrorResponse	"Корзина недоступна"
//	@Failure	504	{object}	ErrorResponse	"Запрос не уложился в срок"
//	@Router		/api/v1/cart [delete]
func (h *gatewayHandler) clearCart(w http.ResponseWriter, r *http.Request) {
	if err := h.cart.Clear(r.Context(), actorFrom(r.Context()).UserID); err != nil {
		h.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *gatewayHandler) writeCart(w http.ResponseWriter, r *http.Request, items []order.CartItem) {
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ProductID)
	}

	found := make(map[int64]catalog.Product, len(ids))
	if len(ids) > 0 {
		products, err := h.catalog.Get(r.Context(), ids)
		if err != nil {
			h.writeError(w, r, err)
			return
		}
		for _, product := range products {
			found[product.ID] = product
		}
	}

	response := cartResponse{Items: make([]cartItemResponse, 0, len(items)), FreeDeliveryFrom: order.FreeDeliveryFrom}
	for _, item := range items {
		product, exists := found[item.ProductID]
		line := cartItemResponse{
			ProductID: item.ProductID,
			Name:      product.Name,
			Image:     product.Image,
			Weight:    product.Weight,
			Price:     product.Price,
			Quantity:  item.Quantity,
			Subtotal:  product.Price * int64(item.Quantity),
			Available: exists && int(product.Stock) >= item.Quantity,
		}
		response.Items = append(response.Items, line)
		response.TotalPrice += line.Subtotal
	}
	response.DeliveryPrice = order.DeliveryPrice(response.TotalPrice)
	writeJSON(w, http.StatusOK, response)
}

func productID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "product_id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errInvalidID
	}
	return id, nil
}
