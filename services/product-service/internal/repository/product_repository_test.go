package repository

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/model"
)

type recordedQuery struct {
	sql  string
	args []any
}

type fakeRow struct {
	scanFn func(dest ...any) error
}

func (r *fakeRow) Scan(dest ...any) error {
	if r.scanFn != nil {
		return r.scanFn(dest...)
	}
	return nil
}

type fakeProductTx struct {
	queries    []recordedQuery
	committed  bool
	rolledBack bool
}

func (t *fakeProductTx) Begin(ctx context.Context) (pgx.Tx, error) {
	return t, nil
}

func (t *fakeProductTx) Commit(ctx context.Context) error {
	t.committed = true
	return nil
}

func (t *fakeProductTx) Rollback(ctx context.Context) error {
	if !t.committed {
		t.rolledBack = true
	}
	return nil
}

func (t *fakeProductTx) CopyFrom(ctx context.Context, tableName pgx.Identifier, columnNames []string, rowSrc pgx.CopyFromSource) (int64, error) {
	return 0, nil
}

func (t *fakeProductTx) SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults {
	return nil
}

func (t *fakeProductTx) LargeObjects() pgx.LargeObjects {
	return pgx.LargeObjects{}
}

func (t *fakeProductTx) Prepare(ctx context.Context, name, sql string) (*pgconn.StatementDescription, error) {
	return nil, nil
}

func (t *fakeProductTx) Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	t.queries = append(t.queries, recordedQuery{sql: sql, args: arguments})
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (t *fakeProductTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return nil, nil
}

func (t *fakeProductTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	t.queries = append(t.queries, recordedQuery{sql: sql, args: args})
	now := time.Now().UTC()

	switch {
	case strings.Contains(sql, "INSERT INTO products"):
		return &fakeRow{
			scanFn: func(dest ...any) error {
				*(dest[0].(*string)) = "prod-123"
				*(dest[1].(*time.Time)) = now
				*(dest[2].(*time.Time)) = now
				return nil
			},
		}
	case strings.Contains(sql, "FOR UPDATE"):
		return &fakeRow{
			scanFn: func(dest ...any) error {
				*(dest[0].(*model.ProductStatus)) = model.StatusDraft
				*(dest[1].(*string)) = "USD"
				*(dest[2].(*string)) = "SKU-123"
				return nil
			},
		}
	case strings.Contains(sql, "UPDATE products"):
		return &fakeRow{
			scanFn: func(dest ...any) error {
				*(dest[0].(*time.Time)) = now
				if len(dest) > 1 {
					if dt, ok := dest[1].(**time.Time); ok {
						*dt = nil
					}
				}
				return nil
			},
		}
	default:
		return &fakeRow{}
	}
}

func (t *fakeProductTx) Conn() *pgx.Conn {
	return nil
}

var placeholderRegex = regexp.MustCompile(`\$(\d+)`)

func assertPlaceholdersMatchArgs(t *testing.T, query recordedQuery, expectedCount int) {
	t.Helper()
	if len(query.args) != expectedCount {
		t.Fatalf("expected %d query arguments, got %d", expectedCount, len(query.args))
	}
	matches := placeholderRegex.FindAllStringSubmatch(query.sql, -1)
	if len(matches) != expectedCount {
		t.Fatalf("expected %d SQL placeholders, got %d in query:\n%s", expectedCount, len(matches), query.sql)
	}
	seen := make(map[int]bool, expectedCount)
	for i, m := range matches {
		idx, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("invalid placeholder %q: %v", m[0], err)
		}
		if idx != i+1 {
			t.Fatalf("expected placeholder $%d at position %d, got $%d in query:\n%s", i+1, i+1, idx, query.sql)
		}
		if seen[idx] {
			t.Fatalf("duplicate placeholder $%d in query:\n%s", idx, query.sql)
		}
		seen[idx] = true
	}
}

