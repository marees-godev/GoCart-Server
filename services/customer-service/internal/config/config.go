package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	App      AppConfig
	HTTP     HTTPConfig
	GRPC     GRPCConfig
	Database DatabaseConfig
	Callback CallbackConfig
	Bolna    BolnaConfig
	Logger   LoggerConfig
	Tracing  TracingConfig
}

type AppConfig struct {
	Name        string
	Environment string
	Version     string
}

type HTTPConfig struct {
	Port string
}

type GRPCConfig struct {
	Port            string
	UserServiceAddr string
	Timeout         time.Duration
}

type DatabaseConfig struct {
	URL            string
	MaxConns       int32
	MinConns       int32
	AutoMigrate    bool
	MigrationsPath string
}

type CallbackConfig struct {
	CooldownMinutes int
}

type BolnaConfig struct {
	BaseURL string
	APIKey  string
	AgentID string
	Timeout time.Duration
}

type LoggerConfig struct {
	Level  string
	Format string
}

type TracingConfig struct {
	Enabled      bool
	Exporter     string
	OTLPEndpoint string
}

func LoadEnv() *Config {
	_ = godotenv.Load()
	_ = godotenv.Load(filepath.Join("services", "customer-service", ".env"))

	migrationsPath := getEnv("DB_MIGRATIONS_PATH", "migrations")
	if _, err := os.Stat(migrationsPath); os.IsNotExist(err) {
		alt := filepath.Join("services", "customer-service", "migrations")
		if _, altErr := os.Stat(alt); altErr == nil {
			migrationsPath = alt
		}
	}

	return &Config{
		App: AppConfig{
			Name:        getEnv("APP_NAME", "customer-service"),
			Environment: getEnv("APP_ENV", "development"),
			Version:     getEnv("APP_VERSION", "1.0.0"),
		},
		HTTP: HTTPConfig{
			Port: getEnv("PORT", "9160"),
		},
		GRPC: GRPCConfig{
			Port:            getEnv("GRPC_PORT", "50066"),
			UserServiceAddr: getEnv("USER_SERVICE_GRPC_ADDR", "localhost:50052"),
			Timeout:         time.Duration(getEnvInt("GRPC_TIMEOUT_SECONDS", 10)) * time.Second,
		},
		Database: DatabaseConfig{
			URL:            getEnv("CUSTOMER_SERVICE_DATABASE_URL", getEnv("DATABASE_URL", "")),
			MaxConns:       int32(getEnvInt("DB_MAX_CONNS", 25)),
			MinConns:       int32(getEnvInt("DB_MIN_CONNS", 2)),
			AutoMigrate:    getEnvBool("DB_AUTO_MIGRATE", true),
			MigrationsPath: migrationsPath,
		},
		Callback: CallbackConfig{
			CooldownMinutes: getEnvInt("CALLBACK_COOLDOWN_MINUTES", 5),
		},
		Bolna: BolnaConfig{
			BaseURL: strings.TrimRight(getEnv("BOLNA_BASE_URL", "https://api.bolna.ai"), "/"),
			APIKey:  strings.TrimSpace(getEnv("BOLNA_API_KEY", "")),
			AgentID: strings.TrimSpace(getEnv("BOLNA_AGENT_ID", "")),
			Timeout: time.Duration(getEnvInt("BOLNA_TIMEOUT_SECONDS", 15)) * time.Second,
		},
		Logger: LoggerConfig{
			Level:  getEnv("LOG_LEVEL", "info"),
			Format: getEnv("LOG_FORMAT", "json"),
		},
		Tracing: TracingConfig{
			Enabled:      getEnvBool("TRACING_ENABLED", false),
			Exporter:     getEnv("TRACING_EXPORTER", "noop"),
			OTLPEndpoint: getEnv("OTEL_EXPORTER_OTLP_ENDPOINT", "localhost:4317"),
		},
	}
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}

func getEnvBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}
