package handler

import (
	"net/http"

	"github.com/masesmirnov/express-orders/internal/order"
)

// listAddresses godoc
//
//	@Summary	Адреса доставки покупателя
//	@Tags		addresses
//	@Produce	json
//	@Security	BearerAuth
//	@Success	200	{array}		order.Address
//	@Failure	401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure	500	{object}	ErrorResponse
//	@Router		/api/v1/addresses [get]
func (h *ordersHandler) listAddresses(w http.ResponseWriter, r *http.Request) {
	addresses, err := h.addresses.List(r.Context(), actorFrom(r.Context()))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, addresses)
}

// addAddress godoc
//
//	@Summary		Добавить адрес доставки
//	@Description	У покупателя может быть не больше 10 адресов.
//	@Tags			addresses
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			request	body		order.Address	true	"Адрес, id в запросе не учитывается"
//	@Success		201		{object}	order.Address
//	@Failure		400		{object}	ErrorResponse	"Некорректный JSON или невалидный адрес"
//	@Failure		401		{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure		409		{object}	ErrorResponse	"Адресов уже 10"
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/addresses [post]
func (h *ordersHandler) addAddress(w http.ResponseWriter, r *http.Request) {
	var input order.Address
	if err := decodeJSON(w, r, &input); err != nil {
		h.writeError(w, r, err)
		return
	}

	added, err := h.addresses.Add(r.Context(), actorFrom(r.Context()), input)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, added)
}

// deleteAddress godoc
//
//	@Summary	Удалить адрес доставки
//	@Tags		addresses
//	@Security	BearerAuth
//	@Param		id	path	int	true	"Идентификатор адреса"
//	@Success	204
//	@Failure	400	{object}	ErrorResponse	"Некорректный идентификатор"
//	@Failure	401	{object}	ErrorResponse	"Нет токена, он повреждён или просрочен"
//	@Failure	404	{object}	ErrorResponse	"Адрес не найден"
//	@Failure	500	{object}	ErrorResponse
//	@Router		/api/v1/addresses/{id} [delete]
func (h *ordersHandler) deleteAddress(w http.ResponseWriter, r *http.Request) {
	id, err := orderID(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	if err := h.addresses.Delete(r.Context(), actorFrom(r.Context()), id); err != nil {
		h.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