func TestCreateProduct_SQLPlaceholdersAndWeightMapping(t *testing.T) {
	tx := &fakeProductTx{}
	repo := NewProductRepository(nil).(*pgProductRepository)
	repo.beginTx = func(ctx context.Context) (pgx.Tx, error) {
		return tx, nil
	}

	product := &model.Product{
		StoreID:             "store-1",
		CategoryID:          "cat-1",
		SKU:                 "SKU-001",
		Name:                "Wireless Mouse",
		Description:         "Ergonomic mouse",
		Price:               29.99,
		MRP:                 39.99,
		Tax:                 2.50,
		Currency:            "USD",
		Status:              model.StatusDraft,
		ImageURL:            "https://example.com/mouse.png",
		AvgRating:           4.5,
		Weight:              0.125,
		Brand:               "Logitech",
		IsExchangeEligible:  true,
		MaxExchangeDiscount: 5.00,
	}

	if err := repo.CreateProduct(context.Background(), product); err != nil {
		t.Fatalf("CreateProduct returned unexpected error: %v", err)
	}
	if !tx.committed {
		t.Fatal("expected transaction to commit")
	}

	var insertQuery *recordedQuery
	for i := range tx.queries {
		if strings.Contains(tx.queries[i].sql, "INSERT INTO products") {
			insertQuery = &tx.queries[i]
			break
		}
	}
	if insertQuery == nil {
		t.Fatal("expected INSERT INTO products query to be executed")
	}

	assertPlaceholdersMatchArgs(t, *insertQuery, 17)

	if got, ok := insertQuery.args[12].(float64); !ok || got != 0.125 {
		t.Fatalf("expected $13 (weight) = 0.125, got %#v", insertQuery.args[12])
	}
	if got, ok := insertQuery.args[13].(bool); !ok || !got {
		t.Fatalf("expected $14 (is_exchange_eligible) = true, got %#v", insertQuery.args[13])
	}
	if got, ok := insertQuery.args[14].(float64); !ok || got != 5.00 {
		t.Fatalf("expected $15 (max_exchange_discount) = 5.00, got %#v", insertQuery.args[14])
	}
	if got, ok := insertQuery.args[15].(string); !ok || got != "Logitech" {
		t.Fatalf("expected $16 (brand) = Logitech, got %#v", insertQuery.args[15])
	}
	if got, ok := insertQuery.args[16].(model.WeightUnit); !ok || got != model.WeightUnitKg {
		t.Fatalf("expected $17 (weight_unit) = KG, got %#v", insertQuery.args[16])
	}
}

func TestUpdateProduct_SQLPlaceholdersAndWeightMapping(t *testing.T) {
	tx := &fakeProductTx{}
	repo := NewProductRepository(nil).(*pgProductRepository)
	repo.beginTx = func(ctx context.Context) (pgx.Tx, error) {
		return tx, nil
	}

	product := &model.Product{
		ID:                  "prod-123",
		StoreID:             "store-1",
		CategoryID:          "cat-2",
		SKU:                 "SKU-001",
		Name:                "Wireless Mouse Pro",
		Description:         "Updated ergonomic mouse",
		Price:               34.99,
		MRP:                 44.99,
		Tax:                 3.00,
		Currency:            "USD",
		Status:              model.StatusDraft,
		ImageURL:            "https://example.com/mouse-pro.png",
		Weight:              0.140,
		Brand:               "Logitech Pro",
		IsExchangeEligible:  true,
		MaxExchangeDiscount: 7.50,
	}

	if err := repo.UpdateProduct(context.Background(), product); err != nil {
		t.Fatalf("UpdateProduct returned unexpected error: %v", err)
	}
	if !tx.committed {
		t.Fatal("expected transaction to commit")
	}

	var updateQuery *recordedQuery
	for i := range tx.queries {
		if strings.Contains(tx.queries[i].sql, "UPDATE products") {
			updateQuery = &tx.queries[i]
			break
		}
	}
	if updateQuery == nil {
		t.Fatal("expected UPDATE products query to be executed")
	}

	assertPlaceholdersMatchArgs(t, *updateQuery, 14)

	expectedClauses := []string{
		"weight = $9",
		"is_exchange_eligible = $10",
		"max_exchange_discount = $11",
		"brand = $12",
		"weight_unit = $13",
		"WHERE id = $14",
	}
	for _, clause := range expectedClauses {
		if !strings.Contains(updateQuery.sql, clause) {
			t.Fatalf("expected UPDATE query to contain %q, got:\n%s", clause, updateQuery.sql)
		}
	}

	if got, ok := updateQuery.args[8].(float64); !ok || got != 0.140 {
		t.Fatalf("expected $9 (weight) = 0.140, got %#v", updateQuery.args[8])
	}
	if got, ok := updateQuery.args[9].(bool); !ok || !got {
		t.Fatalf("expected $10 (is_exchange_eligible) = true, got %#v", updateQuery.args[9])
	}
	if got, ok := updateQuery.args[10].(float64); !ok || got != 7.50 {
		t.Fatalf("expected $11 (max_exchange_discount) = 7.50, got %#v", updateQuery.args[10])
	}
	if got, ok := updateQuery.args[11].(string); !ok || got != "Logitech Pro" {
		t.Fatalf("expected $12 (brand) = Logitech Pro, got %#v", updateQuery.args[11])
	}
	if got, ok := updateQuery.args[12].(model.WeightUnit); !ok || got != model.WeightUnitKg {
		t.Fatalf("expected $13 (weight_unit) = KG, got %#v", updateQuery.args[12])
	}
	if got, ok := updateQuery.args[13].(string); !ok || got != "prod-123" {
		t.Fatalf("expected $14 (id) = prod-123, got %#v", updateQuery.args[13])
	}
}

