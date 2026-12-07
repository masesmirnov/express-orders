//go:build integration

package postgres_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/payment"
	"github.com/masesmirnov/express-orders/internal/repository/postgres"
)

func TestPaymentRepository(t *testing.T) {
	ctx := context.Background()
	created, err := newRepository(t).Create(ctx, newOrder(t))
	require.NoError(t, err)
	payments := postgres.NewPaymentRepository(pool)

	_, err = payments.Get(ctx, created.ID)
	require.ErrorIs(t, err, payment.ErrNotFound)

	first := payment.Payment{OrderID: created.ID, ID: "p-1", Status: payment.StatusPending, Amount: 1150000, ConfirmationURL: "https://pay/p-1"}
	saved, err := payments.Save(ctx, first)
	require.NoError(t, err)
	assert.Equal(t, "p-1", saved.ID)

	_, err = payments.Save(ctx, payment.Payment{OrderID: created.ID, ID: "p-2", Status: payment.StatusPending, Amount: 1150000, ConfirmationURL: "https://pay/p-2"})
	require.ErrorIs(t, err, payment.ErrNotFound, "a live payment is not replaced")

	canceled, err := payments.SetStatus(ctx, "p-1", payment.StatusCanceled)
	require.NoError(t, err)
	assert.Equal(t, payment.StatusCanceled, canceled.Status)

	stale, err := payments.SetStatus(ctx, "p-1", payment.StatusPending)
	require.NoError(t, err)
	assert.Equal(t, payment.StatusCanceled, stale.Status, "a late answer does not reopen a finished payment")

	retried, err := payments.Save(ctx, payment.Payment{OrderID: created.ID, ID: "p-2", Status: payment.StatusPending, Amount: 1150000, ConfirmationURL: "https://pay/p-2"})
	require.NoError(t, err)
	assert.Equal(t, "p-2", retried.ID)

	paid, err := payments.SetStatus(ctx, "p-2", payment.StatusSucceeded)
	require.NoError(t, err)
	found, err := payments.Get(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, paid, found)

	_, err = payments.SetStatus(ctx, "unknown", payment.StatusSucceeded)
	require.ErrorIs(t, err, payment.ErrNotFound)
}
