package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/cart"
	"github.com/masesmirnov/express-orders/internal/grpcclient"
	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/payment"
	"github.com/masesmirnov/express-orders/internal/requestid"
)

const (
	codeInvalidJSON             = "INVALID_JSON"
	codePayloadTooLarge         = "PAYLOAD_TOO_LARGE"
	codeRouteNotFound           = "ROUTE_NOT_FOUND"
	codeMethodNotAllowed        = "METHOD_NOT_ALLOWED"
	codeInvalidID               = "INVALID_ID"
	codeInvalidQuery            = "INVALID_QUERY"
	codeValidation              = "VALIDATION_ERROR"
	codeInvalidStatus           = "INVALID_STATUS"
	codeUnauthorized            = "UNAUTHORIZED"
	codeInvalidCredentials      = "INVALID_CREDENTIALS"
	codeForbidden               = "FORBIDDEN"
	codeLoginTaken              = "LOGIN_TAKEN"
	codeEmptyCart               = "EMPTY_CART"
	codeOutOfStock              = "OUT_OF_STOCK"
	codeProductUnavailable      = "PRODUCT_UNAVAILABLE"
	codeReservationExpired      = "RESERVATION_EXPIRED"
	codeProductNotFound         = "PRODUCT_NOT_FOUND"
	codeCheckoutUnavailable     = "CHECKOUT_UNAVAILABLE"
	codeServiceUnavailable      = "SERVICE_UNAVAILABLE"
	codeEventsUnavailable       = "EVENTS_UNAVAILABLE"
	codeOrderNotFound           = "ORDER_NOT_FOUND"
	codeAddressNotFound         = "ADDRESS_NOT_FOUND"
	codeTooManyAddresses        = "TOO_MANY_ADDRESSES"
	codeInvalidStatusTransition = "INVALID_STATUS_TRANSITION"
	codeConcurrentUpdate        = "CONCURRENT_UPDATE"
	codeInternal                = "INTERNAL_ERROR"
	codeNotReady                = "NOT_READY"
	codeRequestCancelled        = "REQUEST_CANCELLED"
	codeTimeout                 = "TIMEOUT"
	codePaymentsUnavailable     = "PAYMENTS_UNAVAILABLE"
	codePaymentNotFound         = "PAYMENT_NOT_FOUND"
	codeOrderNotPayable         = "ORDER_NOT_PAYABLE"
	codePaymentProvider         = "PAYMENT_PROVIDER_ERROR"
)

const statusClientClosedRequest = 499

var (
	errInvalidJSON     = errors.New("request body must be valid JSON")
	errBodyTooLarge    = errors.New("request body must not exceed 1 MB")
	errInvalidID       = errors.New("identifier in the path must be a positive integer")
	errMissingToken    = errors.New("authorization token is required")
	errInvalidQuantity = fmt.Errorf("quantity must be between 0 and %d", cart.MaxQuantity)
)

type ErrorResponse struct {
	Error string `json:"error" example:"status transition is not allowed: from completed to processing"`
	Code  string `json:"code" example:"INVALID_STATUS_TRANSITION"`
}

