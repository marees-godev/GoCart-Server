package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	"github.com/marees-godev/GoCart-Server/pkg/database"
	"github.com/marees-godev/GoCart-Server/pkg/grpcclient"
	"github.com/marees-godev/GoCart-Server/pkg/health"
	"github.com/marees-godev/GoCart-Server/pkg/kafka"
	"github.com/marees-godev/GoCart-Server/pkg/logger"
	"github.com/marees-godev/GoCart-Server/pkg/metrics"
	"github.com/marees-godev/GoCart-Server/pkg/middleware"
	"github.com/marees-godev/GoCart-Server/pkg/outbox"
	"github.com/marees-godev/GoCart-Server/pkg/tracing"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/client"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/config"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/consumer"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/gateway"
	paymentGRPC "github.com/marees-godev/GoCart-Server/services/payment-service/internal/grpc"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/handler"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/service"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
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

	// 2. Initialize distributed tracing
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

	// 3. Initialize database connection pool
	db, err := database.New(ctx, database.Config{
		URL:            cfg.Database.URL,
		MaxConns:       cfg.Database.MaxConns,
		MinConns:       cfg.Database.MinConns,
		ConnectTimeout: 25 * time.Second,
		MaxRetries:     4,
		RetryInterval:  1 * time.Second,
	})
	if err != nil {
		log.Error("Failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	// 4. Run auto migrations if enabled
	if cfg.Database.AutoMigrate {
		migrator, err := database.NewMigrator(db.Pool, cfg.Database.MigrationsPath)
		if err != nil {
			log.Error("Failed to initialize migrator", "error", err)
			os.Exit(1)
		}
		if err := migrator.Run(ctx); err != nil {
			log.Error("Failed to execute migrations", "error", err)
			os.Exit(1)
		}
	}

	// 5. Initialize Outbox Publisher background worker for Kafka event streaming
	if strings.EqualFold(cfg.App.Environment, "production") && isLocalhostBrokers(cfg.Kafka.Brokers) {
		log.Warn("Kafka disabled: in production environment, KAFKA_BROKERS is pointing to localhost:9092 where no broker exists. To enable, configure KAFKA_BROKERS with a valid remote broker address (e.g. Upstash, Confluent, or internal service URL).")
		cfg.Kafka.Enabled = false
		cfg.Outbox.Enabled = false
	}

	// 5b. Probe broker connectivity before starting Kafka producer and outbox publisher
	if cfg.Kafka.Enabled && len(cfg.Kafka.Brokers) > 0 {
		probeCtx, probeCancel := context.WithTimeout(ctx, 2*time.Second)
		healthRes := kafka.CheckHealth(probeCtx, kafka.Config{
			Brokers:        cfg.Kafka.Brokers,
			ConnectTimeout: 2 * time.Second,
		})
		probeCancel()

		if healthRes.Status != "UP" {
			log.Warn("Kafka broker is currently unreachable at startup; background publisher and consumer reconnect logic will retry until broker recovers",
				"brokers", cfg.Kafka.Brokers,
				"error", healthRes.Error,
			)
		}
	}

	var kafkaProducer *kafka.Producer
	if cfg.Kafka.Enabled && len(cfg.Kafka.Brokers) > 0 {
		kafkaProducer = kafka.NewProducer(kafka.Config{
			Brokers:       cfg.Kafka.Brokers,
			MaxRetries:    3,
			RetryInterval: 1 * time.Second,
		})
		defer func() { _ = kafkaProducer.Close() }()

		if cfg.Outbox.Enabled {
			outboxPublisher := outbox.NewPublisher(db.Pool, kafkaProducer, outbox.NewStore(), outbox.Config{
				ServiceName:    cfg.App.Name,
				PollInterval:   cfg.Outbox.PollInterval,
				BatchSize:      cfg.Outbox.BatchSize,
				MaxRetries:     cfg.Outbox.MaxRetries,
				BaseRetryDelay: cfg.Outbox.BaseRetryDelay,
				MaxRetryDelay:  cfg.Outbox.MaxRetryDelay,
				DLQTopic:       cfg.Outbox.DLQTopic,
			})
			go outboxPublisher.Start(ctx)
		}
	} else {
		log.Info("Outbox publisher or Kafka disabled via configuration")
	}

	// 6. Initialize domain dependencies & Payment Service
	paymentRepo := repository.NewPaymentRepository(db.Pool)
	walletRepo := repository.NewWalletRepository(db.Pool)

	gwConfig := gateway.GatewayConfig{
		Provider:              cfg.Gateway.Provider,
		APIKey:                cfg.Gateway.APIKey,
		RazorpayKeyID:         cfg.Gateway.RazorpayKeyID,
		RazorpayKeySecret:     cfg.Gateway.RazorpayKeySecret,
		RazorpayWebhookSecret: cfg.Gateway.RazorpayWebhookSecret,
		Timeout:               time.Duration(cfg.Gateway.Timeout) * time.Second,
	}
	paymentGW := gateway.NewPaymentGateway(gwConfig)

	orderClient := client.NewOrderClient(cfg.Services.OrderServiceURL)
	paymentService := service.NewPaymentService(paymentRepo, paymentGW, orderClient, gwConfig.Timeout)
	walletService := service.NewWalletServiceWithDependencies(walletRepo, paymentRepo, orderClient)

	// 6b. Start Kafka Event Consumer for OrderCreated and ReturnRefundEligible events
	if cfg.Kafka.Enabled && len(cfg.Kafka.Brokers) > 0 && kafkaProducer != nil {
		consumerCfg := kafka.ConsumerConfig{
			GroupID: "payment-service-group",
			Topics: []string{
				events.TopicReturnRefundEligible,
			},
		}
		paymentKafkaConsumer := kafka.NewConsumer(kafka.Config{
			Brokers:        cfg.Kafka.Brokers,
			ClientID:       "payment-service-consumer",
			MaxRetries:     3,
			RetryInterval:  1 * time.Second,
			ConnectTimeout: 10 * time.Second,
			DLQTopic:       "gocart.dlq",
			DLQSuffix:      ".dlq",
			RetrySuffix:    ".retry",
		}, consumerCfg, kafkaProducer)

		paymentEvtConsumer := consumer.NewPaymentEventConsumer(paymentService)
		go func() {
			log.Info("Starting Payment Kafka Event Consumer...")
			if err := paymentKafkaConsumer.Start(ctx, paymentEvtConsumer.HandleEvent); err != nil && !errors.Is(err, context.Canceled) {
				log.Error("Payment Kafka event consumer failed", "error", err)
			}
		}()
		defer func() {
			if err := paymentKafkaConsumer.Close(); err != nil {
				log.Error("Failed to close Payment Kafka consumer", "error", err)
			}
		}()
	}

	paymentGRPCServer := paymentGRPC.NewPaymentGRPCServer(paymentService, walletService)

	// 7. Setup gRPC server
	grpcServer := grpc.NewServer(
		grpc.UnaryInterceptor(grpcclient.UnaryServerInterceptor()),
		grpc.MaxRecvMsgSize(10*1024*1024),
		grpc.MaxSendMsgSize(10*1024*1024),
	)
	paymentpb.RegisterPaymentServiceServer(grpcServer, paymentGRPCServer)
	reflection.Register(grpcServer)

	grpcLis, err := net.Listen("tcp", fmt.Sprintf(":%s", cfg.GRPC.Port))
	if err != nil {
		log.Error("Failed to listen for gRPC", "port", cfg.GRPC.Port, "error", err)
		os.Exit(1)
	}

	go func() {
		log.Info("gRPC server listening", "service", cfg.App.Name, "port", cfg.GRPC.Port)
		if err := grpcServer.Serve(grpcLis); err != nil {
			log.Error("gRPC server failed", "error", err)
		}
	}()

	// 8. Setup Fiber HTTP server for observability (/health, /ready, /metrics)
	app := fiber.New(fiber.Config{
		DisableStartupMessage: true,
	})

	app.Use(adaptor.HTTPMiddleware(middleware.Recovery))
	app.Use(adaptor.HTTPMiddleware(middleware.RequestID))
	app.Use(adaptor.HTTPMiddleware(middleware.Tracing(cfg.App.Name)))
	app.Use(adaptor.HTTPMiddleware(middleware.Metrics(cfg.App.Name)))
	app.Use(adaptor.HTTPMiddleware(middleware.Logger))

	// Metrics, Health and Readiness endpoints
	healthHandler := health.NewHandler(cfg.App.Name, health.FromPinger(db))
	healthHandler.Register(app)
	app.Get("/metrics", adaptor.HTTPHandler(metrics.Handler()))

	paymentHandler := handler.NewPaymentHandler(paymentRepo, paymentGW, gwConfig, log, orderClient)
	paymentHandler.RegisterRoutes(app)

	// Webhook endpoints
	webhookHandler := handler.NewWebhookHandler(paymentService, gwConfig.RazorpayWebhookSecret)
	webhookHandler.RegisterRoutes(app)

	go func() {
		log.Info("HTTP service listening", "service", cfg.App.Name, "port", cfg.HTTP.Port)
		if err := app.Listen(fmt.Sprintf(":%s", cfg.HTTP.Port)); err != nil {
			log.Error("HTTP server failed", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("Shutting down service gracefully", "service", cfg.App.Name)

	grpcServer.GracefulStop()

	if err := app.Shutdown(); err != nil {
		log.Error("Failed to gracefully shutdown HTTP server", "error", err)
	}

	log.Info("Service stopped", "service", cfg.App.Name)
}

func isLocalhostBrokers(brokers []string) bool {
	for _, b := range brokers {
		trimmed := strings.TrimSpace(b)
		host, _, err := net.SplitHostPort(trimmed)
		if err != nil {
			host = trimmed
		}
		if host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "[::1]" {
			return true
		}
	}
	return false
}
