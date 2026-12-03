package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/broker"
	"github.com/masesmirnov/express-orders/internal/config"
	"github.com/masesmirnov/express-orders/internal/events"
	cartv1 "github.com/masesmirnov/express-orders/internal/gen/cart/v1"
	catalogv1 "github.com/masesmirnov/express-orders/internal/gen/catalog/v1"
	"github.com/masesmirnov/express-orders/internal/grpcclient"
	"github.com/masesmirnov/express-orders/internal/handler"
	"github.com/masesmirnov/express-orders/internal/httpserver"
	"github.com/masesmirnov/express-orders/internal/telemetry"
	"github.com/masesmirnov/express-orders/internal/web"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check that the running gateway is ready and exit")
	flag.Parse()

	action := run
	if *healthcheck {
		action = checkReady
	}
	if err := action(); err != nil {
		fmt.Fprintln(os.Stderr, "gateway:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.LoadGateway()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	logger := slog.New(telemetry.TraceLogs(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel})))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	stopTracing, err := telemetry.StartTracing(ctx, "gateway", cfg.OTLPEndpoint, logger)
	if err != nil {
		return err
	}
	defer stopTracing()

	tokens, err := auth.NewTokenManager(cfg.JWTSecret, time.Hour)
	if err != nil {
		return fmt.Errorf("configure tokens: %w", err)
	}
	ordersURL, err := url.Parse(cfg.OrdersURL)
	if err != nil {
		return fmt.Errorf("parse ORDERS_URL: %w", err)
	}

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

	metrics := telemetry.NewRegistry()
	opsStopped := telemetry.StartOps(ctx, cfg.OpsAddr, metrics, logger)

	deps := handler.GatewayDependencies{
		Catalog: grpcclient.NewCatalog(catalogConn),
		Cart:    grpcclient.NewCart(cartConn),
		Tokens:  tokens,
		Orders:  handler.NewOrdersProxy(ordersURL, logger),
		Pages:   web.Handler(),
		Backends: handler.Pingers{
			grpcclient.NewHealth(catalogConn, catalogv1.CatalogService_ServiceDesc.ServiceName),
			grpcclient.NewHealth(cartConn, cartv1.CartService_ServiceDesc.ServiceName),
			httpserver.ReadyEndpoint(ordersURL.JoinPath("ready").String()),
		},
		Logger:         logger,
		Metrics:        metrics,
		RequestTimeout: cfg.RequestTimeout,
	}

	var endStreams func()
	feedStopped := make(chan struct{})
	if len(cfg.KafkaBrokers) > 0 {
		hub := events.NewHub()
		deps.Events = hub
		endStreams = hub.Close
		go func() {
			defer close(feedStopped)
			if err := broker.Follow(ctx, cfg.KafkaBrokers, cfg.KafkaTopic, func(payload []byte) { hub.Publish(payload) }, logger); err != nil {
				logger.Error("event feed stopped", slog.String("error", err.Error()))
			}
		}()
	} else {
		close(feedStopped)
	}

	err = httpserver.Run(ctx, handler.NewGatewayRouter(deps), httpserver.Config{
		Address:         cfg.HTTPAddr,
		RequestTimeout:  cfg.RequestTimeout,
		ShutdownTimeout: cfg.ShutdownTimeout,
		OnShutdown:      endStreams,
	}, logger)

	stop()
	<-feedStopped
	<-opsStopped
	return err
}

func checkReady() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	return httpserver.LocalReady(os.Getenv("HTTP_ADDR")).Ping(ctx)
}
