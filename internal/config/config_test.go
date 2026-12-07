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

func clearEnv(t *testing.T) {
	t.Helper()

	for _, key := range []string{
		"HTTP_ADDR", "GRPC_ADDR", "OPS_ADDR", "OTEL_EXPORTER_OTLP_ENDPOINT",
		"DATABASE_URL", "DB_MAX_CONNS", "DB_MIN_CONNS", "DB_CONN_MAX_LIFETIME",
		"REQUEST_TIMEOUT", "SHUTDOWN_TIMEOUT", "LOG_LEVEL",
		"JWT_SECRET", "JWT_TTL", "OPERATOR_LOGIN", "OPERATOR_PASSWORD",
		"ORDERS_URL", "CATALOG_GRPC_ADDR", "CART_GRPC_ADDR",
		"RESERVATION_TTL", "OUTBOX_INTERVAL", "KAFKA_BROKERS", "KAFKA_TOPIC",
		"YOOKASSA_SHOP_ID", "YOOKASSA_SECRET_KEY", "PAYMENT_RETURN_URL",
		"YANDEX_MAPS_KEY", "YANDEX_SUGGEST_KEY", "YANDEX_GEOCODER_KEY",
	} {
		t.Setenv(key, "")
	}
}

func setEnv(t *testing.T, env map[string]string) {
	t.Helper()

	for key, value := range env {
		t.Setenv(key, value)
	}
}

var defaultDatabase = config.Database{
	DatabaseURL:       databaseURL,
	DBMaxConns:        10,
	DBMinConns:        2,
	DBConnMaxLifetime: 30 * time.Minute,
}

