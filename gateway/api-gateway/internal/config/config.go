package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/marees-godev/GoCart-Server/pkg/middleware"
)

type Config struct {
	App                         AppConfig
	HTTP                        HTTPConfig
	WS                          WSConfig
	Services                    ServicesConfig
	Logger                      LoggerConfig
	Tracing                     TracingConfig
	GraphQL                     GraphQLConfig
	GRPC                        GRPCConfig
	JWT                         JWTConfig
	RateLimit                   RateLimitConfig
	CORS                        middleware.CORSConfig
	Google                      GoogleConfig
	Facebook                    FacebookConfig
	UserServiceAddr             string
	ProductServiceAddr          string
	CartServiceAddr             string
	OrderServiceAddr            string
	MerchantServiceURL          string
	GraphQLIntrospectionEnabled bool
	AdminAPIKey                 string
	AdminUserID                 string
	RazorpayWebhookSecret       string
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
	Port                 string
	DeliveryServiceWSURL string
}

type ServicesConfig struct {
	UserServiceAddr    string
	ProductServiceAddr string
	CartServiceAddr    string
	OrderServiceAddr   string
	MerchantServiceURL string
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

type GraphQLConfig struct {
	PlaygroundEnabled    bool
	IntrospectionEnabled bool
}

type GRPCConfig struct {
	DefaultTimeout          time.Duration
	AuthServiceAddr         string
	UserServiceAddr         string
	ProductServiceAddr      string
	CategoryServiceAddr     string
	StoreServiceAddr        string
	MerchantServiceAddr     string
	CartServiceAddr         string
	InventoryServiceAddr    string
	OrderServiceAddr        string
	PaymentServiceAddr      string
	DeliveryServiceAddr     string
	ReturnServiceAddr       string
	RatingServiceAddr       string
	NotificationServiceAddr string
	PersonalizationServiceAddr string
	CustomerServiceAddr        string
}

type JWTConfig struct {
	Secret string
	Issuer string
}

type RateLimitConfig struct {
	Enabled bool
	Max     int
	Window  time.Duration
}

type GoogleConfig struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       string
}

type FacebookConfig struct {
	AppID       string
	AppSecret   string
	RedirectURL string
	Scopes      string
}

