package handler

import (
	"context"
	"net/http"
	"strings"

	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/order"
)

const bearerPrefix = "Bearer "

type actorKey struct{}

func actorFrom(ctx context.Context) order.Actor {
	actor, _ := ctx.Value(actorKey{}).(order.Actor)
	return actor
}

func (h *common) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, found := strings.CutPrefix(r.Header.Get("Authorization"), bearerPrefix)
		if !found {
			h.writeError(w, r, errMissingToken)
			return
		}
		identity, err := h.tokens.Parse(raw)
		if err != nil {
			h.writeError(w, r, err)
			return
		}

		actor := order.Actor{UserID: identity.UserID, Operator: identity.Role == auth.RoleOperator}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, actor)))
	})
}

// register godoc
//
//	@Summary		Зарегистрировать покупателя
//	@Description	Логин от 3 до 64 символов, пароль от 8 до 72. Пароль хранится только в виде bcrypt-хэша.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		auth.Credentials	true	"Логин и пароль"
//	@Success		201		{object}	auth.User
//	@Failure		400		{object}	ErrorResponse	"Некорректный JSON, логин или пароль"
//	@Failure		409		{object}	ErrorResponse	"Логин уже занят"
//	@Failure		413		{object}	ErrorResponse	"Тело запроса больше 1 МБ"
//	@Failure		500		{object}	ErrorResponse
//	@Failure		504		{object}	ErrorResponse	"Запрос не уложился в срок"
//	@Router			/api/v1/auth/register [post]
func (h *ordersHandler) register(w http.ResponseWriter, r *http.Request) {
	var credentials auth.Credentials
	if err := decodeJSON(w, r, &credentials); err != nil {
		h.writeError(w, r, err)
		return
	}

	user, err := h.auth.Register(r.Context(), credentials)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, user)
}

// login godoc
//
//	@Summary		Получить токен доступа
//	@Description	Возвращает JWT. Его передают в заголовке Authorization: Bearer <токен>.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		auth.Credentials	true	"Логин и пароль"
//	@Success		200		{object}	auth.Token
//	@Failure		400		{object}	ErrorResponse	"Некорректный JSON"
//	@Failure		401		{object}	ErrorResponse	"Неверный логин или пароль"
//	@Failure		413		{object}	ErrorResponse	"Тело запроса больше 1 МБ"
//	@Failure		500		{object}	ErrorResponse
//	@Failure		504		{object}	ErrorResponse	"Запрос не уложился в срок"
//	@Router			/api/v1/auth/login [post]
func (h *ordersHandler) login(w http.ResponseWriter, r *http.Request) {
	var credentials auth.Credentials
	if err := decodeJSON(w, r, &credentials); err != nil {
		h.writeError(w, r, err)
		return
	}

	token, err := h.auth.Login(r.Context(), credentials)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, token)
}
