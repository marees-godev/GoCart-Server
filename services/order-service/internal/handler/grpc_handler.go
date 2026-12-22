package handler

import (
	"context"
	"log/slog"
	"time"

	orderpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/order"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/logger"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type OrderGRPCHandler struct {
	orderpb.UnimplementedOrderServiceServer
	svc        service.OrderService
	invoiceSvc service.InvoiceService
	log        *slog.Logger
}

func NewOrderGRPCHandler(svc service.OrderService, log *slog.Logger, invoiceSvc ...service.InvoiceService) *OrderGRPCHandler {
	if log == nil {
		log = slog.Default()
	}
	var invSvc service.InvoiceService
	if len(invoiceSvc) > 0 {
		invSvc = invoiceSvc[0]
	}
	return &OrderGRPCHandler{
		svc:        svc,
		invoiceSvc: invSvc,
		log:        log,
	}
}

func (h *OrderGRPCHandler) CreateOrder(ctx context.Context, req *orderpb.CreateOrderRequest) (*orderpb.CreateOrderResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request cannot be nil")
	}

	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if cids := md.Get("x-correlation-id"); len(cids) > 0 && cids[0] != "" {
			ctx = logger.WithCorrelationID(ctx, cids[0])
		}
		if rids := md.Get("x-request-id"); len(rids) > 0 && rids[0] != "" {
			ctx = logger.WithRequestID(ctx, rids[0])
		}
	}

	result, err := h.svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:            req.GetUserId(),
		CartID:            req.GetCartId(),
		ShippingAddress:   req.GetShippingAddress(),
		ShippingAddressID: req.GetShippingAddressId(),
		BillingAddressID:  req.GetBillingAddressId(),
		Currency:          req.GetCurrency(),
		OrderType:         req.GetOrderType(),
		IdempotencyKey:    req.GetIdempotencyKey(),
		PlatformFee:       req.GetPlatformFee(),
		ShippingFee:       req.GetShippingFee(),
		DiscountAmount:    req.GetDiscountAmount(),
	})
	if err != nil {
		return nil, appErrors.ToGRPC(err)
	}

	protoOrders := make([]*orderpb.Order, len(result.Orders))
	for i, o := range result.Orders {
		protoOrders[i] = mapModelToProtoOrder(o)
	}

	return &orderpb.CreateOrderResponse{
		Order:         mapModelToProtoOrder(result.PrimaryOrder),
		Orders:        protoOrders,
		ParentOrderId: result.ParentOrderID,
	}, nil
}

func (h *OrderGRPCHandler) GetOrder(ctx context.Context, req *orderpb.GetOrderRequest) (*orderpb.GetOrderResponse, error) {
	if req == nil || req.GetId() == "" {
		return nil, status.Error(codes.InvalidArgument, "order id is required")
	}

	ord, err := h.svc.GetOrder(ctx, req.GetId(), req.GetUserId())
	if err != nil {
		return nil, appErrors.ToGRPC(err)
	}

	return &orderpb.GetOrderResponse{
		Order: mapModelToProtoOrder(ord),
	}, nil
}

func (h *OrderGRPCHandler) ListOrders(ctx context.Context, req *orderpb.ListOrdersRequest) (*orderpb.ListOrdersResponse, error) {
	if req == nil || req.GetUserId() == "" {
		return nil, status.Error(codes.InvalidArgument, "user_id is required")
	}

	result, err := h.svc.ListOrders(ctx, dto.ListOrdersInput{
		UserID: req.GetUserId(),
		Limit:  int(req.GetLimit()),
		Offset: int(req.GetOffset()),
	})
	if err != nil {
		return nil, appErrors.ToGRPC(err)
	}

	protoOrders := make([]*orderpb.Order, len(result.Orders))
	for i, o := range result.Orders {
		protoOrders[i] = mapModelToProtoOrder(o)
	}

	return &orderpb.ListOrdersResponse{
		Orders: protoOrders,
		Total:  int32(result.Total),
	}, nil
}

