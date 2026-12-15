package handler

import (
	"context"
	"log/slog"
	"time"

	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	"github.com/marees-godev/GoCart-Server/pkg/grpcclient"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ProductGRPCHandler struct {
	productpb.UnimplementedProductServiceServer
	productService service.ProductService
	logger         *slog.Logger
}

func NewProductGRPCHandler(productService service.ProductService, log ...*slog.Logger) *ProductGRPCHandler {
	var l *slog.Logger
	if len(log) > 0 {
		l = log[0]
	}
	return &ProductGRPCHandler{
		productService: productService,
		logger:         l,
	}
}

func (h *ProductGRPCHandler) CreateProduct(ctx context.Context, req *productpb.CreateProductRequest) (*productpb.CreateProductResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	name := req.Name
	if name == "" && req.Productname != "" {
		name = req.Productname
	}

	variants := make([]dto.CreateVariantRequest, 0, len(req.Variants))
	for _, v := range req.Variants {
		variants = append(variants, dto.CreateVariantRequest{
			SKU:            v.Sku,
			Name:           v.Name,
			Price:          v.Price,
			MRP:            v.Mrp,
			Stock:          int(v.Stock),
			AttributesJSON: v.AttributesJson,
		})
	}

	createReq := dto.CreateProductRequest{
		StoreID:             req.StoreId,
		CategoryID:          req.CategoryId,
		SKU:                 req.Sku,
		Name:                name,
		Description:         req.Description,
		Price:               req.Price,
		MRP:                 req.Mrp,
		Tax:                 req.Tax,
		Weight:              req.GetWeight(),
		WeightUnit:          req.GetWeightUnit(),
		Brand:               req.GetBrand(),
		Status:              req.Status,
		ImageURL:            req.ImageUrl,
		IsExchangeEligible:  req.IsExchangeEligible,
		MaxExchangeDiscount: req.MaxExchangeDiscount,
		Images:              req.Images,
		Variants:            variants,
	}

	prod, err := h.productService.CreateProduct(ctx, createReq)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("CreateProduct failed", "error", err)
		}
		return nil, grpcclient.ToGRPCError(err)
	}

	if h.logger != nil {
		h.logger.Info("CreateProduct RPC succeeded", "id", prod.ID)
	}

	return &productpb.CreateProductResponse{
		Product: dto.ToProductPB(prod),
	}, nil
}

func (h *ProductGRPCHandler) GetProduct(ctx context.Context, req *productpb.GetProductRequest) (*productpb.GetProductResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	prod, err := h.productService.GetProduct(ctx, req.Id)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("GetProduct failed", "error", err)
		}
		return nil, grpcclient.ToGRPCError(err)
	}

	return &productpb.GetProductResponse{
		Product: dto.ToProductPB(prod),
	}, nil
}

func mapProtoAttributes(attrs []*productpb.ProductAttributeFilter) ([]dto.AttributeFilter, error) {
	if len(attrs) == 0 {
		return nil, nil
	}
	out := make([]dto.AttributeFilter, 0, len(attrs))
	for _, attr := range attrs {
		if attr == nil {
			return nil, status.Error(codes.InvalidArgument, "attribute filter cannot be nil")
		}
		out = append(out, dto.AttributeFilter{
			Key:   attr.GetKey(),
			Value: attr.GetValue(),
		})
	}
	return out, nil
}

func (h *ProductGRPCHandler) ListProducts(ctx context.Context, req *productpb.ListProductsRequest) (*productpb.ListProductsResponse, error) {
	if req == nil {
		req = &productpb.ListProductsRequest{}
	}

	attrs, err := mapProtoAttributes(req.Attributes)
	if err != nil {
		return nil, err
	}

	listReq := dto.ListProductsRequest{
		Limit:              req.Limit,
		Offset:             req.Offset,
		CategoryID:         req.CategoryId,
		StoreID:            req.StoreId,
		Status:             req.Status,
		Brand:              req.Brand,
		MinPrice:           req.MinPrice,
		MaxPrice:           req.MaxPrice,
		MinRating:          req.MinRating,
		MinDiscount:        req.MinDiscount,
		Availability:       req.Availability,
		IsExchangeEligible: req.IsExchangeEligible,
		Attributes:         attrs,
		SortBy:             req.SortBy,
		SortOrder:          req.SortOrder,
	}

	res, err := h.productService.ListProductsWithFacets(ctx, listReq)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("ListProducts failed", "error", err)
		}
		return nil, grpcclient.ToGRPCError(err)
	}

	return &productpb.ListProductsResponse{
		Products: dto.ToProductListPB(res.Products),
		Total:    res.Total,
		Facets:   dto.ToProductSearchFacetsPB(res.Facets),
	}, nil
}