type fakeRows struct {
	idx    int
	rows   []func(dest ...any) error
	err    error
	closed bool
}

func (r *fakeRows) Close()                                       { r.closed = true }
func (r *fakeRows) Err() error                                   { return r.err }
func (r *fakeRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *fakeRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *fakeRows) Next() bool {
	if r.idx < len(r.rows) {
		r.idx++
		return true
	}
	return false
}
func (r *fakeRows) Scan(dest ...any) error {
	return r.rows[r.idx-1](dest...)
}
func (r *fakeRows) Values() ([]any, error) { return nil, nil }
func (r *fakeRows) RawValues() [][]byte    { return nil }
func (r *fakeRows) Conn() *pgx.Conn        { return nil }
func (r *fakeRows) TypeMap() *pgtype.Map   { return nil }

func scanMockProductRow(id, name string) func(dest ...any) error {
	now := time.Now().UTC()
	return func(dest ...any) error {
		*(dest[0].(*string)) = id
		*(dest[1].(*string)) = "store-1"
		*(dest[2].(*string)) = "cat-1"
		*(dest[3].(*string)) = "SKU-1"
		*(dest[4].(*string)) = name
		*(dest[5].(*string)) = "desc"
		*(dest[6].(*float64)) = 120.0
		*(dest[7].(*float64)) = 150.0
		*(dest[8].(*float64)) = 5.0
		*(dest[9].(*string)) = "USD"
		*(dest[10].(*model.ProductStatus)) = model.StatusPublished
		*(dest[11].(*string)) = ""
		*(dest[12].(*float64)) = 4.5
		*(dest[13].(*float64)) = 0.5
		*(dest[14].(*string)) = "Nike"
		*(dest[15].(*time.Time)) = now
		*(dest[16].(*time.Time)) = now
		*(dest[17].(**time.Time)) = nil
		*(dest[18].(*bool)) = false
		*(dest[19].(*float64)) = 0.0
		*(dest[20].(*model.WeightUnit)) = model.WeightUnitKg
		return nil
	}
}

func TestSearchProducts_SQLFiltersAndVisibility(t *testing.T) {
	var capturedCount recordedQuery
	var capturedSearch recordedQuery

	repo := NewProductRepository(nil).(*pgProductRepository)
	repo.queryRowFn = func(ctx context.Context, sql string, args ...any) pgx.Row {
		capturedCount = recordedQuery{sql: sql, args: args}
		return &fakeRow{
			scanFn: func(dest ...any) error {
				*(dest[0].(*int32)) = 1
				return nil
			},
		}
	}
	repo.queryFn = func(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
		switch {
		case strings.Contains(sql, "FROM product_images"):
			return &fakeRows{}, nil
		case strings.Contains(sql, "SELECT id, product_id, sku"):
			return &fakeRows{}, nil
		default:
			capturedSearch = recordedQuery{sql: sql, args: args}
			return &fakeRows{
				rows: []func(dest ...any) error{
					scanMockProductRow("prod-1", "Nike Air Zoom"),
				},
			}, nil
		}
	}

	brand := "Nike"
	minP := 50.0
	maxP := 200.0
	minR := 4.0
	minD := 20.0
	avail := dto.AvailabilityInStock
	st := "IN_STOCK"
	ex := true
	sb := dto.SortByBestselling
	so := dto.SortOrderDesc
	req := dto.SearchProductsRequest{
		Query:              "shoes",
		CategoryID:         "33333333-3333-3333-3333-333333333333",
		StoreID:            "11111111-1111-1111-1111-111111111111",
		Brand:              &brand,
		MinPrice:           &minP,
		MaxPrice:           &maxP,
		MinRating:          &minR,
		MinDiscount:        &minD,
		Availability:       &avail,
		Status:             &st,
		IsExchangeEligible: &ex,
		SortBy:             &sb,
		SortOrder:          &so,
		Attributes: []dto.AttributeFilter{
			{Key: "color", Value: "Black"},
			{Key: "size", Value: "10"},
		},
		Limit:  20,
		Offset: 0,
	}

	products, total, err := repo.SearchProducts(context.Background(), req, nil)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if total != 1 || len(products) != 1 {
		t.Fatalf("expected 1 product, got total=%d len=%d", total, len(products))
	}

	expectedClauses := []string{
		"deleted_at IS NULL",
		"status NOT IN ('UNPUBLISHED', 'SUSPENDED', 'DELETED', 'DRAFT', 'PENDING_REVIEW')",
		"store_id = $1",
		"category_id = $2",
		"status = $3",
		"LOWER(brand) = LOWER($4)",
		"price >= $5",
		"price <= $6",
		"avg_rating >= $7",
		"CASE WHEN mrp > 0 THEN ((mrp - price) / mrp) * 100.0 ELSE 0 END >= $8",
		"COALESCE(is_exchange_eligible, FALSE) = $9",
		"status IN ('PUBLISHED', 'IN_STOCK', 'LOW_STOCK')",
		"pv.stock > 0",
		"jsonb_each_text(pv.attributes)",
		"similarity(LOWER(name), LOWER($14)) >= 0.3",
		"similarity(LOWER(brand), LOWER($14)) >= 0.3",
	}
	for _, clause := range expectedClauses {
		if !strings.Contains(capturedCount.sql, clause) {
			t.Errorf("countQuery missing expected clause %q:\n%s", clause, capturedCount.sql)
		}
		if !strings.Contains(capturedSearch.sql, clause) {
			t.Errorf("searchQuery missing expected clause %q:\n%s", clause, capturedSearch.sql)
		}
	}
	if !strings.Contains(capturedSearch.sql, "ORDER BY sales_count DESC, avg_rating DESC, created_at DESC") {
		t.Errorf("expected bestselling ORDER BY clause, got:\n%s", capturedSearch.sql)
	}

	if len(capturedCount.args) != 14 {
		t.Fatalf("expected 14 countQuery args, got %d", len(capturedCount.args))
	}
	if len(capturedSearch.args) != 16 {
		t.Fatalf("expected 16 searchQuery args (count args + limit + offset), got %d", len(capturedSearch.args))
	}
}

