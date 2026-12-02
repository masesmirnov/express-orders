package handler

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/masesmirnov/express-orders/internal/order"
)

const maxBodyBytes = 1 << 20

// createOrder godoc
//
//	@Summary		Создать заказ
//	@Description	Проверяет позиции, считает итоговую стоимость и создаёт заказ в статусе new.
//	@Tags			orders
//	@Accept			json
//	@Produce		json
//	@Param			request	body		order.CreateOrderInput	true	"Позиции заказа"
//	@Success		201		{object}	order.Order
//	@Failure		400		{object}	ErrorResponse	"Некорректный JSON или невалидные данные"
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/orders [post]
func (h *Handler) createOrder(w http.ResponseWriter, r *http.Request) {
	var input order.CreateOrderInput
	if err := decodeJSON(w, r, &input); err != nil {
		h.writeError(w, r, err)
		return
	}

	created, err := h.service.Create(r.Context(), input)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// listOrders godoc
//
//	@Summary	Получить список заказов
//	@Tags		orders
//	@Produce	json
//	@Success	200	{array}		order.Order
//	@Failure	500	{object}	ErrorResponse
//	@Router		/api/v1/orders [get]
func (h *Handler) listOrders(w http.ResponseWriter, r *http.Request) {
	orders, err := h.service.List(r.Context())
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
//	@Router		/api/v1/orders/{id} [get]
func (h *Handler) getOrder(w http.ResponseWriter, r *http.Request) {
	id, err := orderID(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	found, err := h.service.GetByID(r.Context(), id)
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
//	@Router			/api/v1/orders/{id}/status [patch]
func (h *Handler) updateOrderStatus(w http.ResponseWriter, r *http.Request) {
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

	updated, err := h.service.UpdateStatus(r.Context(), id, input.Status)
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
//	@Router		/api/v1/orders/{id}/history [get]
func (h *Handler) orderHistory(w http.ResponseWriter, r *http.Request) {
	id, err := orderID(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	history, err := h.service.History(r.Context(), id)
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