func (h *common) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errInvalidJSON):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeInvalidJSON})
	case errors.Is(err, errBodyTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, ErrorResponse{Error: err.Error(), Code: codePayloadTooLarge})
	case errors.Is(err, errInvalidID):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeInvalidID})
	case errors.Is(err, order.ErrInvalidFilter):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeInvalidQuery})
	case errors.Is(err, errMissingToken):
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeJSON(w, http.StatusUnauthorized, ErrorResponse{Error: err.Error(), Code: codeUnauthorized})
	case errors.Is(err, auth.ErrInvalidToken):
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		writeJSON(w, http.StatusUnauthorized, ErrorResponse{Error: "token is invalid or expired", Code: codeUnauthorized})
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeJSON(w, http.StatusUnauthorized, ErrorResponse{Error: auth.ErrInvalidCredentials.Error(), Code: codeInvalidCredentials})
	case errors.Is(err, auth.ErrInvalidUser):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeValidation})
	case errors.Is(err, auth.ErrLoginTaken):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: auth.ErrLoginTaken.Error(), Code: codeLoginTaken})
	case errors.Is(err, order.ErrForbidden):
		writeJSON(w, http.StatusForbidden, ErrorResponse{Error: err.Error(), Code: codeForbidden})
	case errors.Is(err, errProductNotFound):
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: err.Error(), Code: codeProductNotFound})
	case errors.Is(err, errInvalidQuantity):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeValidation})
	case errors.Is(err, grpcclient.ErrInvalidArgument):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeValidation})
	case errors.Is(err, grpcclient.ErrUnavailable):
		h.logger.WarnContext(r.Context(), "backend service is unavailable", h.errorAttrs(r, err)...)
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: grpcclient.ErrUnavailable.Error(), Code: codeServiceUnavailable})
	case errors.Is(err, errEventsUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: err.Error(), Code: codeEventsUnavailable})
	case errors.Is(err, order.ErrEmptyCart):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: order.ErrEmptyCart.Error(), Code: codeEmptyCart})
	case errors.Is(err, order.ErrOutOfStock):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: order.ErrOutOfStock.Error(), Code: codeOutOfStock})
	case errors.Is(err, order.ErrProductUnavailable):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: order.ErrProductUnavailable.Error(), Code: codeProductUnavailable})
	case errors.Is(err, order.ErrReservationExpired):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: order.ErrReservationExpired.Error(), Code: codeReservationExpired})
	case errors.Is(err, order.ErrCheckoutUnavailable):
		h.logger.WarnContext(r.Context(), "checkout dependency is unavailable", h.errorAttrs(r, err)...)
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: order.ErrCheckoutUnavailable.Error(), Code: codeCheckoutUnavailable})
	case errors.Is(err, order.ErrInvalidIdempotencyKey):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeValidation})
	case errors.Is(err, order.ErrInvalidOrder):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeValidation})
	case errors.Is(err, order.ErrInvalidAddress):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeValidation})
	case errors.Is(err, order.ErrAddressNotFound):
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: order.ErrAddressNotFound.Error(), Code: codeAddressNotFound})
	case errors.Is(err, order.ErrTooManyAddresses):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: order.ErrTooManyAddresses.Error(), Code: codeTooManyAddresses})
	case errors.Is(err, order.ErrInvalidStatus):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeInvalidStatus})
	case errors.Is(err, errMissingPaymentID):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeValidation})
	case errors.Is(err, payment.ErrDisabled):
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: payment.ErrDisabled.Error(), Code: codePaymentsUnavailable})
	case errors.Is(err, payment.ErrNotFound):
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: payment.ErrNotFound.Error(), Code: codePaymentNotFound})
	case errors.Is(err, payment.ErrNotPayable):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: payment.ErrNotPayable.Error(), Code: codeOrderNotPayable})
	case errors.Is(err, payment.ErrProvider):
		h.logger.WarnContext(r.Context(), "payment provider failed", h.errorAttrs(r, err)...)
		writeJSON(w, http.StatusBadGateway, ErrorResponse{Error: payment.ErrProvider.Error(), Code: codePaymentProvider})
	case errors.Is(err, order.ErrOrderNotFound):
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: order.ErrOrderNotFound.Error(), Code: codeOrderNotFound})
	case errors.Is(err, order.ErrInvalidStatusTransition):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: err.Error(), Code: codeInvalidStatusTransition})
	case errors.Is(err, order.ErrConcurrentUpdate):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: order.ErrConcurrentUpdate.Error(), Code: codeConcurrentUpdate})
	case errors.Is(err, context.Canceled):
		h.logger.InfoContext(r.Context(), "request cancelled by client", h.errorAttrs(r, err)...)
		writeJSON(w, statusClientClosedRequest, ErrorResponse{Error: "request was cancelled", Code: codeRequestCancelled})
	case errors.Is(err, context.DeadlineExceeded):
		h.logger.WarnContext(r.Context(), "request deadline exceeded", h.errorAttrs(r, err)...)
		writeJSON(w, http.StatusGatewayTimeout, ErrorResponse{Error: "request took too long", Code: codeTimeout})
	default:
		h.logger.ErrorContext(r.Context(), "request failed", h.errorAttrs(r, err)...)
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "internal server error", Code: codeInternal})
	}
}

func (h *common) errorAttrs(r *http.Request, err error) []any {
	return []any{
		slog.String("error", err.Error()),
		slog.String("request_id", requestid.FromContext(r.Context())),
	}
}
