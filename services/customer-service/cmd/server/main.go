package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
	customerpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/customer"
	userpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/user"
	"github.com/marees-godev/GoCart-Server/pkg/database"
	"github.com/marees-godev/GoCart-Server/pkg/grpcclient"
	"github.com/marees-godev/GoCart-Server/pkg/health"
	"github.com/marees-godev/GoCart-Server/pkg/logger"
	"github.com/marees-godev/GoCart-Server/pkg/metrics"
	"github.com/marees-godev/GoCart-Server/pkg/middleware"
	"github.com/marees-godev/GoCart-Server/pkg/tracing"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/client"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/config"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/handler"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/service"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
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
		log.Error("Failed to initialize distributed tracing", slog.Any("error", err))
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
		log.Error("Failed to connect to database", slog.Any("error", err))
		os.Exit(1)
	}
	defer db.Close()

	if cfg.Database.AutoMigrate {
		migrator, err := database.NewMigrator(db.Pool, cfg.Database.MigrationsPath)
		if err != nil {
			log.Error("Failed to initialize migrator", slog.Any("error", err))
			os.Exit(1)
		}
		if err := migrator.Run(ctx); err != nil {
			log.Error("Failed to execute migrations", slog.Any("error", err))
			os.Exit(1)
		}
	}

	var userLookup service.UserPhoneLookup
	if cfg.GRPC.UserServiceAddr != "" {
		userConn, dialErr := grpc.NewClient(cfg.GRPC.UserServiceAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if dialErr == nil {
			userLookup = client.NewUserClient(userpb.NewUserServiceClient(userConn))
			defer userConn.Close()
		} else {
			log.Warn("Failed to dial User Service", slog.Any("error", dialErr))
		}
	}

	bolnaClient := client.NewBolnaClient(cfg.Bolna.BaseURL, cfg.Bolna.APIKey, cfg.Bolna.AgentID, cfg.Bolna.Timeout)
	callbackRepo := repository.NewCallbackRepository(db.Pool)
	customerSvc := service.NewCustomerService(callbackRepo, bolnaClient, userLookup, cfg.Callback.CooldownMinutes, log)
	grpcHandler := handler.NewCustomerGRPCHandler(customerSvc)

	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(
			grpcclient.UnaryServerInterceptor(),
		),
	)
	customerpb.RegisterCustomerServiceServer(grpcServer, grpcHandler)
	reflection.Register(grpcServer)

	grpcLis, err := net.Listen("tcp", fmt.Sprintf(":%s", cfg.GRPC.Port))
	if err != nil {
		log.Error("Failed to listen for gRPC", slog.String("port", cfg.GRPC.Port), slog.Any("error", err))
		os.Exit(1)
	}

	go func() {
		log.Info("gRPC server listening", slog.String("service", cfg.App.Name), slog.String("port", cfg.GRPC.Port))
		if err := grpcServer.Serve(grpcLis); err != nil {
			log.Error("gRPC server failed", slog.Any("error", err))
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
		log.Info("HTTP server listening", slog.String("service", cfg.App.Name), slog.String("port", cfg.HTTP.Port))
		if err := app.Listen(fmt.Sprintf(":%s", cfg.HTTP.Port)); err != nil {
			log.Error("HTTP server failed", slog.Any("error", err))
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("Shutting down service gracefully", slog.String("service", cfg.App.Name))
	grpcServer.GracefulStop()
	if err := app.Shutdown(); err != nil {
		log.Error("Failed to gracefully shutdown HTTP server", slog.Any("error", err))
	}
	log.Info("Service stopped", slog.String("service", cfg.App.Name))
}
