package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	categorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/category"
	merchantpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/merchant"
	notificationpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/notification"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/outbox"
	"github.com/marees-godev/GoCart-Server/pkg/storage"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/dto"
	productEvents "github.com/marees-godev/GoCart-Server/services/product-service/internal/events"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/repository"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type StoreClient interface {
	GetStore(ctx context.Context, in *storepb.GetStoreRequest, opts ...grpc.CallOption) (*storepb.GetStoreResponse, error)
	ListStores(ctx context.Context, in *storepb.ListStoresRequest, opts ...grpc.CallOption) (*storepb.ListStoresResponse, error)
}

type CategoryClient interface {
	GetCategory(ctx context.Context, in *categorypb.GetCategoryRequest, opts ...grpc.CallOption) (*categorypb.GetCategoryResponse, error)
	ListCategories(ctx context.Context, in *categorypb.ListCategoriesRequest, opts ...grpc.CallOption) (*categorypb.ListCategoriesResponse, error)
}

type MerchantClient interface {
	GetMerchant(ctx context.Context, in *merchantpb.GetMerchantRequest, opts ...grpc.CallOption) (*merchantpb.GetMerchantResponse, error)
}

type NotificationClient interface {
	SendNotification(ctx context.Context, in *notificationpb.SendNotificationRequest, opts ...grpc.CallOption) (*notificationpb.SendNotificationResponse, error)
}

type ProductService interface {
	CreateProduct(ctx context.Context, req dto.CreateProductRequest) (*model.Product, error)
	GetProduct(ctx context.Context, id string) (*model.Product, error)
	ListProducts(ctx context.Context, req dto.ListProductsRequest) ([]*model.Product, int32, error)
	ListProductsWithFacets(ctx context.Context, req dto.ListProductsRequest) (*model.ProductListResult, error)
	SearchProducts(ctx context.Context, req dto.SearchProductsRequest) ([]*model.Product, int32, error)
	SearchProductsWithFacets(ctx context.Context, req dto.SearchProductsRequest) (*model.ProductListResult, error)
	UpdateProduct(ctx context.Context, req dto.UpdateProductRequest) (*model.Product, error)
	DeleteProduct(ctx context.Context, id string) error
	DeleteProductVariant(ctx context.Context, productID, variantID string) error
	ListRecentSearches(ctx context.Context, userID, sessionID string, limit int) ([]*model.RecentSearch, error)
	RecordRecentSearch(ctx context.Context, userID, sessionID, query string) (*model.RecentSearch, error)
	DeleteRecentSearch(ctx context.Context, id, userID, sessionID string) (bool, error)
	ClearRecentSearches(ctx context.Context, userID, sessionID string) error
	ReportProduct(ctx context.Context, req dto.ReportProductRequest) (*model.ProductReport, error)
	ListProductReports(ctx context.Context, req dto.ListProductReportsRequest) ([]*model.ProductReport, int32, error)
	UpdateProductReportStatus(ctx context.Context, req dto.UpdateProductReportStatusRequest) (*model.ProductReport, error)
	SyncInventoryStock(ctx context.Context, productID string, variantID *string, availableQuantity int, lowStockThreshold int) error
}

type productService struct {
	repo           repository.ProductRepository
	storeClient    StoreClient
	categoryClient CategoryClient
	merchantClient MerchantClient
	notifClient    NotificationClient
	uploader       storage.Uploader
	stateValidator *model.StateTransitionValidator
	logger         *slog.Logger
}

func NewProductService(
	repo repository.ProductRepository,
	storeClient StoreClient,
	categoryClient CategoryClient,
	uploader storage.Uploader,
	log ...*slog.Logger,
) ProductService {
	return NewProductServiceWithClients(repo, storeClient, categoryClient, nil, uploader, log...)
}

func NewProductServiceWithClients(
	repo repository.ProductRepository,
	storeClient StoreClient,
	categoryClient CategoryClient,
	merchantClient MerchantClient,
	uploader storage.Uploader,
	log ...*slog.Logger,
) ProductService {
	return NewProductServiceWithAllClients(repo, storeClient, categoryClient, merchantClient, nil, uploader, log...)
}

func NewProductServiceWithAllClients(
	repo repository.ProductRepository,
	storeClient StoreClient,
	categoryClient CategoryClient,
	merchantClient MerchantClient,
	notifClient NotificationClient,
	uploader storage.Uploader,
	log ...*slog.Logger,
) ProductService {
	var l *slog.Logger
	if len(log) > 0 {
		l = log[0]
	}
	return &productService{
		repo:           repo,
		storeClient:    storeClient,
		categoryClient: categoryClient,
		merchantClient: merchantClient,
		notifClient:    notifClient,
		uploader:       uploader,
		stateValidator: model.NewStateTransitionValidator(),
		logger:         l,
	}
}