func (h *OrderGRPCHandler) ListStoreOrders(ctx context.Context, req *orderpb.ListStoreOrdersRequest) (*orderpb.ListOrdersResponse, error) {
	if req == nil || req.GetStoreId() == "" {
		return nil, status.Error(codes.InvalidArgument, "store_id is required")
	}

	result, err := h.svc.ListStoreOrders(ctx, dto.ListStoreOrdersInput{
		StoreID: req.GetStoreId(),
		Status:  req.GetStatus(),
		Limit:   int(req.GetLimit()),
		Offset:  int(req.GetOffset()),
	})
	if err != nil {
		return nil, appErrors.ToGRPC(err)
	}

	protoOrders := make([]*orderpb.Order, len(result.Orders))
	for i, o := range result.Orders {
		protoOrders[i] = mapModelToProtoOrder(o)
	}

	return &orderpb.ListOrdersResponse{
		Orders: protoOrders,
		Total:  int32(result.Total),
	}, nil
}

func (h *OrderGRPCHandler) GetStoreOrderAnalytics(ctx context.Context, req *orderpb.GetStoreOrderAnalyticsRequest) (*orderpb.GetStoreOrderAnalyticsResponse, error) {
	if req == nil || req.GetStoreId() == "" {
		return nil, status.Error(codes.InvalidArgument, "store_id is required")
	}

	analytics, err := h.svc.GetStoreOrderAnalytics(ctx, dto.GetStoreOrderAnalyticsInput{
		StoreID:   req.GetStoreId(),
		StartDate: req.GetStartDate(),
		EndDate:   req.GetEndDate(),
	})
	if err != nil {
		return nil, appErrors.ToGRPC(err)
	}

	statusCounts := make([]*orderpb.OrderStatusCount, len(analytics.OrdersByStatus))
	for i, sc := range analytics.OrdersByStatus {
		statusCounts[i] = &orderpb.OrderStatusCount{
			Status: sc.Status,
			Count:  int32(sc.Count),
		}
	}

	topProducts := make([]*orderpb.TopSellingProduct, len(analytics.TopProducts))
	for i, tp := range analytics.TopProducts {
		topProducts[i] = &orderpb.TopSellingProduct{
			ProductId:     tp.ProductID,
			ProductName:   tp.ProductName,
			TotalQuantity: int32(tp.TotalQuantity),
			TotalRevenue:  tp.TotalRevenue,
		}
	}

	salesTrends := make([]*orderpb.SalesTrendPoint, len(analytics.SalesTrends))
	for i, st := range analytics.SalesTrends {
		salesTrends[i] = &orderpb.SalesTrendPoint{
			Date:    st.Date,
			Orders:  int32(st.Orders),
			Revenue: st.Revenue,
		}
	}

	productSales := make([]*orderpb.TopSellingProduct, len(analytics.ProductSales))
	for i, ps := range analytics.ProductSales {
		productSales[i] = &orderpb.TopSellingProduct{
			ProductId:     ps.ProductID,
			ProductName:   ps.ProductName,
			TotalQuantity: int32(ps.TotalQuantity),
			TotalRevenue:  ps.TotalRevenue,
		}
	}

	return &orderpb.GetStoreOrderAnalyticsResponse{
		StoreId:           analytics.StoreID,
		TotalOrders:       int32(analytics.TotalOrders),
		CompletedOrders:   int32(analytics.CompletedOrders),
		CancelledOrders:   int32(analytics.CancelledOrders),
		PendingOrders:     int32(analytics.PendingOrders),
		TotalRevenue:      analytics.TotalRevenue,
		AverageOrderValue: analytics.AverageOrderValue,
		OrdersByStatus:    statusCounts,
		TopProducts:       topProducts,
		SalesTrends:       salesTrends,
		ProductSales:      productSales,
	}, nil
}

func (h *OrderGRPCHandler) UpdateOrderStatus(ctx context.Context, req *orderpb.UpdateOrderStatusRequest) (*orderpb.UpdateOrderStatusResponse, error) {
	if req == nil || req.GetId() == "" {
		return nil, status.Error(codes.InvalidArgument, "order id is required")
	}

	ord, err := h.svc.UpdateOrderStatus(ctx, req.GetId(), model.OrderStatus(req.GetStatus()))
	if err != nil {
		return nil, appErrors.ToGRPC(err)
	}

	return &orderpb.UpdateOrderStatusResponse{
		Order: mapModelToProtoOrder(ord),
	}, nil
}