func (h *ProductGRPCHandler) SearchProducts(ctx context.Context, req *productpb.SearchProductsRequest) (*productpb.SearchProductsResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	attrs, err := mapProtoAttributes(req.Attributes)
	if err != nil {
		return nil, err
	}

	searchReq := dto.SearchProductsRequest{
		Query:              req.GetQuery(),
		Limit:              req.GetLimit(),
		Offset:             req.GetOffset(),
		CategoryID:         req.GetCategoryId(),
		StoreID:            req.GetStoreId(),
		Brand:              req.Brand,
		MinPrice:           req.MinPrice,
		MaxPrice:           req.MaxPrice,
		MinRating:          req.MinRating,
		MinDiscount:        req.MinDiscount,
		Availability:       req.Availability,
		Status:             req.Status,
		IsExchangeEligible: req.IsExchangeEligible,
		Attributes:         attrs,
		SortBy:             req.SortBy,
		SortOrder:          req.SortOrder,
	}

	res, err := h.productService.SearchProductsWithFacets(ctx, searchReq)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("SearchProducts failed", "error", err, "query", req.GetQuery())
		}
		return nil, grpcclient.ToGRPCError(err)
	}

	return &productpb.SearchProductsResponse{
		Products: dto.ToProductListPB(res.Products),
		Total:    res.Total,
		Facets:   dto.ToProductSearchFacetsPB(res.Facets),
	}, nil
}

func (h *ProductGRPCHandler) UpdateProduct(ctx context.Context, req *productpb.UpdateProductRequest) (*productpb.UpdateProductResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	updateReq := dto.UpdateProductRequest{
		ID:         req.Id,
		CategoryID: req.CategoryId,
		Images:     req.Images,
	}

	if req.Name != nil {
		updateReq.Name = req.Name
	} else if req.Productname != nil {
		updateReq.Name = req.Productname
	}

	if req.Description != nil {
		updateReq.Description = req.Description
	}
	if req.Price != nil {
		updateReq.Price = req.Price
	}
	if req.Mrp != nil {
		updateReq.MRP = req.Mrp
	}
	if req.Tax != nil {
		updateReq.Tax = req.Tax
	}
	if req.Weight != nil {
		updateReq.Weight = req.Weight
	}
	if req.WeightUnit != nil {
		updateReq.WeightUnit = req.WeightUnit
	}
	if req.Brand != nil {
		updateReq.Brand = req.Brand
	}
	if req.Status != nil {
		updateReq.Status = req.Status
	}
	if req.ImageUrl != nil {
		updateReq.ImageURL = req.ImageUrl
	}
	if req.IsExchangeEligible != nil {
		updateReq.IsExchangeEligible = req.IsExchangeEligible
	}
	if req.MaxExchangeDiscount != nil {
		updateReq.MaxExchangeDiscount = req.MaxExchangeDiscount
	}

	if len(req.Variants) > 0 {
		updateReq.Variants = make([]dto.UpdateVariantRequest, 0, len(req.Variants))
		for _, v := range req.Variants {
			updateReq.Variants = append(updateReq.Variants, dto.UpdateVariantRequest{
				ID:             v.Id,
				SKU:            v.Sku,
				Name:           v.Name,
				Price:          v.Price,
				MRP:            v.Mrp,
				Stock:          int(v.Stock),
				AttributesJSON: v.AttributesJson,
				Status:         v.Status,
			})
		}
	}

	prod, err := h.productService.UpdateProduct(ctx, updateReq)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("UpdateProduct failed", "error", err)
		}
		return nil, grpcclient.ToGRPCError(err)
	}

	if h.logger != nil {
		h.logger.Info("UpdateProduct RPC succeeded", "id", prod.ID)
	}

	return &productpb.UpdateProductResponse{
		Product: dto.ToProductPB(prod),
	}, nil
}

func (h *ProductGRPCHandler) DeleteProduct(ctx context.Context, req *productpb.DeleteProductRequest) (*productpb.DeleteProductResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	if err := h.productService.DeleteProduct(ctx, req.Id); err != nil {
		if h.logger != nil {
			h.logger.Error("DeleteProduct failed", "error", err)
		}
		return nil, grpcclient.ToGRPCError(err)
	}

	if h.logger != nil {
		h.logger.Info("DeleteProduct RPC succeeded", "id", req.Id)
	}

	return &productpb.DeleteProductResponse{
		Success: true,
		Message: "Product deleted successfully",
	}, nil
}

func (h *ProductGRPCHandler) DeleteProductVariant(ctx context.Context, req *productpb.DeleteProductVariantRequest) (*productpb.DeleteProductVariantResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	if err := h.productService.DeleteProductVariant(ctx, req.ProductId, req.Id); err != nil {
		if h.logger != nil {
			h.logger.Error("DeleteProductVariant failed", "error", err)
		}
		return nil, grpcclient.ToGRPCError(err)
	}

	if h.logger != nil {
		h.logger.Info("DeleteProductVariant RPC succeeded", "product_id", req.ProductId, "variant_id", req.Id)
	}

	return &productpb.DeleteProductVariantResponse{
		Success: true,
		Message: "Product variant deleted successfully",
	}, nil
}

