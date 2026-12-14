package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	"github.com/marees-godev/GoCart-Server/pkg/database"
	"github.com/marees-godev/GoCart-Server/pkg/grpcclient"
	"github.com/marees-godev/GoCart-Server/pkg/health"
	"github.com/marees-godev/GoCart-Server/pkg/kafka"
	"github.com/marees-godev/GoCart-Server/pkg/logger"
	"github.com/marees-godev/GoCart-Server/pkg/metrics"
	"github.com/marees-godev/GoCart-Server/pkg/middleware"
	"github.com/marees-godev/GoCart-Server/pkg/outbox"
	"github.com/marees-godev/GoCart-Server/pkg/storage"
	"github.com/marees-godev/GoCart-Server/pkg/tracing"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/config"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/consumer"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/handler"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/service"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	cfg := config.LoadEnv()

	log := logger.New(logger.Config{
		ServiceName: cfg.App.Name,
		Environment: cfg.App.Environment,
		Version:     cfg.App.Version,
		Level:       cfg.Logger.Level,
		Format:      cfg.Logger.Format,
	})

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

	s3Client, err := storage.NewS3Client(ctx, storage.Config{
		Endpoint:        cfg.Storage.Endpoint,
		Region:          cfg.Storage.Region,
		AccessKeyID:     cfg.Storage.AccessKeyID,
		SecretAccessKey: cfg.Storage.SecretAccessKey,
		Bucket:          cfg.Storage.Bucket,
		PublicURLPrefix: cfg.Storage.PublicURLPrefix,
	})
	if err != nil {
		log.Warn("Failed to initialize S3 storage client for product service", "error", err)
	}

	storeClient, _, _ := grpcclient.NewStoreClient(cfg.GRPC.StoreServiceAddr, 5*time.Second)
	categoryClient, _, _ := grpcclient.NewCategoryClient(cfg.GRPC.CategoryServiceAddr, 5*time.Second)
	merchantClient, _, _ := grpcclient.NewMerchantClient(cfg.GRPC.MerchantServiceAddr, 5*time.Second)
	notifClient, _, _ := grpcclient.NewNotificationClient(cfg.GRPC.NotificationServiceAddr, 5*time.Second)

	outboxStore := outbox.NewStore()
	productRepo := repository.NewProductRepositoryWithOutbox(db.Pool, outboxStore, log)
	if err := productRepo.EnsureProductReportsTable(ctx); err != nil {
		log.Warn("Failed to auto-ensure product_reports table", "error", err)
	}
	productService := service.NewProductServiceWithAllClients(productRepo, storeClient, categoryClient, merchantClient, notifClient, s3Client, log)
	productGRPCHandler := handler.NewProductGRPCHandler(productService, log)

	if cfg.Outbox.Enabled && len(cfg.Kafka.Brokers) > 0 {
		producer := kafka.NewProducer(kafka.Config{
			Brokers:        cfg.Kafka.Brokers,
			ClientID:       cfg.Kafka.ClientID,
			ConnectTimeout: 10 * time.Second,
			MaxRetries:     cfg.Outbox.MaxRetries,
			RetryInterval:  500 * time.Millisecond,
		})
		defer func() {
			if err := producer.Close(); err != nil {
				log.Error("Failed to close Kafka producer", "error", err)
			}
		}()

		outboxPublisher := outbox.NewPublisher(db.Pool, producer, outboxStore, outbox.Config{
			ServiceName:    cfg.App.Name,
			PollInterval:   cfg.Outbox.PollInterval,
			BatchSize:      cfg.Outbox.BatchSize,
			MaxRetries:     cfg.Outbox.MaxRetries,
			BaseRetryDelay: cfg.Outbox.BaseRetryDelay,
			MaxRetryDelay:  cfg.Outbox.MaxRetryDelay,
			DLQTopic:       cfg.Outbox.DLQTopic,
		})
		go outboxPublisher.Start(ctx)

		consumerCfg := kafka.ConsumerConfig{
			GroupID: "product-service-inventory-sync",
			Topics:  []string{events.TopicInventoryCreated},
		}
		kafkaConsumer := kafka.NewConsumer(kafka.Config{
			Brokers:       cfg.Kafka.Brokers,
			ClientID:      cfg.Kafka.ClientID,
			MaxRetries:    3,
			RetryInterval: 500 * time.Millisecond,
		}, consumerCfg, producer)
		invConsumer := consumer.NewInventoryEventConsumer(productService)
		go func() {
			if err := kafkaConsumer.Start(ctx, invConsumer.HandleEvent); err != nil && !errors.Is(err, context.Canceled) {
				log.Error("Product inventory sync consumer failed", "error", err)
			}
		}()
		defer func() { _ = kafkaConsumer.Close() }()
	}

	productMethodRoles := map[string][]string{
		"/gocart.product.v1.ProductService/CreateProduct":             {auth.RoleAdmin, auth.RoleMerchant},
		"/gocart.product.v1.ProductService/UpdateProduct":             {auth.RoleAdmin, auth.RoleMerchant},
		"/gocart.product.v1.ProductService/DeleteProduct":             {auth.RoleAdmin, auth.RoleMerchant},
		"/gocart.product.v1.ProductService/ReportProduct":             {auth.RoleAdmin, auth.RoleMerchant, auth.RoleCustomer, auth.RoleUser},
		"/gocart.product.v1.ProductService/ListProductReports":        {auth.RoleAdmin, auth.RoleMerchant},
		"/gocart.product.v1.ProductService/UpdateProductReportStatus": {auth.RoleAdmin},
	}

	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(
			grpcclient.UnaryServerInterceptor(),
			grpcclient.UnaryRoleAuthInterceptor(productMethodRoles),
		),
	)
	productpb.RegisterProductServiceServer(grpcServer, productGRPCHandler)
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

	app := fiber.New(fiber.Config{
		DisableStartupMessage: true,
	})

	app.Use(adaptor.HTTPMiddleware(middleware.Recovery))
	app.Use(adaptor.HTTPMiddleware(middleware.RequestID))
	app.Use(adaptor.HTTPMiddleware(middleware.Tracing(cfg.App.Name)))
	app.Use(adaptor.HTTPMiddleware(middleware.Metrics(cfg.App.Name)))
	app.Use(adaptor.HTTPMiddleware(middleware.Logger))

	healthHandler := health.NewHandler(cfg.App.Name, health.FromPinger(db))
	healthHandler.Register(app)
	app.Get("/metrics", adaptor.HTTPHandler(metrics.Handler()))

	go func() {
		log.Info("HTTP server listening", "service", cfg.App.Name, "port", cfg.HTTP.Port)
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
