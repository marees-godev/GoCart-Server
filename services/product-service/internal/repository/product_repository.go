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
	SearchProducts(ctx context.Context, req dto.SearchProductsRequest, matchingCategoryIDs []string) ([]*model.Product, int32, error)
	UpdateProduct(ctx context.Context, p *model.Product) error
	DeleteProduct(ctx context.Context, id string) error
	DeleteProductVariant(ctx context.Context, productID, variantID string) error
	ListRecentSearches(ctx context.Context, userID, sessionID string, limit int) ([]*model.RecentSearch, error)
	RecordRecentSearch(ctx context.Context, userID, sessionID, query string) (*model.RecentSearch, error)
	DeleteRecentSearch(ctx context.Context, id, userID, sessionID string) (bool, error)
	ClearRecentSearches(ctx context.Context, userID, sessionID string) error
	CreateProductReport(ctx context.Context, report *model.ProductReport, outboxEvt ...*outbox.Event) error
	GetProductReportByID(ctx context.Context, id string) (*model.ProductReport, error)
	GetProductReportByUserAndProduct(ctx context.Context, productID, reporterID string) (*model.ProductReport, error)
	ListProductReports(ctx context.Context, req dto.ListProductReportsRequest) ([]*model.ProductReport, int32, error)
	EnsureProductReportsTable(ctx context.Context) error
}

