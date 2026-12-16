package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/outbox"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/dto"
	productEvents "github.com/marees-godev/GoCart-Server/services/product-service/internal/events"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/model"
)

type ProductRepository interface {
	CreateProduct(ctx context.Context, p *model.Product) error
	GetProductByID(ctx context.Context, id string) (*model.Product, error)
	GetProductBySKU(ctx context.Context, storeID, sku string) (*model.Product, error)
	ListProducts(ctx context.Context, filter dto.ListProductsRequest) ([]*model.Product, int32, error)
	ListProductsWithFacets(ctx context.Context, filter dto.ListProductsRequest) (*model.ProductListResult, error)
	SearchProducts(ctx context.Context, req dto.SearchProductsRequest, matchingCategoryIDs []string) ([]*model.Product, int32, error)
	SearchProductsWithFacets(ctx context.Context, req dto.SearchProductsRequest, matchingCategoryIDs []string) (*model.ProductListResult, error)
	UpdateProduct(ctx context.Context, p *model.Product) error
	UpdateProductWithReportSync(ctx context.Context, p *model.Product) error
	DeleteProduct(ctx context.Context, id string) error
	DeleteProductWithReportSync(ctx context.Context, id string) error
	DeleteProductVariant(ctx context.Context, productID, variantID string) error
	ListRecentSearches(ctx context.Context, userID, sessionID string, limit int) ([]*model.RecentSearch, error)
	RecordRecentSearch(ctx context.Context, userID, sessionID, query string) (*model.RecentSearch, error)
	DeleteRecentSearch(ctx context.Context, id, userID, sessionID string) (bool, error)
	ClearRecentSearches(ctx context.Context, userID, sessionID string) error
	CreateProductReport(ctx context.Context, report *model.ProductReport, outboxEvt ...*outbox.Event) error
	GetProductReportByID(ctx context.Context, id string) (*model.ProductReport, error)
	GetProductReportByUserAndProduct(ctx context.Context, productID, reporterID string) (*model.ProductReport, error)
	ListProductReports(ctx context.Context, req dto.ListProductReportsRequest) ([]*model.ProductReport, int32, error)
	UpdateProductReportStatus(ctx context.Context, id string, status model.ReportStatus) (*model.ProductReport, error)
	EnsureProductReportsTable(ctx context.Context) error
	SyncInventoryStock(ctx context.Context, productID string, variantID *string, availableQuantity int, lowStockThreshold int) error
	EnqueueOutboxEvent(ctx context.Context, evt *outbox.Event) error
}

type pgProductRepository struct {
	pool        *pgxpool.Pool
	outboxStore *outbox.Store
	logger      *slog.Logger
	beginTx     func(ctx context.Context) (pgx.Tx, error)
	queryFn     func(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	queryRowFn  func(ctx context.Context, sql string, args ...any) pgx.Row
}

func NewProductRepository(pool *pgxpool.Pool, log ...*slog.Logger) ProductRepository {
	return NewProductRepositoryWithOutbox(pool, outbox.NewStore(), log...)
}

func NewProductRepositoryWithOutbox(pool *pgxpool.Pool, outboxStore *outbox.Store, log ...*slog.Logger) ProductRepository {
	if outboxStore == nil {
		outboxStore = outbox.NewStore()
	}
	var l *slog.Logger
	if len(log) > 0 {
		l = log[0]
	}
	return &pgProductRepository{
		pool:        pool,
		outboxStore: outboxStore,
		logger:      l,
	}
}

func (r *pgProductRepository) startTx(ctx context.Context) (pgx.Tx, error) {
	if r.beginTx != nil {
		return r.beginTx(ctx)
	}
	return r.pool.Begin(ctx)
}

func (r *pgProductRepository) query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if r.queryFn != nil {
		return r.queryFn(ctx, sql, args...)
	}
	return r.pool.Query(ctx, sql, args...)
}

func (r *pgProductRepository) queryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if r.queryRowFn != nil {
		return r.queryRowFn(ctx, sql, args...)
	}
	return r.pool.QueryRow(ctx, sql, args...)
}

