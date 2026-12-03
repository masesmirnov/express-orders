package grpcclient

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc/filters"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	_ "google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/requestid"
)

var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrUnavailable     = errors.New("service is unavailable")
)

// Dial prepares a connection to the named gRPC service at address. The
// connection is established lazily on the first call. Every call carries the
// request id and the trace of the request it belongs to.
//
// Calls are spread over every address the name resolves to, and each address
// is used only while the server there reports the named service as serving.
// When a server goes away and its address is given to another service, the
// client notices that the new owner does not serve what it needs, stops
// sending calls there and looks the name up again.
//
// Service config lookup is disabled: by default the client asks DNS for a TXT
// record with settings, and in a network whose DNS does not answer such
// queries the first call waits for that lookup to time out.
func Dial(address, service string, extra ...grpc.DialOption) (*grpc.ClientConn, error) {
	options := append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDisableServiceConfig(),
		grpc.WithDefaultServiceConfig(fmt.Sprintf(
			`{"loadBalancingConfig": [{"round_robin": {}}], "healthCheckConfig": {"serviceName": %q}}`, service,
		)),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler(otelgrpc.WithFilter(filters.Not(filters.HealthCheck())))),
		grpc.WithUnaryInterceptor(forwardRequestID),
	}, extra...)

	connection, err := grpc.NewClient(address, options...)
	if err != nil {
		return nil, fmt.Errorf("create gRPC client for %s: %w", address, err)
	}
	return connection, nil
}

// Health reports whether the named gRPC service behind the connection is
// serving. Asking by name catches a connection that has reached a live server
// of another service.
type Health struct {
	client  healthv1.HealthClient
	service string
}

func NewHealth(connection grpc.ClientConnInterface, service string) Health {
	return Health{client: healthv1.NewHealthClient(connection), service: service}
}

func (h Health) Ping(ctx context.Context) error {
	response, err := h.client.Check(ctx, &healthv1.HealthCheckRequest{Service: h.service})
	if status.Code(err) == codes.NotFound {
		return fmt.Errorf("%w: the server does not know %s", ErrUnavailable, h.service)
	}
	if err != nil {
		return translate(err)
	}
	if response.GetStatus() != healthv1.HealthCheckResponse_SERVING {
		return fmt.Errorf("%w: status %s", ErrUnavailable, response.GetStatus())
	}
	return nil
}

func forwardRequestID(ctx context.Context, method string, request, reply any, connection *grpc.ClientConn, invoker grpc.UnaryInvoker, options ...grpc.CallOption) error {
	if id := requestid.FromContext(ctx); id != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, requestid.MetadataKey, id)
	}
	return invoker(ctx, method, request, reply, connection, options...)
}

// translate turns gRPC status codes back into errors the callers understand.
func translate(err error) error {
	switch status.Code(err) {
	case codes.OK:
		return nil
	case codes.InvalidArgument:
		return fmt.Errorf("%w: %s", ErrInvalidArgument, status.Convert(err).Message())
	case codes.NotFound:
		return fmt.Errorf("%w: %s", order.ErrProductUnavailable, status.Convert(err).Message())
	case codes.FailedPrecondition:
		return fmt.Errorf("%w: %s", order.ErrOutOfStock, status.Convert(err).Message())
	case codes.Aborted:
		return fmt.Errorf("%w: %s", order.ErrReservationExpired, status.Convert(err).Message())
	case codes.Canceled:
		return context.Canceled
	case codes.DeadlineExceeded:
		return context.DeadlineExceeded
	case codes.Unavailable:
		return fmt.Errorf("%w: %s", ErrUnavailable, status.Convert(err).Message())
	default:
		return err
	}
}
