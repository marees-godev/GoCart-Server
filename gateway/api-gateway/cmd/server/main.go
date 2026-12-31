package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/client"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/config"
	gwGraphQL "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql"
	gwResolver "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/resolvers"
	gatewayGRPC "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/routes"
	"github.com/marees-godev/GoCart-Server/pkg/health"
	"github.com/marees-godev/GoCart-Server/pkg/logger"
	"github.com/marees-godev/GoCart-Server/pkg/metrics"
	"github.com/marees-godev/GoCart-Server/pkg/middleware"
	"github.com/marees-godev/GoCart-Server/pkg/tracing"
)

func main() {
	cfg := config.LoadEnv()

	// 1. Initialize structured logger
	log := logger.New(logger.Config{
		ServiceName: cfg.App.Name,
		Environment: cfg.App.Environment,
		Version:     cfg.App.Version,
		Level:       cfg.Logger.Level,
		Format:      cfg.Logger.Format,
	})

	// 2. Validate configuration and JWT secret before starting servers
	if err := cfg.Validate(); err != nil {
		log.Error("Startup validation failed: JWT secret misconfigured", "error", err)
		os.Exit(1)
	}

	// 3. Initialize distributed tracing if enabled
	tp, err := tracing.Init(tracing.Config{
		ServiceName: cfg.App.Name,
		Environment: cfg.App.Environment,
		Version:     cfg.App.Version,
		Enabled:     cfg.Tracing.Enabled,
		Exporter:    cfg.Tracing.Exporter,
	})
	if err != nil {
		log.Error("Failed to initialize distributed tracing", "error", err)
		os.Exit(1)
	}
	if tp != nil {
		defer func() { _ = tp.Shutdown(context.Background()) }()
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// 4. Setup Fiber HTTP server with observability and CORS middleware
	app := fiber.New(fiber.Config{
		DisableStartupMessage: true,
	})

	app.Use(cors.New(cors.Config{
		AllowOrigins:     strings.Join(cfg.CORS.AllowedOrigins, ", "),
		AllowMethods:     strings.Join(cfg.CORS.AllowedMethods, ", "),
		AllowHeaders:     strings.Join(cfg.CORS.AllowedHeaders, ", "),
		ExposeHeaders:    strings.Join(cfg.CORS.ExposedHeaders, ", "),
		AllowCredentials: cfg.CORS.AllowCredentials,
		MaxAge:           cfg.CORS.MaxAge,
	}))

	app.Use(adaptor.HTTPMiddleware(middleware.Recovery))

	app.Use(adaptor.HTTPMiddleware(middleware.RequestID))
	app.Use(adaptor.HTTPMiddleware(middleware.Tracing(cfg.App.Name)))
	app.Use(adaptor.HTTPMiddleware(middleware.Metrics(cfg.App.Name)))
	app.Use(adaptor.HTTPMiddleware(middleware.Logger))

	if cfg.RateLimit.Enabled {
		rateLimiter := middleware.NewRateLimiter(middleware.RateLimiterConfig{
			MaxRequests: cfg.RateLimit.Max,
			Window:      cfg.RateLimit.Window,
		})
		app.Use(adaptor.HTTPMiddleware(rateLimiter.Middleware))
	}

	// 5. Register Health and Readiness endpoints
	healthHandler := health.NewHandler(cfg.App.Name)
	healthHandler.Register(app)
	app.Get("/metrics", adaptor.HTTPHandler(metrics.Handler()))

	// 6. Initialize gRPC client manager
	clientMgr, err := client.NewClientManager(cfg)
	if err != nil {
		log.Error("Failed to initialize gRPC client manager", "error", err)
		os.Exit(1)
	}
	defer clientMgr.Close()

	// 7. Initialize gRPC clients and GraphQL server
	grpcClients, err := gatewayGRPC.NewClients(cfg)
	if err != nil {
		log.Warn("Failed to initialize gRPC clients", "error", err)
	} else if grpcClients != nil {
		defer grpcClients.Close()
	}

	gqlResolver := gwResolver.NewResolverWithManager(grpcClients, clientMgr, cfg.App.Version)
	gqlResolver.Config = cfg
	gqlSchema, err := gwGraphQL.NewSchema(gqlResolver)
	if err != nil {
		log.Error("Failed to initialize GraphQL schema", "error", err)
		os.Exit(1)
	}

	gqlHandler := gwGraphQL.NewHandler(gqlSchema, cfg)
	gqlHandler.RegisterRoutes(app)
	routes.RegisterNotificationRoutes(app, grpcClients)
	routes.RegisterPaymentRoutes(app, clientMgr.PaymentClient, cfg.RazorpayWebhookSecret)

	wsMux := http.NewServeMux()
	routes.RegisterDeliveryWSRoutes(wsMux, cfg.WS.DeliveryServiceWSURL, cfg.JWT.Secret, grpcClients, cfg.CORS.AllowedOrigins...)
	wsServer := &http.Server{
		Addr:              fmt.Sprintf(":%s", cfg.WS.Port),
		Handler:           wsMux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		log.Info("API Gateway WebSocket server listening", "service", cfg.App.Name, "port", cfg.WS.Port)
		if err := wsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("API Gateway WebSocket server failed", "error", err)
		}
	}()

	if cfg.GraphQL.PlaygroundEnabled {
		playgroundHandler := gwGraphQL.PlaygroundHandler("GoCart API Gateway GraphQL", "/graphql")
		app.Get("/playground", adaptor.HTTPHandler(playgroundHandler))
		app.Get("/", adaptor.HTTPHandler(playgroundHandler))
	}

	go func() {
		log.Info("API Gateway listening", "service", cfg.App.Name, "port", cfg.HTTP.Port)
		if err := app.Listen(fmt.Sprintf(":%s", cfg.HTTP.Port)); err != nil {
			log.Error("HTTP server failed", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("Shutting down API Gateway gracefully", "service", cfg.App.Name)

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := wsServer.Shutdown(shutdownCtx); err != nil {
		log.Error("Failed to gracefully shutdown WebSocket server", "error", err)
	}

	if err := app.Shutdown(); err != nil {
		log.Error("Failed to gracefully shutdown HTTP server", "error", err)
	}

	log.Info("API Gateway stopped", "service", cfg.App.Name)
}