func (r *pgProductRepository) CreateProduct(ctx context.Context, p *model.Product) error {
	tx, err := r.startTx(ctx)
	if err != nil {
		return appErrors.Internal(err, "failed to start database transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	query := `
		INSERT INTO products (
			store_id, category_id, sku, name, description, price, mrp, tax, currency, status, image_url, avg_rating, weight, is_exchange_eligible, max_exchange_discount, brand, weight_unit
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17
		) RETURNING id, created_at, updated_at
	`

	currency := p.Currency
	if currency == "" {
		currency = "USD"
	}
	weightUnit := p.WeightUnit
	if weightUnit == "" {
		weightUnit = model.WeightUnitKg
	}

	err = tx.QueryRow(ctx, query,
		p.StoreID, p.CategoryID, p.SKU, p.Name, p.Description,
		p.Price, p.MRP, p.Tax, currency, p.Status, p.ImageURL, p.AvgRating, p.Weight,
		p.IsExchangeEligible, p.MaxExchangeDiscount, p.Brand, weightUnit,
	).Scan(&p.ID, &p.CreatedAt, &p.UpdatedAt)

	if err != nil {
		if strings.Contains(err.Error(), "products_store_id_sku_key") || strings.Contains(err.Error(), "duplicate key") {
			return appErrors.AlreadyExists("product SKU already exists in this store")
		}
		return appErrors.Internal(err, "failed to insert product")
	}

	// Insert Images
	for i, img := range p.Images {
		imgQuery := `
			INSERT INTO product_images (product_id, url, alt_text, is_primary, display_order)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id, created_at
		`
		err = tx.QueryRow(ctx, imgQuery, p.ID, img.URL, img.AltText, img.IsPrimary, i).Scan(&img.ID, &img.CreatedAt)
		if err != nil {
			return appErrors.Internal(err, "failed to insert product image")
		}
		img.ProductID = p.ID
		p.Images[i] = img
	}

	// Insert Variants
	for i, v := range p.Variants {
		var existingVarID string
		err = tx.QueryRow(ctx, `
			SELECT pv.id
			FROM product_variants pv
			JOIN products p ON pv.product_id = p.id
			WHERE p.store_id = $1 AND pv.sku = $2 AND pv.deleted_at IS NULL
		`, p.StoreID, v.SKU).Scan(&existingVarID)
		if err == nil {
			return appErrors.AlreadyExists(fmt.Sprintf("variant SKU %s already exists in this store", v.SKU))
		}

		vQuery := `
			INSERT INTO product_variants (product_id, sku, name, price, mrp, stock, attributes, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			RETURNING id, created_at, updated_at
		`
		attr := v.AttributesJSON
		if attr == "" {
			attr = "{}"
		}

		vStatus := v.Status
		if vStatus == "" {
			vStatus = model.StatusInStock
		}

		err = tx.QueryRow(ctx, vQuery, p.ID, v.SKU, v.Name, v.Price, v.MRP, v.Stock, attr, vStatus).Scan(&v.ID, &v.CreatedAt, &v.UpdatedAt)
		if err != nil {
			if strings.Contains(err.Error(), "product_variants_product_id_sku_key") || strings.Contains(err.Error(), "duplicate key") {
				return appErrors.AlreadyExists(fmt.Sprintf("variant SKU %s already exists for this product", v.SKU))
			}
			return appErrors.Internal(err, "failed to insert product variant")
		}
		v.ProductID = p.ID
		p.Variants[i] = v
	}

	// Insert Outbox Events
	outboxEvt, err := productEvents.BuildProductCreatedOutboxEvent(p)
	if err != nil {
		return appErrors.Internal(err, "failed to build ProductCreated outbox event")
	}
	if err := r.outboxStore.Insert(ctx, tx, outboxEvt); err != nil {
		return appErrors.Internal(err, "failed to record outbox event for ProductCreated")
	}

	if p.Status == model.StatusPublished {
		pubEvt, err := productEvents.BuildProductPublishedOutboxEvent(p, p.CreatedAt)
		if err != nil {
			return appErrors.Internal(err, "failed to build ProductPublished outbox event")
		}
		if err := r.outboxStore.Insert(ctx, tx, pubEvt); err != nil {
			return appErrors.Internal(err, "failed to record outbox event for ProductPublished")
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return appErrors.Internal(err, "failed to commit transaction")
	}

	return nil
}

func (r *pgProductRepository) GetProductByID(ctx context.Context, id string) (*model.Product, error) {
	query := `
		SELECT id, store_id, category_id, sku, name, description, price, mrp, tax, currency, status, COALESCE(image_url, ''), avg_rating, weight, COALESCE(brand, ''), created_at, updated_at, deleted_at, COALESCE(is_exchange_eligible, FALSE), COALESCE(max_exchange_discount, 0.00), COALESCE(weight_unit::text, 'KG')
		FROM products
		WHERE id = $1 AND deleted_at IS NULL AND status != 'DELETED'
	`

	var p model.Product
	err := r.pool.QueryRow(ctx, query, id).Scan(
		&p.ID, &p.StoreID, &p.CategoryID, &p.SKU, &p.Name, &p.Description,
		&p.Price, &p.MRP, &p.Tax, &p.Currency, &p.Status, &p.ImageURL, &p.AvgRating, &p.Weight, &p.Brand, &p.CreatedAt, &p.UpdatedAt, &p.DeletedAt,
		&p.IsExchangeEligible, &p.MaxExchangeDiscount, &p.WeightUnit,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("product not found")
		}
		return nil, appErrors.Internal(err, "failed to fetch product")
	}

	// Fetch Images
	imgRows, err := r.pool.Query(ctx, `
		SELECT id, product_id, url, COALESCE(alt_text, ''), is_primary, display_order, created_at
		FROM product_images
		WHERE product_id = $1
		ORDER BY display_order ASC
	`, p.ID)
	if err == nil {
		defer imgRows.Close()
		for imgRows.Next() {
			var img model.ProductImage
			if err := imgRows.Scan(&img.ID, &img.ProductID, &img.URL, &img.AltText, &img.IsPrimary, &img.DisplayOrder, &img.CreatedAt); err == nil {
				p.Images = append(p.Images, img)
			}
		}
	}

	// Fetch Variants
	vRows, err := r.pool.Query(ctx, `
		SELECT id, product_id, sku, name, price, mrp, stock, attributes, status, created_at, updated_at, deleted_at
		FROM product_variants
		WHERE product_id = $1 AND deleted_at IS NULL
		ORDER BY created_at ASC
	`, p.ID)
	if err == nil {
		defer vRows.Close()
		for vRows.Next() {
			var v model.ProductVariant
			var attrBytes []byte
			if err := vRows.Scan(&v.ID, &v.ProductID, &v.SKU, &v.Name, &v.Price, &v.MRP, &v.Stock, &attrBytes, &v.Status, &v.CreatedAt, &v.UpdatedAt, &v.DeletedAt); err == nil {
				v.AttributesJSON = string(attrBytes)
				p.Variants = append(p.Variants, v)
			}
		}
	}

	return &p, nil
}

func (r *pgProductRepository) GetProductBySKU(ctx context.Context, storeID, sku string) (*model.Product, error) {
	query := `
		SELECT id, store_id, category_id, sku, name, description, price, mrp, tax, currency, status, COALESCE(image_url, ''), avg_rating, weight, COALESCE(brand, ''), created_at, updated_at, deleted_at, COALESCE(weight_unit::text, 'KG')
		FROM products
		WHERE store_id = $1 AND sku = $2 AND deleted_at IS NULL
	`

	var p model.Product
	err := r.pool.QueryRow(ctx, query, storeID, sku).Scan(
		&p.ID, &p.StoreID, &p.CategoryID, &p.SKU, &p.Name, &p.Description,
		&p.Price, &p.MRP, &p.Tax, &p.Currency, &p.Status, &p.ImageURL, &p.AvgRating, &p.Weight, &p.Brand, &p.CreatedAt, &p.UpdatedAt, &p.DeletedAt, &p.WeightUnit,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("product not found")
		}
		return nil, appErrors.Internal(err, "failed to fetch product by sku")
	}

	return &p, nil
}

type commonFilterArgs struct {
	StoreID            string
	CategoryID         string
	Status             string
	Brand              *string
	MinPrice           *float64
	MaxPrice           *float64
	MinRating          *float64
	MinDiscount        *float64
	Availability       *string
	IsExchangeEligible *bool
	Attributes         []dto.AttributeFilter
}

func appendCommonProductFilters(whereClauses []string, args []any, argPos int, f commonFilterArgs) ([]string, []any, int) {
	if f.StoreID != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("store_id = $%d", argPos))
		args = append(args, f.StoreID)
		argPos++
	}

	if f.CategoryID != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("category_id = $%d", argPos))
		args = append(args, f.CategoryID)
		argPos++
	}

	if f.Status != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("status = $%d", argPos))
		args = append(args, f.Status)
		argPos++
	}

	if f.Brand != nil && strings.TrimSpace(*f.Brand) != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("LOWER(brand) = LOWER($%d)", argPos))
		args = append(args, strings.TrimSpace(*f.Brand))
		argPos++
	}

	if f.MinPrice != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("price >= $%d", argPos))
		args = append(args, *f.MinPrice)
		argPos++
	}

	if f.MaxPrice != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("price <= $%d", argPos))
		args = append(args, *f.MaxPrice)
		argPos++
	}

	if f.MinRating != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("avg_rating >= $%d", argPos))
		args = append(args, *f.MinRating)
		argPos++
	}

	if f.MinDiscount != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("CASE WHEN mrp > 0 THEN ((mrp - price) / mrp) * 100.0 ELSE 0 END >= $%d", argPos))
		args = append(args, *f.MinDiscount)
		argPos++
	}

	if f.IsExchangeEligible != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("COALESCE(is_exchange_eligible, FALSE) = $%d", argPos))
		args = append(args, *f.IsExchangeEligible)
		argPos++
	}

	if f.Availability != nil {
		switch *f.Availability {
		case dto.AvailabilityInStock:
			whereClauses = append(whereClauses, "status IN ('PUBLISHED', 'IN_STOCK', 'LOW_STOCK')")
			whereClauses = append(whereClauses, `(
				EXISTS (
					SELECT 1 FROM product_variants pv
					WHERE pv.product_id = products.id
						AND pv.deleted_at IS NULL
						AND pv.stock > 0
						AND pv.status NOT IN ('OUT_OF_STOCK', 'DISCONTINUED', 'UNPUBLISHED', 'SUSPENDED', 'DELETED')
				)
				OR NOT EXISTS (
					SELECT 1 FROM product_variants pv
					WHERE pv.product_id = products.id AND pv.deleted_at IS NULL
				)
			)`)
		case dto.AvailabilityOutOfStock:
			whereClauses = append(whereClauses, `(
				status IN ('OUT_OF_STOCK', 'DISCONTINUED')
				OR (
					EXISTS (
						SELECT 1 FROM product_variants pv
						WHERE pv.product_id = products.id AND pv.deleted_at IS NULL
					)
					AND NOT EXISTS (
						SELECT 1 FROM product_variants pv
						WHERE pv.product_id = products.id
							AND pv.deleted_at IS NULL
							AND pv.stock > 0
							AND pv.status NOT IN ('OUT_OF_STOCK', 'DISCONTINUED', 'UNPUBLISHED', 'SUSPENDED', 'DELETED')
					)
				)
			)`)
		case dto.AvailabilityLowStock:
			whereClauses = append(whereClauses, "status IN ('PUBLISHED', 'IN_STOCK', 'LOW_STOCK')")
			whereClauses = append(whereClauses, `(
				status = 'LOW_STOCK'
				OR EXISTS (
					SELECT 1 FROM product_variants pv
					WHERE pv.product_id = products.id
						AND pv.deleted_at IS NULL
						AND (pv.status = 'LOW_STOCK' OR (pv.stock > 0 AND pv.stock <= 5))
						AND pv.status NOT IN ('OUT_OF_STOCK', 'DISCONTINUED', 'UNPUBLISHED', 'SUSPENDED', 'DELETED')
				)
			)`)
		}
	}

	if len(f.Attributes) > 0 {
		variantConds := []string{
			"pv.product_id = products.id",
			"pv.deleted_at IS NULL",
		}
		if f.Availability != nil {
			switch *f.Availability {
			case dto.AvailabilityInStock:
				variantConds = append(variantConds, "pv.stock > 0", "pv.status NOT IN ('OUT_OF_STOCK', 'DISCONTINUED', 'UNPUBLISHED', 'SUSPENDED', 'DELETED')")
			case dto.AvailabilityLowStock:
				variantConds = append(variantConds, "(pv.status = 'LOW_STOCK' OR (pv.stock > 0 AND pv.stock <= 5))", "pv.status NOT IN ('OUT_OF_STOCK', 'DISCONTINUED', 'UNPUBLISHED', 'SUSPENDED', 'DELETED')")
			}
		}
		for _, attr := range f.Attributes {
			keyPos := argPos
			valPos := argPos + 1
			args = append(args, attr.Key, attr.Value)
			argPos += 2
			variantConds = append(variantConds, fmt.Sprintf(
				"EXISTS (SELECT 1 FROM jsonb_each_text(pv.attributes) kv WHERE LOWER(kv.key) = LOWER($%d) AND LOWER(kv.value) = LOWER($%d))",
				keyPos, valPos,
			))
		}
		whereClauses = append(whereClauses, fmt.Sprintf("EXISTS (SELECT 1 FROM product_variants pv WHERE %s)", strings.Join(variantConds, " AND ")))
	}

	return whereClauses, args, argPos
}

func buildProductOrderByClause(sortBy, sortOrder *string, relevanceExpr string) string {
	dirFor := func(defaultDir string) string {
		if sortOrder != nil {
			so := strings.ToUpper(strings.TrimSpace(*sortOrder))
			if so == dto.SortOrderAsc || so == dto.SortOrderDesc {
				return so
			}
		}
		return defaultDir
	}

	sb := ""
	if sortBy != nil {
		sb = strings.ToUpper(strings.TrimSpace(*sortBy))
	}

	switch sb {
	case dto.SortByPriceAsc:
		return "price ASC, created_at DESC, id ASC"
	case dto.SortByPriceDesc:
		return "price DESC, created_at DESC, id ASC"
	case dto.SortByPrice:
		return fmt.Sprintf("price %s, created_at DESC, id ASC", dirFor(dto.SortOrderAsc))
	case dto.SortByRatingDesc:
		return "avg_rating DESC, sales_count DESC, created_at DESC, id ASC"
	case dto.SortByRating:
		return fmt.Sprintf("avg_rating %s, sales_count DESC, created_at DESC, id ASC", dirFor(dto.SortOrderDesc))
	case dto.SortByNewest:
		return fmt.Sprintf("created_at %s, id ASC", dirFor(dto.SortOrderDesc))
	case dto.SortByBestselling:
		return fmt.Sprintf("sales_count %s, avg_rating DESC, created_at DESC, id ASC", dirFor(dto.SortOrderDesc))
	case dto.SortByPopularity:
		return fmt.Sprintf("(COALESCE(sales_count, 0) * 1.0 + COALESCE(avg_rating, 0.0) * 5.0) %s, sales_count DESC, avg_rating DESC, created_at DESC, id ASC", dirFor(dto.SortOrderDesc))
	case dto.SortByRelevance, "":
		if relevanceExpr != "" {
			return fmt.Sprintf("(%s) %s, created_at DESC, id ASC", relevanceExpr, dirFor(dto.SortOrderDesc))
		}
		return fmt.Sprintf("created_at %s, id ASC", dirFor(dto.SortOrderDesc))
	default:
		if relevanceExpr != "" {
			return fmt.Sprintf("(%s) DESC, created_at DESC, id ASC", relevanceExpr)
		}
		return "created_at DESC, id ASC"
	}
}

func (r *pgProductRepository) scanProductsWithDetails(ctx context.Context, rows pgx.Rows, scanErrMsg, iterErrMsg string) ([]*model.Product, error) {
	products := []*model.Product{}
	for rows.Next() {
		var p model.Product
		err := rows.Scan(
			&p.ID, &p.StoreID, &p.CategoryID, &p.SKU, &p.Name, &p.Description,
			&p.Price, &p.MRP, &p.Tax, &p.Currency, &p.Status, &p.ImageURL, &p.AvgRating, &p.Weight, &p.Brand, &p.CreatedAt, &p.UpdatedAt, &p.DeletedAt,
			&p.IsExchangeEligible, &p.MaxExchangeDiscount, &p.WeightUnit,
		)
		if err != nil {
			return nil, appErrors.Internal(err, scanErrMsg)
		}
		products = append(products, &p)
	}
	if err := rows.Err(); err != nil {
		return nil, appErrors.Internal(err, iterErrMsg)
	}
	if len(products) == 0 {
		return products, nil
	}

	productIDs := make([]string, len(products))
	productMap := make(map[string]*model.Product, len(products))
	for i, p := range products {
		productIDs[i] = p.ID
		productMap[p.ID] = p
	}

	imgRows, err := r.query(ctx, `
		SELECT id, product_id, url, COALESCE(alt_text, ''), is_primary, display_order, created_at
		FROM product_images
		WHERE product_id = ANY($1)
		ORDER BY product_id ASC, display_order ASC
	`, productIDs)
	if err == nil {
		for imgRows.Next() {
			var img model.ProductImage
			if err := imgRows.Scan(&img.ID, &img.ProductID, &img.URL, &img.AltText, &img.IsPrimary, &img.DisplayOrder, &img.CreatedAt); err == nil {
				if p, ok := productMap[img.ProductID]; ok {
					p.Images = append(p.Images, img)
				}
			}
		}
		if err := imgRows.Err(); err != nil {
			imgRows.Close()
			return nil, appErrors.Internal(err, "failed to iterate product image rows")
		}
		imgRows.Close()
	}

	vRows, err := r.query(ctx, `
		SELECT id, product_id, sku, name, price, mrp, stock, attributes, status, created_at, updated_at, deleted_at
		FROM product_variants
		WHERE product_id = ANY($1) AND deleted_at IS NULL
		ORDER BY product_id ASC, created_at ASC
	`, productIDs)
	if err == nil {
		for vRows.Next() {
			var v model.ProductVariant
			var attrBytes []byte
			if err := vRows.Scan(&v.ID, &v.ProductID, &v.SKU, &v.Name, &v.Price, &v.MRP, &v.Stock, &attrBytes, &v.Status, &v.CreatedAt, &v.UpdatedAt, &v.DeletedAt); err == nil {
				v.AttributesJSON = string(attrBytes)
				if p, ok := productMap[v.ProductID]; ok {
					p.Variants = append(p.Variants, v)
				}
			}
		}
		if err := vRows.Err(); err != nil {
			vRows.Close()
			return nil, appErrors.Internal(err, "failed to iterate product variant rows")
		}
		vRows.Close()
	}

	return products, nil
}

func (r *pgProductRepository) computeProductFacets(ctx context.Context, whereStmt string, filterArgs []any) (*model.ProductSearchFacets, error) {
	facets := &model.ProductSearchFacets{
		Categories: []model.CategoryFacetCount{},
		Brands:     []model.BrandFacetCount{},
		Attributes: []model.AttributeFacet{},
	}

	var r4, r3, r2, r1 int32
	var d10, d20, d30, d50 int32
	summaryQuery := fmt.Sprintf(`
		SELECT
			COUNT(*) FILTER (WHERE avg_rating >= 4.0) AS rating_4_up,
			COUNT(*) FILTER (WHERE avg_rating >= 3.0) AS rating_3_up,
			COUNT(*) FILTER (WHERE avg_rating >= 2.0) AS rating_2_up,
			COUNT(*) FILTER (WHERE avg_rating >= 1.0) AS rating_1_up,
			COUNT(*) FILTER (WHERE mrp > 0 AND ((mrp - price) / mrp) * 100.0 >= 10.0) AS disc_10_up,
			COUNT(*) FILTER (WHERE mrp > 0 AND ((mrp - price) / mrp) * 100.0 >= 20.0) AS disc_20_up,
			COUNT(*) FILTER (WHERE mrp > 0 AND ((mrp - price) / mrp) * 100.0 >= 30.0) AS disc_30_up,
			COUNT(*) FILTER (WHERE mrp > 0 AND ((mrp - price) / mrp) * 100.0 >= 50.0) AS disc_50_up,
			COUNT(*) FILTER (WHERE COALESCE(is_exchange_eligible, FALSE) = TRUE) AS exchange_eligible_count,
			COALESCE(MIN(price), 0.0) AS min_price,
			COALESCE(MAX(price), 0.0) AS max_price,
			COUNT(*) FILTER (WHERE status IN ('PUBLISHED', 'IN_STOCK', 'LOW_STOCK') AND (
				EXISTS (SELECT 1 FROM product_variants pv WHERE pv.product_id = products.id AND pv.deleted_at IS NULL AND pv.stock > 0 AND pv.status NOT IN ('OUT_OF_STOCK', 'DISCONTINUED', 'UNPUBLISHED', 'SUSPENDED', 'DELETED'))
				OR NOT EXISTS (SELECT 1 FROM product_variants pv WHERE pv.product_id = products.id AND pv.deleted_at IS NULL)
			)) AS in_stock_count,
			COUNT(*) FILTER (WHERE status IN ('OUT_OF_STOCK', 'DISCONTINUED') OR (
				EXISTS (SELECT 1 FROM product_variants pv WHERE pv.product_id = products.id AND pv.deleted_at IS NULL)
				AND NOT EXISTS (SELECT 1 FROM product_variants pv WHERE pv.product_id = products.id AND pv.deleted_at IS NULL AND pv.stock > 0 AND pv.status NOT IN ('OUT_OF_STOCK', 'DISCONTINUED', 'UNPUBLISHED', 'SUSPENDED', 'DELETED'))
			)) AS out_of_stock_count,
			COUNT(*) FILTER (WHERE status IN ('PUBLISHED', 'IN_STOCK', 'LOW_STOCK') AND (
				status = 'LOW_STOCK'
				OR EXISTS (SELECT 1 FROM product_variants pv WHERE pv.product_id = products.id AND pv.deleted_at IS NULL AND (pv.status = 'LOW_STOCK' OR (pv.stock > 0 AND pv.stock <= 5)) AND pv.status NOT IN ('OUT_OF_STOCK', 'DISCONTINUED', 'UNPUBLISHED', 'SUSPENDED', 'DELETED'))
			)) AS low_stock_count
		FROM products
		WHERE %s
	`, whereStmt)

	if err := r.queryRow(ctx, summaryQuery, filterArgs...).Scan(
		&r4, &r3, &r2, &r1,
		&d10, &d20, &d30, &d50,
		&facets.ExchangeEligibleCount,
		&facets.PriceRange.MinPrice,
		&facets.PriceRange.MaxPrice,
		&facets.Availability.InStock,
		&facets.Availability.OutOfStock,
		&facets.Availability.LowStock,
	); err != nil {
		return nil, appErrors.Internal(err, "failed to compute summary facets")
	}

	facets.Ratings = []model.RatingFacetCount{
		{MinRating: 4, Label: "4★ & Up", Count: r4},
		{MinRating: 3, Label: "3★ & Up", Count: r3},
		{MinRating: 2, Label: "2★ & Up", Count: r2},
		{MinRating: 1, Label: "1★ & Up", Count: r1},
	}
	facets.Discounts = []model.DiscountFacetCount{
		{MinDiscount: 10, Label: "10% & Up", Count: d10},
		{MinDiscount: 20, Label: "20% & Up", Count: d20},
		{MinDiscount: 30, Label: "30% & Up", Count: d30},
		{MinDiscount: 50, Label: "50% & Up", Count: d50},
	}

	catQuery := fmt.Sprintf(`
		SELECT category_id, COUNT(*)
		FROM products
		WHERE %s
		GROUP BY category_id
		ORDER BY COUNT(*) DESC, category_id ASC
	`, whereStmt)
	catRows, err := r.query(ctx, catQuery, filterArgs...)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to compute category facets")
	}
	defer catRows.Close()
	for catRows.Next() {
		var item model.CategoryFacetCount
		if err := catRows.Scan(&item.CategoryID, &item.Count); err != nil {
			return nil, appErrors.Internal(err, "failed to scan category facet row")
		}
		facets.Categories = append(facets.Categories, item)
	}
	if err := catRows.Err(); err != nil {
		return nil, appErrors.Internal(err, "failed to iterate category facet rows")
	}

	brandQuery := fmt.Sprintf(`
		SELECT TRIM(brand), COUNT(*)
		FROM products
		WHERE %s AND TRIM(COALESCE(brand, '')) <> ''
		GROUP BY TRIM(brand)
		ORDER BY COUNT(*) DESC, TRIM(brand) ASC
	`, whereStmt)
	brandRows, err := r.query(ctx, brandQuery, filterArgs...)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to compute brand facets")
	}
	defer brandRows.Close()
	for brandRows.Next() {
		var item model.BrandFacetCount
		if err := brandRows.Scan(&item.Brand, &item.Count); err != nil {
			return nil, appErrors.Internal(err, "failed to scan brand facet row")
		}
		facets.Brands = append(facets.Brands, item)
	}
	if err := brandRows.Err(); err != nil {
		return nil, appErrors.Internal(err, "failed to iterate brand facet rows")
	}

	attrQuery := fmt.Sprintf(`
		SELECT kv.key, kv.value, COUNT(DISTINCT pv_attr.product_id)
		FROM product_variants pv_attr
		CROSS JOIN LATERAL jsonb_each_text(pv_attr.attributes) kv
		WHERE pv_attr.deleted_at IS NULL
			AND pv_attr.product_id IN (SELECT id FROM products WHERE %s)
			AND TRIM(kv.key) <> ''
			AND TRIM(kv.value) <> ''
		GROUP BY kv.key, kv.value
		ORDER BY kv.key ASC, COUNT(DISTINCT pv_attr.product_id) DESC, kv.value ASC
	`, whereStmt)
	attrRows, err := r.query(ctx, attrQuery, filterArgs...)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to compute attribute facets")
	}
	defer attrRows.Close()

	attrMap := make(map[string]*model.AttributeFacet)
	var attrKeys []string
	for attrRows.Next() {
		var k, v string
		var cnt int32
		if err := attrRows.Scan(&k, &v, &cnt); err != nil {
			return nil, appErrors.Internal(err, "failed to scan attribute facet row")
		}
		af, exists := attrMap[k]
		if !exists {
			af = &model.AttributeFacet{Key: k, Values: []model.AttributeValueFacetCount{}}
			attrMap[k] = af
			attrKeys = append(attrKeys, k)
		}
		af.Values = append(af.Values, model.AttributeValueFacetCount{Value: v, Count: cnt})
	}
	if err := attrRows.Err(); err != nil {
		return nil, appErrors.Internal(err, "failed to iterate attribute facet rows")
	}
	for _, k := range attrKeys {
		facets.Attributes = append(facets.Attributes, *attrMap[k])
	}

	return facets, nil
}

func (r *pgProductRepository) ListProducts(ctx context.Context, filter dto.ListProductsRequest) ([]*model.Product, int32, error) {
	res, err := r.listProductsInternal(ctx, filter, false)
	if err != nil {
		return nil, 0, err
	}
	return res.Products, res.Total, nil
}

func (r *pgProductRepository) ListProductsWithFacets(ctx context.Context, filter dto.ListProductsRequest) (*model.ProductListResult, error) {
	return r.listProductsInternal(ctx, filter, true)
}

func (r *pgProductRepository) listProductsInternal(ctx context.Context, filter dto.ListProductsRequest, includeFacets bool) (*model.ProductListResult, error) {
	whereClauses := []string{"deleted_at IS NULL"}
	args := []any{}
	argPos := 1

	whereClauses, args, argPos = appendCommonProductFilters(whereClauses, args, argPos, commonFilterArgs{
		StoreID:            filter.StoreID,
		CategoryID:         filter.CategoryID,
		Status:             filter.Status,
		Brand:              filter.Brand,
		MinPrice:           filter.MinPrice,
		MaxPrice:           filter.MaxPrice,
		MinRating:          filter.MinRating,
		MinDiscount:        filter.MinDiscount,
		Availability:       filter.Availability,
		IsExchangeEligible: filter.IsExchangeEligible,
		Attributes:         filter.Attributes,
	})

	whereStmt := strings.Join(whereClauses, " AND ")
	filterArgs := append([]any(nil), args...)

	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM products WHERE %s", whereStmt)
	var total int32
	err := r.queryRow(ctx, countQuery, filterArgs...).Scan(&total)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to count products")
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	orderByClause := buildProductOrderByClause(filter.SortBy, filter.SortOrder, "")

	listQuery := fmt.Sprintf(`
		SELECT id, store_id, category_id, sku, name, description, price, mrp, tax, currency, status, COALESCE(image_url, ''), avg_rating, weight, COALESCE(brand, ''), created_at, updated_at, deleted_at, COALESCE(is_exchange_eligible, FALSE), COALESCE(max_exchange_discount, 0.00), COALESCE(weight_unit::text, 'KG')
		FROM products
		WHERE %s
		ORDER BY %s
		LIMIT $%d OFFSET $%d
	`, whereStmt, orderByClause, argPos, argPos+1)

	args = append(args, limit, offset)

	rows, err := r.query(ctx, listQuery, args...)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to list products")
	}
	defer rows.Close()

	products, err := r.scanProductsWithDetails(ctx, rows, "failed to scan product row", "failed to iterate product rows")
	if err != nil {
		return nil, err
	}

	var facets *model.ProductSearchFacets
	if includeFacets {
		facets, err = r.computeProductFacets(ctx, whereStmt, filterArgs)
		if err != nil {
			return nil, err
		}
	}

	return &model.ProductListResult{
		Products: products,
		Total:    total,
		Facets:   facets,
	}, nil
}

func (r *pgProductRepository) SearchProducts(ctx context.Context, req dto.SearchProductsRequest, matchingCategoryIDs []string) ([]*model.Product, int32, error) {
	res, err := r.searchProductsInternal(ctx, req, matchingCategoryIDs, false)
	if err != nil {
		return nil, 0, err
	}
	return res.Products, res.Total, nil
}

func (r *pgProductRepository) SearchProductsWithFacets(ctx context.Context, req dto.SearchProductsRequest, matchingCategoryIDs []string) (*model.ProductListResult, error) {
	return r.searchProductsInternal(ctx, req, matchingCategoryIDs, true)
}

func (r *pgProductRepository) searchProductsInternal(ctx context.Context, req dto.SearchProductsRequest, matchingCategoryIDs []string, includeFacets bool) (*model.ProductListResult, error) {
	whereClauses := []string{
		"deleted_at IS NULL",
		"status NOT IN ('UNPUBLISHED', 'SUSPENDED', 'DELETED', 'DRAFT', 'PENDING_REVIEW')",
	}
	args := []any{}
	argPos := 1

	statusFilter := ""
	if req.Status != nil {
		statusFilter = *req.Status
	}

	whereClauses, args, argPos = appendCommonProductFilters(whereClauses, args, argPos, commonFilterArgs{
		StoreID:            req.StoreID,
		CategoryID:         req.CategoryID,
		Status:             statusFilter,
		Brand:              req.Brand,
		MinPrice:           req.MinPrice,
		MaxPrice:           req.MaxPrice,
		MinRating:          req.MinRating,
		MinDiscount:        req.MinDiscount,
		Availability:       req.Availability,
		IsExchangeEligible: req.IsExchangeEligible,
		Attributes:         req.Attributes,
	})

	trimmedQuery := strings.TrimSpace(req.Query)
	queryArgPos := argPos
	args = append(args, trimmedQuery)
	argPos++

	searchConds := []string{
		fmt.Sprintf("to_tsvector('english', coalesce(name, '') || ' ' || coalesce(brand, '') || ' ' || coalesce(description, '')) @@ plainto_tsquery('english', $%d)", queryArgPos),
		fmt.Sprintf("name ILIKE '%%' || $%d || '%%'", queryArgPos),
		fmt.Sprintf("brand ILIKE '%%' || $%d || '%%'", queryArgPos),
		fmt.Sprintf("description ILIKE '%%' || $%d || '%%'", queryArgPos),
		fmt.Sprintf("EXISTS (SELECT 1 FROM product_variants pv WHERE pv.product_id = products.id AND pv.deleted_at IS NULL AND (pv.name ILIKE '%%' || $%d || '%%' OR pv.sku ILIKE '%%' || $%d || '%%'))", queryArgPos, queryArgPos),
	}

	if len([]rune(trimmedQuery)) >= 3 {
		searchConds = append(searchConds,
			fmt.Sprintf("similarity(LOWER(name), LOWER($%d)) >= 0.3", queryArgPos),
			fmt.Sprintf("similarity(LOWER(brand), LOWER($%d)) >= 0.3", queryArgPos),
		)
	}

	catArgPos := 0
	if len(matchingCategoryIDs) > 0 {
		catArgPos = argPos
		args = append(args, matchingCategoryIDs)
		argPos++
		searchConds = append(searchConds, fmt.Sprintf("category_id = ANY($%d)", catArgPos))
	}

	whereClauses = append(whereClauses, "("+strings.Join(searchConds, " OR ")+")")
	whereStmt := strings.Join(whereClauses, " AND ")
	filterArgs := append([]any(nil), args...)

	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM products WHERE %s", whereStmt)
	var total int32
	err := r.queryRow(ctx, countQuery, filterArgs...).Scan(&total)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to count search products")
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}

	categoryBonusClause := "0.0"
	if catArgPos > 0 {
		categoryBonusClause = fmt.Sprintf("CASE WHEN category_id = ANY($%d) THEN 15.0 ELSE 0.0 END", catArgPos)
	}

	relevanceExpr := fmt.Sprintf(`
			CASE 
				WHEN LOWER(name) = LOWER($%d) THEN 100.0
				WHEN LOWER(brand) = LOWER($%d) THEN 80.0
				WHEN LOWER(name) LIKE LOWER($%d) || '%%' THEN 60.0
				WHEN LOWER(name) LIKE '%%' || LOWER($%d) || '%%' THEN 30.0
				WHEN LOWER(brand) LIKE '%%' || LOWER($%d) || '%%' THEN 25.0
				ELSE 0.0
			END
			+
			ts_rank(
				setweight(to_tsvector('english', coalesce(name, '')), 'A') ||
				setweight(to_tsvector('english', coalesce(brand, '')), 'B') ||
				setweight(to_tsvector('english', coalesce(description, '')), 'C'),
				plainto_tsquery('english', $%d)
			) * 20.0
			+
			%s
			+
			GREATEST(similarity(LOWER(name), LOWER($%d)), similarity(LOWER(brand), LOWER($%d))) * 15.0
			+
			(COALESCE(sales_count, 0) * 0.01 + COALESCE(avg_rating, 0.0) * 0.1)
	`, queryArgPos, queryArgPos, queryArgPos, queryArgPos, queryArgPos, queryArgPos, categoryBonusClause, queryArgPos, queryArgPos)

	orderByClause := buildProductOrderByClause(req.SortBy, req.SortOrder, relevanceExpr)

	searchQuery := fmt.Sprintf(`
		SELECT id, store_id, category_id, sku, name, description, price, mrp, tax, currency, status, COALESCE(image_url, ''), avg_rating, weight, COALESCE(brand, ''), created_at, updated_at, deleted_at, COALESCE(is_exchange_eligible, FALSE), COALESCE(max_exchange_discount, 0.00), COALESCE(weight_unit::text, 'KG')
		FROM products
		WHERE %s
		ORDER BY %s
		LIMIT $%d OFFSET $%d
	`, whereStmt, orderByClause, argPos, argPos+1)

	args = append(args, limit, offset)

	rows, err := r.query(ctx, searchQuery, args...)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to search products")
	}
	defer rows.Close()

	products, err := r.scanProductsWithDetails(ctx, rows, "failed to scan search product row", "failed to iterate search product rows")
	if err != nil {
		return nil, err
	}

	var facets *model.ProductSearchFacets
	if includeFacets {
		facets, err = r.computeProductFacets(ctx, whereStmt, filterArgs)
		if err != nil {
			return nil, err
		}
	}

	return &model.ProductListResult{
		Products: products,
		Total:    total,
		Facets:   facets,
	}, nil
}

func (r *pgProductRepository) UpdateProduct(ctx context.Context, p *model.Product) error {
	return r.updateProduct(ctx, p, false)
}

func (r *pgProductRepository) UpdateProductWithReportSync(ctx context.Context, p *model.Product) error {
	return r.updateProduct(ctx, p, true)
}

func (r *pgProductRepository) updateProduct(ctx context.Context, p *model.Product, syncReports bool) error {
	tx, err := r.startTx(ctx)
	if err != nil {
		return appErrors.Internal(err, "failed to start database transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var oldStatus model.ProductStatus
	var oldCurrency, oldSKU string
	err = tx.QueryRow(ctx, `
		SELECT status, COALESCE(currency, 'USD'), sku
		FROM products
		WHERE id = $1 AND deleted_at IS NULL
		FOR UPDATE
	`, p.ID).Scan(&oldStatus, &oldCurrency, &oldSKU)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return appErrors.NotFound("product not found")
		}
		return appErrors.Internal(err, "failed to query product for update")
	}

	weightUnit := p.WeightUnit
	if weightUnit == "" {
		weightUnit = model.WeightUnitKg
	}

	query := `
		UPDATE products
		SET category_id = $1, name = $2, description = $3, price = $4, mrp = $5, tax = $6, status = $7, image_url = $8, weight = $9, is_exchange_eligible = $10, max_exchange_discount = $11, brand = $12, weight_unit = $13, updated_at = NOW()
		WHERE id = $14 AND deleted_at IS NULL
		RETURNING updated_at, deleted_at
	`

	err = tx.QueryRow(ctx, query,
		p.CategoryID, p.Name, p.Description, p.Price, p.MRP, p.Tax, p.Status, p.ImageURL, p.Weight, p.IsExchangeEligible, p.MaxExchangeDiscount, p.Brand, weightUnit, p.ID,
	).Scan(&p.UpdatedAt, &p.DeletedAt)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return appErrors.NotFound("product not found")
		}
		return appErrors.Internal(err, "failed to update product")
	}

	// Update Images if provided
	if len(p.Images) > 0 {
		_, _ = tx.Exec(ctx, "DELETE FROM product_images WHERE product_id = $1", p.ID)
		for i, img := range p.Images {
			imgQuery := `
				INSERT INTO product_images (product_id, url, alt_text, is_primary, display_order)
				VALUES ($1, $2, $3, $4, $5)
				RETURNING id, created_at
			`
			_ = tx.QueryRow(ctx, imgQuery, p.ID, img.URL, img.AltText, img.IsPrimary, i).Scan(&img.ID, &img.CreatedAt)
			img.ProductID = p.ID
			p.Images[i] = img
		}
	}

	// Update Variants if provided
	if len(p.Variants) > 0 {
		for i, v := range p.Variants {
			if v.ID != "" {
				if v.SKU != "" {
					var existingVarID string
					err = tx.QueryRow(ctx, `
						SELECT pv.id
						FROM product_variants pv
						JOIN products p ON pv.product_id = p.id
						WHERE p.store_id = $1 AND pv.sku = $2 AND pv.deleted_at IS NULL AND pv.id != $3
					`, p.StoreID, v.SKU, v.ID).Scan(&existingVarID)
					if err == nil {
						return appErrors.AlreadyExists(fmt.Sprintf("variant SKU %s already exists in this store", v.SKU))
					}
				}

				vQuery := `
					UPDATE product_variants
					SET sku = $1, name = $2, price = $3, mrp = $4, stock = $5, attributes = $6, status = $7, updated_at = NOW()
					WHERE id = $8 AND product_id = $9 AND deleted_at IS NULL
				`
				attr := v.AttributesJSON
				if attr == "" {
					attr = "{}"
				}
				vStatus := v.Status
				if vStatus == "" {
					vStatus = model.StatusInStock
				}
				res, err := tx.Exec(ctx, vQuery, v.SKU, v.Name, v.Price, v.MRP, v.Stock, attr, vStatus, v.ID, p.ID)
				if err != nil {
					if strings.Contains(err.Error(), "duplicate key") || strings.Contains(err.Error(), "product_variants_product_id_sku_key") {
						return appErrors.AlreadyExists(fmt.Sprintf("variant SKU %s already exists", v.SKU))
					}
					return appErrors.Internal(err, "failed to update variant")
				}
				if res.RowsAffected() == 0 {
					return appErrors.InvalidArgument(fmt.Sprintf("variant %s does not belong to product %s or does not exist", v.ID, p.ID))
				}
			} else {
				if v.SKU != "" {
					var existingVarID string
					err = tx.QueryRow(ctx, `
						SELECT pv.id
						FROM product_variants pv
						JOIN products p ON pv.product_id = p.id
						WHERE p.store_id = $1 AND pv.sku = $2 AND pv.deleted_at IS NULL
					`, p.StoreID, v.SKU).Scan(&existingVarID)
					if err == nil {
						return appErrors.AlreadyExists(fmt.Sprintf("variant SKU %s already exists in this store", v.SKU))
					}
				}

				vQuery := `
					INSERT INTO product_variants (product_id, sku, name, price, mrp, stock, attributes, status)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
					RETURNING id, created_at, updated_at
				`
				attr := v.AttributesJSON
				if attr == "" {
					attr = "{}"
				}
				vStatus := v.Status
				if vStatus == "" {
					vStatus = model.StatusInStock
				}
				err = tx.QueryRow(ctx, vQuery, p.ID, v.SKU, v.Name, v.Price, v.MRP, v.Stock, attr, vStatus).Scan(&v.ID, &v.CreatedAt, &v.UpdatedAt)
				if err != nil {
					if strings.Contains(err.Error(), "duplicate key") || strings.Contains(err.Error(), "product_variants_product_id_sku_key") {
						return appErrors.AlreadyExists(fmt.Sprintf("variant SKU %s already exists", v.SKU))
					}
					return appErrors.Internal(err, "failed to insert variant during update")
				}
				v.ProductID = p.ID
				p.Variants[i] = v
			}
		}
	}

	if p.Currency == "" {
		p.Currency = oldCurrency
	}
	if p.SKU == "" {
		p.SKU = oldSKU
	}

	// Record outbox event for ProductUpdated
	outboxEvt, err := productEvents.BuildProductUpdatedOutboxEvent(p)
	if err != nil {
		return appErrors.Internal(err, "failed to build ProductUpdated outbox event")
	}
	if err := r.outboxStore.Insert(ctx, tx, outboxEvt); err != nil {
		return appErrors.Internal(err, "failed to record outbox event for ProductUpdated")
	}

	// If product transitioned to PUBLISHED, publish ProductPublished event
	if p.Status == model.StatusPublished && oldStatus != model.StatusPublished {
		pubEvt, err := productEvents.BuildProductPublishedOutboxEvent(p, p.UpdatedAt)
		if err != nil {
			return appErrors.Internal(err, "failed to build ProductPublished outbox event")
		}
		if err := r.outboxStore.Insert(ctx, tx, pubEvt); err != nil {
			return appErrors.Internal(err, "failed to record outbox event for ProductPublished")
		}
	}

	if p.Status == model.StatusDeleted {
		if _, err := tx.Exec(ctx, "UPDATE products SET deleted_at = COALESCE(deleted_at, NOW()) WHERE id = $1", p.ID); err != nil {
			return appErrors.Internal(err, "failed to set deleted_at for deleted product")
		}
		now := p.UpdatedAt
		p.DeletedAt = &now
		_, _ = tx.Exec(ctx, "UPDATE product_variants SET status = 'DELETED', deleted_at = NOW(), updated_at = NOW() WHERE product_id = $1 AND deleted_at IS NULL", p.ID)
		if oldStatus != model.StatusDeleted {
			delEvt, err := productEvents.BuildProductDeletedOutboxEvent(p.ID, p.StoreID, p.UpdatedAt)
			if err != nil {
				return appErrors.Internal(err, "failed to build ProductDeleted outbox event")
			}
			if err := r.outboxStore.Insert(ctx, tx, delEvt); err != nil {
				return appErrors.Internal(err, "failed to record outbox event for ProductDeleted")
			}
		}
	}

	if syncReports {
		if _, err := tx.Exec(ctx, `
			UPDATE product_reports
			SET status = $1, updated_at = NOW()
			WHERE product_id = $2 AND status IN ($3, $4)
		`, model.ReportStatusActionTaken, p.ID, model.ReportStatusPending, model.ReportStatusReviewed); err != nil {
			return appErrors.Internal(err, "failed to synchronize product reports")
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return appErrors.Internal(err, "failed to commit transaction")
	}

	return nil
}

func (r *pgProductRepository) DeleteProduct(ctx context.Context, id string) error {
	return r.deleteProduct(ctx, id, false)
}

func (r *pgProductRepository) DeleteProductWithReportSync(ctx context.Context, id string) error {
	return r.deleteProduct(ctx, id, true)
}

func (r *pgProductRepository) deleteProduct(ctx context.Context, id string, syncReports bool) error {
	tx, err := r.startTx(ctx)
	if err != nil {
		return appErrors.Internal(err, "failed to start database transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now()
	// Soft delete setting status = 'DELETED' and deleted_at = NOW()
	query := `
		UPDATE products
		SET status = 'DELETED', deleted_at = $2, updated_at = $2
		WHERE id = $1 AND deleted_at IS NULL
		RETURNING store_id
	`
	var storeID string
	err = tx.QueryRow(ctx, query, id, now).Scan(&storeID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return appErrors.NotFound("product not found")
		}
		return appErrors.Internal(err, "failed to delete product")
	}

	// Also soft delete variants setting status = 'DELETED' and deleted_at = NOW()
	_, _ = tx.Exec(ctx, "UPDATE product_variants SET status = 'DELETED', deleted_at = $2, updated_at = $2 WHERE product_id = $1 AND deleted_at IS NULL", id, now)

	if syncReports {
		if _, err := tx.Exec(ctx, `
			UPDATE product_reports
			SET status = $1, updated_at = NOW()
			WHERE product_id = $2 AND status IN ($3, $4)
		`, model.ReportStatusActionTaken, id, model.ReportStatusPending, model.ReportStatusReviewed); err != nil {
			return appErrors.Internal(err, "failed to synchronize product reports")
		}
	}

	// Outbox event for ProductDeleted
	delEvt, err := productEvents.BuildProductDeletedOutboxEvent(id, storeID, now)
	if err != nil {
		return appErrors.Internal(err, "failed to build ProductDeleted outbox event")
	}
	if err := r.outboxStore.Insert(ctx, tx, delEvt); err != nil {
		return appErrors.Internal(err, "failed to record outbox event for ProductDeleted")
	}

	if err := tx.Commit(ctx); err != nil {
		return appErrors.Internal(err, "failed to commit transaction")
	}

	return nil
}

func (r *pgProductRepository) DeleteProductVariant(ctx context.Context, productID, variantID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return appErrors.Internal(err, "failed to start database transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now()
	query := `
		UPDATE product_variants
		SET status = 'DELETED', deleted_at = $3, updated_at = $3
		WHERE id = $1 AND product_id = $2 AND deleted_at IS NULL
		RETURNING sku
	`
	var sku string
	err = tx.QueryRow(ctx, query, variantID, productID, now).Scan(&sku)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return appErrors.NotFound("product variant not found for this product")
		}
		return appErrors.Internal(err, "failed to delete product variant")
	}

	eventPayload, _ := json.Marshal(map[string]interface{}{
		"variant_id": variantID,
		"product_id": productID,
		"sku":        sku,
		"status":     "discontinued",
		"deleted_at": now.Format(time.RFC3339),
	})
	outboxQuery := `
		INSERT INTO outbox_events (aggregate_type, aggregate_id, event_type, payload, status)
		VALUES ($1, $2, $3, $4, 'PENDING')
	`
	_, _ = tx.Exec(ctx, outboxQuery, "PRODUCT_VARIANT", variantID, "product_variant.deleted", eventPayload)

	if err := tx.Commit(ctx); err != nil {
		return appErrors.Internal(err, "failed to commit transaction")
	}

	return nil
}

func (r *pgProductRepository) ListRecentSearches(ctx context.Context, userID, sessionID string, limit int) ([]*model.RecentSearch, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id::text, session_id, search_query, searched_at
		FROM recent_searches
		WHERE user_id = NULLIF($1, '')::uuid
		   OR (session_id = NULLIF($2, '') AND user_id IS NULL)
		ORDER BY searched_at DESC
		LIMIT $3`,
		userID, sessionID, limit,
	)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to list recent searches")
	}
	defer rows.Close()

	var results []*model.RecentSearch
	for rows.Next() {
		var item model.RecentSearch
		if err := rows.Scan(&item.ID, &item.UserID, &item.SessionID, &item.SearchQuery, &item.SearchedAt); err != nil {
			return nil, appErrors.Internal(err, "failed to scan recent search")
		}
		results = append(results, &item)
	}
	if err := rows.Err(); err != nil {
		return nil, appErrors.Internal(err, "failed to iterate recent searches")
	}
	return results, nil
}

func (r *pgProductRepository) RecordRecentSearch(ctx context.Context, userID, sessionID, query string) (*model.RecentSearch, error) {
	id := uuid.NewString()
	var res model.RecentSearch

	var row pgx.Row
	if userID != "" {
		row = r.pool.QueryRow(ctx, `
			INSERT INTO recent_searches (id, user_id, search_query, searched_at)
			VALUES ($1, $2, $3, NOW())
			ON CONFLICT (user_id, search_query) WHERE user_id IS NOT NULL
			DO UPDATE SET searched_at = NOW()
			RETURNING id, user_id::text, session_id, search_query, searched_at`,
			id, userID, query,
		)
	} else {
		row = r.pool.QueryRow(ctx, `
			INSERT INTO recent_searches (id, session_id, search_query, searched_at)
			VALUES ($1, $2, $3, NOW())
			ON CONFLICT (session_id, search_query) WHERE session_id IS NOT NULL AND user_id IS NULL
			DO UPDATE SET searched_at = NOW()
			RETURNING id, user_id::text, session_id, search_query, searched_at`,
			id, sessionID, query,
		)
	}

	if err := row.Scan(&res.ID, &res.UserID, &res.SessionID, &res.SearchQuery, &res.SearchedAt); err != nil {
		return nil, appErrors.Internal(err, "failed to record recent search")
	}
	return &res, nil
}

func (r *pgProductRepository) DeleteRecentSearch(ctx context.Context, id, userID, sessionID string) (bool, error) {
	var sqlStr, ownerArg string
	if userID != "" {
		sqlStr = `DELETE FROM recent_searches WHERE id = $1 AND user_id = $2`
		ownerArg = userID
	} else {
		sqlStr = `DELETE FROM recent_searches WHERE id = $1 AND session_id = $2 AND user_id IS NULL`
		ownerArg = sessionID
	}

	tag, err := r.pool.Exec(ctx, sqlStr, id, ownerArg)
	if err != nil {
		return false, appErrors.Internal(err, "failed to delete recent search")
	}
	return tag.RowsAffected() > 0, nil
}

func (r *pgProductRepository) ClearRecentSearches(ctx context.Context, userID, sessionID string) error {
	var err error
	if userID != "" {
		_, err = r.pool.Exec(ctx, `DELETE FROM recent_searches WHERE user_id = $1`, userID)
	} else {
		_, err = r.pool.Exec(ctx, `DELETE FROM recent_searches WHERE session_id = $1 AND user_id IS NULL`, sessionID)
	}
	if err != nil {
		return appErrors.Internal(err, "failed to clear recent searches")
	}
	return nil
}

func (r *pgProductRepository) CreateProductReport(ctx context.Context, report *model.ProductReport, outboxEvt ...*outbox.Event) error {
	tx, err := r.startTx(ctx)
	if err != nil {
		return appErrors.Internal(err, "failed to start database transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	query := `
		INSERT INTO product_reports (
			id, product_id, reporter_id, reason, description, status, created_at, updated_at
		) VALUES (
			COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2, $3, $4, $5, $6, $7, $8
		) RETURNING id, created_at, updated_at
	`
	status := report.Status
	if status == "" {
		status = model.ReportStatusPending
	}
	createdAt := report.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	updatedAt := report.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = createdAt
	}

	err = tx.QueryRow(ctx, query,
		report.ID, report.ProductID, report.ReporterID, report.Reason, report.Description, status, createdAt, updatedAt,
	).Scan(&report.ID, &report.CreatedAt, &report.UpdatedAt)

	if err != nil {
		if strings.Contains(err.Error(), "product_reports") || strings.Contains(err.Error(), "does not exist") {
			_ = tx.Rollback(ctx)
			if ensErr := r.EnsureProductReportsTable(ctx); ensErr == nil {
				return r.CreateProductReport(ctx, report, outboxEvt...)
			}
		}
		if strings.Contains(err.Error(), "uq_product_reports_user_product") || strings.Contains(err.Error(), "duplicate key") {
			return appErrors.Conflict("you have already reported this product")
		}
		return appErrors.Internal(err, "failed to insert product report")
	}

	report.Status = status

	for _, evt := range outboxEvt {
		if evt != nil {
			if err := r.outboxStore.Insert(ctx, tx, evt); err != nil {
				return appErrors.Internal(err, "failed to record outbox event for ProductReported")
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return appErrors.Internal(err, "failed to commit transaction")
	}

	return nil
}

func (r *pgProductRepository) GetProductReportByID(ctx context.Context, id string) (*model.ProductReport, error) {
	query := `
		SELECT id, product_id, reporter_id, reason, COALESCE(description, ''), status, created_at, updated_at
		FROM product_reports
		WHERE id = $1
	`
	var rep model.ProductReport
	err := r.pool.QueryRow(ctx, query, id).Scan(
		&rep.ID, &rep.ProductID, &rep.ReporterID, &rep.Reason, &rep.Description, &rep.Status, &rep.CreatedAt, &rep.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("product report not found")
		}
		return nil, appErrors.Internal(err, "failed to fetch product report")
	}
	return &rep, nil
}

func (r *pgProductRepository) GetProductReportByUserAndProduct(ctx context.Context, productID, reporterID string) (*model.ProductReport, error) {
	query := `
		SELECT id, product_id, reporter_id, reason, COALESCE(description, ''), status, created_at, updated_at
		FROM product_reports
		WHERE product_id = $1 AND reporter_id = $2
	`
	var rep model.ProductReport
	err := r.pool.QueryRow(ctx, query, productID, reporterID).Scan(
		&rep.ID, &rep.ProductID, &rep.ReporterID, &rep.Reason, &rep.Description, &rep.Status, &rep.CreatedAt, &rep.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, appErrors.Internal(err, "failed to query product report")
	}
	return &rep, nil
}

func (r *pgProductRepository) EnsureProductReportsTable(ctx context.Context) error {
	ddl := `
	DO $$
	BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_type WHERE typname = 'report_reason') THEN
			CREATE TYPE report_reason AS ENUM (
				'INAPPROPRIATE_CONTENT',
				'MISLEADING_INFORMATION',
				'COUNTERFEIT_OR_FRAUDULENT',
				'PROHIBITED_PRODUCT',
				'SPAM_OR_DUPLICATE',
				'OTHER'
			);
		END IF;
	END $$;

	DO $$
	BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_type WHERE typname = 'report_status') THEN
			CREATE TYPE report_status AS ENUM (
				'PENDING',
				'REVIEWED',
				'DISMISSED',
				'ACTION_TAKEN'
			);
		END IF;
	END $$;

	CREATE TABLE IF NOT EXISTS product_reports (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		product_id UUID NOT NULL REFERENCES products(id) ON DELETE CASCADE,
		reporter_id UUID NOT NULL,
		reason report_reason NOT NULL,
		description TEXT,
		status report_status NOT NULL DEFAULT 'PENDING',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CONSTRAINT uq_product_reports_user_product UNIQUE (product_id, reporter_id)
	);

	CREATE INDEX IF NOT EXISTS idx_product_reports_product_id ON product_reports(product_id);
	CREATE INDEX IF NOT EXISTS idx_product_reports_reporter_id ON product_reports(reporter_id);
	CREATE INDEX IF NOT EXISTS idx_product_reports_status ON product_reports(status);
	CREATE INDEX IF NOT EXISTS idx_product_reports_created_at ON product_reports(created_at DESC);
	`
	_, err := r.pool.Exec(ctx, ddl)
	return err
}

func (r *pgProductRepository) ListProductReports(ctx context.Context, req dto.ListProductReportsRequest) ([]*model.ProductReport, int32, error) {
	whereClauses := []string{"1=1"}
	args := []interface{}{}
	argPos := 1

	if req.ProductID != "" {
		if _, err := uuid.Parse(req.ProductID); err != nil {
			return []*model.ProductReport{}, 0, nil
		}
		whereClauses = append(whereClauses, fmt.Sprintf("product_reports.product_id = $%d", argPos))
		args = append(args, req.ProductID)
		argPos++
	}

	if req.Status != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("product_reports.status = $%d", argPos))
		args = append(args, req.Status)
		argPos++
	}

	joinClause := ""
	if len(req.StoreIDs) > 0 {
		joinClause = "JOIN products ON product_reports.product_id = products.id"
		whereClauses = append(whereClauses, fmt.Sprintf("products.store_id = ANY($%d)", argPos))
		args = append(args, req.StoreIDs)
		argPos++
	}

	whereStmt := strings.Join(whereClauses, " AND ")

	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM product_reports %s WHERE %s", joinClause, whereStmt)
	var total int32
	err := r.pool.QueryRow(ctx, countQuery, args...).Scan(&total)
	if err != nil {
		if strings.Contains(err.Error(), "product_reports") || strings.Contains(err.Error(), "does not exist") {
			if ensErr := r.EnsureProductReportsTable(ctx); ensErr == nil {
				return []*model.ProductReport{}, 0, nil
			}
		}
		return nil, 0, appErrors.Internal(err, "failed to count product reports")
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}

	listQuery := fmt.Sprintf(`
		SELECT product_reports.id, product_reports.product_id, product_reports.reporter_id, product_reports.reason, COALESCE(product_reports.description, ''), product_reports.status, product_reports.created_at, product_reports.updated_at
		FROM product_reports
		%s
		WHERE %s
		ORDER BY product_reports.created_at DESC
		LIMIT $%d OFFSET $%d
	`, joinClause, whereStmt, argPos, argPos+1)

	args = append(args, limit, offset)

	rows, err := r.pool.Query(ctx, listQuery, args...)
	if err != nil {
		if strings.Contains(err.Error(), "product_reports") || strings.Contains(err.Error(), "does not exist") {
			if ensErr := r.EnsureProductReportsTable(ctx); ensErr == nil {
				return []*model.ProductReport{}, 0, nil
			}
		}
		return nil, 0, appErrors.Internal(err, "failed to list product reports")
	}
	defer rows.Close()

	var reports []*model.ProductReport
	for rows.Next() {
		var rep model.ProductReport
		if err := rows.Scan(
			&rep.ID, &rep.ProductID, &rep.ReporterID, &rep.Reason, &rep.Description, &rep.Status, &rep.CreatedAt, &rep.UpdatedAt,
		); err != nil {
			return nil, 0, appErrors.Internal(err, "failed to scan product report row")
		}
		reports = append(reports, &rep)
	}

	return reports, total, nil
}

func (r *pgProductRepository) UpdateProductReportStatus(ctx context.Context, id string, status model.ReportStatus) (*model.ProductReport, error) {
	tx, err := r.startTx(ctx)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to start database transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var rep model.ProductReport
	err = tx.QueryRow(ctx, `
		SELECT id, product_id, reporter_id, reason, COALESCE(description, ''), status, created_at, updated_at
		FROM product_reports
		WHERE id = $1
		FOR UPDATE
	`, id).Scan(&rep.ID, &rep.ProductID, &rep.ReporterID, &rep.Reason, &rep.Description, &rep.Status, &rep.CreatedAt, &rep.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("product report not found")
		}
		return nil, appErrors.Internal(err, "failed to query product report for update")
	}

	if err := model.ValidateReportStatusTransition(rep.Status, status); err != nil {
		return nil, err
	}

	if rep.Status == status {
		if err := tx.Commit(ctx); err != nil {
			return nil, appErrors.Internal(err, "failed to commit transaction")
		}
		return &rep, nil
	}

	err = tx.QueryRow(ctx, `
		UPDATE product_reports
		SET status = $1, updated_at = NOW()
		WHERE id = $2
		RETURNING updated_at
	`, status, id).Scan(&rep.UpdatedAt)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to update product report status")
	}
	rep.Status = status

	if err := tx.Commit(ctx); err != nil {
		return nil, appErrors.Internal(err, "failed to commit transaction")
	}

	return &rep, nil
}

func (r *pgProductRepository) SyncInventoryStock(ctx context.Context, productID string, variantID *string, availableQuantity int, lowStockThreshold int) error {
	if strings.TrimSpace(productID) == "" {
		return appErrors.BadRequest("product_id is required")
	}
	if availableQuantity < 0 {
		availableQuantity = 0
	}
	if lowStockThreshold <= 0 {
		lowStockThreshold = 5
	}

	tx, err := r.startTx(ctx)
	if err != nil {
		return appErrors.Internal(err, "failed to start inventory sync transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if variantID != nil && strings.TrimSpace(*variantID) != "" {
		vID := strings.TrimSpace(*variantID)
		vStatus := model.StatusInStock
		if availableQuantity <= 0 {
			vStatus = model.StatusOutOfStock
		} else if availableQuantity <= lowStockThreshold {
			vStatus = model.StatusLowStock
		}
		_, err = tx.Exec(ctx, `
			UPDATE product_variants
			SET stock = $1, status = $2, updated_at = NOW()
			WHERE id = $3 AND product_id = $4 AND deleted_at IS NULL;
		`, availableQuantity, vStatus, vID, productID)
		if err != nil {
			return appErrors.Internal(err, "failed to sync variant stock")
		}

		var totalStock int
		var variantCount int
		err = tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(stock), 0), COUNT(*)
			FROM product_variants
			WHERE product_id = $1 AND deleted_at IS NULL;
		`, productID).Scan(&totalStock, &variantCount)
		if err != nil {
			return appErrors.Internal(err, "failed to calculate total variant stock")
		}

		if variantCount > 0 {
			if totalStock <= 0 {
				_, err = tx.Exec(ctx, `
					UPDATE products
					SET status = 'OUT_OF_STOCK', updated_at = NOW()
					WHERE id = $1 AND deleted_at IS NULL AND status IN ('PUBLISHED', 'IN_STOCK', 'LOW_STOCK');
				`, productID)
			} else {
				_, err = tx.Exec(ctx, `
					UPDATE products
					SET status = 'PUBLISHED', updated_at = NOW()
					WHERE id = $1 AND deleted_at IS NULL AND status = 'OUT_OF_STOCK';
				`, productID)
			}
			if err != nil {
				return appErrors.Internal(err, "failed to sync product status from variant stock")
			}
		}
	} else {
		var totalStock int
		var variantCount int
		err = tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(stock), 0), COUNT(*)
			FROM product_variants
			WHERE product_id = $1 AND deleted_at IS NULL;
		`, productID).Scan(&totalStock, &variantCount)
		if err != nil {
			return appErrors.Internal(err, "failed to check variant stock during inventory sync")
		}

		effectiveStock := availableQuantity
		if variantCount > 0 {
			effectiveStock = totalStock
		}

		if effectiveStock <= 0 {
			_, err = tx.Exec(ctx, `
				UPDATE products
				SET status = 'OUT_OF_STOCK', updated_at = NOW()
				WHERE id = $1 AND deleted_at IS NULL AND status IN ('PUBLISHED', 'IN_STOCK', 'LOW_STOCK');
			`, productID)
		} else {
			_, err = tx.Exec(ctx, `
				UPDATE products
				SET status = 'PUBLISHED', updated_at = NOW()
				WHERE id = $1 AND deleted_at IS NULL AND status = 'OUT_OF_STOCK';
			`, productID)
		}
		if err != nil {
			return appErrors.Internal(err, "failed to sync product status from inventory")
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return appErrors.Internal(err, "failed to commit inventory sync transaction")
	}
	return nil
}

func (r *pgProductRepository) EnqueueOutboxEvent(ctx context.Context, evt *outbox.Event) error {
	if r.pool == nil || r.outboxStore == nil || evt == nil {
		return nil
	}
	tx, err := r.startTx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := r.outboxStore.Insert(ctx, tx, evt); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