func (h *ProductGRPCHandler) ListRecentSearches(ctx context.Context, req *productpb.ListRecentSearchesRequest) (*productpb.ListRecentSearchesResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	items, err := h.productService.ListRecentSearches(ctx, req.GetUserId(), req.GetSessionId(), int(req.GetLimit()))
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}
	pbItems := make([]*productpb.RecentSearch, 0, len(items))
	for _, it := range items {
		pbItems = append(pbItems, &productpb.RecentSearch{
			Id:          it.ID,
			SearchQuery: it.SearchQuery,
			SearchedAt:  it.SearchedAt.UTC().Format(time.RFC3339),
		})
	}
	return &productpb.ListRecentSearchesResponse{RecentSearches: pbItems}, nil
}

func (h *ProductGRPCHandler) RecordRecentSearch(ctx context.Context, req *productpb.RecordRecentSearchRequest) (*productpb.RecordRecentSearchResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	item, err := h.productService.RecordRecentSearch(ctx, req.GetUserId(), req.GetSessionId(), req.GetSearchQuery())
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}
	return &productpb.RecordRecentSearchResponse{
		RecentSearch: &productpb.RecentSearch{
			Id:          item.ID,
			SearchQuery: item.SearchQuery,
			SearchedAt:  item.SearchedAt.UTC().Format(time.RFC3339),
		},
	}, nil
}

func (h *ProductGRPCHandler) DeleteRecentSearch(ctx context.Context, req *productpb.DeleteRecentSearchRequest) (*productpb.DeleteRecentSearchResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	result, err := h.productService.DeleteRecentSearch(ctx, req.GetId(), req.GetUserId(), req.GetSessionId())
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}
	return &productpb.DeleteRecentSearchResponse{
		Success: result,
	}, nil
}

func (h *ProductGRPCHandler) ClearRecentSearches(ctx context.Context, req *productpb.ClearRecentSearchesRequest) (*productpb.ClearRecentSearchesResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if err := h.productService.ClearRecentSearches(ctx, req.GetUserId(), req.GetSessionId()); err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}
	return &productpb.ClearRecentSearchesResponse{
		Success: true,
	}, nil
}

func (h *ProductGRPCHandler) ReportProduct(ctx context.Context, req *productpb.ReportProductRequest) (*productpb.ReportProductResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	desc := ""
	if req.Description != nil {
		desc = *req.Description
	}

	reportReq := dto.ReportProductRequest{
		ProductID:   req.ProductId,
		ReporterID:  req.ReporterId,
		Reason:      req.Reason,
		Description: desc,
	}

	rep, err := h.productService.ReportProduct(ctx, reportReq)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("ReportProduct failed", "error", err)
		}
		return nil, grpcclient.ToGRPCError(err)
	}

	if h.logger != nil {
		h.logger.Info("ReportProduct RPC succeeded", "report_id", rep.ID, "product_id", rep.ProductID)
	}

	return &productpb.ReportProductResponse{
		Success: true,
		Message: "Product reported successfully",
		Report:  dto.ToProductReportPB(rep),
	}, nil
}

func (h *ProductGRPCHandler) ListProductReports(ctx context.Context, req *productpb.ListProductReportsRequest) (*productpb.ListProductReportsResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	prodID := ""
	if req.ProductId != nil {
		prodID = *req.ProductId
	}

	st := ""
	if req.Status != nil {
		st = *req.Status
	}

	reports, total, err := h.productService.ListProductReports(ctx, dto.ListProductReportsRequest{
		ProductID: prodID,
		Limit:     req.Limit,
		Offset:    req.Offset,
		Status:    st,
	})
	if err != nil {
		if h.logger != nil {
			h.logger.Error("ListProductReports failed", "error", err)
		}
		return nil, grpcclient.ToGRPCError(err)
	}

	return &productpb.ListProductReportsResponse{
		Reports: dto.ToProductReportListPB(reports),
		Total:   total,
	}, nil
}

func (h *ProductGRPCHandler) UpdateProductReportStatus(ctx context.Context, req *productpb.UpdateProductReportStatusRequest) (*productpb.UpdateProductReportStatusResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	rep, err := h.productService.UpdateProductReportStatus(ctx, dto.UpdateProductReportStatusRequest{
		ID:     req.Id,
		Status: req.Status,
	})
	if err != nil {
		if h.logger != nil {
			h.logger.Error("UpdateProductReportStatus failed", "error", err)
		}
		return nil, grpcclient.ToGRPCError(err)
	}

	if h.logger != nil {
		h.logger.Info("UpdateProductReportStatus RPC succeeded", "report_id", rep.ID, "status", rep.Status)
	}

	return &productpb.UpdateProductReportStatusResponse{
		Report: dto.ToProductReportPB(rep),
	}, nil
}
