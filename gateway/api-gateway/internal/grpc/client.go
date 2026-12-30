package grpc

import (
	"github.com/marees-godev/GoCart-Server/contracts/protobuf/auth"
	cartpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/cart"
	categorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/category"
	customerpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/customer"
	inventorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/inventory"
	notificationpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/notification"
	orderpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/order"
	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	"github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	userpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/user"
	deliverypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/delivery"
	merchantpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/merchant"
	returnpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/return"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/config"
	"github.com/marees-godev/GoCart-Server/pkg/grpcclient"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type Clients struct {
	AuthClient         auth.AuthServiceClient
	UserClient         userpb.UserServiceClient
	ProductClient      productpb.ProductServiceClient
	StoreClient        store.StoreServiceClient
	CategoryClient     categorypb.CategoryServiceClient
	MerchantClient     merchantpb.MerchantServiceClient
	CartClient         cartpb.CartServiceClient
	InventoryClient    inventorypb.InventoryServiceClient
	OrderClient        orderpb.OrderServiceClient
	DeliveryClient     deliverypb.DeliveryServiceClient
	ReturnClient       returnpb.ReturnServiceClient
	NotificationClient notificationpb.NotificationServiceClient
	CustomerClient     customerpb.CustomerServiceClient
	conns              []*grpc.ClientConn
}

func NewClients(cfg *config.Config, extraOpts ...grpc.DialOption) (*Clients, error) {
	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(grpcclient.UnaryClientInterceptor(cfg.GRPC.DefaultTimeout)),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(10*1024*1024),
			grpc.MaxCallSendMsgSize(10*1024*1024),
		),
	}
	opts = append(opts, extraOpts...)

	authAddr := cfg.GRPC.AuthServiceAddr
	if authAddr == "" {
		authAddr = "localhost:50051"
	}
	authConn, err := grpc.NewClient(authAddr, opts...)
	if err != nil {
		return nil, err
	}

	userAddr := cfg.GRPC.UserServiceAddr
	if userAddr == "" {
		userAddr = cfg.UserServiceAddr
	}
	if userAddr == "" {
		userAddr = "localhost:50052"
	}
	userConn, err := grpc.NewClient(userAddr, opts...)
	if err != nil {
		authConn.Close()
		return nil, err
	}

	productAddr := cfg.GRPC.ProductServiceAddr
	if productAddr == "" {
		productAddr = cfg.ProductServiceAddr
	}
	if productAddr == "" {
		productAddr = "localhost:50053"
	}
	productConn, err := grpc.NewClient(productAddr, opts...)
	if err != nil {
		authConn.Close()
		userConn.Close()
		return nil, err
	}

	cartAddr := cfg.GRPC.CartServiceAddr
	if cartAddr == "" {
		cartAddr = cfg.CartServiceAddr
	}
	if cartAddr == "" {
		cartAddr = "localhost:50057"
	}
	cartConn, err := grpc.NewClient(cartAddr, opts...)
	if err != nil {
		authConn.Close()
		userConn.Close()
		productConn.Close()
		return nil, err
	}

	orderAddr := cfg.GRPC.OrderServiceAddr
	if orderAddr == "" {
		orderAddr = cfg.OrderServiceAddr
	}
	if orderAddr == "" {
		orderAddr = "localhost:50059"
	}
	orderConn, err := grpc.NewClient(orderAddr, opts...)
	if err != nil {
		authConn.Close()
		userConn.Close()
		productConn.Close()
		cartConn.Close()
		return nil, err
	}

	categoryAddr := cfg.GRPC.CategoryServiceAddr
	if categoryAddr == "" {
		categoryAddr = "localhost:50054"
	}
	categoryConn, err := grpc.NewClient(categoryAddr, opts...)
	if err != nil {
		authConn.Close()
		userConn.Close()
		productConn.Close()
		cartConn.Close()
		orderConn.Close()
		return nil, err
	}

	storeAddr := cfg.GRPC.StoreServiceAddr
	if storeAddr == "" {
		storeAddr = "localhost:50055"
	}
	storeConn, err := grpc.NewClient(storeAddr, opts...)
	if err != nil {
		authConn.Close()
		userConn.Close()
		productConn.Close()
		cartConn.Close()
		orderConn.Close()
		categoryConn.Close()
		return nil, err
	}

	invAddr := cfg.GRPC.InventoryServiceAddr
	if invAddr == "" {
		invAddr = "localhost:50058"
	}
	invConn, err := grpc.NewClient(invAddr, opts...)
	if err != nil {
		userConn.Close()
		productConn.Close()
		cartConn.Close()
		orderConn.Close()
		storeConn.Close()
		return nil, err
	}

	deliveryAddr := cfg.GRPC.DeliveryServiceAddr
	if deliveryAddr == "" {
		deliveryAddr = "localhost:50061"
	}
	deliveryConn, err := grpc.NewClient(deliveryAddr, opts...)
	if err != nil {
		userConn.Close()
		productConn.Close()
		cartConn.Close()
		orderConn.Close()
		storeConn.Close()
		invConn.Close()
		return nil, err
	}

	returnAddr := cfg.GRPC.ReturnServiceAddr
	if returnAddr == "" {
		returnAddr = "localhost:50062"
	}
	returnConn, err := grpc.NewClient(returnAddr, opts...)
	if err != nil {
		userConn.Close()
		productConn.Close()
		cartConn.Close()
		orderConn.Close()
		storeConn.Close()
		invConn.Close()
		deliveryConn.Close()
		return nil, err
	}

	notifAddr := cfg.GRPC.NotificationServiceAddr
	if notifAddr == "" {
		notifAddr = "localhost:50064"
	}
	notifConn, err := grpc.NewClient(notifAddr, opts...)
	if err != nil {
		authConn.Close()
		userConn.Close()
		productConn.Close()
		cartConn.Close()
		orderConn.Close()
		storeConn.Close()
		categoryConn.Close()
		invConn.Close()
		deliveryConn.Close()
		returnConn.Close()
		return nil, err
	}

	customerAddr := cfg.GRPC.CustomerServiceAddr
	if customerAddr == "" {
		customerAddr = "localhost:50066"
	}
	customerConn, err := grpc.NewClient(customerAddr, opts...)
	if err != nil {
		authConn.Close()
		userConn.Close()
		productConn.Close()
		cartConn.Close()
		orderConn.Close()
		storeConn.Close()
		categoryConn.Close()
		invConn.Close()
		deliveryConn.Close()
		returnConn.Close()
		notifConn.Close()
		return nil, err
	}

	return &Clients{
		AuthClient:         auth.NewAuthServiceClient(authConn),
		UserClient:         userpb.NewUserServiceClient(userConn),
		ProductClient:      productpb.NewProductServiceClient(productConn),
		StoreClient:        store.NewStoreServiceClient(storeConn),
		CategoryClient:     categorypb.NewCategoryServiceClient(categoryConn),
		CartClient:         cartpb.NewCartServiceClient(cartConn),
		InventoryClient:    inventorypb.NewInventoryServiceClient(invConn),
		OrderClient:        orderpb.NewOrderServiceClient(orderConn),
		DeliveryClient:     deliverypb.NewDeliveryServiceClient(deliveryConn),
		ReturnClient:       returnpb.NewReturnServiceClient(returnConn),
		NotificationClient: notificationpb.NewNotificationServiceClient(notifConn),
		CustomerClient:     customerpb.NewCustomerServiceClient(customerConn),
		conns: []*grpc.ClientConn{
			authConn, userConn, productConn, cartConn, orderConn, storeConn, categoryConn, invConn, deliveryConn, returnConn, notifConn, customerConn,
		},
	}, nil
}

