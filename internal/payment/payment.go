package payment

import (
	"context"
	"errors"
	"time"
)

type Status string

const (
	StatusPending           Status = "pending"
	StatusWaitingForCapture Status = "waiting_for_capture"
	StatusSucceeded         Status = "succeeded"
	StatusCanceled          Status = "canceled"
)

var (
	ErrDisabled   = errors.New("payments are not configured")
	ErrNotFound   = errors.New("payment not found")
	ErrNotPayable = errors.New("only a new order can be paid")
	ErrProvider   = errors.New("payment provider is unavailable")
)

type Payment struct {
	OrderID         int64     `json:"order_id" example:"1"`
	ID              string    `json:"id" example:"2f4e1b9a-000f-5000-8000-1a2b3c4d5e6f"`
	Status          Status    `json:"status" example:"pending"`
	Amount          int64     `json:"amount" example:"509900"`
	ConfirmationURL string    `json:"confirmation_url" example:"https://yoomoney.ru/checkout/payments/v2/contract?orderId=2f4e1b9a-000f-5000-8000-1a2b3c4d5e6f"`
	UpdatedAt       time.Time `json:"updated_at" example:"2026-12-03T10:15:00Z"`
}

func (p Payment) Final() bool {
	return p.Status == StatusSucceeded || p.Status == StatusCanceled
}

type Repository interface {
	Get(ctx context.Context, orderID int64) (Payment, error)
	Save(ctx context.Context, value Payment) (Payment, error)
	SetStatus(ctx context.Context, id string, status Status) (Payment, error)
}
