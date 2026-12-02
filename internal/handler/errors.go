package handler

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/masesmirnov/express-orders/internal/order"
)

const (
	codeInvalidJSON             = "INVALID_JSON"
	codeInvalidID               = "INVALID_ID"
	codeValidation              = "VALIDATION_ERROR"
	codeInvalidStatus           = "INVALID_STATUS"
	codeOrderNotFound           = "ORDER_NOT_FOUND"
	codeInvalidStatusTransition = "INVALID_STATUS_TRANSITION"
	codeInternal                = "INTERNAL_ERROR"
)

var (
	errInvalidJSON = errors.New("request body must be valid JSON")
	errInvalidID   = errors.New("order id must be a positive integer")
)

type ErrorResponse struct {
	Error string `json:"error" example:"status transition is not allowed: from completed to processing"`
	Code  string `json:"code" example:"INVALID_STATUS_TRANSITION"`
}

func (h *Handler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errInvalidJSON):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeInvalidJSON})
	case errors.Is(err, errInvalidID):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeInvalidID})
	case errors.Is(err, order.ErrInvalidOrder):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeValidation})
	case errors.Is(err, order.ErrInvalidStatus):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error(), Code: codeInvalidStatus})
	case errors.Is(err, order.ErrOrderNotFound):
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: order.ErrOrderNotFound.Error(), Code: codeOrderNotFound})
	case errors.Is(err, order.ErrInvalidStatusTransition):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: err.Error(), Code: codeInvalidStatusTransition})
	default:
		h.logger.ErrorContext(r.Context(), "request failed",
			slog.String("error", err.Error()),
			slog.String("request_id", requestIDFrom(r.Context())),
		)
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "internal server error", Code: codeInternal})
	}
}