func TestSearchProductsWithFacets_ComputesFacetCounts(t *testing.T) {
	repo := NewProductRepository(nil).(*pgProductRepository)
	repo.queryRowFn = func(ctx context.Context, sql string, args ...any) pgx.Row {
		if strings.Contains(sql, "rating_4_up") {
			return &fakeRow{
				scanFn: func(dest ...any) error {
					*(dest[0].(*int32)) = 18
					*(dest[1].(*int32)) = 25
					*(dest[2].(*int32)) = 30
					*(dest[3].(*int32)) = 32
					*(dest[4].(*int32)) = 20
					*(dest[5].(*int32)) = 12
					*(dest[6].(*int32)) = 8
					*(dest[7].(*int32)) = 3
					*(dest[8].(*int32)) = 9
					*(dest[9].(*float64)) = 49.99
					*(dest[10].(*float64)) = 999.99
					*(dest[11].(*int32)) = 28
					*(dest[12].(*int32)) = 4
					*(dest[13].(*int32)) = 6
					return nil
				},
			}
		}
		return &fakeRow{
			scanFn: func(dest ...any) error {
				*(dest[0].(*int32)) = 1
				return nil
			},
		}
	}
	repo.queryFn = func(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
		switch {
		case strings.Contains(sql, "FROM product_images"), strings.Contains(sql, "SELECT id, product_id, sku"):
			return &fakeRows{}, nil
		case strings.Contains(sql, "GROUP BY category_id"):
			return &fakeRows{
				rows: []func(dest ...any) error{
					func(dest ...any) error {
						*(dest[0].(*string)) = "cat-elec"
						*(dest[1].(*int32)) = 42
						return nil
					},
				},
			}, nil
		case strings.Contains(sql, "GROUP BY TRIM(brand)"):
			return &fakeRows{
				rows: []func(dest ...any) error{
					func(dest ...any) error {
						*(dest[0].(*string)) = "Sony"
						*(dest[1].(*int32)) = 15
						return nil
					},
				},
			}, nil
		case strings.Contains(sql, "GROUP BY kv.key, kv.value"):
			if !strings.Contains(sql, "pv_attr.product_id IN (SELECT id FROM products WHERE") {
				t.Errorf("expected attrQuery to isolate products subquery to prevent ambiguous columns, got:\n%s", sql)
			}
			return &fakeRows{
				rows: []func(dest ...any) error{
					func(dest ...any) error {
						*(dest[0].(*string)) = "Color"
						*(dest[1].(*string)) = "Black"
						*(dest[2].(*int32)) = 11
						return nil
					},
				},
			}, nil
		default:
			return &fakeRows{
				rows: []func(dest ...any) error{
					scanMockProductRow("prod-1", "Sony Headphones"),
				},
			}, nil
		}
	}

	res, err := repo.SearchProductsWithFacets(context.Background(), dto.SearchProductsRequest{Query: "headphones"}, nil)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if res.Facets == nil {
		t.Fatal("expected non-nil facets")
	}
	if len(res.Facets.Categories) != 1 || res.Facets.Categories[0].Count != 42 {
		t.Errorf("unexpected category facets: %+v", res.Facets.Categories)
	}
	if len(res.Facets.Brands) != 1 || res.Facets.Brands[0].Brand != "Sony" || res.Facets.Brands[0].Count != 15 {
		t.Errorf("unexpected brand facets: %+v", res.Facets.Brands)
	}
	if res.Facets.Ratings[0].Label != "4★ & Up" || res.Facets.Ratings[0].Count != 18 {
		t.Errorf("unexpected rating facets: %+v", res.Facets.Ratings)
	}
	if res.Facets.ExchangeEligibleCount != 9 || res.Facets.PriceRange.MaxPrice != 999.99 {
		t.Errorf("unexpected exchange/price facets: %+v", res.Facets)
	}
	if len(res.Facets.Attributes) != 1 || res.Facets.Attributes[0].Key != "Color" || res.Facets.Attributes[0].Values[0].Count != 11 {
		t.Errorf("unexpected attribute facets: %+v", res.Facets.Attributes)
	}
}