func (s *productService) checkPublishPrerequisites(ctx context.Context, storeID string, p *model.Product) error {
	if err := p.ValidateForPublishing(); err != nil {
		return err
	}

	var merchantID string
	if s.storeClient != nil {
		stResp, err := s.storeClient.GetStore(ctx, &storepb.GetStoreRequest{Id: storeID})
		if err != nil || stResp == nil || stResp.Store == nil {
			return appErrors.InvalidArgument("invalid or non-existent store_id")
		}
		appStatus := strings.ToUpper(strings.TrimSpace(stResp.Store.ApprovalStatus))
		if appStatus != "APPROVED" {
			return appErrors.Conflict(fmt.Sprintf("cannot publish product: store approval status must be APPROVED (current: '%s')", stResp.Store.ApprovalStatus))
		}
		merchantID = stResp.Store.MerchantId
	}

	if s.merchantClient != nil && merchantID != "" {
		mResp, err := s.merchantClient.GetMerchant(ctx, &merchantpb.GetMerchantRequest{Id: merchantID})
		if err != nil || mResp == nil || mResp.Merchant == nil {
			return appErrors.InvalidArgument("invalid or non-existent merchant for store")
		}
		mStatus := strings.ToUpper(strings.TrimSpace(mResp.Merchant.Status.String()))
		if mStatus != "ACTIVE" && mStatus != "APPROVED" {
			return appErrors.Conflict(fmt.Sprintf("cannot publish product: merchant status must be ACTIVE (current: '%s')", mResp.Merchant.Status.String()))
		}
	}

	return nil
}

func (s *productService) processImageDataURL(ctx context.Context, input string, folder string) (string, error) {
	if !strings.HasPrefix(input, "data:") {
		return input, nil
	}

	if s.uploader == nil {
		return "", appErrors.Internal(nil, "storage service is not configured or unavailable")
	}

	parts := strings.SplitN(input, ";base64,", 2)
	if len(parts) != 2 {
		return "", appErrors.BadRequest("invalid image data URL format")
	}
	header := parts[0]
	b64Data := parts[1]

	var contentType, ext string
	switch {
	case strings.Contains(header, "image/jpeg") || strings.Contains(header, "image/jpg"):
		contentType, ext = "image/jpeg", ".jpg"
	case strings.Contains(header, "image/png"):
		contentType, ext = "image/png", ".png"
	case strings.Contains(header, "image/webp"):
		contentType, ext = "image/webp", ".webp"
	case strings.Contains(header, "image/svg+xml"):
		contentType, ext = "image/svg+xml", ".svg"
	default:
		return "", appErrors.BadRequest("unsupported image type: only JPEG, PNG, WebP, and SVG are allowed")
	}

	decoded, err := base64.StdEncoding.DecodeString(b64Data)
	if err != nil {
		return "", appErrors.BadRequest("failed to decode base64 image data")
	}

	key := s.uploader.GenerateKey(folder, "product"+ext)
	uploadedURL, err := s.uploader.UploadBytes(ctx, key, decoded, contentType)
	if err != nil {
		return "", appErrors.Internal(err, "failed to upload image to storage")
	}

	return uploadedURL, nil
}

func (s *productService) CreateProduct(ctx context.Context, req dto.CreateProductRequest) (*model.Product, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	user, hasUser := auth.UserFromContext(ctx)
	if hasUser && user.Role == auth.RoleMerchant {
		if s.storeClient != nil {
			stResp, err := s.storeClient.GetStore(ctx, &storepb.GetStoreRequest{Id: req.StoreID})
			if err != nil || stResp == nil || stResp.Store == nil {
				return nil, appErrors.InvalidArgument("invalid or non-existent store_id")
			}
			if stResp.Store.MerchantId != user.UserID {
				return nil, appErrors.Forbidden("merchant does not own this store")
			}
		}
	}

	if s.categoryClient != nil {
		catResp, err := s.categoryClient.GetCategory(ctx, &categorypb.GetCategoryRequest{Id: req.CategoryID})
		if err != nil || catResp == nil || catResp.Category == nil || catResp.Category.Id == "" {
			return nil, appErrors.InvalidArgument("invalid or non-existent category_id")
		}
		if !catResp.Category.IsActive {
			return nil, appErrors.InvalidArgument("referenced category is inactive")
		}
	}

	existing, err := s.repo.GetProductBySKU(ctx, req.StoreID, req.SKU)
	if err == nil && existing != nil {
		return nil, appErrors.AlreadyExists("SKU already exists in this store")
	}

	name := req.Name

	imgURL, err := s.processImageDataURL(ctx, req.ImageURL, "products")
	if err != nil {
		return nil, err
	}

	images := make([]model.ProductImage, 0, len(req.Images))
	for i, raw := range req.Images {
		u, err := s.processImageDataURL(ctx, raw, "products")
		if err != nil {
			return nil, err
		}
		images = append(images, model.ProductImage{
			URL:          u,
			IsPrimary:    i == 0,
			DisplayOrder: i,
		})
	}

	variants := make([]model.ProductVariant, 0, len(req.Variants))
	for _, v := range req.Variants {
		variants = append(variants, model.ProductVariant{
			SKU:            v.SKU,
			Name:           v.Name,
			Price:          v.Price,
			MRP:            v.MRP,
			Stock:          v.Stock,
			AttributesJSON: v.AttributesJSON,
			Status:         model.StatusInStock,
		})
	}

	if imgURL == "" && len(images) > 0 {
		imgURL = images[0].URL
	}

	prodStatus := model.ProductStatus(req.Status)
	if prodStatus == "" {
		prodStatus = model.StatusDraft
	}
	if !prodStatus.IsValid() {
		return nil, appErrors.BadRequest("invalid product status")
	}

	product := &model.Product{
		StoreID:             req.StoreID,
		CategoryID:          req.CategoryID,
		SKU:                 req.SKU,
		Name:                name,
		Description:         req.Description,
		Price:               req.Price,
		MRP:                 req.MRP,
		Tax:                 req.Tax,
		Currency:            "USD",
		Status:              prodStatus,
		ImageURL:            imgURL,
		AvgRating:           0.00,
		Brand:               req.Brand,
		Weight:              req.Weight,
		WeightUnit:          model.WeightUnit(req.WeightUnit),
		IsExchangeEligible:  req.IsExchangeEligible,
		MaxExchangeDiscount: req.MaxExchangeDiscount,
		Images:              images,
		Variants:            variants,
	}

	if prodStatus == model.StatusPublished {
		if err := s.checkPublishPrerequisites(ctx, req.StoreID, product); err != nil {
			return nil, err
		}
	}

	if err := s.repo.CreateProduct(ctx, product); err != nil {
		return nil, err
	}

	return product, nil
}

