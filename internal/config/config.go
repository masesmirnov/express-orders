package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultHTTPAddr    = ":8080"
	DefaultGRPCAddr    = ":9090"
	HealthcheckTimeout = 2 * time.Second
)

type Database struct {
	DatabaseURL       string
	DBMaxConns        int32
	DBMinConns        int32
	DBConnMaxLifetime time.Duration
}

type Config struct {
	Database
	HTTPAddr         string
	OpsAddr          string
	OTLPEndpoint     string
	RequestTimeout   time.Duration
	ShutdownTimeout  time.Duration
	LogLevel         slog.Level
	JWTSecret        string
	JWTTTL           time.Duration
	OperatorLogin    string
	OperatorPassword string
	CatalogAddr      string
	CartAddr         string
	ReservationTTL   time.Duration
	OutboxInterval   time.Duration
	KafkaBrokers     []string
	KafkaTopic       string
	YooKassaShopID   string
	YooKassaKey      string
	PaymentReturnURL string
}

type GRPC struct {
	Database
	GRPCAddr        string
	OpsAddr         string
	OTLPEndpoint    string
	ShutdownTimeout time.Duration
	LogLevel        slog.Level
}

type Gateway struct {
	HTTPAddr        string
	OpsAddr         string
	OTLPEndpoint    string
	KafkaBrokers    []string
	KafkaTopic      string
	OrdersURL       string
	CatalogAddr     string
	CartAddr        string
	JWTSecret       string
	MapsKey         string
	SuggestKey      string
	GeocoderKey     string
	RequestTimeout  time.Duration
	ShutdownTimeout time.Duration
	LogLevel        slog.Level
}

