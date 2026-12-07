package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

const YooKassaURL = "https://api.yookassa.ru/v3"

type YooKassa struct {
	URL       string
	ShopID    string
	SecretKey string
	Client    *http.Client
}

type yooAmount struct {
	Value    string `json:"value"`
	Currency string `json:"currency"`
}

type yooConfirmation struct {
	Type      string `json:"type"`
	ReturnURL string `json:"return_url,omitempty"`
	URL       string `json:"confirmation_url,omitempty"`
}

type yooPayment struct {
	ID           string            `json:"id,omitempty"`
	Status       Status            `json:"status,omitempty"`
	Amount       yooAmount         `json:"amount"`
	Capture      bool              `json:"capture,omitempty"`
	Confirmation yooConfirmation   `json:"confirmation"`
	Description  string            `json:"description,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

func (y *YooKassa) Create(ctx context.Context, key string, orderID, amount int64, returnURL string) (Payment, error) {
	request := yooPayment{
		Amount:       yooAmount{Value: fmt.Sprintf("%d.%02d", amount/100, amount%100), Currency: "RUB"},
		Capture:      true,
		Confirmation: yooConfirmation{Type: "redirect", ReturnURL: returnURL},
		Description:  fmt.Sprintf("Заказ № %d", orderID),
		Metadata:     map[string]string{"order_id": strconv.FormatInt(orderID, 10)},
	}
	var created yooPayment
	if err := y.do(ctx, http.MethodPost, "/payments", key, request, &created); err != nil {
		return Payment{}, err
	}
	return Payment{
		OrderID:         orderID,
		ID:              created.ID,
		Status:          created.Status,
		Amount:          amount,
		ConfirmationURL: created.Confirmation.URL,
	}, nil
}

func (y *YooKassa) Status(ctx context.Context, id string) (Status, error) {
	var found yooPayment
	if err := y.do(ctx, http.MethodGet, "/payments/"+url.PathEscape(id), "", nil, &found); err != nil {
		return "", err
	}
	return found.Status, nil
}

func (y *YooKassa) do(ctx context.Context, method, path, key string, body, dst any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, y.URL+path, reader)
	if err != nil {
		return err
	}
	request.SetBasicAuth(y.ShopID, y.SecretKey)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		request.Header.Set("Idempotence-Key", key)
	}

	response, err := y.Client.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrProvider, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %s %s answered %d", ErrProvider, method, path, response.StatusCode)
	}
	if err := json.NewDecoder(response.Body).Decode(dst); err != nil {
		return fmt.Errorf("%w: decode answer: %w", ErrProvider, err)
	}
	return nil
}