func TestSearchProducts_ReturnsErrorOnRowsErr(t *testing.T) {
	iterErr := errors.New("stream interrupted mid-fetch")
	repo := NewProductRepository(nil).(*pgProductRepository)
	repo.queryRowFn = func(ctx context.Context, sql string, args ...any) pgx.Row {
		return &fakeRow{
			scanFn: func(dest ...any) error {
				*(dest[0].(*int32)) = 2
				return nil
			},
		}
	}
	repo.queryFn = func(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
		return &fakeRows{
			rows: []func(dest ...any) error{
				scanMockProductRow("prod-1", "Phone"),
			},
			err: iterErr,
		}, nil
	}

	products, total, err := repo.SearchProducts(context.Background(), dto.SearchProductsRequest{Query: "phone"}, nil)
	if err == nil {
		t.Fatal("expected error when rows.Err() is non-nil, got nil")
	}
	if !strings.Contains(err.Error(), "failed to iterate search product rows") {
		t.Fatalf("expected iteration error message, got: %v", err)
	}
	if products != nil || total != 0 {
		t.Fatalf("expected nil products and 0 total on error, got len=%d total=%d", len(products), total)
	}
}

func TestSearchProductsWithFacets_BindArgs_And_BatchDetailLoading(t *testing.T) {
	var imageQueries, variantQueries int
	var capturedWhereArgs []int

	repo := NewProductRepository(nil).(*pgProductRepository)
	repo.queryRowFn = func(ctx context.Context, sql string, args ...any) pgx.Row {
		if strings.Contains(sql, "SELECT COUNT(*)") || strings.Contains(sql, "rating_4_up") {
			capturedWhereArgs = append(capturedWhereArgs, len(args))
			for i := 1; i <= len(args)+1; i++ {
				placeholder := "$" + string(rune('0'+i))
				if i < 10 && strings.Contains(sql, placeholder) && i > len(args) {
					t.Fatalf("missing bind arg for %s in query: %s", placeholder, sql)
				}
			}
		}
		if strings.Contains(sql, "SELECT COUNT(*)") {
			if !strings.Contains(sql, "EXISTS (SELECT 1 FROM product_variants pv WHERE pv.product_id = products.id AND pv.deleted_at IS NULL AND pv.stock > 0") ||
				!strings.Contains(sql, "jsonb_each_text(pv.attributes)") {
				t.Fatalf("expected availability and attribute conditions in same variant EXISTS, got: %s", sql)
			}
			return &fakeRow{
				scanFn: func(dest ...any) error {
					*(dest[0].(*int32)) = 3
					return nil
				},
			}
		}
		return &fakeRow{
			scanFn: func(dest ...any) error {
				return nil
			},
		}
	}

	repo.queryFn = func(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
		switch {
		case strings.Contains(sql, "SELECT id, store_id, category_id"):
			return &fakeRows{
				rows: []func(dest ...any) error{
					scanMockProductRow("prod-1", "Phone 1"),
					scanMockProductRow("prod-2", "Phone 2"),
					scanMockProductRow("prod-3", "Phone 3"),
				},
			}, nil
		case strings.Contains(sql, "SELECT id, product_id, url"):
			imageQueries++
			if !strings.Contains(sql, "WHERE product_id = ANY($1)") {
				t.Fatalf("expected batch image query with ANY($1), got: %s", sql)
			}
			return &fakeRows{
				rows: []func(dest ...any) error{
					func(dest ...any) error {
						*(dest[0].(*string)) = "img-1"
						*(dest[1].(*string)) = "prod-1"
						*(dest[2].(*string)) = "https://example.com/1.png"
						*(dest[3].(*string)) = "alt-1"
						*(dest[4].(*bool)) = true
						*(dest[5].(*int)) = 1
						*(dest[6].(*time.Time)) = time.Now()
						return nil
					},
					func(dest ...any) error {
						*(dest[0].(*string)) = "img-3"
						*(dest[1].(*string)) = "prod-3"
						*(dest[2].(*string)) = "https://example.com/3.png"
						*(dest[3].(*string)) = "alt-3"
						*(dest[4].(*bool)) = true
						*(dest[5].(*int)) = 1
						*(dest[6].(*time.Time)) = time.Now()
						return nil
					},
				},
			}, nil
		case strings.Contains(sql, "SELECT id, product_id, sku"):
			variantQueries++
			if !strings.Contains(sql, "WHERE product_id = ANY($1)") {
				t.Fatalf("expected batch variant query with ANY($1), got: %s", sql)
			}
			return &fakeRows{
				rows: []func(dest ...any) error{
					func(dest ...any) error {
						*(dest[0].(*string)) = "var-2"
						*(dest[1].(*string)) = "prod-2"
						*(dest[2].(*string)) = "SKU-2"
						*(dest[3].(*string)) = "Blue"
						*(dest[4].(*float64)) = 199.0
						*(dest[5].(*float64)) = 249.0
						*(dest[6].(*int)) = 10
						*(dest[7].(*[]byte)) = []byte(`{"Color":"Blue"}`)
						*(dest[8].(*model.ProductStatus)) = model.ProductStatus("IN_STOCK")
						*(dest[9].(*time.Time)) = time.Now()
						*(dest[10].(*time.Time)) = time.Now()
						*(dest[11].(**time.Time)) = nil
						return nil
					},
				},
			}, nil
		default:
			capturedWhereArgs = append(capturedWhereArgs, len(args))
			return &fakeRows{}, nil
		}
	}

	avail := dto.AvailabilityInStock
	res, err := repo.SearchProductsWithFacets(context.Background(), dto.SearchProductsRequest{
		Query:        "phone",
		Availability: &avail,
		Attributes: []dto.AttributeFilter{
			{Key: "Color", Value: "Blue"},
		},
	}, []string{"cat-1"})
	if err != nil {
		t.Fatalf("SearchProductsWithFacets failed: %v", err)
	}
	if len(res.Products) != 3 {
		t.Fatalf("expected 3 products, got %d", len(res.Products))
	}
	if imageQueries != 1 || variantQueries != 1 {
		t.Fatalf("expected 1 batch image query and 1 batch variant query, got images=%d variants=%d", imageQueries, variantQueries)
	}
	if len(res.Products[0].Images) != 1 || len(res.Products[2].Images) != 1 || len(res.Products[1].Variants) != 1 {
		t.Fatalf("unexpected grouped images/variants: p0=%+v p1=%+v p2=%+v", res.Products[0].Images, res.Products[1].Variants, res.Products[2].Images)
	}
	if len(capturedWhereArgs) < 2 || capturedWhereArgs[0] != 4 || capturedWhereArgs[1] != 4 {
		t.Fatalf("expected identical 4 filterArgs (2 attr + 1 query + 1 catIDs) across count and facets, got %v", capturedWhereArgs)
	}
}