func NewClientsWithServices(
	u userpb.UserServiceClient,
	extraServices ...any,
) *Clients {
	c := &Clients{
		UserClient: u,
	}
	for _, svc := range extraServices {
		if s, ok := svc.(store.StoreServiceClient); ok {
			c.StoreClient = s
		}
		if a, ok := svc.(auth.AuthServiceClient); ok {
			c.AuthClient = a
		}
		if cat, ok := svc.(categorypb.CategoryServiceClient); ok {
			c.CategoryClient = cat
		}
		if m, ok := svc.(merchantpb.MerchantServiceClient); ok {
			c.MerchantClient = m
		}
		if p, ok := svc.(productpb.ProductServiceClient); ok {
			c.ProductClient = p
		}
		if inv, ok := svc.(inventorypb.InventoryServiceClient); ok {
			c.InventoryClient = inv
		}
		if ord, ok := svc.(orderpb.OrderServiceClient); ok {
			c.OrderClient = ord
		}
		if d, ok := svc.(deliverypb.DeliveryServiceClient); ok {
			c.DeliveryClient = d
		}
		if cart, ok := svc.(cartpb.CartServiceClient); ok {
			c.CartClient = cart
		}
		if ret, ok := svc.(returnpb.ReturnServiceClient); ok {
			c.ReturnClient = ret
		}
		if notif, ok := svc.(notificationpb.NotificationServiceClient); ok {
			c.NotificationClient = notif
		}
		if cust, ok := svc.(customerpb.CustomerServiceClient); ok {
			c.CustomerClient = cust
		}
	}
	return c
}

func (c *Clients) Close() {
	for _, conn := range c.conns {
		if conn != nil {
			_ = conn.Close()
		}
	}
}
