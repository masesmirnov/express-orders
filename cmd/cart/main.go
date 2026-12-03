package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/masesmirnov/express-orders/internal/cart"
	"github.com/masesmirnov/express-orders/internal/config"
	cartv1 "github.com/masesmirnov/express-orders/internal/gen/cart/v1"
	"github.com/masesmirnov/express-orders/internal/grpcserver"
	"github.com/masesmirnov/express-orders/internal/repository/postgres"
	"github.com/masesmirnov/express-orders/internal/telemetry"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check that the running service is serving and exit")
	flag.Parse()

	action := run
	if *healthcheck {
		action = checkHealth
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("cart panicked", slog.Any("panic", recovered), slog.String("stack", string(debug.Stack())))
			os.Exit(2)
		}
	}()
	if err := action(); err != nil {
		slog.Error("cart failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.LoadGRPC()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	logger := slog.New(telemetry.TraceLogs(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel})))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	stopTracing, err := telemetry.StartTracing(ctx, "cart", cfg.OTLPEndpoint, logger)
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
	opsStopped := telemetry.StartOps(ctx, cfg.OpsAddr, metrics, logger)

	server := grpcserver.New(logger, metrics)
	service := cart.NewService(postgres.NewCartRepository(pool))
	cartv1.RegisterCartServiceServer(server, grpcserver.NewCartServer(service))
	checks := grpcserver.EnableHealth(server)

	err = grpcserver.Serve(ctx, server, checks, cfg.GRPCAddr, cfg.ShutdownTimeout, logger)

	stop()
	<-opsStopped
	return err
}

func checkHealth() error {
	ctx, cancel := context.WithTimeout(context.Background(), config.HealthcheckTimeout)
	defer cancel()

	return grpcserver.CheckHealth(ctx, cmp.Or(os.Getenv("GRPC_ADDR"), config.DefaultGRPCAddr))
}
