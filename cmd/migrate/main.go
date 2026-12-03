package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/masesmirnov/express-orders/migrations"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("migrate panicked", slog.Any("panic", recovered), slog.String("stack", string(debug.Stack())))
			os.Exit(2)
		}
	}()
	if err := run(); err != nil {
		slog.Error("migrate failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

func run() error {
	service := flag.String("service", migrations.Orders, "whose schema to migrate: orders, catalog or cart")
	up := flag.Bool("up", false, "apply all pending migrations")
	down := flag.Bool("down", false, "roll back the last migration")
	reset := flag.Bool("reset", false, "roll back all migrations")
	status := flag.Bool("status", false, "print migration status")
	flag.Parse()

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	switch {
	case *up:
		return migrations.Up(ctx, *service, databaseURL)
	case *down:
		return migrations.Down(ctx, *service, databaseURL)
	case *reset:
		return migrations.Reset(ctx, *service, databaseURL)
	case *status:
		lines, err := migrations.Status(ctx, *service, databaseURL)
		for _, line := range lines {
			fmt.Println(line)
		}
		return err
	default:
		flag.Usage()
		return errors.New("choose one of -up, -down, -reset, -status")
	}
}
