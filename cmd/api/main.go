package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	_ "github.com/masesmirnov/express-orders/docs"
	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/broker"
	"github.com/masesmirnov/express-orders/internal/config"
	cartv1 "github.com/masesmirnov/express-orders/internal/gen/cart/v1"
	catalogv1 "github.com/masesmirnov/express-orders/internal/gen/catalog/v1"
	"github.com/masesmirnov/express-orders/internal/grpcclient"
	"github.com/masesmirnov/express-orders/internal/handler"
	"github.com/masesmirnov/express-orders/internal/httpserver"
	"github.com/masesmirnov/express-orders/internal/outbox"
	"github.com/masesmirnov/express-orders/internal/payment"
	"github.com/masesmirnov/express-orders/internal/repository/postgres"
	"github.com/masesmirnov/express-orders/internal/service"
	"github.com/masesmirnov/express-orders/internal/telemetry"
)

//	@title						Экспресс-заказы
//	@version					1.0
//	@description				Заказ продуктов из магазина: каталог с остатками, корзина, оформление заказа с резервом товара, статусы и история. Маршруты каталога и корзины обслуживает шлюз.
//	@BasePath					/
//	@securityDefinitions.apikey	BearerAuth
//	@in							header
//	@name						Authorization
//	@description				Токен из /api/v1/auth/login в виде "Bearer <токен>"

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check that the running service is ready and exit")
	flag.Parse()

	action := run
	if *healthcheck {
		action = checkReady
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("orders panicked", slog.Any("panic", recovered), slog.String("stack", string(debug.Stack())))
			os.Exit(2)
		}
	}()
	if err := action(); err != nil {
		slog.Error("orders failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	logger := slog.New(telemetry.TraceLogs(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel})))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	stopTracing, err := telemetry.StartTracing(ctx, "orders", cfg.OTLPEndpoint, logger)
	if err != nil {
		return err
	}
	defer stopTracing()

	pool, err := postgres.NewPool(ctx, postgres.PoolConfig{
		DatabaseURL:     cfg.DatabaseURL,
		MaxConns:        cfg.DBMaxConns,
		MinConns:        cfg.DBMinConns,
		ConnMaxLifetime: cfg.DBConnMaxLifetime,
	})
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer func() {
		pool.Close()
		logger.Info("database connections closed")
	}()

	metrics := telemetry.NewRegistry()
	postgres.RegisterPoolMetrics(metrics, pool)
	postgres.RegisterOutboxMetrics(metrics, pool)
	opsStopped := telemetry.StartOps(ctx, cfg.OpsAddr, metrics, logger)

	tokens, err := auth.NewTokenManager(cfg.JWTSecret, cfg.JWTTTL)
	if err != nil {
		return fmt.Errorf("configure tokens: %w", err)
	}
	authService := auth.NewService(postgres.NewUserRepository(pool), tokens)
	if cfg.OperatorLogin != "" {
		operator := auth.Credentials{Login: cfg.OperatorLogin, Password: cfg.OperatorPassword}
		if err := authService.EnsureOperator(ctx, operator); err != nil {
			return fmt.Errorf("create operator: %w", err)
		}
	}

	addresses := postgres.NewAddressRepository(pool)
	var checkout *service.Checkout
	deliveries := map[string]outbox.Handler{}
	if cfg.CatalogAddr != "" {
		catalogConn, err := grpcclient.Dial(cfg.CatalogAddr, catalogv1.CatalogService_ServiceDesc.ServiceName)
		if err != nil {
			return err
		}
		defer func() { _ = catalogConn.Close() }()

		cartConn, err := grpcclient.Dial(cfg.CartAddr, cartv1.CartService_ServiceDesc.ServiceName)
		if err != nil {
			return err
		}
		defer func() { _ = cartConn.Close() }()

		stock := grpcclient.NewCatalog(catalogConn)
		checkout = &service.Checkout{
			Cart:           grpcclient.NewCart(cartConn),
			Stock:          stock,
			Addresses:      addresses,
			ReservationTTL: cfg.ReservationTTL,
			Logger:         logger,
		}
		deliveries[outbox.KindReleaseReservation] = func(ctx context.Context, message outbox.Message) error {
			return stock.Release(ctx, message.Key)
		}
		deliveries[outbox.KindRemoveFromCart] = func(ctx context.Context, message outbox.Message) error {
			return checkout.RemoveFromCart(ctx, message.Payload)
		}
	}
	if len(cfg.KafkaBrokers) > 0 {
		publisher, err := broker.NewPublisher(cfg.KafkaBrokers, cfg.KafkaTopic)
		if err != nil {
			return err
		}
		defer publisher.Close()
		deliveries[outbox.KindOrderEvent] = publisher.Publish
	} else {
		deliveries[outbox.KindOrderEvent] = func(ctx context.Context, message outbox.Message) error {
			logger.InfoContext(ctx, "order event, no broker is configured", slog.String("event", string(message.Payload)))
			return nil
		}
	}

	worker := outbox.NewWorker(postgres.NewOutboxRepository(pool), deliveries, cfg.OutboxInterval, logger, metrics)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	workerStopped := make(chan struct{})
	go func() {
		defer close(workerStopped)
		worker.Run(workerCtx)
	}()

	orders := service.NewOrderService(postgres.NewOrderRepository(pool), checkout)
	var payments *service.PaymentService
	if cfg.YooKassaShopID != "" {
		provider := &payment.YooKassa{
			URL:       payment.YooKassaURL,
			ShopID:    cfg.YooKassaShopID,
			SecretKey: cfg.YooKassaKey,
			Client:    &http.Client{Timeout: cfg.RequestTimeout, Transport: otelhttp.NewTransport(http.DefaultTransport)},
		}
		payments = service.NewPaymentService(orders, postgres.NewPaymentRepository(pool), provider, cfg.PaymentReturnURL)
	}

	router := handler.NewRouter(handler.Dependencies{
		Orders:         orders,
		Addresses:      service.NewAddressService(addresses),
		Payments:       payments,
		Auth:           authService,
		Tokens:         tokens,
		Storage:        pool,
		Logger:         logger,
		Metrics:        metrics,
		RequestTimeout: cfg.RequestTimeout,
	})
	err = httpserver.Run(ctx, router, httpserver.Config{
		Address:         cfg.HTTPAddr,
		RequestTimeout:  cfg.RequestTimeout,
		ShutdownTimeout: cfg.ShutdownTimeout,
	}, logger)

	stop()
	stopWorker()
	<-workerStopped
	<-opsStopped
	return err
}

func checkReady() error {
	ready, err := httpserver.LocalReady(cmp.Or(os.Getenv("HTTP_ADDR"), config.DefaultHTTPAddr))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), config.HealthcheckTimeout)
	defer cancel()

	return ready.Ping(ctx)
}