func (s *productService) GetProduct(ctx context.Context, id string) (*model.Product, error) {
	if id == "" {
		return nil, appErrors.InvalidArgument("product id is required")
	}
	p, err := s.repo.GetProductByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if isCustomerVisibleProduct(p) {
		s.enqueueActivityEvent(ctx, events.EventTypeProductViewed, p.ID, p.CategoryID)
	}
	return p, nil
}

func (s *productService) ListProducts(ctx context.Context, req dto.ListProductsRequest) ([]*model.Product, int32, error) {
	if err := req.Validate(); err != nil {
		return nil, 0, err
	}
	prods, total, err := s.repo.ListProducts(ctx, req)
	if err != nil {
		return nil, 0, err
	}
	if req.CategoryID != "" {
		s.enqueueActivityEvent(ctx, events.EventTypeCategoryViewed, "", req.CategoryID)
	}
	return prods, total, nil
}

func (s *productService) ListProductsWithFacets(ctx context.Context, req dto.ListProductsRequest) (*model.ProductListResult, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	res, err := s.repo.ListProductsWithFacets(ctx, req)
	if err != nil {
		return nil, err
	}
	if req.CategoryID != "" {
		s.enqueueActivityEvent(ctx, events.EventTypeCategoryViewed, "", req.CategoryID)
	}
	return res, nil
}

func isCustomerVisibleProduct(p *model.Product) bool {
	if p == nil || p.DeletedAt != nil {
		return false
	}
	switch p.Status {
	case model.StatusUnpublished, model.StatusSuspended, model.StatusDeleted, model.StatusDraft, model.StatusPendingReview:
		return false
	default:
		return true
	}
}

func emptySearchFacets() *model.ProductSearchFacets {
	return &model.ProductSearchFacets{
		Categories: []model.CategoryFacetCount{},
		Brands:     []model.BrandFacetCount{},
		Ratings: []model.RatingFacetCount{
			{MinRating: 4, Label: "4★ & Up", Count: 0},
			{MinRating: 3, Label: "3★ & Up", Count: 0},
			{MinRating: 2, Label: "2★ & Up", Count: 0},
			{MinRating: 1, Label: "1★ & Up", Count: 0},
		},
		Discounts: []model.DiscountFacetCount{
			{MinDiscount: 10, Label: "10% & Up", Count: 0},
			{MinDiscount: 20, Label: "20% & Up", Count: 0},
			{MinDiscount: 30, Label: "30% & Up", Count: 0},
			{MinDiscount: 50, Label: "50% & Up", Count: 0},
		},
		Attributes: []model.AttributeFacet{},
	}
}

func (s *productService) resolveSearchCategoryIDs(ctx context.Context, query string) []string {
	var matchingCategoryIDs []string
	if s.categoryClient == nil {
		return matchingCategoryIDs
	}

	const pageSize int32 = 100
	var offset int32
	queryLower := strings.ToLower(query)
	words := strings.Fields(queryLower)

	for {
		catResp, err := s.categoryClient.ListCategories(ctx, &categorypb.ListCategoriesRequest{
			Limit:  pageSize,
			Offset: offset,
		})
		if err != nil || catResp == nil || len(catResp.Categories) == 0 {
			break
		}

		for _, cat := range catResp.Categories {
			if cat == nil || !cat.IsActive {
				continue
			}
			catNameLower := strings.ToLower(cat.Name)
			matched := strings.Contains(catNameLower, queryLower) || strings.Contains(queryLower, catNameLower)
			if !matched {
				for _, w := range words {
					if len(w) >= 3 && strings.Contains(catNameLower, w) {
						matched = true
						break
					}
				}
			}
			if matched && cat.Id != "" {
				matchingCategoryIDs = append(matchingCategoryIDs, cat.Id)
			}
		}

		offset += int32(len(catResp.Categories))
		if int32(len(catResp.Categories)) < pageSize || (catResp.Total > 0 && offset >= catResp.Total) {
			break
		}
	}
	return matchingCategoryIDs
}

func (s *productService) SearchProducts(ctx context.Context, req dto.SearchProductsRequest) ([]*model.Product, int32, error) {
	res, err := s.searchProductsInternal(ctx, req, false)
	if err != nil {
		return nil, 0, err
	}
	return res.Products, res.Total, nil
}