func TestLoad_Defaults(t *testing.T) {
	clearEnv(t)
	t.Setenv("DATABASE_URL", databaseURL)
	t.Setenv("JWT_SECRET", jwtSecret)

	cfg, err := config.Load()

	require.NoError(t, err)
	assert.Equal(t, config.Config{
		Database:        defaultDatabase,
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
	clearEnv(t)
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
	t.Setenv("CATALOG_GRPC_ADDR", "catalog:9090")
	t.Setenv("CART_GRPC_ADDR", "cart:9090")
	t.Setenv("RESERVATION_TTL", "2m")
	t.Setenv("OUTBOX_INTERVAL", "250ms")
	t.Setenv("KAFKA_BROKERS", " kafka-1:9092, kafka-2:9092,,")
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
	assert.Equal(t, "catalog:9090", cfg.CatalogAddr)
	assert.Equal(t, "cart:9090", cfg.CartAddr)
	assert.Equal(t, 2*time.Minute, cfg.ReservationTTL)
	assert.Equal(t, 250*time.Millisecond, cfg.OutboxInterval)
	assert.Equal(t, []string{"kafka-1:9092", "kafka-2:9092"}, cfg.KafkaBrokers)
	assert.Equal(t, "orders.events.v2", cfg.KafkaTopic)
}

func TestLoad_Invalid(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{name: "database url is missing", env: map[string]string{"DATABASE_URL": ""}, wantErr: "DATABASE_URL"},
		{name: "token secret is missing", env: map[string]string{"JWT_SECRET": ""}, wantErr: "JWT_SECRET"},
		{name: "token lifetime is not a duration", env: map[string]string{"JWT_TTL": "soon"}, wantErr: "JWT_TTL"},
		{name: "operator without password", env: map[string]string{"OPERATOR_LOGIN": "operator"}, wantErr: "OPERATOR_PASSWORD"},
		{name: "catalog without cart", env: map[string]string{"CATALOG_GRPC_ADDR": "catalog:9090"}, wantErr: "CART_GRPC_ADDR"},
		{name: "cart without catalog", env: map[string]string{"CART_GRPC_ADDR": "cart:9090"}, wantErr: "CATALOG_GRPC_ADDR"},
		{name: "pool size is not a number", env: map[string]string{"DATABASE_URL": databaseURL, "DB_MAX_CONNS": "many"}, wantErr: "DB_MAX_CONNS"},
		{name: "pool size is zero", env: map[string]string{"DATABASE_URL": databaseURL, "DB_MAX_CONNS": "0"}, wantErr: "DB_MAX_CONNS"},
		{name: "minimum exceeds maximum", env: map[string]string{"DATABASE_URL": databaseURL, "DB_MAX_CONNS": "2", "DB_MIN_CONNS": "5"}, wantErr: "DB_MIN_CONNS"},
		{name: "timeout without unit", env: map[string]string{"DATABASE_URL": databaseURL, "REQUEST_TIMEOUT": "5"}, wantErr: "REQUEST_TIMEOUT"},
		{name: "negative timeout", env: map[string]string{"DATABASE_URL": databaseURL, "SHUTDOWN_TIMEOUT": "-1s"}, wantErr: "SHUTDOWN_TIMEOUT"},
		{name: "reservation as long as the request", env: map[string]string{"REQUEST_TIMEOUT": "5s", "RESERVATION_TTL": "5s"}, wantErr: "RESERVATION_TTL"},
		{name: "reservation shorter than the request", env: map[string]string{"REQUEST_TIMEOUT": "10s", "SHUTDOWN_TIMEOUT": "20s", "RESERVATION_TTL": "5s"}, wantErr: "RESERVATION_TTL"},
		{name: "shutdown as long as the request", env: map[string]string{"REQUEST_TIMEOUT": "5s", "SHUTDOWN_TIMEOUT": "5s"}, wantErr: "SHUTDOWN_TIMEOUT"},
		{name: "unknown log level", env: map[string]string{"DATABASE_URL": databaseURL, "LOG_LEVEL": "loud"}, wantErr: "LOG_LEVEL"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("DATABASE_URL", databaseURL)
			t.Setenv("JWT_SECRET", jwtSecret)
			setEnv(t, tt.env)

			_, err := config.Load()

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestLoadGRPC(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    config.GRPC
		wantErr string
	}{
		{
			name: "defaults",
			want: config.GRPC{
				Database:        defaultDatabase,
				GRPCAddr:        ":9090",
				OpsAddr:         ":9100",
				ShutdownTimeout: 10 * time.Second,
				LogLevel:        slog.LevelInfo,
			},
		},
		{
			name: "from environment",
			env: map[string]string{
				"GRPC_ADDR":                   ":7000",
				"OPS_ADDR":                    ":7100",
				"OTEL_EXPORTER_OTLP_ENDPOINT": "http://otel:4317",
				"DB_MAX_CONNS":                "4",
				"DB_MIN_CONNS":                "1",
				"DB_CONN_MAX_LIFETIME":        "1m",
				"SHUTDOWN_TIMEOUT":            "3s",
				"LOG_LEVEL":                   "warn",
			},
			want: config.GRPC{
				Database: config.Database{
					DatabaseURL:       databaseURL,
					DBMaxConns:        4,
					DBMinConns:        1,
					DBConnMaxLifetime: time.Minute,
				},
				GRPCAddr:        ":7000",
				OpsAddr:         ":7100",
				OTLPEndpoint:    "http://otel:4317",
				ShutdownTimeout: 3 * time.Second,
				LogLevel:        slog.LevelWarn,
			},
		},
		{name: "database url is missing", env: map[string]string{"DATABASE_URL": ""}, wantErr: "DATABASE_URL"},
		{name: "minimum exceeds maximum", env: map[string]string{"DB_MAX_CONNS": "2", "DB_MIN_CONNS": "5"}, wantErr: "DB_MIN_CONNS"},
		{name: "connection lifetime is not a duration", env: map[string]string{"DB_CONN_MAX_LIFETIME": "long"}, wantErr: "DB_CONN_MAX_LIFETIME"},
		{name: "shutdown timeout is not a duration", env: map[string]string{"SHUTDOWN_TIMEOUT": "soon"}, wantErr: "SHUTDOWN_TIMEOUT"},
		{name: "unknown log level", env: map[string]string{"LOG_LEVEL": "loud"}, wantErr: "LOG_LEVEL"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("DATABASE_URL", databaseURL)
			setEnv(t, tt.env)

			cfg, err := config.LoadGRPC()

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg)
		})
	}
}

func TestLoadGateway(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    config.Gateway
		wantErr string
	}{
		{
			name: "defaults",
			want: config.Gateway{
				HTTPAddr:        ":8080",
				OpsAddr:         ":9100",
				KafkaTopic:      "orders.events",
				OrdersURL:       "http://orders:8080",
				CatalogAddr:     "catalog:9090",
				CartAddr:        "cart:9090",
				JWTSecret:       jwtSecret,
				RequestTimeout:  5 * time.Second,
				ShutdownTimeout: 10 * time.Second,
				LogLevel:        slog.LevelInfo,
			},
		},
		{
			name: "from environment",
			env: map[string]string{
				"HTTP_ADDR":                   ":8081",
				"OPS_ADDR":                    ":9101",
				"OTEL_EXPORTER_OTLP_ENDPOINT": "http://otel:4317",
				"KAFKA_BROKERS":               "kafka-1:9092, kafka-2:9092",
				"KAFKA_TOPIC":                 "orders.events.v2",
				"YANDEX_MAPS_KEY":             "maps-key",
				"YANDEX_SUGGEST_KEY":          "suggest-key",
				"YANDEX_GEOCODER_KEY":         "geocoder-key",
				"REQUEST_TIMEOUT":             "2s",
				"SHUTDOWN_TIMEOUT":            "15s",
				"LOG_LEVEL":                   "error",
			},
			want: config.Gateway{
				HTTPAddr:        ":8081",
				OpsAddr:         ":9101",
				OTLPEndpoint:    "http://otel:4317",
				KafkaBrokers:    []string{"kafka-1:9092", "kafka-2:9092"},
				KafkaTopic:      "orders.events.v2",
				OrdersURL:       "http://orders:8080",
				CatalogAddr:     "catalog:9090",
				CartAddr:        "cart:9090",
				JWTSecret:       jwtSecret,
				MapsKey:         "maps-key",
				SuggestKey:      "suggest-key",
				GeocoderKey:     "geocoder-key",
				RequestTimeout:  2 * time.Second,
				ShutdownTimeout: 15 * time.Second,
				LogLevel:        slog.LevelError,
			},
		},
		{name: "orders url is missing", env: map[string]string{"ORDERS_URL": ""}, wantErr: "ORDERS_URL"},
		{name: "catalog address is missing", env: map[string]string{"CATALOG_GRPC_ADDR": ""}, wantErr: "CATALOG_GRPC_ADDR"},
		{name: "cart address is missing", env: map[string]string{"CART_GRPC_ADDR": ""}, wantErr: "CART_GRPC_ADDR"},
		{name: "token secret is missing", env: map[string]string{"JWT_SECRET": ""}, wantErr: "JWT_SECRET"},
		{name: "request timeout without unit", env: map[string]string{"REQUEST_TIMEOUT": "5"}, wantErr: "REQUEST_TIMEOUT"},
		{name: "negative shutdown timeout", env: map[string]string{"SHUTDOWN_TIMEOUT": "-1s"}, wantErr: "SHUTDOWN_TIMEOUT"},
		{name: "shutdown shorter than the request", env: map[string]string{"REQUEST_TIMEOUT": "15s", "SHUTDOWN_TIMEOUT": "10s"}, wantErr: "SHUTDOWN_TIMEOUT"},
		{name: "unknown log level", env: map[string]string{"LOG_LEVEL": "loud"}, wantErr: "LOG_LEVEL"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("ORDERS_URL", "http://orders:8080")
			t.Setenv("CATALOG_GRPC_ADDR", "catalog:9090")
			t.Setenv("CART_GRPC_ADDR", "cart:9090")
			t.Setenv("JWT_SECRET", jwtSecret)
			setEnv(t, tt.env)

			cfg, err := config.LoadGateway()

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg)
		})
	}
}