func TestUpdateProductWithReportSync_ExecutesAtomicReportUpdate(t *testing.T) {
	tx := &fakeProductTx{}
	repo := NewProductRepository(nil).(*pgProductRepository)
	repo.beginTx = func(ctx context.Context) (pgx.Tx, error) {
		return tx, nil
	}

	product := &model.Product{
		ID:         "prod-sync-1",
		StoreID:    "store-1",
		CategoryID: "cat-1",
		SKU:        "SKU-SYNC-1",
		Name:       "Suspended Item",
		Status:     model.StatusSuspended,
	}

	if err := repo.UpdateProductWithReportSync(context.Background(), product); err != nil {
		t.Fatalf("UpdateProductWithReportSync failed: %v", err)
	}
	if !tx.committed {
		t.Fatal("expected transaction to commit")
	}

	var reportSyncQuery *recordedQuery
	for i := range tx.queries {
		if strings.Contains(tx.queries[i].sql, "UPDATE product_reports") {
			reportSyncQuery = &tx.queries[i]
			break
		}
	}
	if reportSyncQuery == nil {
		t.Fatal("expected UPDATE product_reports query inside UpdateProductWithReportSync tx")
	}
	if len(reportSyncQuery.args) != 4 ||
		reportSyncQuery.args[0] != model.ReportStatusActionTaken ||
		reportSyncQuery.args[1] != "prod-sync-1" ||
		reportSyncQuery.args[2] != model.ReportStatusPending ||
		reportSyncQuery.args[3] != model.ReportStatusReviewed {
		t.Fatalf("unexpected report sync args: %+v", reportSyncQuery.args)
	}
}

