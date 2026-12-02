package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/masesmirnov/express-orders/docs"
	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/config"
	"github.com/masesmirnov/express-orders/internal/handler"
	"github.com/masesmirnov/express-orders/internal/repository/postgres"
	"github.com/masesmirnov/express-orders/internal/service"
)

//	@title						Сервис заказов
//	@version					1.0
//	@description				Backend-сервис заказов: создание заказа, получение заказа и списка, смена статуса и история статусов.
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
	if err := action(); err != nil {
		fmt.Fprintln(os.Stderr, "orders:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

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

	server := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: handler.NewRouter(handler.Dependencies{
			Orders:         service.NewOrderService(postgres.NewOrderRepository(pool)),
			Auth:           authService,
			Tokens:         tokens,
			Storage:        pool,
			Logger:         logger,
			RequestTimeout: cfg.RequestTimeout,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      cfg.RequestTimeout + 5*time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("HTTP server started", slog.String("address", cfg.HTTPAddr))
		serverErr <- server.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("HTTP server: %w", err)
	case <-ctx.Done():
		logger.Info("shutdown signal received, waiting for active requests")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown HTTP server: %w", err)
	}
	if err := <-serverErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("HTTP server: %w", err)
	}
	logger.Info("HTTP server stopped, all active requests completed")
	return nil
}

func checkReady() error {
	_, port, err := net.SplitHostPort(os.Getenv("HTTP_ADDR"))
	if err != nil {
		port = "8080"
	}

	client := http.Client{Timeout: 2 * time.Second}
	response, err := client.Get("http://127.0.0.1:" + port + "/ready")
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("service is not ready: %s", response.Status)
	}
	return nil
}
