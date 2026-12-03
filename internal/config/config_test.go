package config_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/config"
)

const (
	databaseURL = "postgres://orders:orders@localhost:5432/orders?sslmode=disable"
	jwtSecret   = "test-secret-that-is-long-enough-32b"
)

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("DATABASE_URL", databaseURL)
	t.Setenv("JWT_SECRET", jwtSecret)

	cfg, err := config.Load()

	require.NoError(t, err)
	assert.Equal(t, config.Config{
		Database: config.Database{
			DatabaseURL:       databaseURL,
			DBMaxConns:        10,
			DBMinConns:        2,
			DBConnMaxLifetime: 30 * time.Minute,
		},
		HTTPAddr:        ":8080",
		OpsAddr:         ":9100",
		RequestTimeout:  5 * time.Second,
		ShutdownTimeout: 10 * time.Second,
		LogLevel:        slog.LevelInfo,
		JWTSecret:       jwtSecret,
		JWTTTL:          time.Hour,
		ReservationTTL:  30 * time.Second,
		OutboxInterval:  time.Second,
		KafkaTopic:      "orders.events",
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
	t.Setenv("JWT_SECRET", jwtSecret)
	t.Setenv("JWT_TTL", "15m")
	t.Setenv("OPERATOR_LOGIN", "operator")
	t.Setenv("OPERATOR_PASSWORD", "operator-password")
	t.Setenv("RESERVATION_TTL", "2m")
	t.Setenv("OUTBOX_INTERVAL", "250ms")
	t.Setenv("KAFKA_BROKERS", "kafka-1:9092,kafka-2:9092")
	t.Setenv("KAFKA_TOPIC", "orders.events.v2")

	cfg, err := config.Load()

	require.NoError(t, err)
	assert.Equal(t, ":9090", cfg.HTTPAddr)
	assert.Equal(t, int32(25), cfg.DBMaxConns)
	assert.Equal(t, int32(5), cfg.DBMinConns)
	assert.Equal(t, 5*time.Minute, cfg.DBConnMaxLifetime)
	assert.Equal(t, 750*time.Millisecond, cfg.RequestTimeout)
	assert.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
	assert.Equal(t, slog.LevelDebug, cfg.LogLevel)
	assert.Equal(t, 15*time.Minute, cfg.JWTTTL)
	assert.Equal(t, "operator", cfg.OperatorLogin)
	assert.Equal(t, "operator-password", cfg.OperatorPassword)
	assert.Equal(t, 2*time.Minute, cfg.ReservationTTL)
	assert.Equal(t, 250*time.Millisecond, cfg.OutboxInterval)
	assert.Equal(t, []string{"kafka-1:9092", "kafka-2:9092"}, cfg.KafkaBrokers)
	assert.Equal(t, "orders.events.v2", cfg.KafkaTopic)
}

func TestLoad_Invalid(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{name: "database url is missing", env: map[string]string{"DATABASE_URL": ""}},
		{name: "token secret is missing", env: map[string]string{"JWT_SECRET": ""}},
		{name: "token lifetime is not a duration", env: map[string]string{"JWT_TTL": "soon"}},
		{name: "operator without password", env: map[string]string{"OPERATOR_LOGIN": "operator"}},
		{name: "pool size is not a number", env: map[string]string{"DATABASE_URL": databaseURL, "DB_MAX_CONNS": "many"}},
		{name: "pool size is zero", env: map[string]string{"DATABASE_URL": databaseURL, "DB_MAX_CONNS": "0"}},
		{name: "minimum exceeds maximum", env: map[string]string{"DATABASE_URL": databaseURL, "DB_MAX_CONNS": "2", "DB_MIN_CONNS": "5"}},
		{name: "timeout without unit", env: map[string]string{"DATABASE_URL": databaseURL, "REQUEST_TIMEOUT": "5"}},
		{name: "negative timeout", env: map[string]string{"DATABASE_URL": databaseURL, "SHUTDOWN_TIMEOUT": "-1s"}},
		{name: "unknown log level", env: map[string]string{"DATABASE_URL": databaseURL, "LOG_LEVEL": "loud"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", databaseURL)
			t.Setenv("JWT_SECRET", jwtSecret)
			for key, value := range tt.env {
				t.Setenv(key, value)
			}

			_, err := config.Load()

			require.Error(t, err)
		})
	}
}