func TestUpdateProductWithReportSync_DeletedSetsDeletedAtAndSoftDeletesVariants(t *testing.T) {
	tx := &fakeProductTx{}
	repo := NewProductRepository(nil).(*pgProductRepository)
	repo.beginTx = func(ctx context.Context) (pgx.Tx, error) {
		return tx, nil
	}

	product := &model.Product{
		ID:         "prod-del-update-1",
		StoreID:    "store-1",
		CategoryID: "cat-1",
		SKU:        "SKU-DEL-UPD-1",
		Name:       "Deleted Item",
		Status:     model.StatusDeleted,
	}

	if err := repo.UpdateProductWithReportSync(context.Background(), product); err != nil {
		t.Fatalf("UpdateProductWithReportSync failed: %v", err)
	}
	if !tx.committed {
		t.Fatal("expected transaction to commit")
	}

	var hasDeletedAtCase, hasVariantSoftDelete bool
	for _, q := range tx.queries {
		if strings.Contains(q.sql, "UPDATE products SET deleted_at = COALESCE(deleted_at, NOW())") {
			hasDeletedAtCase = true
		}
		if strings.Contains(q.sql, "UPDATE product_variants SET status = 'DELETED'") {
			hasVariantSoftDelete = true
		}
	}
	if !hasDeletedAtCase {
		t.Fatal("expected UPDATE products to set deleted_at when status is DELETED")
	}
	if !hasVariantSoftDelete {
		t.Fatal("expected product_variants to be soft-deleted when status is DELETED")
	}
}

func TestDeleteProductWithReportSync_ExecutesAtomicReportUpdate(t *testing.T) {
	tx := &fakeProductTx{}
	repo := NewProductRepository(nil).(*pgProductRepository)
	repo.beginTx = func(ctx context.Context) (pgx.Tx, error) {
		return &deleteSyncTx{fakeProductTx: tx, storeID: "store-1"}, nil
	}

	if err := repo.DeleteProductWithReportSync(context.Background(), "prod-del-sync-1"); err != nil {
		t.Fatalf("DeleteProductWithReportSync failed: %v", err)
	}
	if !tx.committed {
		t.Fatal("expected transaction to commit")
	}

	var reportSyncQuery *recordedQuery
	for i := range tx.queries {
		if strings.Contains(tx.queries[i].sql, "UPDATE product_reports") {
			reportSyncQuery = &tx.queries[i]
			break
		}
	}
	if reportSyncQuery == nil {
		t.Fatal("expected UPDATE product_reports query inside DeleteProductWithReportSync tx")
	}
	if len(reportSyncQuery.args) != 4 ||
		reportSyncQuery.args[0] != model.ReportStatusActionTaken ||
		reportSyncQuery.args[1] != "prod-del-sync-1" ||
		reportSyncQuery.args[2] != model.ReportStatusPending ||
		reportSyncQuery.args[3] != model.ReportStatusReviewed {
		t.Fatalf("unexpected report sync args: %+v", reportSyncQuery.args)
	}
}

func TestUpdateProductReportStatus_TransitionsAndPersistence(t *testing.T) {
	now := time.Now().UTC()

	t.Run("Valid transition PENDING -> REVIEWED commits update", func(t *testing.T) {
		tx := &fakeProductTx{}
		repo := NewProductRepository(nil).(*pgProductRepository)
		repo.beginTx = func(ctx context.Context) (pgx.Tx, error) {
			return &reportStatusTx{
				fakeProductTx: tx,
				initialReport: model.ProductReport{
					ID:         "rep-1",
					ProductID:  "prod-1",
					ReporterID: "user-1",
					Reason:     model.ReportReasonSpamOrDuplicate,
					Status:     model.ReportStatusPending,
					CreatedAt:  now,
					UpdatedAt:  now,
				},
			}, nil
		}

		rep, err := repo.UpdateProductReportStatus(context.Background(), "rep-1", model.ReportStatusReviewed)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if !tx.committed {
			t.Fatal("expected transaction to commit")
		}
		if rep.Status != model.ReportStatusReviewed {
			t.Fatalf("expected REVIEWED status, got %s", rep.Status)
		}
	})

	t.Run("Invalid transition DISMISSED -> ACTION_TAKEN rolls back", func(t *testing.T) {
		tx := &fakeProductTx{}
		repo := NewProductRepository(nil).(*pgProductRepository)
		repo.beginTx = func(ctx context.Context) (pgx.Tx, error) {
			return &reportStatusTx{
				fakeProductTx: tx,
				initialReport: model.ProductReport{
					ID:         "rep-2",
					ProductID:  "prod-1",
					ReporterID: "user-1",
					Reason:     model.ReportReasonOther,
					Status:     model.ReportStatusDismissed,
					CreatedAt:  now,
					UpdatedAt:  now,
				},
			}, nil
		}

		_, err := repo.UpdateProductReportStatus(context.Background(), "rep-2", model.ReportStatusActionTaken)
		if err == nil {
			t.Fatal("expected error for invalid transition DISMISSED -> ACTION_TAKEN")
		}
		if tx.committed {
			t.Fatal("expected transaction NOT to commit on invalid transition")
		}
		if !tx.rolledBack {
			t.Fatal("expected transaction to roll back on invalid transition")
		}
	})
}

