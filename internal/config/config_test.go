package config_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/config"
)

const databaseURL = "postgres://orders:orders@localhost:5432/orders?sslmode=disable"

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("DATABASE_URL", databaseURL)

	cfg, err := config.Load()

	require.NoError(t, err)
	assert.Equal(t, config.Config{
		HTTPAddr:          ":8080",
		DatabaseURL:       databaseURL,
		DBMaxConns:        10,
		DBMinConns:        2,
		DBConnMaxLifetime: 30 * time.Minute,
		RequestTimeout:    5 * time.Second,
		ShutdownTimeout:   10 * time.Second,
		LogLevel:          slog.LevelInfo,
	}, cfg)
}

func TestLoad_FromEnvironment(t *testing.T) {
	t.Setenv("DATABASE_URL", databaseURL)
	t.Setenv("HTTP_ADDR", ":9090")
	t.Setenv("DB_MAX_CONNS", "25")
	t.Setenv("DB_MIN_CONNS", "5")
	t.Setenv("DB_CONN_MAX_LIFETIME", "5m")
	t.Setenv("REQUEST_TIMEOUT", "750ms")
	t.Setenv("SHUTDOWN_TIMEOUT", "20s")
	t.Setenv("LOG_LEVEL", "debug")

	cfg, err := config.Load()

	require.NoError(t, err)
	assert.Equal(t, ":9090", cfg.HTTPAddr)
	assert.Equal(t, int32(25), cfg.DBMaxConns)
	assert.Equal(t, int32(5), cfg.DBMinConns)
	assert.Equal(t, 5*time.Minute, cfg.DBConnMaxLifetime)
	assert.Equal(t, 750*time.Millisecond, cfg.RequestTimeout)
	assert.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
	assert.Equal(t, slog.LevelDebug, cfg.LogLevel)
}

func TestLoad_Invalid(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{name: "database url is missing", env: map[string]string{}},
		{name: "pool size is not a number", env: map[string]string{"DATABASE_URL": databaseURL, "DB_MAX_CONNS": "many"}},
		{name: "pool size is zero", env: map[string]string{"DATABASE_URL": databaseURL, "DB_MAX_CONNS": "0"}},
		{name: "minimum exceeds maximum", env: map[string]string{"DATABASE_URL": databaseURL, "DB_MAX_CONNS": "2", "DB_MIN_CONNS": "5"}},
		{name: "timeout without unit", env: map[string]string{"DATABASE_URL": databaseURL, "REQUEST_TIMEOUT": "5"}},
		{name: "negative timeout", env: map[string]string{"DATABASE_URL": databaseURL, "SHUTDOWN_TIMEOUT": "-1s"}},
		{name: "unknown log level", env: map[string]string{"DATABASE_URL": databaseURL, "LOG_LEVEL": "loud"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "")
			for key, value := range tt.env {
				t.Setenv(key, value)
			}

			_, err := config.Load()

			require.Error(t, err)
		})
	}
}