func (s *productService) SearchProductsWithFacets(ctx context.Context, req dto.SearchProductsRequest) (*model.ProductListResult, error) {
	return s.searchProductsInternal(ctx, req, true)
}

func (s *productService) searchProductsInternal(ctx context.Context, req dto.SearchProductsRequest, includeFacets bool) (*model.ProductListResult, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	if req.CategoryID != "" && s.categoryClient != nil {
		catResp, err := s.categoryClient.GetCategory(ctx, &categorypb.GetCategoryRequest{Id: req.CategoryID})
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return nil, appErrors.InvalidArgument("invalid or non-existent category_id")
			}
			if s.logger != nil {
				s.logger.Warn("SearchProducts category lookup failed, proceeding with repository filter", "category_id", req.CategoryID, "error", err)
			}
		} else if catResp != nil && catResp.Category != nil && !catResp.Category.IsActive {
			res := &model.ProductListResult{Products: []*model.Product{}, Total: 0}
			if includeFacets {
				res.Facets = emptySearchFacets()
			}
			return res, nil
		}
	}

	if req.StoreID != "" && s.storeClient != nil {
		stResp, err := s.storeClient.GetStore(ctx, &storepb.GetStoreRequest{Id: req.StoreID})
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return nil, appErrors.InvalidArgument("invalid or non-existent store_id")
			}
			if s.logger != nil {
				s.logger.Warn("SearchProducts store lookup failed, proceeding with repository filter", "store_id", req.StoreID, "error", err)
			}
		} else if stResp != nil && stResp.Store != nil && strings.ToUpper(strings.TrimSpace(stResp.Store.ApprovalStatus)) != "APPROVED" {
			res := &model.ProductListResult{Products: []*model.Product{}, Total: 0}
			if includeFacets {
				res.Facets = emptySearchFacets()
			}
			return res, nil
		}
	}

	var matchingCategoryIDs []string
	if req.CategoryID == "" {
		matchingCategoryIDs = s.resolveSearchCategoryIDs(ctx, req.Query)
	}

	var result *model.ProductListResult
	if includeFacets {
		var err error
		result, err = s.repo.SearchProductsWithFacets(ctx, req, matchingCategoryIDs)
		if err != nil {
			return nil, err
		}
	} else {
		products, total, err := s.repo.SearchProducts(ctx, req, matchingCategoryIDs)
		if err != nil {
			return nil, err
		}
		result = &model.ProductListResult{Products: products, Total: total}
	}

	visible := make([]*model.Product, 0, len(result.Products))
	removed := int32(0)
	for _, p := range result.Products {
		if !isCustomerVisibleProduct(p) {
			removed++
			continue
		}
		visible = append(visible, p)
	}
	if removed > 0 {
		result.Total -= removed
		if result.Total < 0 {
			result.Total = 0
		}
	}
	result.Products = visible

	if s.logger != nil {
		s.logger.Debug("SearchProducts completed",
			"query", req.Query,
			"category_id", req.CategoryID,
			"store_id", req.StoreID,
			"has_brand", req.Brand != nil,
			"has_min_price", req.MinPrice != nil,
			"has_max_price", req.MaxPrice != nil,
			"has_min_rating", req.MinRating != nil,
			"has_min_discount", req.MinDiscount != nil,
			"has_availability", req.Availability != nil,
			"has_status", req.Status != nil,
			"has_exchange_eligible", req.IsExchangeEligible != nil,
			"attribute_filters", len(req.Attributes),
			"has_sort_by", req.SortBy != nil,
			"total", result.Total,
		)
	}

	searchedProductID := ""
	searchedCategoryID := req.CategoryID
	if len(result.Products) > 0 {
		searchedProductID = result.Products[0].ID
		if searchedCategoryID == "" {
			searchedCategoryID = result.Products[0].CategoryID
		}
	}
	if searchedCategoryID == "" && len(matchingCategoryIDs) > 0 {
		searchedCategoryID = matchingCategoryIDs[0]
	}
	s.enqueueActivityEvent(ctx, events.EventTypeProductSearched, searchedProductID, searchedCategoryID)

	return result, nil
}

