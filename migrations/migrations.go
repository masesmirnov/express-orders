package migrations

import (
	"context"
	"database/sql"
	"embed"
	"fmt"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

//go:embed *.sql
var files embed.FS

func Up(ctx context.Context, databaseURL string) error {
	return run(ctx, databaseURL, goose.UpContext)
}

func Down(ctx context.Context, databaseURL string) error {
	return run(ctx, databaseURL, goose.DownContext)
}

func Reset(ctx context.Context, databaseURL string) error {
	return run(ctx, databaseURL, func(ctx context.Context, db *sql.DB, dir string, opts ...goose.OptionsFunc) error {
		return goose.DownToContext(ctx, db, dir, 0, opts...)
	})
}

func Status(ctx context.Context, databaseURL string) error {
	return run(ctx, databaseURL, goose.StatusContext)
}

type command func(ctx context.Context, db *sql.DB, dir string, opts ...goose.OptionsFunc) error

func run(ctx context.Context, databaseURL string, execute command) error {
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = db.Close() }()

	goose.SetBaseFS(files)
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("set dialect: %w", err)
	}
	return execute(ctx, db, ".")
}
