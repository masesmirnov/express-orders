package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/payment"
)

type PaymentProvider interface {
	Create(ctx context.Context, key string, orderID, amount int64, returnURL string) (payment.Payment, error)
	Status(ctx context.Context, id string) (payment.Status, error)
}

type PaymentService struct {
	orders    *OrderService
	payments  payment.Repository
	provider  PaymentProvider
	returnURL string
}

func NewPaymentService(orders *OrderService, payments payment.Repository, provider PaymentProvider, returnURL string) *PaymentService {
	return &PaymentService{orders: orders, payments: payments, provider: provider, returnURL: returnURL}
}

func (s *PaymentService) Pay(ctx context.Context, actor order.Actor, orderID int64) (payment.Payment, error) {
	found, err := s.orders.GetByID(ctx, actor, orderID)
	if err != nil {
		return payment.Payment{}, err
	}
	current, err := s.Get(ctx, actor, orderID)
	if err != nil && !errors.Is(err, payment.ErrNotFound) {
		return payment.Payment{}, err
	}
	if current.Status == payment.StatusSucceeded {
		return current, nil
	}
	if found.Status != order.StatusNew {
		return payment.Payment{}, fmt.Errorf("pay order %d: %w", orderID, payment.ErrNotPayable)
	}
	if err == nil && current.Status != payment.StatusCanceled {
		return current, nil
	}

	key := fmt.Sprintf("polka-order-%d", orderID)
	if current.ID != "" {
		key += "-after-" + current.ID
	}
	created, err := s.provider.Create(ctx, key, orderID, found.TotalPrice+found.DeliveryPrice, fmt.Sprintf("%s#/order/%d", s.returnURL, orderID))
	if err != nil {
		return payment.Payment{}, fmt.Errorf("pay order %d: %w", orderID, err)
	}
	saved, err := s.payments.Save(ctx, created)
	if errors.Is(err, payment.ErrNotFound) {
		return s.payments.Get(ctx, orderID)
	}
	return saved, err
}

func (s *PaymentService) Get(ctx context.Context, actor order.Actor, orderID int64) (payment.Payment, error) {
	if _, err := s.orders.GetByID(ctx, actor, orderID); err != nil {
		return payment.Payment{}, err
	}
	current, err := s.payments.Get(ctx, orderID)
	if err != nil || current.Final() {
		return current, err
	}
	status, err := s.provider.Status(ctx, current.ID)
	if err != nil {
		return payment.Payment{}, fmt.Errorf("payment of order %d: %w", orderID, err)
	}
	if status == current.Status {
		return current, nil
	}
	return s.payments.SetStatus(ctx, current.ID, status)
}

// Notify takes only the payment id from a notification and asks the provider
// for the status, so a forged notification changes nothing.
func (s *PaymentService) Notify(ctx context.Context, id string) error {
	status, err := s.provider.Status(ctx, id)
	if errors.Is(err, payment.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("payment %s: %w", id, err)
	}
	_, err = s.payments.SetStatus(ctx, id, status)
	if errors.Is(err, payment.ErrNotFound) {
		return nil
	}
	return err
}