func (s *productService) enqueueActivityEvent(ctx context.Context, eventType, productID, categoryID string) {
	if s.repo == nil {
		return
	}
	userCtx, ok := auth.UserFromContext(ctx)
	if !ok || userCtx == nil || userCtx.UserID == "" {
		return
	}
	userID := userCtx.UserID
	payload := events.CustomerActivityEvent{
		UserID:     userID,
		EventType:  eventType,
		ProductID:  productID,
		CategoryID: categoryID,
		Timestamp:  time.Now().UTC(),
	}
	aggID := productID
	if aggID == "" {
		aggID = categoryID
	}
	if aggID == "" {
		aggID = userID
	}
	env, err := events.NewEventEnvelopeWithAggregate(eventType, "product-service", aggID, payload)
	if err != nil {
		return
	}
	raw, err := env.Marshal()
	if err != nil {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.repo.EnqueueOutboxEvent(callCtx, &outbox.Event{
		AggregateType: "product_activity",
		AggregateID:   aggID,
		EventType:     eventType,
		Payload:       raw,
		Topic:         events.TopicCustomerActivity,
	}); err != nil && s.logger != nil {
		s.logger.Warn("failed to enqueue product activity outbox event", "event_type", eventType, "error", err)
	}
}

func (s *productService) UpdateProduct(ctx context.Context, req dto.UpdateProductRequest) (*model.Product, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	existing, err := s.repo.GetProductByID(ctx, req.ID)
	if err != nil {
		return nil, err
	}

	user, hasUser := auth.UserFromContext(ctx)
	if hasUser && (user.Role == auth.RoleMerchant || strings.EqualFold(user.Role, "MERCHANT")) {
		if s.storeClient != nil {
			stResp, err := s.storeClient.GetStore(ctx, &storepb.GetStoreRequest{Id: existing.StoreID})
			if err != nil || stResp == nil || stResp.Store == nil {
				return nil, appErrors.Forbidden("merchant does not own this store")
			}
			if stResp.Store.MerchantId != user.UserID {
				return nil, appErrors.Forbidden("merchant does not own this product's store")
			}
		}
		if existing.Status == model.StatusSuspended {
			return nil, appErrors.Forbidden("suspended products cannot be updated or modified")
		}
	}

	if req.CategoryID != nil && *req.CategoryID != existing.CategoryID {
		if s.categoryClient != nil {
			catResp, err := s.categoryClient.GetCategory(ctx, &categorypb.GetCategoryRequest{Id: *req.CategoryID})
			if err != nil || catResp == nil || catResp.Category == nil || catResp.Category.Id == "" {
				return nil, appErrors.InvalidArgument("invalid or non-existent category_id")
			}
			if !catResp.Category.IsActive {
				return nil, appErrors.InvalidArgument("referenced category is inactive")
			}
		}
		existing.CategoryID = *req.CategoryID
	}

	if req.Name != nil {
		existing.Name = *req.Name
	}
	if req.Description != nil {
		existing.Description = *req.Description
	}
	if req.Price != nil {
		existing.Price = *req.Price
	}
	if req.MRP != nil {
		existing.MRP = *req.MRP
	}
	if req.Tax != nil {
		existing.Tax = *req.Tax
	}
	if req.Weight != nil && req.WeightUnit != nil {
		existing.Weight = *req.Weight
		existing.WeightUnit = model.WeightUnit(*req.WeightUnit)
	} else if req.Weight != nil {
		existing.Weight = *req.Weight
	} else if req.WeightUnit != nil {
		targetUnit := model.WeightUnit(*req.WeightUnit)
		existing.Weight = model.ConvertWeight(existing.Weight, existing.WeightUnit, targetUnit)
		existing.WeightUnit = targetUnit
	}
	if req.Brand != nil {
		existing.Brand = *req.Brand
	}

	if req.Status != nil {
		targetStatus := model.ProductStatus(*req.Status)
		if !targetStatus.IsValid() {
			return nil, appErrors.BadRequest("invalid product status")
		}
		if err := s.stateValidator.Validate(existing.Status, targetStatus); err != nil {
			return nil, err
		}
		existing.Status = targetStatus
	}

	if req.ImageURL != nil {
		u, err := s.processImageDataURL(ctx, *req.ImageURL, "products")
		if err != nil {
			return nil, err
		}
		existing.ImageURL = u
	}

	if req.IsExchangeEligible != nil {
		existing.IsExchangeEligible = *req.IsExchangeEligible
	}
	if req.MaxExchangeDiscount != nil {
		existing.MaxExchangeDiscount = *req.MaxExchangeDiscount
	}

	if len(req.Images) > 0 {
		newImages := make([]model.ProductImage, 0, len(req.Images))
		for i, raw := range req.Images {
			u, err := s.processImageDataURL(ctx, raw, "products")
			if err != nil {
				return nil, err
			}
			newImages = append(newImages, model.ProductImage{
				ProductID:    existing.ID,
				URL:          u,
				IsPrimary:    i == 0,
				DisplayOrder: i,
			})
		}
		existing.Images = newImages
		if req.ImageURL == nil && len(newImages) > 0 {
			existing.ImageURL = newImages[0].URL
		}
	}

	if len(req.Variants) > 0 {
		newVariants := make([]model.ProductVariant, 0, len(req.Variants))
		for _, v := range req.Variants {
			vStatus := model.ProductStatus(v.Status)
			if vStatus == "" {
				vStatus = model.StatusInStock
			}
			newVariants = append(newVariants, model.ProductVariant{
				ID:             v.ID,
				ProductID:      existing.ID,
				SKU:            v.SKU,
				Name:           v.Name,
				Price:          v.Price,
				MRP:            v.MRP,
				Stock:          v.Stock,
				AttributesJSON: v.AttributesJSON,
				Status:         vStatus,
			})
		}
		existing.Variants = newVariants
	}

	if existing.Status == model.StatusPublished {
		if err := s.checkPublishPrerequisites(ctx, existing.StoreID, existing); err != nil {
			return nil, err
		}
	}

	isModerationUpdate := req.Status != nil && shouldSyncProductReportsOnUpdate(existing.Status, hasUser, user)
	if isModerationUpdate {
		if err := s.repo.UpdateProductWithReportSync(ctx, existing); err != nil {
			return nil, err
		}
		s.notifyMerchantModerationAction(ctx, existing, existing.Status)
	} else {
		if err := s.repo.UpdateProduct(ctx, existing); err != nil {
			return nil, err
		}
	}

	return existing, nil
}

func (s *productService) notifyMerchantModerationAction(ctx context.Context, prod *model.Product, newStatus model.ProductStatus) {
	if s.notifClient == nil || s.storeClient == nil || prod == nil || prod.StoreID == "" {
		return
	}

	var subject, content, eventType string
	switch newStatus {
	case model.StatusSuspended:
		subject = fmt.Sprintf("Product Suspended: %s", prod.Name)
		content = fmt.Sprintf("Your product %q has been suspended following a moderation review and can no longer be modified. Please contact support if you believe this is an error.", prod.Name)
		eventType = events.EventTypeProductUpdated
	case model.StatusUnpublished:
		subject = fmt.Sprintf("Product Unpublished: %s", prod.Name)
		content = fmt.Sprintf("Your product %q has been unpublished following a moderation review. Please review the product details and update its status once resolved.", prod.Name)
		eventType = events.EventTypeProductUpdated
	case model.StatusDeleted:
		subject = fmt.Sprintf("Product Deleted: %s", prod.Name)
		content = fmt.Sprintf("Your product %q has been deleted following a moderation review and is no longer visible to users.", prod.Name)
		eventType = events.EventTypeProductDeleted
	default:
		return
	}

	stResp, err := s.storeClient.GetStore(ctx, &storepb.GetStoreRequest{Id: prod.StoreID})
	if err != nil || stResp == nil || stResp.Store == nil || stResp.Store.MerchantId == "" {
		return
	}
	merchantID := stResp.Store.MerchantId

	go func() {
		nCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_, notifErr := s.notifClient.SendNotification(nCtx, &notificationpb.SendNotificationRequest{
			UserId:    merchantID,
			Channel:   "IN_APP",
			Subject:   subject,
			Content:   content,
			EventType: eventType,
			Recipient: merchantID,
		})
		if notifErr != nil && s.logger != nil {
			s.logger.WarnContext(nCtx, "failed to notify merchant of product moderation action", "product_id", prod.ID, "merchant_id", merchantID, "status", newStatus, "error", notifErr)
		}
	}()
}

func shouldSyncProductReportsOnUpdate(targetStatus model.ProductStatus, hasUser bool, user *auth.UserContext) bool {
	switch targetStatus {
	case model.StatusSuspended:
		if !hasUser || user == nil {
			return true
		}
		return strings.EqualFold(user.Role, auth.RoleAdmin) || strings.EqualFold(user.Role, "ADMIN")
	case model.StatusUnpublished, model.StatusDeleted:
		return hasUser && user != nil && (strings.EqualFold(user.Role, auth.RoleAdmin) || strings.EqualFold(user.Role, "ADMIN"))
	default:
		return false
	}
}

func (s *productService) DeleteProduct(ctx context.Context, id string) error {
	if id == "" {
		return appErrors.InvalidArgument("product id is required")
	}

	existing, err := s.repo.GetProductByID(ctx, id)
	if err != nil {
		return err
	}

	user, hasUser := auth.UserFromContext(ctx)
	if hasUser && (user.Role == auth.RoleMerchant || strings.EqualFold(user.Role, "MERCHANT")) {
		if s.storeClient != nil {
			stResp, err := s.storeClient.GetStore(ctx, &storepb.GetStoreRequest{Id: existing.StoreID})
			if err != nil || stResp == nil || stResp.Store == nil {
				return appErrors.Forbidden("merchant does not own this store")
			}
			if stResp.Store.MerchantId != user.UserID {
				return appErrors.Forbidden("merchant does not own this product's store")
			}

		}
		if existing.Status == model.StatusSuspended {
			return appErrors.Forbidden("suspended products cannot be deleted or modified")
		}
	}

	if hasUser && (strings.EqualFold(user.Role, auth.RoleAdmin) || strings.EqualFold(user.Role, "ADMIN")) {
		if err := s.repo.DeleteProductWithReportSync(ctx, id); err != nil {
			return err
		}
		s.notifyMerchantModerationAction(ctx, existing, model.StatusDeleted)
		return nil
	}

	return s.repo.DeleteProduct(ctx, id)
}

func (s *productService) DeleteProductVariant(ctx context.Context, productID, variantID string) error {
	if productID == "" {
		return appErrors.InvalidArgument("product id is required")
	}
	if variantID == "" {
		return appErrors.InvalidArgument("variant id is required")
	}

	existing, err := s.repo.GetProductByID(ctx, productID)
	if err != nil {
		return err
	}

	user, hasUser := auth.UserFromContext(ctx)
	if hasUser && (user.Role == auth.RoleMerchant || strings.EqualFold(user.Role, "MERCHANT")) {
		if s.storeClient != nil {
			stResp, err := s.storeClient.GetStore(ctx, &storepb.GetStoreRequest{Id: existing.StoreID})
			if err != nil || stResp == nil || stResp.Store == nil {
				return appErrors.Forbidden("merchant does not own this store")
			}
			if stResp.Store.MerchantId != user.UserID {
				return appErrors.Forbidden("merchant does not own this product's store")
			}
		}
		if existing.Status == model.StatusSuspended {
			return appErrors.Forbidden("suspended products cannot be updated or modified")
		}
	}

	return s.repo.DeleteProductVariant(ctx, productID, variantID)
}

func (s *productService) ListRecentSearches(ctx context.Context, userID, sessionID string, limit int) ([]*model.RecentSearch, error) {
	uid := strings.TrimSpace(userID)
	sid := strings.TrimSpace(sessionID)

	if uid != "" {
		if _, err := uuid.Parse(uid); err != nil {
			return nil, appErrors.BadRequest("invalid user_id format")
		}
	} else if sid == "" {
		return nil, appErrors.Unauthorized("user authentication or session_id is required")
	}

	if limit <= 0 {
		limit = 10
	} else if limit > 15 {
		limit = 15
	}
	return s.repo.ListRecentSearches(ctx, uid, sid, limit)
}

func (s *productService) RecordRecentSearch(ctx context.Context, userID, sessionID, query string) (*model.RecentSearch, error) {
	uid := strings.TrimSpace(userID)
	sid := strings.TrimSpace(sessionID)

	if uid != "" {
		if _, err := uuid.Parse(uid); err != nil {
			return nil, appErrors.BadRequest("invalid user_id format")
		}
		sid = ""
	} else if sid == "" {
		return nil, appErrors.Unauthorized("user authentication or session_id is required")
	}

	normalized := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(query))), " ")
	if normalized == "" {
		return nil, appErrors.BadRequest("search_query cannot be empty")
	}

	return s.repo.RecordRecentSearch(ctx, uid, sid, normalized)
}