type reportStatusTx struct {
	*fakeProductTx
	initialReport model.ProductReport
}

func (tx *reportStatusTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	tx.queries = append(tx.queries, recordedQuery{sql: sql, args: args})
	if strings.Contains(sql, "FROM product_reports") {
		return &fakeRow{
			scanFn: func(dest ...any) error {
				*(dest[0].(*string)) = tx.initialReport.ID
				*(dest[1].(*string)) = tx.initialReport.ProductID
				*(dest[2].(*string)) = tx.initialReport.ReporterID
				*(dest[3].(*model.ReportReason)) = tx.initialReport.Reason
				*(dest[4].(*string)) = tx.initialReport.Description
				*(dest[5].(*model.ReportStatus)) = tx.initialReport.Status
				*(dest[6].(*time.Time)) = tx.initialReport.CreatedAt
				*(dest[7].(*time.Time)) = tx.initialReport.UpdatedAt
				return nil
			},
		}
	}
	if strings.Contains(sql, "UPDATE product_reports") {
		return &fakeRow{
			scanFn: func(dest ...any) error {
				*(dest[0].(*time.Time)) = time.Now().UTC()
				return nil
			},
		}
	}
	return tx.fakeProductTx.QueryRow(ctx, sql, args...)
}

type deleteSyncTx struct {
	*fakeProductTx
	storeID string
}

func (tx *deleteSyncTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	tx.queries = append(tx.queries, recordedQuery{sql: sql, args: args})
	if strings.Contains(sql, "RETURNING store_id") {
		return &fakeRow{
			scanFn: func(dest ...any) error {
				*(dest[0].(*string)) = tx.storeID
				return nil
			},
		}
	}
	return tx.fakeProductTx.QueryRow(ctx, sql, args...)
}

func TestBuildProductOrderByClause_DeterministicAndAllModes(t *testing.T) {
	relExpr := "ts_rank(to_tsvector('english', name), plainto_tsquery('english', $1))"
	strPtr := func(s string) *string { return &s }

	cases := []struct {
		name     string
		sortBy   *string
		expected string
	}{
		{"Default relevance", nil, "(" + relExpr + ") DESC, created_at DESC, id ASC"},
		{"Explicit relevance", strPtr(dto.SortByRelevance), "(" + relExpr + ") DESC, created_at DESC, id ASC"},
		{"Price ascending", strPtr(dto.SortByPriceAsc), "price ASC, created_at DESC, id ASC"},
		{"Price descending", strPtr(dto.SortByPriceDesc), "price DESC, created_at DESC, id ASC"},
		{"Newest", strPtr(dto.SortByNewest), "created_at DESC, id ASC"},
		{"Popularity", strPtr(dto.SortByPopularity), "(COALESCE(sales_count, 0) * 1.0 + COALESCE(avg_rating, 0.0) * 5.0) DESC, sales_count DESC, avg_rating DESC, created_at DESC, id ASC"},
		{"Bestselling", strPtr(dto.SortByBestselling), "sales_count DESC, avg_rating DESC, created_at DESC, id ASC"},
		{"Rating", strPtr(dto.SortByRatingDesc), "avg_rating DESC, sales_count DESC, created_at DESC, id ASC"},
		{"Invalid fallback to relevance", strPtr("INVALID"), "(" + relExpr + ") DESC, created_at DESC, id ASC"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildProductOrderByClause(tc.sortBy, nil, relExpr)
			if got != tc.expected {
				t.Fatalf("expected %q, got %q", tc.expected, got)
			}
			if !strings.HasSuffix(got, "id ASC") {
				t.Fatalf("expected deterministic id ASC tie-breaker in %q", got)
			}
		})
	}
}
