package config

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	App       AppConfig
	HTTP      HTTPConfig
	WS        WSConfig
	GRPC      GRPCConfig
	JWT       JWTConfig
	Database  DatabaseConfig
	Logger   LoggerConfig
	Tracing  TracingConfig
	Kafka    KafkaConfig
	Outbox   OutboxConfig
	Services  ServicesConfig
	GSTIN     GSTINConfig
	Retention RetentionConfig
	Shipping  ShippingConfig
	ETA       ETAConfig
}

type ETAConfig struct {
	SameCityMinDays      int
	SameCityMaxDays      int
	SameCityTargetDays   int
	SameStateMinDays     int
	SameStateMaxDays     int
	SameStateTargetDays  int
	InterStateMinDays    int
	InterStateMaxDays    int
	InterStateTargetDays int
	OutForDeliveryHours  int
	Disclaimer           string
}

type ShippingConfig struct {
	DefaultModel string
	BaseFlatRate float64
	Currency     string
}

type RetentionConfig struct {
	Period   time.Duration
	Interval time.Duration
}

type GSTINConfig struct {
	APIKey  string
	BaseURL string
	Enabled bool
	Timeout time.Duration
}

type ServicesConfig struct {
	OrderServiceURL          string
	InventoryServiceGRPCAddr string
}

type GRPCConfig struct {
	Port string
}

type KafkaConfig struct {
	Brokers  []string
	ClientID string
	Enabled  bool
}

type OutboxConfig struct {
	Enabled        bool
	PollInterval   time.Duration
	BatchSize      int
	MaxRetries     int
	BaseRetryDelay time.Duration
	MaxRetryDelay  time.Duration
	DLQTopic       string
}

type AppConfig struct {
	Name        string
	Environment string
	Version     string
}

type HTTPConfig struct {
	Port string
}

type WSConfig struct {
	Port           string
	AllowedOrigins []string
}

type JWTConfig struct {
	Secret string
}

