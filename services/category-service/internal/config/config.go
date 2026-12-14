package config

import (
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	App      AppConfig
	HTTP     HTTPConfig
	GRPC     GRPCConfig
	Database DatabaseConfig
	Storage  StorageConfig
	Logger   LoggerConfig
	Tracing  TracingConfig
	Kafka    KafkaConfig
	Outbox   OutboxConfig
}

type StorageConfig struct {
	Endpoint        string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	Bucket          string
	PublicURLPrefix string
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
	Port string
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

type KafkaConfig struct {
	Enabled  bool
	Brokers  []string
	ClientID string
}

type OutboxConfig struct {
	Enabled        bool
	PollIntervalMS int
	BatchSize      int
	MaxRetries     int
}

func LoadEnv() *Config {
	_ = godotenv.Load(".env")
	_ = godotenv.Load("services/category-service/.env")
	_ = godotenv.Load("../.env")
	_ = godotenv.Load("../../.env")

	return &Config{
		App: AppConfig{
			Name:        GetEnv("APP_NAME", "category-service"),
			Environment: GetEnv("APP_ENV", GetEnv("ENV", "development")),
			Version:     GetEnv("APP_VERSION", "1.0.0"),
		},
		HTTP: HTTPConfig{
			Port: GetEnv("PORT", "7080"),
		},
		GRPC: GRPCConfig{
			Port: GetEnv("CATEGORY_SERVICE_GRPC_PORT", GetEnv("GRPC_PORT", "50054")),
		},
		Database: DatabaseConfig{
			URL:            GetEnv("CATEGORY_SERVICE_DATABASE_URL", GetEnv("DATABASE_URL", "")),
			MaxConns:       int32(GetEnvAsInt("DB_MAX_CONNS", 25)),
			MinConns:       int32(GetEnvAsInt("DB_MIN_CONNS", 2)),
			AutoMigrate:    GetEnvAsBool("DB_AUTO_MIGRATE", true),
			MigrationsPath: GetEnv("DB_MIGRATIONS_PATH", "./migrations"),
		},
		Storage: StorageConfig{
			Endpoint:        GetEnv("CATEGORY_S3_ENDPOINT", GetEnv("S3_ENDPOINT", "https://cljkfzbiywvhzpmlbbuy.storage.supabase.co/storage/v1/s3")),
			Region:          GetEnv("CATEGORY_S3_REGION", GetEnv("S3_REGION", "ap-south-1")),
			AccessKeyID:     GetEnv("CATEGORY_S3_ACCESS_KEY_ID", GetEnv("S3_ACCESS_KEY_ID", "")),
			SecretAccessKey: GetEnv("CATEGORY_S3_SECRET_ACCESS_KEY", GetEnv("S3_SECRET_ACCESS_KEY", "")),
			Bucket:          GetEnv("CATEGORY_S3_BUCKET", GetEnv("S3_BUCKET", "categories")),
			PublicURLPrefix: GetEnv("CATEGORY_S3_PUBLIC_URL_PREFIX", GetEnv("S3_PUBLIC_URL_PREFIX", "")),
		},
		Logger: LoggerConfig{
			Level:  GetEnv("LOG_LEVEL", "debug"),
			Format: GetEnv("LOG_FORMAT", "json"),
		},
		Tracing: TracingConfig{
			Enabled:      GetEnvAsBool("TRACING_ENABLED", true),
			Exporter:     GetEnv("TRACING_EXPORTER", "stdout"),
			OTLPEndpoint: GetEnv("OTEL_EXPORTER_OTLP_ENDPOINT", "localhost:4317"),
		},
		Kafka: KafkaConfig{
			Enabled:  GetEnvAsBool("KAFKA_ENABLED", true),
			Brokers:  splitAndTrim(GetEnv("KAFKA_BROKERS", "localhost:9092")),
			ClientID: GetEnv("KAFKA_CLIENT_ID", "category-service"),
		},
		Outbox: OutboxConfig{
			Enabled:        GetEnvAsBool("OUTBOX_ENABLED", true),
			PollIntervalMS: GetEnvAsInt("OUTBOX_POLL_INTERVAL_MS", 500),
			BatchSize:      GetEnvAsInt("OUTBOX_BATCH_SIZE", 50),
			MaxRetries:     GetEnvAsInt("OUTBOX_MAX_RETRIES", 5),
		},
	}
}

func splitAndTrim(val string) []string {
	if val == "" {
		return nil
	}
	parts := strings.Split(val, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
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
