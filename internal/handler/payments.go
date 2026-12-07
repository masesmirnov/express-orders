package handler

import (
	"errors"
	"net/http"

	"github.com/masesmirnov/express-orders/internal/payment"
)

var errMissingPaymentID = errors.New("object.id is required")

// payOrder godoc
//
//	@Summary		Оплатить заказ
//	@Description	Создаёт платёж в ЮKassa и возвращает ссылку на её страницу оплаты. Повтор отдаёт тот же платёж, пока он не отменён. Оплатить можно только заказ в статусе new.
//	@Tags			payments
//	@Produce		json
//	@Param			id	path		int	true	"Идентификатор заказа"
//	@Success		200	{object}	payment.Payment
//	@Failure		400	{object}	ErrorResponse	"Некорректный идентификатор"
//	@Failure		401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure		404	{object}	ErrorResponse	"Заказ не найден"
//	@Failure		409	{object}	ErrorResponse	"Заказ уже не в статусе new"
//	@Failure		502	{object}	ErrorResponse	"ЮKassa не ответила"
//	@Failure		503	{object}	ErrorResponse	"Оплата не настроена"
//	@Security		BearerAuth
//	@Router			/api/v1/orders/{id}/payment [post]
func (h *ordersHandler) payOrder(w http.ResponseWriter, r *http.Request) {
	if h.payments == nil {
		h.writeError(w, r, payment.ErrDisabled)
		return
	}
	id, err := orderID(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	created, err := h.payments.Pay(r.Context(), actorFrom(r.Context()), id)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, created)
}

// orderPayment godoc
//
//	@Summary		Платёж по заказу
//	@Description	Отдаёт платёж и, пока он не завершён, сверяет статус с ЮKassa.
//	@Tags			payments
//	@Produce		json
//	@Param			id	path		int	true	"Идентификатор заказа"
//	@Success		200	{object}	payment.Payment
//	@Failure		400	{object}	ErrorResponse	"Некорректный идентификатор"
//	@Failure		401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure		404	{object}	ErrorResponse	"Заказ или платёж не найден"
//	@Failure		502	{object}	ErrorResponse	"ЮKassa не ответила"
//	@Failure		503	{object}	ErrorResponse	"Оплата не настроена"
//	@Security		BearerAuth
//	@Router			/api/v1/orders/{id}/payment [get]
func (h *ordersHandler) orderPayment(w http.ResponseWriter, r *http.Request) {
	if h.payments == nil {
		h.writeError(w, r, payment.ErrDisabled)
		return
	}
	id, err := orderID(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	found, err := h.payments.Get(r.Context(), actorFrom(r.Context()), id)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, found)
}

type paymentNotification struct {
	Event  string `json:"event" example:"payment.succeeded"`
	Object struct {
		ID string `json:"id" example:"2f4e1b9a-000f-5000-8000-1a2b3c4d5e6f"`
	} `json:"object"`
}

// paymentNotified godoc
//
//	@Summary		Уведомление ЮKassa
//	@Description	Берёт из уведомления только id платежа и спрашивает статус у самой ЮKassa, поэтому поддельное уведомление ничего не меняет. Повторы безопасны.
//	@Tags			payments
//	@Accept			json
//	@Param			request	body	paymentNotification	true	"Уведомление"
//	@Success		200
//	@Failure		400	{object}	ErrorResponse	"Некорректный JSON или нет object.id"
//	@Failure		502	{object}	ErrorResponse	"ЮKassa не ответила, она пришлёт уведомление ещё раз"
//	@Failure		503	{object}	ErrorResponse	"Оплата не настроена"
//	@Router			/api/v1/payments/yookassa [post]
func (h *ordersHandler) paymentNotified(w http.ResponseWriter, r *http.Request) {
	if h.payments == nil {
		h.writeError(w, r, payment.ErrDisabled)
		return
	}
	var notification paymentNotification
	if err := decodeJSON(w, r, &notification); err != nil {
		h.writeError(w, r, err)
		return
	}
	if notification.Object.ID == "" {
		h.writeError(w, r, errMissingPaymentID)
		return
	}

	if err := h.payments.Notify(r.Context(), notification.Object.ID); err != nil {
		h.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}
