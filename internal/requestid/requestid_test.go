package requestid_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/masesmirnov/express-orders/internal/requestid"
)

func TestAccept(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		id       string
		accepted bool
	}{
		{name: "uuid", id: "5f0c3a52-8d6f-4c1e-9d0b-6c1f5f6c2a11", accepted: true},
		{name: "letters, digits, dot, dash, underscore", id: "demo-checkout_1.2", accepted: true},
		{name: "empty", id: ""},
		{name: "too long", id: strings.Repeat("a", 65)},
		{name: "cyrillic cannot travel in gRPC metadata", id: "заказ-1"},
		{name: "line break", id: "a\nb"},
		{name: "space", id: "a b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := requestid.Accept(tt.id)

			if tt.accepted {
				assert.Equal(t, tt.id, got)
			} else {
				assert.NotEqual(t, tt.id, got)
				assert.Len(t, got, 36)
			}
		})
	}
}