func LoadEnv() *Config {
	_ = godotenv.Load(".env")
	_ = godotenv.Load("gateway/api-gateway/.env")
	_ = godotenv.Load("../.env")
	_ = godotenv.Load("../../.env")

	userServiceAddr := GetEnv("USER_SERVICE_GRPC_ADDR", GetEnv("USER_SERVICE_ADDR", "localhost:50052"))
	productServiceAddr := GetEnv("PRODUCT_SERVICE_GRPC_ADDR", GetEnv("PRODUCT_SERVICE_ADDR", "localhost:50053"))
	cartServiceAddr := GetEnv("CART_SERVICE_GRPC_ADDR", GetEnv("CART_SERVICE_ADDR", "localhost:50057"))
	orderServiceAddr := GetEnv("ORDER_SERVICE_GRPC_ADDR", GetEnv("ORDER_SERVICE_ADDR", "localhost:50059"))
	merchantServiceURL := GetEnv("MERCHANT_SERVICE_URL", "http://localhost:7600")
	introEnabled := GetEnvAsBool("GRAPHQL_INTROSPECTION_ENABLED", GetEnvAsBool("GRAPHQL_PLAYGROUND_ENABLED", true))

	return &Config{
		App: AppConfig{
			Name:        GetEnv("APP_NAME", "api-gateway"),
			Environment: GetEnv("APP_ENV", GetEnv("ENV", "development")),
			Version:     GetEnv("APP_VERSION", "1.0.0"),
		},
		HTTP: HTTPConfig{
			Port: GetEnv("PORT", "8080"),
		},
		WS: WSConfig{
			Port:                 GetEnv("WS_PORT", "8081"),
			DeliveryServiceWSURL: GetEnv("DELIVERY_SERVICE_WS_URL", "ws://localhost:9051"),
		},
		Services: ServicesConfig{
			UserServiceAddr:    userServiceAddr,
			ProductServiceAddr: productServiceAddr,
			CartServiceAddr:    cartServiceAddr,
			OrderServiceAddr:   orderServiceAddr,
			MerchantServiceURL: merchantServiceURL,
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
		GraphQL: GraphQLConfig{
			PlaygroundEnabled:    GetEnvAsBool("GRAPHQL_PLAYGROUND_ENABLED", true),
			IntrospectionEnabled: introEnabled,
		},
		GRPC: GRPCConfig{
			DefaultTimeout:          GetEnvAsDuration("GRPC_DEFAULT_TIMEOUT", 30*time.Second),
			AuthServiceAddr:         GetEnv("AUTH_SERVICE_GRPC_ADDR", "localhost:50051"),
			UserServiceAddr:         GetEnv("USER_SERVICE_GRPC_ADDR", "localhost:50052"),
			ProductServiceAddr:      GetEnv("PRODUCT_SERVICE_GRPC_ADDR", "localhost:50053"),
			CategoryServiceAddr:     GetEnv("CATEGORY_SERVICE_GRPC_ADDR", "localhost:50054"),
			StoreServiceAddr:        GetEnv("STORE_SERVICE_GRPC_ADDR", "localhost:50055"),
			MerchantServiceAddr:     GetEnv("MERCHANT_SERVICE_GRPC_ADDR", "localhost:50056"),
			CartServiceAddr:         GetEnv("CART_SERVICE_GRPC_ADDR", "localhost:50057"),
			InventoryServiceAddr:    GetEnv("INVENTORY_SERVICE_GRPC_ADDR", "localhost:50058"),
			OrderServiceAddr:        GetEnv("ORDER_SERVICE_GRPC_ADDR", "localhost:50059"),
			PaymentServiceAddr:      GetEnv("PAYMENT_SERVICE_GRPC_ADDR", "localhost:50060"),
			DeliveryServiceAddr:     GetEnv("DELIVERY_SERVICE_GRPC_ADDR", "localhost:50061"),
			ReturnServiceAddr:       GetEnv("RETURN_SERVICE_GRPC_ADDR", "localhost:50062"),
			RatingServiceAddr:       GetEnv("RATING_SERVICE_GRPC_ADDR", "localhost:50063"),
			NotificationServiceAddr: GetEnv("NOTIFICATION_SERVICE_GRPC_ADDR", "localhost:50064"),
			PersonalizationServiceAddr: GetEnv("PERSONALIZATION_SERVICE_GRPC_ADDR", "localhost:50065"),
			CustomerServiceAddr:        GetEnv("CUSTOMER_SERVICE_GRPC_ADDR", "localhost:50066"),
		},
		JWT: JWTConfig{
			Secret: GetEnv("JWT_SECRET", "gocart-secret-key-change-in-production"),
			Issuer: GetEnv("JWT_ISSUER", "gocart-api-gateway"),
		},
		RateLimit: RateLimitConfig{
			Enabled: GetEnvAsBool("RATE_LIMIT_ENABLED", true),
			Max:     GetEnvAsInt("RATE_LIMIT_MAX_REQUESTS", 1000),
			Window:  GetEnvAsDuration("RATE_LIMIT_WINDOW", time.Minute),
		},
		CORS: func() middleware.CORSConfig {
			origins := GetEnvAsStringSlice("CORS_ALLOWED_ORIGINS", []string{"*"})
			hasWildcard := false
			for _, o := range origins {
				if o == "*" {
					hasWildcard = true
					break
				}
			}
			defaultAllowCredentials := false
			if !hasWildcard {
				defaultAllowCredentials = true
			}
			allowCredentials := GetEnvAsBool("CORS_ALLOW_CREDENTIALS", defaultAllowCredentials)
			if hasWildcard && allowCredentials {
				allowCredentials = false
			}

			return middleware.CORSConfig{
				AllowedOrigins:   origins,
				AllowedMethods:   GetEnvAsStringSlice("CORS_ALLOWED_METHODS", []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD"}),
				AllowedHeaders:   GetEnvAsStringSlice("CORS_ALLOWED_HEADERS", []string{"Origin", "Content-Type", "Accept", "Authorization", "X-Requested-With", "X-Request-ID", "X-Admin-Key"}),
				ExposedHeaders:   GetEnvAsStringSlice("CORS_EXPOSED_HEADERS", []string{"Content-Length", "Access-Control-Allow-Origin", "Access-Control-Allow-Headers"}),
				AllowCredentials: allowCredentials,
				MaxAge:           GetEnvAsInt("CORS_MAX_AGE", 86400),
			}
		}(),

		UserServiceAddr:             userServiceAddr,
		ProductServiceAddr:          productServiceAddr,
		CartServiceAddr:             cartServiceAddr,
		OrderServiceAddr:            orderServiceAddr,
		MerchantServiceURL:          merchantServiceURL,
		GraphQLIntrospectionEnabled: introEnabled,
		AdminAPIKey:                 GetEnv("ADMIN_KEY", GetEnv("ADMIN_API_KEY", "")),
		AdminUserID:                 GetEnv("ADMIN_USER_ID", "admin"),
		RazorpayWebhookSecret:       GetEnv("RAZORPAY_WEBHOOK_SECRET", ""),
		Google: GoogleConfig{
			ClientID:     GetEnv("GOOGLE_CLIENT_ID", ""),
			ClientSecret: GetEnv("GOOGLE_CLIENT_SECRET", ""),
			RedirectURL:  GetEnv("GOOGLE_REDIRECT_URL", fmt.Sprintf("http://localhost:%s/api/v1/auth/google/callback", GetEnv("PORT", "8080"))),
			Scopes:       GetEnv("GOOGLE_SCOPES", "openid email profile"),
		},
		Facebook: FacebookConfig{
			AppID:       GetEnv("FACEBOOK_APP_ID", GetEnv("FACEBOOK_CLIENT_ID", "")),
			AppSecret:   GetEnv("FACEBOOK_APP_SECRET", GetEnv("FACEBOOK_CLIENT_SECRET", "")),
			RedirectURL:  GetEnv("FACEBOOK_REDIRECT_URL", fmt.Sprintf("http://localhost:%s/api/v1/auth/facebook/callback", GetEnv("PORT", "8080"))),
			Scopes:      GetEnv("FACEBOOK_SCOPES", "email,public_profile"),
		},
	}
}

// Validate validates critical configuration requirements.
// In deployed environments (production, staging, etc.), JWT_SECRET must be configured
// through environment variables or secret manager, and must not use insecure defaults.
func (c *Config) Validate() error {
	isDev := strings.EqualFold(c.App.Environment, "development") ||
		strings.EqualFold(c.App.Environment, "dev") ||
		strings.EqualFold(c.App.Environment, "local") ||
		strings.EqualFold(c.App.Environment, "test")

	secret := strings.TrimSpace(c.JWT.Secret)
	if !isDev {
		if secret == "" {
			return errors.New("JWT_SECRET is required in deployed environment (" + c.App.Environment + ")")
		}
		if secret == "super-secret-key-change-in-production" ||
			secret == "gocart-secret-key-change-in-production" ||
			secret == "your-jwt-secret-key" ||
			secret == "your-secret-key" {
			return errors.New("JWT_SECRET must not use insecure default value in deployed environment (" + c.App.Environment + ")")
		}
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

func GetEnvAsDuration(key string, defaultValue time.Duration) time.Duration {
	valStr := os.Getenv(key)
	if valStr == "" {
		return defaultValue
	}
	d, err := time.ParseDuration(valStr)
	if err != nil {
		return defaultValue
	}
	return d
}

func GetEnvAsStringSlice(key string, defaultValue []string) []string {
	valStr := os.Getenv(key)
	if valStr == "" {
		return defaultValue
	}
	parts := strings.Split(valStr, ",")
	var result []string
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}
	if len(result) == 0 {
		return defaultValue
	}
	return result
}
