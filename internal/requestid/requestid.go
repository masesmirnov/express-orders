package requestid

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

const (
	Header      = "X-Request-ID"
	MetadataKey = "x-request-id"
	maxLength   = 64
)

type contextKey struct{}

// Accept returns id when it is usable as a request id and a new one otherwise.
// A usable id is short and consists of Latin letters, digits, dots, dashes and
// underscores: it travels in HTTP headers, gRPC metadata and logs.
func Accept(id string) string {
	if id == "" || len(id) > maxLength || strings.ContainsFunc(id, forbidden) {
		return uuid.NewString()
	}
	return id
}

func forbidden(symbol rune) bool {
	switch {
	case symbol >= 'a' && symbol <= 'z', symbol >= 'A' && symbol <= 'Z', symbol >= '0' && symbol <= '9':
		return false
	case symbol == '.', symbol == '-', symbol == '_':
		return false
	}
	return true
}

func NewContext(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

func FromContext(ctx context.Context) string {
	id, _ := ctx.Value(contextKey{}).(string)
	return id
}
