package migrations

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"slices"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

const (
	Orders  = "orders"
	Catalog = "catalog"
	Cart    = "cart"
)

//go:embed orders/*.sql catalog/*.sql cart/*.sql
var files embed.FS

func Up(ctx context.Context, service, databaseURL string) error {
	return run(ctx, service, databaseURL, func(provider *goose.Provider) error {
		_, err := provider.Up(ctx)
		return err
	})
}

func Down(ctx context.Context, service, databaseURL string) error {
	return run(ctx, service, databaseURL, func(provider *goose.Provider) error {
		_, err := provider.Down(ctx)
		return err
	})
}

func Reset(ctx context.Context, service, databaseURL string) error {
	return run(ctx, service, databaseURL, func(provider *goose.Provider) error {
		_, err := provider.DownTo(ctx, 0)
		return err
	})
}

func Status(ctx context.Context, service, databaseURL string) ([]string, error) {
	var lines []string
	err := run(ctx, service, databaseURL, func(provider *goose.Provider) error {
		statuses, err := provider.Status(ctx)
		if err != nil {
			return err
		}
		for _, status := range statuses {
			lines = append(lines, fmt.Sprintf("%-8s %s", status.State, status.Source.Path))
		}
		return nil
	})
	return lines, err
}

// run executes a migration command under a database lock, so several copies
// of a service that start together apply the migrations one after another.
func run(ctx context.Context, service, databaseURL string, execute func(*goose.Provider) error) error {
	if !slices.Contains([]string{Orders, Catalog, Cart}, service) {
		return fmt.Errorf("unknown service %q", service)
	}
	scripts, err := fs.Sub(files, service)
	if err != nil {
		return fmt.Errorf("open migrations: %w", err)
	}

	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = db.Close() }()

	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, 300))
	if err != nil {
		return fmt.Errorf("prepare migration lock: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, scripts, goose.WithSessionLocker(locker))
	if err != nil {
		return fmt.Errorf("prepare migrations: %w", err)
	}
	return execute(provider)
}
