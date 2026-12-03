package grpcclient

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/masesmirnov/express-orders/internal/order"
)

func TestTranslate(t *testing.T) {
	t.Parallel()

	plain := errors.New("connection reset")
	internal := status.Error(codes.Internal, "panic in handler")
	tests := []struct {
		name        string
		err         error
		want        error
		wantMessage string
	}{
		{name: "no error", err: nil, want: nil},
		{name: "invalid argument", err: status.Error(codes.InvalidArgument, "quantity must be positive"), want: ErrInvalidArgument, wantMessage: "quantity must be positive"},
		{name: "not found", err: status.Error(codes.NotFound, "product 7"), want: order.ErrProductUnavailable, wantMessage: "product 7"},
		{name: "failed precondition", err: status.Error(codes.FailedPrecondition, "only 2 left"), want: order.ErrOutOfStock, wantMessage: "only 2 left"},
		{name: "aborted", err: status.Error(codes.Aborted, "reservation 5"), want: order.ErrReservationExpired, wantMessage: "reservation 5"},
		{name: "canceled", err: status.Error(codes.Canceled, "client left"), want: context.Canceled},
		{name: "deadline exceeded", err: status.Error(codes.DeadlineExceeded, "too slow"), want: context.DeadlineExceeded},
		{name: "unavailable", err: status.Error(codes.Unavailable, "connection refused"), want: ErrUnavailable, wantMessage: "connection refused"},
		{name: "unimplemented", err: status.Error(codes.Unimplemented, "unknown method RemoveItems"), want: ErrUnavailable, wantMessage: "unknown method RemoveItems"},
		{name: "unknown code", err: internal, want: internal},
		{name: "not a gRPC status", err: plain, want: plain},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := translate(tt.err)

			if tt.want == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.want)
			if tt.wantMessage != "" {
				assert.ErrorContains(t, err, tt.wantMessage)
			}
		})
	}
}
