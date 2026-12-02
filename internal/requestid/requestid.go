package requestid

import (
	"context"

	"github.com/google/uuid"
)

const (
	Header      = "X-Request-ID"
	MetadataKey = "x-request-id"
	maxLength   = 64
)

type contextKey struct{}

// Accept returns id when it is usable as a request id and a new one otherwise.
func Accept(id string) string {
	if id == "" || len(id) > maxLength {
		return uuid.NewString()
	}
	return id
}

func NewContext(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

func FromContext(ctx context.Context) string {
	id, _ := ctx.Value(contextKey{}).(string)
	return id
}