type DatabaseConfig struct {
	URL            string
	MaxConns       int32
	MinConns       int32
	AutoMigrate    bool
	MigrationsPath string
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
	_ = godotenv.Load(".env")
	_ = godotenv.Load("services/delivery-service/.env")
	_ = godotenv.Load("../.env")
	_ = godotenv.Load("../../.env")

	timeoutSec := GetEnvAsInt("GSTIN_API_TIMEOUT_SECONDS", 10)

	return &Config{
		App: AppConfig{
			Name:        GetEnv("APP_NAME", "delivery-service"),
			Environment: GetEnv("APP_ENV", GetEnv("ENV", "development")),
			Version:     GetEnv("APP_VERSION", "1.0.0"),
		},
		HTTP: HTTPConfig{
			Port: GetEnv("PORT", "9050"),
		},
		WS: WSConfig{
			Port: GetEnv("WS_PORT", "9051"),
			AllowedOrigins: func() []string {
				raw := GetEnv("WS_ALLOWED_ORIGINS", GetEnv("CORS_ALLOWED_ORIGINS", "http://localhost:3000,http://localhost:5173,http://localhost:8080"))
				var out []string
				for _, o := range strings.Split(raw, ",") {
					if trimmed := strings.TrimSpace(o); trimmed != "" {
						out = append(out, trimmed)
					}
				}
				return out
			}(),
		},
		GRPC: GRPCConfig{
			Port: GetEnv("GRPC_PORT", "50061"),
		},
		JWT: JWTConfig{
			Secret: GetEnv("JWT_SECRET", "gocart-secret-key-change-in-production"),
		},
		Database: DatabaseConfig{
			URL:            GetEnv("DELIVERY_SERVICE_DATABASE_URL", GetEnv("DATABASE_URL", "")),
			MaxConns:       int32(GetEnvAsInt("DB_MAX_CONNS", 25)),
			MinConns:       int32(GetEnvAsInt("DB_MIN_CONNS", 2)),
			AutoMigrate:    GetEnvAsBool("DB_AUTO_MIGRATE", true),
			MigrationsPath: GetEnv("DB_MIGRATIONS_PATH", "migrations"),
		},
		Logger: LoggerConfig{
			Level:  GetEnv("LOG_LEVEL", "debug"),
			Format: GetEnv("LOG_FORMAT", "json"),
		},
		Tracing: TracingConfig{
			Enabled:      GetEnvAsBool("TRACING_ENABLED", false),
			Exporter:     GetEnv("TRACING_EXPORTER", "stdout"),
			OTLPEndpoint: GetEnv("OTEL_EXPORTER_OTLP_ENDPOINT", "localhost:4317"),
		},
		Kafka: KafkaConfig{
			Brokers:  GetEnvAsStringSlice("KAFKA_BROKERS", []string{"localhost:9092"}),
			ClientID: GetEnv("KAFKA_CLIENT_ID", "delivery-service"),
			Enabled:  GetEnvAsBool("KAFKA_ENABLED", false),
		},
		Outbox: OutboxConfig{
			Enabled:        GetEnvAsBool("OUTBOX_ENABLED", true),
			PollInterval:   time.Duration(GetEnvAsInt("OUTBOX_POLL_INTERVAL_MS", 2000)) * time.Millisecond,
			BatchSize:      GetEnvAsInt("OUTBOX_BATCH_SIZE", 50),
			MaxRetries:     GetEnvAsInt("OUTBOX_MAX_RETRIES", 5),
			BaseRetryDelay: time.Duration(GetEnvAsInt("OUTBOX_BASE_RETRY_DELAY_MS", 1000)) * time.Millisecond,
			MaxRetryDelay:  time.Duration(GetEnvAsInt("OUTBOX_MAX_RETRY_DELAY_MS", 60000)) * time.Millisecond,
			DLQTopic:       GetEnv("OUTBOX_DLQ_TOPIC", "gocart.dlq"),
		},
		Services: ServicesConfig{
			OrderServiceURL:          GetEnv("ORDER_SERVICE_GRPC_URL", GetEnv("ORDER_SERVICE_GRPC_ADDR", "localhost:50059")),
			InventoryServiceGRPCAddr: GetEnv("INVENTORY_SERVICE_GRPC_ADDR", "localhost:50058"),
		},
		GSTIN: func() GSTINConfig {
			apiKey := GetEnv("GSTIN_API_KEY", "")
			defaultEnabled := strings.TrimSpace(apiKey) != ""
			return GSTINConfig{
				APIKey:  apiKey,
				BaseURL: GetEnv("GSTIN_API_BASE_URL", "https://www.gstinapi.in/v1"),
				Enabled: GetEnvAsBool("GSTIN_VERIFICATION_ENABLED", defaultEnabled),
				Timeout: time.Duration(timeoutSec) * time.Second,
			}
		}(),
		Retention: RetentionConfig{
			Period:   time.Duration(GetEnvAsInt("DEACTIVATION_RETENTION_DAYS", 30)) * 24 * time.Hour,
			Interval: time.Duration(GetEnvAsInt("DEACTIVATION_CHECK_INTERVAL_HOURS", 1)) * time.Hour,
		},
		Shipping: ShippingConfig{
			DefaultModel: GetEnv("SHIPPING_FEE_MODEL", "WEIGHT_BASED"),
			BaseFlatRate: GetEnvAsFloat("SHIPPING_FLAT_RATE", 50.0),
			Currency:     GetEnv("SHIPPING_BASE_CURRENCY", "INR"),
		},
		ETA: ETAConfig{
			SameCityMinDays:      GetEnvAsInt("ETA_SAME_CITY_MIN_DAYS", 1),
			SameCityMaxDays:      GetEnvAsInt("ETA_SAME_CITY_MAX_DAYS", 2),
			SameCityTargetDays:   GetEnvAsInt("ETA_SAME_CITY_TARGET_DAYS", 2),
			SameStateMinDays:     GetEnvAsInt("ETA_SAME_STATE_MIN_DAYS", 2),
			SameStateMaxDays:     GetEnvAsInt("ETA_SAME_STATE_MAX_DAYS", 4),
			SameStateTargetDays:  GetEnvAsInt("ETA_SAME_STATE_TARGET_DAYS", 4),
			InterStateMinDays:    GetEnvAsInt("ETA_INTER_STATE_MIN_DAYS", 4),
			InterStateMaxDays:    GetEnvAsInt("ETA_INTER_STATE_MAX_DAYS", 7),
			InterStateTargetDays: GetEnvAsInt("ETA_INTER_STATE_TARGET_DAYS", 7),
			OutForDeliveryHours:  GetEnvAsInt("ETA_OUT_FOR_DELIVERY_HOURS", 6),
			Disclaimer:           GetEnv("ETA_DEFAULT_DISCLAIMER", "Estimated delivery times are not guaranteed and may vary due to carrier, weather, or transit conditions."),
		},
	}
}

// Validate validates critical configuration requirements.
func (c *Config) Validate() error {
	isDev := strings.EqualFold(c.App.Environment, "development") ||
		strings.EqualFold(c.App.Environment, "dev") ||
		strings.EqualFold(c.App.Environment, "local") ||
		strings.EqualFold(c.App.Environment, "test")

	if !isDev && strings.TrimSpace(c.Database.URL) == "" {
		return errors.New("database URL is required in deployed environment (" + c.App.Environment + ")")
	}
	return nil
}

func GetEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func GetEnvAsInt(key string, defaultValue int) int {
	valStr := os.Getenv(key)
	if valStr == "" {
		return defaultValue
	}
	val, err := strconv.Atoi(valStr)
	if err != nil {
		return defaultValue
	}
	return val
}

func GetEnvAsFloat(key string, defaultValue float64) float64 {
	valStr := os.Getenv(key)
	if valStr == "" {
		return defaultValue
	}
	val, err := strconv.ParseFloat(valStr, 64)
	if err != nil {
		return defaultValue
	}
	return val
}

func GetEnvAsBool(key string, defaultValue bool) bool {
	valStr := os.Getenv(key)
	if valStr == "" {
		return defaultValue
	}
	val, err := strconv.ParseBool(valStr)
	if err != nil {
		return defaultValue
	}
	return val
}

func GetEnvAsStringSlice(key string, defaultValue []string) []string {
	valStr := os.Getenv(key)
	if valStr == "" {
		return defaultValue
	}
	parts := strings.Split(valStr, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			result = append(result, t)
		}
	}
	if len(result) == 0 {
		return defaultValue
	}
	return result
}