func (h *OrderGRPCHandler) CancelOrder(ctx context.Context, req *orderpb.CancelOrderRequest) (*orderpb.CancelOrderResponse, error) {
	if req == nil || req.GetId() == "" {
		return nil, status.Error(codes.InvalidArgument, "order id is required")
	}

	ord, err := h.svc.CancelOrder(ctx, req.GetId(), req.GetUserId(), req.GetReason())
	if err != nil {
		return nil, appErrors.ToGRPC(err)
	}

	return &orderpb.CancelOrderResponse{
		Order: mapModelToProtoOrder(ord),
	}, nil
}

func mapModelToProtoOrder(o *model.Order) *orderpb.Order {
	if o == nil {
		return nil
	}

	protoItems := make([]*orderpb.OrderItem, len(o.Items))
	for i, it := range o.Items {
		protoItems[i] = &orderpb.OrderItem{
			Id:          it.ID,
			ProductId:   it.ProductID,
			VariantId:   it.VariantID,
			StoreId:     it.StoreID,
			Sku:         it.SKU,
			ProductName: it.ProductName,
			Quantity:    int32(it.Quantity),
			UnitPrice:   it.UnitPrice,
			Tax:         it.Tax,
			Discount:    it.Discount,
			TotalPrice:  it.TotalPrice,
		}
	}

	parentID := ""
	if o.ParentOrderID != nil {
		parentID = *o.ParentOrderID
	}
	shipAddrID := ""
	if o.ShippingAddressID != nil {
		shipAddrID = *o.ShippingAddressID
	}
	billAddrID := ""
	if o.BillingAddressID != nil {
		billAddrID = *o.BillingAddressID
	}

	return &orderpb.Order{
		Id:                o.ID,
		OrderNumber:       o.OrderNumber,
		ParentOrderId:     parentID,
		UserId:            o.UserID,
		StoreId:           o.StoreID,
		Status:            string(o.Status),
		OrderStatus:       string(o.Status),
		PaymentStatus:     string(o.PaymentStatus),
		OrderType:         string(o.OrderType),
		Subtotal:          o.Subtotal,
		TaxAmount:         o.TaxAmount,
		PlatformFee:       o.PlatformFee,
		ShippingFee:       o.ShippingFee,
		DiscountAmount:    o.DiscountAmount,
		TotalAmount:       o.TotalAmount,
		Currency:          o.Currency,
		ShippingAddress:   o.ShippingAddress,
		ShippingAddressId: shipAddrID,
		BillingAddressId:  billAddrID,
		Items:             protoItems,
		CreatedAt:         o.CreatedAt.Format(time.RFC3339),
		UpdatedAt:         o.UpdatedAt.Format(time.RFC3339),
		CanCancel:         model.CanCancel(o.Status),
		MerchantCanCancel: model.CanMerchantCancelOrder(o.Status, o.PaymentStatus),
	}
}

func (h *OrderGRPCHandler) GenerateInvoice(ctx context.Context, req *orderpb.GenerateInvoiceRequest) (*orderpb.InvoiceResponse, error) {
	if req == nil || req.GetOrderId() == "" {
		return nil, status.Error(codes.InvalidArgument, "order_id is required")
	}
	if h.invoiceSvc == nil {
		return nil, status.Error(codes.Unimplemented, "invoice service is not configured")
	}

	inv, err := h.invoiceSvc.GenerateInvoice(ctx, req.GetOrderId())
	if err != nil {
		return nil, appErrors.ToGRPC(err)
	}
	return &orderpb.InvoiceResponse{
		Invoice: mapModelToProtoInvoice(inv),
	}, nil
}

func (h *OrderGRPCHandler) GenerateInvoicePDF(ctx context.Context, req *orderpb.GenerateInvoicePDFRequest) (*orderpb.InvoiceResponse, error) {
	if req == nil || req.GetOrderId() == "" {
		return nil, status.Error(codes.InvalidArgument, "order_id is required")
	}
	if h.invoiceSvc == nil {
		return nil, status.Error(codes.Unimplemented, "invoice service is not configured")
	}

	inv, err := h.invoiceSvc.GenerateInvoicePDF(ctx, req.GetOrderId())
	if err != nil {
		return nil, appErrors.ToGRPC(err)
	}
	return &orderpb.InvoiceResponse{
		Invoice: mapModelToProtoInvoice(inv),
	}, nil
}

