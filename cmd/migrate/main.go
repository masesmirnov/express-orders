package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/masesmirnov/express-orders/migrations"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run() error {
	up := flag.Bool("up", false, "apply all pending migrations")
	down := flag.Bool("down", false, "roll back the last migration")
	reset := flag.Bool("reset", false, "roll back all migrations")
	status := flag.Bool("status", false, "print migration status")
	flag.Parse()

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	switch {
	case *up:
		return migrations.Up(ctx, databaseURL)
	case *down:
		return migrations.Down(ctx, databaseURL)
	case *reset:
		return migrations.Reset(ctx, databaseURL)
	case *status:
		return migrations.Status(ctx, databaseURL)
	default:
		flag.Usage()
		return fmt.Errorf("choose one of -up, -down, -reset, -status")
	}
}