type pgProductRepository struct {
	pool        *pgxpool.Pool
	outboxStore *outbox.Store
	logger      *slog.Logger
	beginTx     func(ctx context.Context) (pgx.Tx, error)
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

func (r *pgProductRepository) CreateProduct(ctx context.Context, p *model.Product) error {
	tx, err := r.startTx(ctx)
	if err != nil {
		return appErrors.Internal(err, "failed to start database transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	query := `
		INSERT INTO products (
			store_id, category_id, sku, name, description, price, mrp, tax, currency, status, image_url, avg_rating, weight, is_exchange_eligible, max_exchange_discount, brand
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16
		) RETURNING id, created_at, updated_at
	`

	currency := p.Currency
	if currency == "" {
		currency = "USD"
	}

	err = tx.QueryRow(ctx, query,
		p.StoreID, p.CategoryID, p.SKU, p.Name, p.Description,
		p.Price, p.MRP, p.Tax, currency, p.Status, p.ImageURL, p.AvgRating, p.Weight,
		p.IsExchangeEligible, p.MaxExchangeDiscount, p.Brand,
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
		SELECT id, store_id, category_id, sku, name, description, price, mrp, tax, currency, status, COALESCE(image_url, ''), avg_rating, weight, COALESCE(brand, ''), created_at, updated_at, deleted_at, COALESCE(is_exchange_eligible, FALSE), COALESCE(max_exchange_discount, 0.00)
		FROM products
		WHERE id = $1 AND deleted_at IS NULL
	`

	var p model.Product
	err := r.pool.QueryRow(ctx, query, id).Scan(
		&p.ID, &p.StoreID, &p.CategoryID, &p.SKU, &p.Name, &p.Description,
		&p.Price, &p.MRP, &p.Tax, &p.Currency, &p.Status, &p.ImageURL, &p.AvgRating, &p.Weight, &p.Brand, &p.CreatedAt, &p.UpdatedAt, &p.DeletedAt,
		&p.IsExchangeEligible, &p.MaxExchangeDiscount,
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
		SELECT id, store_id, category_id, sku, name, description, price, mrp, tax, currency, status, COALESCE(image_url, ''), avg_rating, weight, COALESCE(brand, ''), created_at, updated_at, deleted_at
		FROM products
		WHERE store_id = $1 AND sku = $2 AND deleted_at IS NULL
	`

	var p model.Product
	err := r.pool.QueryRow(ctx, query, storeID, sku).Scan(
		&p.ID, &p.StoreID, &p.CategoryID, &p.SKU, &p.Name, &p.Description,
		&p.Price, &p.MRP, &p.Tax, &p.Currency, &p.Status, &p.ImageURL, &p.AvgRating, &p.Weight, &p.Brand, &p.CreatedAt, &p.UpdatedAt, &p.DeletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("product not found")
		}
		return nil, appErrors.Internal(err, "failed to fetch product by sku")
	}

	return &p, nil
}

func (r *pgProductRepository) ListProducts(ctx context.Context, filter dto.ListProductsRequest) ([]*model.Product, int32, error) {
	whereClauses := []string{"deleted_at IS NULL"}
	args := []interface{}{}
	argPos := 1

	if filter.StoreID != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("store_id = $%d", argPos))
		args = append(args, filter.StoreID)
		argPos++
	}

	if filter.CategoryID != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("category_id = $%d", argPos))
		args = append(args, filter.CategoryID)
		argPos++
	}

	if filter.Status != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("status = $%d", argPos))
		args = append(args, filter.Status)
		argPos++
	}

	whereStmt := strings.Join(whereClauses, " AND ")

	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM products WHERE %s", whereStmt)
	var total int32
	err := r.pool.QueryRow(ctx, countQuery, args...).Scan(&total)
	if err != nil {
		return nil, 0, appErrors.Internal(err, "failed to count products")
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	listQuery := fmt.Sprintf(`
		SELECT id, store_id, category_id, sku, name, description, price, mrp, tax, currency, status, COALESCE(image_url, ''), avg_rating, weight, COALESCE(brand, ''), created_at, updated_at, deleted_at, COALESCE(is_exchange_eligible, FALSE), COALESCE(max_exchange_discount, 0.00)
		FROM products
		WHERE %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereStmt, argPos, argPos+1)

	args = append(args, limit, offset)

	rows, err := r.pool.Query(ctx, listQuery, args...)
	if err != nil {
		return nil, 0, appErrors.Internal(err, "failed to list products")
	}
	defer rows.Close()

	products := []*model.Product{}
	for rows.Next() {
		var p model.Product
		err := rows.Scan(
			&p.ID, &p.StoreID, &p.CategoryID, &p.SKU, &p.Name, &p.Description,
			&p.Price, &p.MRP, &p.Tax, &p.Currency, &p.Status, &p.ImageURL, &p.AvgRating, &p.Weight, &p.Brand, &p.CreatedAt, &p.UpdatedAt, &p.DeletedAt,
			&p.IsExchangeEligible, &p.MaxExchangeDiscount,
		)
		if err != nil {
			return nil, 0, appErrors.Internal(err, "failed to scan product row")
		}
		products = append(products, &p)
	}

	// Batch load images & variants for listed products
	for _, p := range products {
		imgRows, err := r.pool.Query(ctx, `
			SELECT id, product_id, url, COALESCE(alt_text, ''), is_primary, display_order, created_at
			FROM product_images
			WHERE product_id = $1
			ORDER BY display_order ASC
		`, p.ID)
		if err == nil {
			for imgRows.Next() {
				var img model.ProductImage
				if err := imgRows.Scan(&img.ID, &img.ProductID, &img.URL, &img.AltText, &img.IsPrimary, &img.DisplayOrder, &img.CreatedAt); err == nil {
					p.Images = append(p.Images, img)
				}
			}
			imgRows.Close()
		}

		vRows, err := r.pool.Query(ctx, `
			SELECT id, product_id, sku, name, price, mrp, stock, attributes, status, created_at, updated_at, deleted_at
			FROM product_variants
			WHERE product_id = $1 AND deleted_at IS NULL
		`, p.ID)
		if err == nil {
			for vRows.Next() {
				var v model.ProductVariant
				var attrBytes []byte
				if err := vRows.Scan(&v.ID, &v.ProductID, &v.SKU, &v.Name, &v.Price, &v.MRP, &v.Stock, &attrBytes, &v.Status, &v.CreatedAt, &v.UpdatedAt, &v.DeletedAt); err == nil {
					v.AttributesJSON = string(attrBytes)
					p.Variants = append(p.Variants, v)
				}
			}
			vRows.Close()
		}
	}

	return products, total, nil
}

func (r *pgProductRepository) SearchProducts(ctx context.Context, req dto.SearchProductsRequest, matchingCategoryIDs []string) ([]*model.Product, int32, error) {
	whereClauses := []string{
		"deleted_at IS NULL",
		"status NOT IN ('UNPUBLISHED', 'SUSPENDED', 'DELETED', 'DRAFT', 'PENDING_REVIEW')",
	}
	args := []interface{}{}
	argPos := 1

	if req.StoreID != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("store_id = $%d", argPos))
		args = append(args, req.StoreID)
		argPos++
	}

	if req.CategoryID != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("category_id = $%d", argPos))
		args = append(args, req.CategoryID)
		argPos++
	}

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

	catArgPos := 0
	if len(matchingCategoryIDs) > 0 {
		catArgPos = argPos
		args = append(args, matchingCategoryIDs)
		argPos++
		searchConds = append(searchConds, fmt.Sprintf("category_id = ANY($%d)", catArgPos))
	}

	whereClauses = append(whereClauses, "("+strings.Join(searchConds, " OR ")+")")
	whereStmt := strings.Join(whereClauses, " AND ")

	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM products WHERE %s", whereStmt)
	var total int32
	err := r.pool.QueryRow(ctx, countQuery, args...).Scan(&total)
	if err != nil {
		return nil, 0, appErrors.Internal(err, "failed to count search products")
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

	searchQuery := fmt.Sprintf(`
		SELECT id, store_id, category_id, sku, name, description, price, mrp, tax, currency, status, COALESCE(image_url, ''), avg_rating, weight, COALESCE(brand, ''), created_at, updated_at, deleted_at, COALESCE(is_exchange_eligible, FALSE), COALESCE(max_exchange_discount, 0.00)
		FROM products
		WHERE %s
		ORDER BY (
			CASE 
				WHEN LOWER(name) = LOWER($%d) THEN 100.0
				WHEN LOWER(name) LIKE LOWER($%d) || '%%' THEN 60.0
				WHEN LOWER(name) LIKE '%%' || LOWER($%d) || '%%' THEN 30.0
				ELSE 0.0
			END
			+
			CASE
				WHEN LOWER(brand) = LOWER($%d) THEN 50.0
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
			coalesce(avg_rating, 0.0) * 0.1
		) DESC, created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereStmt, queryArgPos, queryArgPos, queryArgPos, queryArgPos, queryArgPos, queryArgPos, categoryBonusClause, argPos, argPos+1)

	args = append(args, limit, offset)

	rows, err := r.pool.Query(ctx, searchQuery, args...)
	if err != nil {
		return nil, 0, appErrors.Internal(err, "failed to search products")
	}
	defer rows.Close()

	products := []*model.Product{}
	for rows.Next() {
		var p model.Product
		err := rows.Scan(
			&p.ID, &p.StoreID, &p.CategoryID, &p.SKU, &p.Name, &p.Description,
			&p.Price, &p.MRP, &p.Tax, &p.Currency, &p.Status, &p.ImageURL, &p.AvgRating, &p.Weight, &p.Brand, &p.CreatedAt, &p.UpdatedAt, &p.DeletedAt,
			&p.IsExchangeEligible, &p.MaxExchangeDiscount,
		)
		if rows.Err() != nil {
			return nil, 0, appErrors.Internal(rows.Err(), "failed to scan search product row")
		} else if err != nil {
			return nil, 0, appErrors.Internal(err, "failed to scan search product row")
		}
		products = append(products, &p)
	}

	for _, p := range products {
		imgRows, err := r.pool.Query(ctx, `
			SELECT id, product_id, url, COALESCE(alt_text, ''), is_primary, display_order, created_at
			FROM product_images
			WHERE product_id = $1
			ORDER BY display_order ASC
		`, p.ID)
		if err == nil {
			for imgRows.Next() {
				var img model.ProductImage
				if err := imgRows.Scan(&img.ID, &img.ProductID, &img.URL, &img.AltText, &img.IsPrimary, &img.DisplayOrder, &img.CreatedAt); err == nil {
					p.Images = append(p.Images, img)
				}
			}
			imgRows.Close()
		}

		vRows, err := r.pool.Query(ctx, `
			SELECT id, product_id, sku, name, price, mrp, stock, attributes, status, created_at, updated_at, deleted_at
			FROM product_variants
			WHERE product_id = $1 AND deleted_at IS NULL
			ORDER BY created_at ASC
		`, p.ID)
		if err == nil {
			for vRows.Next() {
				var v model.ProductVariant
				var attrBytes []byte
				if err := vRows.Scan(&v.ID, &v.ProductID, &v.SKU, &v.Name, &v.Price, &v.MRP, &v.Stock, &attrBytes, &v.Status, &v.CreatedAt, &v.UpdatedAt, &v.DeletedAt); err == nil {
					v.AttributesJSON = string(attrBytes)
					p.Variants = append(p.Variants, v)
				}
			}
			vRows.Close()
		}
	}

	return products, total, nil
}

func (r *pgProductRepository) UpdateProduct(ctx context.Context, p *model.Product) error {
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

	query := `
		UPDATE products
		SET category_id = $1, name = $2, description = $3, price = $4, mrp = $5, tax = $6, status = $7, image_url = $8, weight = $9, is_exchange_eligible = $10, max_exchange_discount = $11, brand = $12, updated_at = NOW()
		WHERE id = $13 AND deleted_at IS NULL
		RETURNING updated_at
	`

	err = tx.QueryRow(ctx, query,
		p.CategoryID, p.Name, p.Description, p.Price, p.MRP, p.Tax, p.Status, p.ImageURL, p.Weight, p.IsExchangeEligible, p.MaxExchangeDiscount, p.Brand, p.ID,
	).Scan(&p.UpdatedAt)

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

	if err := tx.Commit(ctx); err != nil {
		return appErrors.Internal(err, "failed to commit transaction")
	}

	return nil
}

func (r *pgProductRepository) DeleteProduct(ctx context.Context, id string) error {
	tx, err := r.pool.Begin(ctx)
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
	var rows pgx.Rows
	var err error
	if userID != "" {
		rows, err = r.pool.Query(ctx, `
			SELECT id, user_id::text, session_id, search_query, searched_at
			FROM recent_searches
			WHERE user_id = $1
			ORDER BY searched_at DESC
			LIMIT $2`,
			userID, limit,
		)
	} else {
		rows, err = r.pool.Query(ctx, `
			SELECT id, user_id::text, session_id, search_query, searched_at
			FROM recent_searches
			WHERE session_id = $1 AND user_id IS NULL
			ORDER BY searched_at DESC
			LIMIT $2`,
			sessionID, limit,
		)
	}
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
