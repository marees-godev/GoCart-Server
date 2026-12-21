package client

import (
	"context"

	cartpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/cart"
	deliverypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/delivery"
	inventorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/inventory"
	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	userpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/user"
)

type CartClient interface {
	GetCart(ctx context.Context, userID string) (*cartpb.Cart, error)
	ClearCart(ctx context.Context, userID string) error
}

type ProductClient interface {
	GetProduct(ctx context.Context, productID string) (*productpb.Product, error)
}

type InventoryClient interface {
	GetStock(ctx context.Context, productID, variantID string) (*inventorypb.StockItem, error)
	ReserveStock(ctx context.Context, orderID string, items []*inventorypb.ReservationItem, expirationMinutes int32) (string, error)
	ReleaseStock(ctx context.Context, orderID, reason string) error
}

type DeliveryClient interface {
	CalculateShippingFee(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error)
}

type PaymentClient interface {
	GetPaymentByOrderID(ctx context.Context, orderID string) (*paymentpb.Payment, error)
}

type UserClient interface {
	GetUser(ctx context.Context, userID string) (*userpb.User, error)
}

type StoreClient interface {
	GetStore(ctx context.Context, storeID string) (*storepb.Store, error)
}

type cartClient struct {
	client cartpb.CartServiceClient
}

func NewCartClient(c cartpb.CartServiceClient) CartClient {
	return &cartClient{client: c}
}

func (c *cartClient) GetCart(ctx context.Context, userID string) (*cartpb.Cart, error) {
	resp, err := c.client.GetCart(ctx, &cartpb.GetCartRequest{UserId: userID})
	if err != nil {
		return nil, err
	}
	return resp.GetCart(), nil
}

func (c *cartClient) ClearCart(ctx context.Context, userID string) error {
	_, err := c.client.ClearCart(ctx, &cartpb.ClearCartRequest{UserId: userID})
	return err
}

type productClient struct {
	client productpb.ProductServiceClient
}

func NewProductClient(c productpb.ProductServiceClient) ProductClient {
	return &productClient{client: c}
}

func (p *productClient) GetProduct(ctx context.Context, productID string) (*productpb.Product, error) {
	resp, err := p.client.GetProduct(ctx, &productpb.GetProductRequest{Id: productID})
	if err != nil {
		return nil, err
	}
	return resp.GetProduct(), nil
}

type inventoryClient struct {
	client inventorypb.InventoryServiceClient
}

func NewInventoryClient(c inventorypb.InventoryServiceClient) InventoryClient {
	return &inventoryClient{client: c}
}

func (i *inventoryClient) GetStock(ctx context.Context, productID, variantID string) (*inventorypb.StockItem, error) {
	resp, err := i.client.GetStock(ctx, &inventorypb.GetStockRequest{
		ProductId: productID,
		VariantId: variantID,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetStock(), nil
}

func (i *inventoryClient) ReserveStock(ctx context.Context, orderID string, items []*inventorypb.ReservationItem, expirationMinutes int32) (string, error) {
	resp, err := i.client.ReserveStock(ctx, &inventorypb.ReserveStockRequest{
		OrderId:           orderID,
		Items:             items,
		ExpirationMinutes: expirationMinutes,
	})
	if err != nil {
		return "", err
	}
	return resp.GetReservationId(), nil
}

func (i *inventoryClient) ReleaseStock(ctx context.Context, orderID, reason string) error {
	_, err := i.client.ReleaseStock(ctx, &inventorypb.ReleaseStockRequest{
		OrderId: orderID,
		Reason:  reason,
	})
	return err
}

type deliveryClient struct {
	client deliverypb.DeliveryServiceClient
}

func NewDeliveryClient(c deliverypb.DeliveryServiceClient) DeliveryClient {
	return &deliveryClient{client: c}
}

func (d *deliveryClient) CalculateShippingFee(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error) {
	return d.client.CalculateShippingFee(ctx, req)
}

type paymentClient struct {
	client paymentpb.PaymentServiceClient
}

func NewPaymentClient(c paymentpb.PaymentServiceClient) PaymentClient {
	return &paymentClient{client: c}
}

func (p *paymentClient) GetPaymentByOrderID(ctx context.Context, orderID string) (*paymentpb.Payment, error) {
	resp, err := p.client.GetPaymentByOrderID(ctx, &paymentpb.GetPaymentByOrderIDRequest{OrderId: orderID})
	if err != nil {
		return nil, err
	}
	return resp.GetPayment(), nil
}

type userClient struct {
	client userpb.UserServiceClient
}

func NewUserClient(c userpb.UserServiceClient) UserClient {
	return &userClient{client: c}
}

func (u *userClient) GetUser(ctx context.Context, userID string) (*userpb.User, error) {
	resp, err := u.client.GetUser(ctx, &userpb.GetUserRequest{Id: userID})
	if err != nil {
		return nil, err
	}
	return resp.GetUser(), nil
}

type storeClient struct {
	client storepb.StoreServiceClient
}

func NewStoreClient(c storepb.StoreServiceClient) StoreClient {
	return &storeClient{client: c}
}

func (s *storeClient) GetStore(ctx context.Context, storeID string) (*storepb.Store, error) {
	resp, err := s.client.GetStore(ctx, &storepb.GetStoreRequest{Id: storeID})
	if err != nil {
		return nil, err
	}
	return resp.GetStore(), nil
}