func (s *productService) DeleteRecentSearch(ctx context.Context, id, userID, sessionID string) (bool, error) {
	uid := strings.TrimSpace(userID)
	sid := strings.TrimSpace(sessionID)

	if uid != "" {
		if _, err := uuid.Parse(uid); err != nil {
			return false, appErrors.BadRequest("invalid user_id format")
		}
		sid = ""
	} else if sid == "" {
		return false, appErrors.Unauthorized("user authentication or session_id is required")
	}

	cleanID := strings.TrimSpace(id)
	if _, err := uuid.Parse(cleanID); err != nil {
		return false, appErrors.BadRequest("invalid recent search id format")
	}

	return s.repo.DeleteRecentSearch(ctx, cleanID, uid, sid)
}

func (s *productService) ClearRecentSearches(ctx context.Context, userID, sessionID string) error {
	uid := strings.TrimSpace(userID)
	sid := strings.TrimSpace(sessionID)

	if uid != "" {
		if _, err := uuid.Parse(uid); err != nil {
			return appErrors.BadRequest("invalid user_id format")
		}
		sid = ""
	} else if sid == "" {
		return appErrors.Unauthorized("user authentication or session_id is required")
	}

	return s.repo.ClearRecentSearches(ctx, uid, sid)
}

func (s *productService) ReportProduct(ctx context.Context, req dto.ReportProductRequest) (*model.ProductReport, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	normalizedReason, err := model.NormalizeReportReason(req.Reason)
	if err != nil {
		return nil, err
	}

	prod, err := s.repo.GetProductByID(ctx, req.ProductID)
	if err != nil {
		return nil, err
	}
	if prod == nil {
		return nil, appErrors.NotFound("product not found")
	}

	if prod.DeletedAt != nil || prod.Status == model.StatusDeleted {
		return nil, appErrors.BadRequest("cannot report a deleted product")
	}
	if prod.Status == model.StatusDraft {
		return nil, appErrors.BadRequest("cannot report an unpublished draft product")
	}

	existing, err := s.repo.GetProductReportByUserAndProduct(ctx, req.ProductID, req.ReporterID)
	if err == nil && existing != nil {
		return nil, appErrors.Conflict("you have already reported this product")
	}

	now := time.Now().UTC()
	report := &model.ProductReport{
		ID:          uuid.New().String(),
		ProductID:   req.ProductID,
		ReporterID:  req.ReporterID,
		Reason:      normalizedReason,
		Description: req.Description,
		Status:      model.ReportStatusPending,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	var merchantID string
	if s.storeClient != nil && prod.StoreID != "" {
		stResp, err := s.storeClient.GetStore(ctx, &storepb.GetStoreRequest{Id: prod.StoreID})
		if err == nil && stResp != nil && stResp.Store != nil {
			merchantID = stResp.Store.MerchantId
		}
	}

	var outboxEvts []*outbox.Event
	outboxEvt, err := productEvents.BuildProductReportedOutboxEvent(report, prod, merchantID)
	if err != nil {
		if s.logger != nil {
			s.logger.ErrorContext(ctx, "failed to build ProductReported outbox event", "error", err, "product_id", prod.ID)
		}
		return nil, appErrors.Internal(err, "failed to build product report notification event")
	}
	if outboxEvt != nil {
		outboxEvts = append(outboxEvts, outboxEvt)
	}

	if err := s.repo.CreateProductReport(ctx, report, outboxEvts...); err != nil {
		return nil, err
	}

	if s.notifClient != nil {
		go func() {
			nCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if merchantID != "" {
				_, notifErr := s.notifClient.SendNotification(nCtx, &notificationpb.SendNotificationRequest{
					UserId:    merchantID,
					Channel:   "IN_APP",
					Subject:   fmt.Sprintf("Product Reported: %s", prod.Name),
					Content:   fmt.Sprintf("Your product %q was reported for %s. Details: %s", prod.Name, report.Reason, report.Description),
					EventType: events.EventTypeProductReported,
					Recipient: merchantID,
				})
				if notifErr != nil && s.logger != nil {
					s.logger.WarnContext(nCtx, "failed to notify merchant of product report", "product_id", prod.ID, "merchant_id", merchantID, "error", notifErr)
				}
			}

			if req.ReporterID != "" {
				_, notifErr := s.notifClient.SendNotification(nCtx, &notificationpb.SendNotificationRequest{
					UserId:    req.ReporterID,
					Channel:   "IN_APP",
					Subject:   fmt.Sprintf("Report Received: %s", prod.Name),
					Content:   fmt.Sprintf("Thank you for your report regarding %q. Our moderation team will review it.", prod.Name),
					EventType: events.EventTypeProductReported,
					Recipient: req.ReporterID,
				})
				if notifErr != nil && s.logger != nil {
					s.logger.WarnContext(nCtx, "failed to send report confirmation notification to reporter", "product_id", prod.ID, "reporter_id", req.ReporterID, "error", notifErr)
				}
			}
		}()
	}

	return report, nil
}

func (s *productService) ListProductReports(ctx context.Context, req dto.ListProductReportsRequest) ([]*model.ProductReport, int32, error) {
	if req.Status != "" {
		st := model.ReportStatus(strings.ToUpper(strings.TrimSpace(req.Status)))
		if !st.IsValid() {
			return nil, 0, appErrors.BadRequest("invalid report status filter")
		}
		req.Status = string(st)
	}

	user, hasUser := auth.UserFromContext(ctx)
	if !hasUser || user == nil || user.UserID == "" {
		return nil, 0, appErrors.Unauthorized("authentication required")
	}

	isAdmin := strings.EqualFold(user.Role, auth.RoleAdmin) || strings.EqualFold(user.Role, "ADMIN")
	isMerchant := strings.EqualFold(user.Role, auth.RoleMerchant) || strings.EqualFold(user.Role, "MERCHANT")
	if !isAdmin && !isMerchant {
		return nil, 0, appErrors.Forbidden("only admins and merchants can list product reports")
	}

	if isMerchant {
		req.StoreIDs = nil
		if s.storeClient == nil {
			return nil, 0, appErrors.Forbidden("unable to verify merchant store ownership")
		}

		storeIDs := s.getMerchantStoreIDs(ctx, user.UserID)
		if len(storeIDs) == 0 {
			if req.ProductID != "" {
				return nil, 0, appErrors.Forbidden("merchant does not own this product")
			}
			return []*model.ProductReport{}, 0, nil
		}

		if req.ProductID != "" {
			prod, err := s.repo.GetProductByID(ctx, req.ProductID)
			if err != nil {
				return nil, 0, err
			}
			owned := false
			for _, sid := range storeIDs {
				if prod.StoreID == sid {
					owned = true
					break
				}
			}
			if !owned {
				return nil, 0, appErrors.Forbidden("merchant does not own this product")
			}
			req.StoreIDs = []string{prod.StoreID}
		} else {
			req.StoreIDs = storeIDs
		}
	}

	return s.repo.ListProductReports(ctx, req)
}

func (s *productService) getMerchantStoreIDs(ctx context.Context, merchantID string) []string {
	var storeIDs []string
	if s.storeClient == nil || merchantID == "" {
		return storeIDs
	}
	stList, err := s.storeClient.ListStores(ctx, &storepb.ListStoresRequest{MerchantId: merchantID, Limit: 100})
	if err == nil && stList != nil {
		for _, st := range stList.Stores {
			if st != nil && st.Id != "" {
				storeIDs = append(storeIDs, st.Id)
			}
		}
	}
	if len(storeIDs) == 0 {
		stResp, err := s.storeClient.GetStore(ctx, &storepb.GetStoreRequest{MerchantId: merchantID})
		if err == nil && stResp != nil && stResp.Store != nil && stResp.Store.Id != "" {
			storeIDs = append(storeIDs, stResp.Store.Id)
		}
	}
	return storeIDs
}

func (s *productService) UpdateProductReportStatus(ctx context.Context, req dto.UpdateProductReportStatusRequest) (*model.ProductReport, error) {
	user, hasUser := auth.UserFromContext(ctx)
	if !hasUser || user == nil || user.UserID == "" {
		return nil, appErrors.Unauthorized("authentication required")
	}
	if !strings.EqualFold(user.Role, auth.RoleAdmin) && !strings.EqualFold(user.Role, "ADMIN") {
		return nil, appErrors.Forbidden("only admins can update product report status")
	}

	if err := req.Validate(); err != nil {
		return nil, err
	}

	targetStatus, err := model.NormalizeReportStatus(req.Status)
	if err != nil {
		return nil, err
	}

	return s.repo.UpdateProductReportStatus(ctx, req.ID, targetStatus)
}

func (s *productService) SyncInventoryStock(ctx context.Context, productID string, variantID *string, availableQuantity int, lowStockThreshold int) error {
	return s.repo.SyncInventoryStock(ctx, productID, variantID, availableQuantity, lowStockThreshold)
}