func (h *OrderGRPCHandler) GetInvoiceByOrderID(ctx context.Context, req *orderpb.GetInvoiceByOrderIDRequest) (*orderpb.InvoiceResponse, error) {
	if req == nil || req.GetOrderId() == "" {
		return nil, status.Error(codes.InvalidArgument, "order_id is required")
	}
	if h.invoiceSvc == nil {
		return nil, status.Error(codes.Unimplemented, "invoice service is not configured")
	}

	inv, err := h.invoiceSvc.GetInvoiceByOrderID(ctx, req.GetOrderId())
	if err != nil {
		return nil, appErrors.ToGRPC(err)
	}
	return &orderpb.InvoiceResponse{
		Invoice: mapModelToProtoInvoice(inv),
	}, nil
}

func (h *OrderGRPCHandler) GetInvoice(ctx context.Context, req *orderpb.GetInvoiceRequest) (*orderpb.InvoiceResponse, error) {
	if req == nil || req.GetId() == "" {
		return nil, status.Error(codes.InvalidArgument, "invoice id is required")
	}
	if h.invoiceSvc == nil {
		return nil, status.Error(codes.Unimplemented, "invoice service is not configured")
	}

	inv, err := h.invoiceSvc.GetInvoiceByID(ctx, req.GetId())
	if err != nil {
		return nil, appErrors.ToGRPC(err)
	}
	return &orderpb.InvoiceResponse{
		Invoice: mapModelToProtoInvoice(inv),
	}, nil
}

func mapModelToProtoInvoice(inv *model.Invoice) *orderpb.Invoice {
	if inv == nil {
		return nil
	}

	items := make([]*orderpb.InvoiceItem, len(inv.Items))
	for i, it := range inv.Items {
		items[i] = &orderpb.InvoiceItem{
			Id:             it.ID,
			InvoiceId:      it.InvoiceID,
			OrderItemId:    it.OrderItemID,
			ProductId:      it.ProductID,
			VariantId:      it.VariantID,
			Sku:            it.SKU,
			ProductName:    it.ProductName,
			Quantity:       int32(it.Quantity),
			UnitPrice:      it.UnitPrice,
			TaxAmount:      it.TaxAmount,
			DiscountAmount: it.DiscountAmount,
			TotalPrice:     it.TotalPrice,
		}
	}

	paidAt := ""
	if inv.PaidAt != nil {
		paidAt = inv.PaidAt.Format(time.RFC3339)
	}

	return &orderpb.Invoice{
		Id:                   inv.ID,
		InvoiceNumber:        inv.InvoiceNumber,
		OrderId:              inv.OrderID,
		OrderNumber:          inv.OrderNumber,
		UserId:               inv.UserID,
		StoreId:              inv.StoreID,
		CustomerName:         inv.CustomerName,
		CustomerEmail:        inv.CustomerEmail,
		CustomerPhone:        inv.CustomerPhone,
		BillingAddress:       inv.BillingAddress,
		ShippingAddress:      inv.ShippingAddress,
		SellerName:           inv.SellerName,
		SellerEmail:          inv.SellerEmail,
		SellerPhone:          inv.SellerPhone,
		SellerAddress:        inv.SellerAddress,
		SellerGstin:          inv.SellerGSTIN,
		Subtotal:             inv.Subtotal,
		TaxAmount:            inv.TaxAmount,
		DiscountAmount:       inv.DiscountAmount,
		ShippingFee:          inv.ShippingFee,
		PlatformFee:          inv.PlatformFee,
		TotalAmount:          inv.TotalAmount,
		Currency:             inv.Currency,
		PaymentId:            inv.PaymentID,
		PaymentMethod:        inv.PaymentMethod,
		PaymentStatus:        inv.PaymentStatus,
		TransactionReference: inv.TransactionReference,
		PaidAt:               paidAt,
		Status:               string(inv.Status),
		IsInvoiceGenerated:   inv.IsInvoiceGenerated,
		PdfUrl:               inv.PDFURL,
		IssuedAt:             inv.IssuedAt.Format(time.RFC3339),
		Items:                items,
		CreatedAt:            inv.CreatedAt.Format(time.RFC3339),
		UpdatedAt:            inv.UpdatedAt.Format(time.RFC3339),
	}
}
