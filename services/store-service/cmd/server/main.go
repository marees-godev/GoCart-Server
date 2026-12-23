package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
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
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/client/gstin"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/config"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/handler"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/service"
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

	// 5. Initialize Kafka producer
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

	// 6. Initialize outbox store, repository & publisher
	outboxStore := outbox.NewStore()
	if cfg.Outbox.Enabled {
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
	} else {
		log.Info("Outbox publisher is disabled via OUTBOX_ENABLED=false")
	}

	// 7. Initialize application layers
	s3Client, err := storage.NewS3Client(ctx, storage.Config{
		Endpoint:        cfg.Storage.Endpoint,
		Region:          cfg.Storage.Region,
		AccessKeyID:     cfg.Storage.AccessKeyID,
		SecretAccessKey: cfg.Storage.SecretAccessKey,
		Bucket:          cfg.Storage.Bucket,
		PublicURLPrefix: cfg.Storage.PublicURLPrefix,
	})
	if err != nil {
		log.Warn("Failed to initialize S3 storage client", "error", err)
	}

	gstinClient := gstin.NewGSTINClient(cfg.GSTIN)
	storeRepo := repository.NewStoreRepository(db.Pool, outboxStore)
	couponRepo := repository.NewCouponRepository(db.Pool)
	policyRepo := repository.NewPolicyRepository(db.Pool)
	storeService := service.NewStoreService(storeRepo, s3Client, gstinClient)
	couponService := service.NewCouponService(couponRepo, storeRepo, log)
	policyService := service.NewPolicyService(policyRepo, storeRepo, log)
	if _, err := couponService.ProcessExpiredCoupons(ctx); err != nil {
		log.Warn("Initial expired coupon sweep failed", "error", err)
	}
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if count, err := couponService.ProcessExpiredCoupons(ctx); err != nil {
					log.Warn("Periodic expired coupon sweep failed", "error", err)
				} else if count > 0 {
					log.Info("Soft-deleted expired coupons", "count", count)
				}
			}
		}
	}()
	storeGRPCHandler := handler.NewStoreGRPCHandler(storeService, log)
	storeGRPCHandler.SetCouponService(couponService)
	storeGRPCHandler.SetPolicyService(policyService)

	// 6. Setup gRPC Server with role-based auth interceptor
	storeMethodRoles := map[string][]string{
		"/gocart.store.v1.StoreService/CreateStore":      {auth.RoleMerchant},
		"/gocart.store.v1.StoreService/UpdateStore":      {auth.RoleMerchant},
		"/gocart.store.v1.StoreService/SubmitStore":      {auth.RoleMerchant},
		"/gocart.store.v1.StoreService/GetUploadUrl":     {auth.RoleMerchant},
		"/gocart.store.v1.StoreService/ApproveStore":     {auth.RoleAdmin},
		"/gocart.store.v1.StoreService/RejectStore":      {auth.RoleAdmin},
		"/gocart.store.v1.StoreService/SubmitKYC":        {auth.RoleMerchant},
		"/gocart.store.v1.StoreService/PublishStore":     {auth.RoleMerchant, auth.RoleAdmin},
		"/gocart.store.v1.StoreService/UnpublishStore":   {auth.RoleMerchant, auth.RoleAdmin},
		"/gocart.store.v1.StoreService/SuspendStore":     {auth.RoleAdmin},
		"/gocart.store.v1.StoreService/UnsuspendStore":   {auth.RoleAdmin},
		"/gocart.store.v1.StoreService/AppealStore":      {auth.RoleMerchant},
		"/gocart.store.v1.StoreService/GetStoreAppeals":  {auth.RoleMerchant, auth.RoleAdmin},
		"/gocart.store.v1.StoreService/CloseStore":       {auth.RoleMerchant, auth.RoleAdmin},
		"/gocart.store.v1.StoreService/CreateCoupon":     {auth.RoleMerchant, auth.RoleAdmin},
		"/gocart.store.v1.StoreService/UpdateCoupon":     {auth.RoleMerchant, auth.RoleAdmin},
		"/gocart.store.v1.StoreService/DeleteCoupon":     {auth.RoleMerchant, auth.RoleAdmin},
		"/gocart.store.v1.StoreService/GetCoupon":         {auth.RoleMerchant, auth.RoleAdmin},
		"/gocart.store.v1.StoreService/ListStoreCoupons":  {auth.RoleMerchant, auth.RoleAdmin},
		"/gocart.store.v1.StoreService/CreateStorePolicy":   {auth.RoleMerchant},
		"/gocart.store.v1.StoreService/UpdateStorePolicy":   {auth.RoleMerchant},
		"/gocart.store.v1.StoreService/DeleteStorePolicy":   {auth.RoleMerchant},
		"/gocart.store.v1.StoreService/CreateDefaultPolicy": {auth.RoleAdmin},
		"/gocart.store.v1.StoreService/UpdateDefaultPolicy": {auth.RoleAdmin},
		"/gocart.store.v1.StoreService/DeleteDefaultPolicy": {auth.RoleAdmin},
		"/gocart.store.v1.StoreService/ListDefaultPolicies": {auth.RoleAdmin},
	}

	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(
			grpcclient.UnaryServerInterceptor(),
			grpcclient.UnaryRoleAuthInterceptor(storeMethodRoles),
		),
	)
	storepb.RegisterStoreServiceServer(grpcServer, storeGRPCHandler)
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

	// 7. Setup Fiber HTTP server for observability (health checks & Prometheus metrics)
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