func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:         envOrDefault("HTTP_ADDR", DefaultHTTPAddr),
		OpsAddr:          envOrDefault("OPS_ADDR", ":9100"),
		OTLPEndpoint:     os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
		JWTSecret:        os.Getenv("JWT_SECRET"),
		OperatorLogin:    os.Getenv("OPERATOR_LOGIN"),
		OperatorPassword: os.Getenv("OPERATOR_PASSWORD"),
		CatalogAddr:      os.Getenv("CATALOG_GRPC_ADDR"),
		CartAddr:         os.Getenv("CART_GRPC_ADDR"),
		KafkaBrokers:     envList("KAFKA_BROKERS"),
		KafkaTopic:       envOrDefault("KAFKA_TOPIC", "orders.events"),
		YooKassaShopID:   os.Getenv("YOOKASSA_SHOP_ID"),
		YooKassaKey:      os.Getenv("YOOKASSA_SECRET_KEY"),
		PaymentReturnURL: os.Getenv("PAYMENT_RETURN_URL"),
	}
	if cfg.JWTSecret == "" {
		return Config{}, errors.New("JWT_SECRET is required")
	}
	if cfg.OperatorLogin != "" && cfg.OperatorPassword == "" {
		return Config{}, errors.New("OPERATOR_PASSWORD is required when OPERATOR_LOGIN is set")
	}
	if (cfg.CatalogAddr == "") != (cfg.CartAddr == "") {
		return Config{}, errors.New("CATALOG_GRPC_ADDR and CART_GRPC_ADDR must be set together")
	}
	if (cfg.YooKassaShopID == "") != (cfg.YooKassaKey == "") {
		return Config{}, errors.New("YOOKASSA_SHOP_ID and YOOKASSA_SECRET_KEY must be set together")
	}
	if cfg.YooKassaShopID != "" && cfg.PaymentReturnURL == "" {
		return Config{}, errors.New("PAYMENT_RETURN_URL is required when YOOKASSA_SHOP_ID is set")
	}

	var err error
	if cfg.Database, err = loadDatabase(); err != nil {
		return Config{}, err
	}
	if cfg.RequestTimeout, err = envDuration("REQUEST_TIMEOUT", 5*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.ShutdownTimeout, err = envDuration("SHUTDOWN_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.ShutdownTimeout <= cfg.RequestTimeout {
		return Config{}, errors.New("SHUTDOWN_TIMEOUT must be longer than REQUEST_TIMEOUT")
	}
	if cfg.JWTTTL, err = envDuration("JWT_TTL", time.Hour); err != nil {
		return Config{}, err
	}
	if cfg.ReservationTTL, err = envDuration("RESERVATION_TTL", 30*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.ReservationTTL <= cfg.RequestTimeout {
		return Config{}, errors.New("RESERVATION_TTL must be longer than REQUEST_TIMEOUT")
	}
	if cfg.OutboxInterval, err = envDuration("OUTBOX_INTERVAL", time.Second); err != nil {
		return Config{}, err
	}
	if cfg.LogLevel, err = logLevel(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func LoadGRPC() (GRPC, error) {
	cfg := GRPC{
		GRPCAddr:     envOrDefault("GRPC_ADDR", DefaultGRPCAddr),
		OpsAddr:      envOrDefault("OPS_ADDR", ":9100"),
		OTLPEndpoint: os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
	}

	var err error
	if cfg.Database, err = loadDatabase(); err != nil {
		return GRPC{}, err
	}
	if cfg.ShutdownTimeout, err = envDuration("SHUTDOWN_TIMEOUT", 10*time.Second); err != nil {
		return GRPC{}, err
	}
	if cfg.LogLevel, err = logLevel(); err != nil {
		return GRPC{}, err
	}
	return cfg, nil
}

func LoadGateway() (Gateway, error) {
	cfg := Gateway{
		HTTPAddr:     envOrDefault("HTTP_ADDR", DefaultHTTPAddr),
		OpsAddr:      envOrDefault("OPS_ADDR", ":9100"),
		OTLPEndpoint: os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
		OrdersURL:    os.Getenv("ORDERS_URL"),
		CatalogAddr:  os.Getenv("CATALOG_GRPC_ADDR"),
		CartAddr:     os.Getenv("CART_GRPC_ADDR"),
		JWTSecret:    os.Getenv("JWT_SECRET"),
		KafkaBrokers: envList("KAFKA_BROKERS"),
		KafkaTopic:   envOrDefault("KAFKA_TOPIC", "orders.events"),
		MapsKey:      os.Getenv("YANDEX_MAPS_KEY"),
		SuggestKey:   os.Getenv("YANDEX_SUGGEST_KEY"),
		GeocoderKey:  os.Getenv("YANDEX_GEOCODER_KEY"),
	}
	required := []struct{ key, value string }{
		{"ORDERS_URL", cfg.OrdersURL},
		{"CATALOG_GRPC_ADDR", cfg.CatalogAddr},
		{"CART_GRPC_ADDR", cfg.CartAddr},
		{"JWT_SECRET", cfg.JWTSecret},
	}
	for _, variable := range required {
		if variable.value == "" {
			return Gateway{}, fmt.Errorf("%s is required", variable.key)
		}
	}

	var err error
	if cfg.RequestTimeout, err = envDuration("REQUEST_TIMEOUT", 5*time.Second); err != nil {
		return Gateway{}, err
	}
	if cfg.ShutdownTimeout, err = envDuration("SHUTDOWN_TIMEOUT", 10*time.Second); err != nil {
		return Gateway{}, err
	}
	if cfg.ShutdownTimeout <= cfg.RequestTimeout {
		return Gateway{}, errors.New("SHUTDOWN_TIMEOUT must be longer than REQUEST_TIMEOUT")
	}
	if cfg.LogLevel, err = logLevel(); err != nil {
		return Gateway{}, err
	}
	return cfg, nil
}

func loadDatabase() (Database, error) {
	database := Database{DatabaseURL: os.Getenv("DATABASE_URL")}
	if database.DatabaseURL == "" {
		return Database{}, errors.New("DATABASE_URL is required")
	}

	maxConns, err := envInt("DB_MAX_CONNS", 10)
	if err != nil {
		return Database{}, err
	}
	minConns, err := envInt("DB_MIN_CONNS", 2)
	if err != nil {
		return Database{}, err
	}
	if minConns > maxConns {
		return Database{}, errors.New("DB_MIN_CONNS must not exceed DB_MAX_CONNS")
	}
	database.DBMaxConns, database.DBMinConns = int32(maxConns), int32(minConns)

	if database.DBConnMaxLifetime, err = envDuration("DB_CONN_MAX_LIFETIME", 30*time.Minute); err != nil {
		return Database{}, err
	}
	return database, nil
}

func logLevel() (slog.Level, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(envOrDefault("LOG_LEVEL", "info"))); err != nil {
		return 0, fmt.Errorf("LOG_LEVEL: %w", err)
	}
	return level, nil
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envList(key string) []string {
	var values []string
	for value := range strings.SplitSeq(os.Getenv(key), ",") {
		if value = strings.TrimSpace(value); value != "" {
			values = append(values, value)
		}
	}
	return values
}

func envInt(key string, fallback int) (int, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > 1000 {
		return 0, fmt.Errorf("%s must be a number between 1 and 1000", key)
	}
	return value, nil
}

func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration like 5s or 1m", key)
	}
	return value, nil
}
