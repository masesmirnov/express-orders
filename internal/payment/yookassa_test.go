package payment_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/payment"
)

func TestYooKassaCreate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shop, key, ok := r.BasicAuth()
		assert.True(t, ok)
		assert.Equal(t, "shop", shop)
		assert.Equal(t, "secret", key)
		assert.Equal(t, "polka-order-7", r.Header.Get("Idempotence-Key"))

		var body struct {
			Amount       struct{ Value, Currency string }
			Capture      bool
			Confirmation struct {
				Type      string
				ReturnURL string `json:"return_url"`
			}
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, "1599.05", body.Amount.Value)
		assert.Equal(t, "RUB", body.Amount.Currency)
		assert.True(t, body.Capture)
		assert.Equal(t, "redirect", body.Confirmation.Type)
		assert.Equal(t, "https://shop/#/order/7", body.Confirmation.ReturnURL)

		_, _ = w.Write([]byte(`{"id":"p-1","status":"pending","confirmation":{"type":"redirect","confirmation_url":"https://pay/p-1"}}`))
	}))
	defer server.Close()
	client := &payment.YooKassa{URL: server.URL, ShopID: "shop", SecretKey: "secret", Client: server.Client()}

	created, err := client.Create(t.Context(), "polka-order-7", 7, 159905, "https://shop/#/order/7")

	require.NoError(t, err)
	assert.Equal(t, payment.Payment{OrderID: 7, ID: "p-1", Status: payment.StatusPending, Amount: 159905, ConfirmationURL: "https://pay/p-1"}, created)
}

func TestYooKassaStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/payments/p-1":
			_, _ = w.Write([]byte(`{"id":"p-1","status":"succeeded"}`))
		case "/payments/p-2":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := &payment.YooKassa{URL: server.URL, Client: server.Client()}

	status, err := client.Status(t.Context(), "p-1")
	require.NoError(t, err)
	assert.Equal(t, payment.StatusSucceeded, status)

	_, err = client.Status(t.Context(), "p-2")
	require.ErrorIs(t, err, payment.ErrProvider)

	_, err = client.Status(t.Context(), "missing")
	require.ErrorIs(t, err, payment.ErrNotFound)
}
