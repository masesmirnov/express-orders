package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/masesmirnov/express-orders/internal/order"
)

const (
	maxBodyBytes         = 1 << 20
	idempotencyKeyHeader = "Idempotency-Key"
)

// createOrder godoc
//
//	@Summary		Создать заказ
//	@Description	Проверяет позиции, считает итоговую стоимость и создаёт заказ в статусе new.
//	@Tags			orders
//	@Accept			json
//	@Produce		json
//	@Param			request	body		order.CreateOrderInput	true	"Позиции заказа"
//	@Param	Idempotency-Key	header	string	false	"Ключ запроса: повтор с тем же ключом вернёт уже созданный заказ"
//	@Success		201		{object}	order.Order
//	@Failure		400		{object}	ErrorResponse	"Некорректный JSON или невалидные данные"
//	@Failure		500		{object}	ErrorResponse
//	@Security		BearerAuth
//	@Failure		401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Router			/api/v1/orders [post]
func (h *ordersHandler) createOrder(w http.ResponseWriter, r *http.Request) {
	var input order.CreateOrderInput
	if err := decodeJSON(w, r, &input); err != nil {
		h.writeError(w, r, err)
		return
	}

	input.IdempotencyKey = r.Header.Get(idempotencyKeyHeader)
	created, err := h.orders.Create(r.Context(), actorFrom(r.Context()), input)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// checkoutOrder godoc
//
//	@Summary		Оформить заказ из корзины
//	@Description	Берёт корзину покупателя, резервирует товары в каталоге, создаёт заказ с названиями и ценами на момент резерва и убирает купленное из корзины.
//	@Tags			orders
//	@Produce		json
//	@Security		BearerAuth
//	@Param	Idempotency-Key	header	string	false	"Ключ запроса: повтор с тем же ключом вернёт уже созданный заказ"
//	@Success		201	{object}	order.Order
//	@Failure		400	{object}	ErrorResponse	"Корзина пуста"
//	@Failure		401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure		409	{object}	ErrorResponse	"Товара не хватает, он снят с продажи или оформление шло дольше срока резерва"
//	@Failure		503	{object}	ErrorResponse	"Каталог или корзина недоступны"
//	@Router			/api/v1/orders/checkout [post]
func (h *ordersHandler) checkoutOrder(w http.ResponseWriter, r *http.Request) {
	created, err := h.orders.Checkout(r.Context(), actorFrom(r.Context()), r.Header.Get(idempotencyKeyHeader))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// listOrders godoc
//
//	@Summary		Получить список заказов
//	@Description	Заказы идут в порядке создания. Без параметров отдаются первые 50.
//	@Tags			orders
//	@Produce		json
//	@Param			status	query		string	false	"Только заказы в этом статусе"	Enums(new, processing, completed, cancelled)
//	@Param			sort	query		string	false	"Порядок: сначала старые или сначала новые"	Enums(oldest, newest)	default(oldest)
//	@Param			limit	query		int		false	"Размер страницы, от 1 до 200"	default(50)
//	@Param			offset	query		int		false	"Сколько заказов пропустить"	default(0)
//	@Success		200		{array}		order.Order
//	@Failure		400		{object}	ErrorResponse	"Некорректные параметры списка"
//	@Failure		500		{object}	ErrorResponse
//	@Security		BearerAuth
//	@Failure		401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Router			/api/v1/orders [get]
func (h *ordersHandler) listOrders(w http.ResponseWriter, r *http.Request) {
	filter, err := listFilter(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	orders, err := h.orders.List(r.Context(), actorFrom(r.Context()), filter)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, orders)
}

// getOrder godoc
//
//	@Summary	Получить заказ
//	@Tags		orders
//	@Produce	json
//	@Param		id	path		int	true	"Идентификатор заказа"
//	@Success	200	{object}	order.Order
//	@Failure	400	{object}	ErrorResponse	"Некорректный идентификатор"
//	@Failure	404	{object}	ErrorResponse	"Заказ не найден"
//	@Failure	500	{object}	ErrorResponse
//	@Security	BearerAuth
//	@Failure	401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Router		/api/v1/orders/{id} [get]
func (h *ordersHandler) getOrder(w http.ResponseWriter, r *http.Request) {
	id, err := orderID(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	found, err := h.orders.GetByID(r.Context(), actorFrom(r.Context()), id)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, found)
}

// updateOrderStatus godoc
//
//	@Summary		Изменить статус заказа
//	@Description	Допустимые переходы: new → processing, new → cancelled, processing → completed, processing → cancelled.
//	@Tags			orders
//	@Accept			json
//	@Produce		json
//	@Param			id		path		int						true	"Идентификатор заказа"
//	@Param			request	body		order.UpdateStatusInput	true	"Целевой статус"
//	@Success		200		{object}	order.Order
//	@Failure		400		{object}	ErrorResponse	"Некорректный JSON, идентификатор или статус"
//	@Failure		404		{object}	ErrorResponse	"Заказ не найден"
//	@Failure		409		{object}	ErrorResponse	"Недопустимый переход статуса"
//	@Failure		500		{object}	ErrorResponse
//	@Security		BearerAuth
//	@Failure		401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure		403	{object}	ErrorResponse	"Статус меняет только оператор"
//	@Router			/api/v1/orders/{id}/status [patch]
func (h *ordersHandler) updateOrderStatus(w http.ResponseWriter, r *http.Request) {
	id, err := orderID(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	var input order.UpdateStatusInput
	if err := decodeJSON(w, r, &input); err != nil {
		h.writeError(w, r, err)
		return
	}

	updated, err := h.orders.UpdateStatus(r.Context(), actorFrom(r.Context()), id, input.Status)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// orderHistory godoc
//
//	@Summary	Получить историю статусов заказа
//	@Tags		orders
//	@Produce	json
//	@Param		id	path		int	true	"Идентификатор заказа"
//	@Success	200	{array}		order.StatusChange
//	@Failure	400	{object}	ErrorResponse	"Некорректный идентификатор"
//	@Failure	404	{object}	ErrorResponse	"Заказ не найден"
//	@Failure	500	{object}	ErrorResponse
//	@Security	BearerAuth
//	@Failure	401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Router		/api/v1/orders/{id}/history [get]
func (h *ordersHandler) orderHistory(w http.ResponseWriter, r *http.Request) {
	id, err := orderID(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	history, err := h.orders.History(r.Context(), actorFrom(r.Context()), id)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, history)
}

func orderID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errInvalidID
	}
	return id, nil
}

func listFilter(r *http.Request) (order.ListFilter, error) {
	query := r.URL.Query()
	filter := order.ListFilter{Status: order.Status(query.Get("status"))}

	switch query.Get("sort") {
	case "", "oldest":
	case "newest":
		filter.NewestFirst = true
	default:
		return order.ListFilter{}, fmt.Errorf("%w: sort must be oldest or newest", order.ErrInvalidFilter)
	}

	var err error
	if filter.Limit, err = positiveInt(query.Get("limit"), 1); err != nil {
		return order.ListFilter{}, fmt.Errorf("%w: limit must be between 1 and %d", order.ErrInvalidFilter, order.MaxListLimit)
	}
	if filter.Offset, err = positiveInt(query.Get("offset"), 0); err != nil {
		return order.ListFilter{}, fmt.Errorf("%w: offset must not be negative", order.ErrInvalidFilter)
	}
	return filter, nil
}

func positiveInt(raw string, minimum int) (int, error) {
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < minimum {
		return 0, order.ErrInvalidFilter
	}
	return value, nil
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		return errInvalidJSON
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
