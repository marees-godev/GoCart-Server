package graphql_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/99designs/gqlgen/graphql/handler"
	inventorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/inventory"
	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	gqlschema "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/resolvers"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	grpclib "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type stubInventoryGRPCClient struct {
	inventorypb.InventoryServiceClient
	stockByKey     map[string]*inventorypb.StockItem
	getStockCalls  int
	batchCalls     int
	batchErr       error
}

func (m *stubInventoryGRPCClient) GetStock(ctx context.Context, in *inventorypb.GetStockRequest, opts ...grpclib.CallOption) (*inventorypb.GetStockResponse, error) {
	m.getStockCalls++
	if in.VariantId != "" {
		if item, ok := m.stockByKey[in.ProductId+":"+in.VariantId]; ok {
			return &inventorypb.GetStockResponse{Stock: item}, nil
		}
		return nil, status.Error(codes.NotFound, "variant stock not found")
	}
	if item, ok := m.stockByKey[in.ProductId]; ok {
		return &inventorypb.GetStockResponse{Stock: item}, nil
	}
	return nil, status.Error(codes.NotFound, "product stock not found")
}

func (m *stubInventoryGRPCClient) GetBatchStock(ctx context.Context, in *inventorypb.GetBatchStockRequest, opts ...grpclib.CallOption) (*inventorypb.GetBatchStockResponse, error) {
	m.batchCalls++
	if m.batchErr != nil {
		return nil, m.batchErr
	}
	stocks := make([]*inventorypb.StockItem, 0, len(in.GetItems()))
	for _, it := range in.GetItems() {
		if it.VariantId != "" {
			if item, ok := m.stockByKey[it.ProductId+":"+it.VariantId]; ok {
				stocks = append(stocks, item)
			}
		} else if item, ok := m.stockByKey[it.ProductId]; ok {
			stocks = append(stocks, item)
		}
	}
	return &inventorypb.GetBatchStockResponse{Stocks: stocks}, nil
}

func (m *stubInventoryGRPCClient) GetInventory(ctx context.Context, in *inventorypb.GetInventoryRequest, opts ...grpclib.CallOption) (*inventorypb.GetInventoryResponse, error) {
	return &inventorypb.GetInventoryResponse{
		Inventory: &inventorypb.InventoryItem{
			InventoryId:       "inv-1",
			WarehouseId:       "wh-internal-1",
			ProductId:         in.ProductId,
			VariantId:         in.VariantId,
			Sku:               "SKU-1",
			AvailableQuantity: 10,
			ReservedQuantity:  2,
			LowStockThreshold: 5,
		},
	}, nil
}

type stubProductGRPCClient struct {
	productpb.ProductServiceClient
	products map[string]*productpb.Product
}

func (m *stubProductGRPCClient) GetProduct(ctx context.Context, in *productpb.GetProductRequest, opts ...grpclib.CallOption) (*productpb.GetProductResponse, error) {
	p, ok := m.products[in.Id]
	if !ok {
		return nil, status.Error(codes.NotFound, "product not found")
	}
	return &productpb.GetProductResponse{Product: cloneProtoProduct(p)}, nil
}

func (m *stubProductGRPCClient) ListProducts(ctx context.Context, in *productpb.ListProductsRequest, opts ...grpclib.CallOption) (*productpb.ListProductsResponse, error) {
	var list []*productpb.Product
	for _, p := range m.products {
		list = append(list, cloneProtoProduct(p))
	}
	return &productpb.ListProductsResponse{
		Products: list,
		Total:    int32(len(list)),
	}, nil
}

func (m *stubProductGRPCClient) SearchProducts(ctx context.Context, in *productpb.SearchProductsRequest, opts ...grpclib.CallOption) (*productpb.SearchProductsResponse, error) {
	var list []*productpb.Product
	for _, p := range m.products {
		list = append(list, cloneProtoProduct(p))
	}
	return &productpb.SearchProductsResponse{
		Products: list,
		Total:    int32(len(list)),
	}, nil
}

func cloneProtoProduct(p *productpb.Product) *productpb.Product {
	if p == nil {
		return nil
	}
	return proto.Clone(p).(*productpb.Product)
}

func executeGraphQL(t *testing.T, srv *handler.Server, user *auth.UserContext, query string, vars map[string]interface{}) map[string]interface{} {
	t.Helper()
	body, _ := json.Marshal(map[string]interface{}{
		"query":     query,
		"variables": vars,
	})
	req := httptest.NewRequest(http.MethodPost, "/graphql", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if user != nil {
		req = req.WithContext(auth.WithUser(req.Context(), user))
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode GraphQL response: %v, body=%s", err, rec.Body.String())
	}
	return resp
}

func TestGuestAndAuthStockAndProductSync(t *testing.T) {
	invClient := &stubInventoryGRPCClient{
		stockByKey: map[string]*inventorypb.StockItem{
			"prod-with-vars": {
				ProductId:         "prod-with-vars",
				AvailableQuantity: 0,
				ReservedQuantity:  0,
			},
			"prod-with-vars:var-1": {
				ProductId:         "prod-with-vars",
				VariantId:         "var-1",
				AvailableQuantity: 0,
				ReservedQuantity:  0,
			},
			"prod-with-vars:var-2": {
				ProductId:         "prod-with-vars",
				VariantId:         "var-2",
				AvailableQuantity: 0,
				ReservedQuantity:  0,
			},
			"prod-no-vars": {
				ProductId:         "prod-no-vars",
				AvailableQuantity: 0,
				ReservedQuantity:  0,
			},
		},
	}

	prodClient := &stubProductGRPCClient{
		products: map[string]*productpb.Product{
			"prod-with-vars": {
				Id:     "prod-with-vars",
				Name:   "T-Shirt",
				Status: "PUBLISHED",
				Variants: []*productpb.ProductVariant{
					{Id: "var-1", ProductId: "prod-with-vars", Sku: "TS-S", Name: "Small", Stock: 50, Status: "IN_STOCK"},
					{Id: "var-2", ProductId: "prod-with-vars", Sku: "TS-M", Name: "Medium", Stock: 50, Status: "IN_STOCK"},
				},
			},
			"prod-no-vars": {
				Id:     "prod-no-vars",
				Name:   "Mug",
				Status: "PUBLISHED",
			},
		},
	}

	res := resolvers.NewResolver(&grpc.Clients{
		InventoryClient: invClient,
		ProductClient:   prodClient,
	})
	execSchema, err := gqlschema.NewSchema(res)
	if err != nil {
		t.Fatalf("NewSchema failed: %v", err)
	}
	srv := handler.NewDefaultServer(execSchema)

	// 1. Guest user can query variant-level stock(productId, variantId) without UNAUTHORIZED
	stockQuery := `query($pid: ID!, $vid: String) { stock(productId: $pid, variantId: $vid) { productId variantId availableQuantity reservedQuantity } }`
	resp := executeGraphQL(t, srv, nil, stockQuery, map[string]interface{}{"pid": "prod-with-vars", "vid": "var-1"})
	if resp["errors"] != nil {
		t.Fatalf("expected guest variant stock query to succeed, got errors: %v", resp["errors"])
	}
	stockData := resp["data"].(map[string]interface{})["stock"].(map[string]interface{})
	if stockData["variantId"] != "var-1" || int(stockData["availableQuantity"].(float64)) != 0 {
		t.Fatalf("unexpected guest variant stock response: %+v", stockData)
	}

	// 2. Guest user can query product-level stock(productId) without variantId
	resp = executeGraphQL(t, srv, nil, stockQuery, map[string]interface{}{"pid": "prod-no-vars"})
	if resp["errors"] != nil {
		t.Fatalf("expected guest product stock query to succeed, got errors: %v", resp["errors"])
	}

	// 3. Authenticated customer can also query stock(productId, variantId)
	customer := &auth.UserContext{UserID: "cust-1", Role: auth.RoleCustomer}
	resp = executeGraphQL(t, srv, customer, stockQuery, map[string]interface{}{"pid": "prod-with-vars", "vid": "var-2"})
	if resp["errors"] != nil {
		t.Fatalf("expected authenticated customer stock query to succeed, got errors: %v", resp["errors"])
	}

	// 4. Guest user is still UNAUTHORIZED for internal inventory(productId, variantId) query
	invQuery := `query($pid: ID, $vid: String) { inventory(productId: $pid, variantId: $vid) { inventoryId warehouseId availableQuantity } }`
	resp = executeGraphQL(t, srv, nil, invQuery, map[string]interface{}{"pid": "prod-with-vars", "vid": "var-1"})
	if resp["errors"] == nil {
		t.Fatalf("expected UNAUTHORIZED error for guest inventory query, got nil")
	}

	// 5. Merchant user can still access inventory(productId, variantId)
	merchant := &auth.UserContext{UserID: "merch-1", Role: auth.RoleMerchant}
	resp = executeGraphQL(t, srv, merchant, invQuery, map[string]interface{}{"pid": "prod-with-vars", "vid": "var-1"})
	if resp["errors"] != nil {
		t.Fatalf("expected merchant inventory query to succeed, got errors: %v", resp["errors"])
	}

	// 6. Guest products query synchronizes stale stock (50 -> 0) and updates status from PUBLISHED to OUT_OF_STOCK
	// Verify it uses a single GetBatchStock call rather than N+1 GetStock calls.
	invClient.getStockCalls = 0
	invClient.batchCalls = 0
	productsQuery := `query { products { products { id status variants { id stock status } } } }`
	resp = executeGraphQL(t, srv, nil, productsQuery, nil)
	if resp["errors"] != nil {
		t.Fatalf("expected guest products query to succeed, got errors: %v", resp["errors"])
	}
	if invClient.getStockCalls != 0 || invClient.batchCalls != 1 {
		t.Fatalf("expected 0 GetStock calls and 1 GetBatchStock call, got getStock=%d batch=%d", invClient.getStockCalls, invClient.batchCalls)
	}
	prods := resp["data"].(map[string]interface{})["products"].(map[string]interface{})["products"].([]interface{})
	for _, raw := range prods {
		p := raw.(map[string]interface{})
		if p["status"] != "OUT_OF_STOCK" {
			t.Errorf("expected product %s status OUT_OF_STOCK when inventory=0, got %v", p["id"], p["status"])
		}
		if vars, ok := p["variants"].([]interface{}); ok {
			for _, rv := range vars {
				v := rv.(map[string]interface{})
				if int(v["stock"].(float64)) != 0 || v["status"] != "OUT_OF_STOCK" {
					t.Errorf("expected variant %v stock=0 and OUT_OF_STOCK, got stock=%v status=%v", v["id"], v["stock"], v["status"])
				}
			}
		}
	}

	// 7. After inventory restock on var-1 (0 -> 12), guest products query reflects stock=12 and status=PUBLISHED
	invClient.stockByKey["prod-with-vars:var-1"].AvailableQuantity = 12
	invClient.stockByKey["prod-with-vars"].AvailableQuantity = 12
	resp = executeGraphQL(t, srv, nil, productsQuery, nil)
	if resp["errors"] != nil {
		t.Fatalf("expected guest products query after restock to succeed, got errors: %v", resp["errors"])
	}
	prods = resp["data"].(map[string]interface{})["products"].(map[string]interface{})["products"].([]interface{})
	for _, raw := range prods {
		p := raw.(map[string]interface{})
		if p["id"] == "prod-with-vars" {
			if p["status"] != "PUBLISHED" {
				t.Errorf("expected prod-with-vars status PUBLISHED after restock, got %v", p["status"])
			}
			vars := p["variants"].([]interface{})
			for _, rv := range vars {
				v := rv.(map[string]interface{})
				if v["id"] == "var-1" && (int(v["stock"].(float64)) != 12 || v["status"] != "IN_STOCK") {
					t.Errorf("expected var-1 stock=12 IN_STOCK, got stock=%v status=%v", v["stock"], v["status"])
				}
				if v["id"] == "var-2" && (int(v["stock"].(float64)) != 0 || v["status"] != "OUT_OF_STOCK") {
					t.Errorf("expected var-2 stock=0 OUT_OF_STOCK, got stock=%v status=%v", v["stock"], v["status"])
				}
			}
		}
	}

	// 8. Low-stock threshold handling: 0 -> 3 (threshold 5) => LOW_STOCK; then 3 -> 12 => IN_STOCK
	invClient.stockByKey["prod-with-vars:var-2"].AvailableQuantity = 3
	invClient.stockByKey["prod-with-vars:var-2"].LowStockThreshold = 5
	resp = executeGraphQL(t, srv, nil, productsQuery, nil)
	if resp["errors"] != nil {
		t.Fatalf("expected guest products query for low stock to succeed, got errors: %v", resp["errors"])
	}
	prods = resp["data"].(map[string]interface{})["products"].(map[string]interface{})["products"].([]interface{})
	for _, raw := range prods {
		p := raw.(map[string]interface{})
		if p["id"] == "prod-with-vars" {
			vars := p["variants"].([]interface{})
			for _, rv := range vars {
				v := rv.(map[string]interface{})
				if v["id"] == "var-2" && (int(v["stock"].(float64)) != 3 || v["status"] != "LOW_STOCK") {
					t.Errorf("expected var-2 stock=3 LOW_STOCK, got stock=%v status=%v", v["stock"], v["status"])
				}
			}
		}
	}

	// Variant previously marked LOW_STOCK transitions to IN_STOCK when quantity exceeds threshold
	prodClient.products["prod-with-vars"].Variants[1].Status = "LOW_STOCK"
	invClient.stockByKey["prod-with-vars:var-2"].AvailableQuantity = 12
	resp = executeGraphQL(t, srv, nil, productsQuery, nil)
	if resp["errors"] != nil {
		t.Fatalf("expected guest products query after restock above threshold to succeed, got errors: %v", resp["errors"])
	}
	prods = resp["data"].(map[string]interface{})["products"].(map[string]interface{})["products"].([]interface{})
	for _, raw := range prods {
		p := raw.(map[string]interface{})
		if p["id"] == "prod-with-vars" {
			vars := p["variants"].([]interface{})
			for _, rv := range vars {
				v := rv.(map[string]interface{})
				if v["id"] == "var-2" && (int(v["stock"].(float64)) != 12 || v["status"] != "IN_STOCK") {
					t.Errorf("expected var-2 stock=12 IN_STOCK, got stock=%v status=%v", v["stock"], v["status"])
				}
			}
		}
	}
}

func TestProductAvailableQuantity_AllQueriesAndEdgeCases(t *testing.T) {
	invClient := &stubInventoryGRPCClient{
		stockByKey: map[string]*inventorypb.StockItem{
			"prod-with-vars:var-1": {
				ProductId:         "prod-with-vars",
				VariantId:         "var-1",
				AvailableQuantity: 7,
				LowStockThreshold: 5,
			},
			"prod-with-vars:var-2": {
				ProductId:         "prod-with-vars",
				VariantId:         "var-2",
				AvailableQuantity: 3,
				LowStockThreshold: 4,
			},
			"prod-no-vars": {
				ProductId:         "prod-no-vars",
				AvailableQuantity: 19,
				LowStockThreshold: 5,
			},
		},
	}

	prodClient := &stubProductGRPCClient{
		products: map[string]*productpb.Product{
			"prod-with-vars": {
				Id:     "prod-with-vars",
				Name:   "Sneakers",
				Status: "PUBLISHED",
				Variants: []*productpb.ProductVariant{
					{Id: "var-1", ProductId: "prod-with-vars", Sku: "SN-1", Name: "Size 8", Stock: 1, Status: "IN_STOCK"},
					{Id: "var-2", ProductId: "prod-with-vars", Sku: "SN-2", Name: "Size 9", Stock: 1, Status: "IN_STOCK"},
				},
			},
			"prod-no-vars": {
				Id:     "prod-no-vars",
				Name:   "Backpack",
				Status: "PUBLISHED",
			},
			"prod-missing-inv": {
				Id:     "prod-missing-inv",
				Name:   "Unstocked Item",
				Status: "PUBLISHED",
			},
		},
	}

	res := resolvers.NewResolver(&grpc.Clients{
		InventoryClient: invClient,
		ProductClient:   prodClient,
	})
	execSchema, err := gqlschema.NewSchema(res)
	if err != nil {
		t.Fatalf("NewSchema failed: %v", err)
	}
	srv := handler.NewDefaultServer(execSchema)

	// 1. products query returns availableQuantity for with-variants, without-variants, and missing inventory
	productsQ := `query { products { products { id availableQuantity status variants { id availableQuantity lowStockThreshold status } } } }`
	resp := executeGraphQL(t, srv, nil, productsQ, nil)
	if resp["errors"] != nil {
		t.Fatalf("products query failed: %v", resp["errors"])
	}
	if invClient.getStockCalls != 0 || invClient.batchCalls != 1 {
		t.Fatalf("expected 0 GetStock calls and 1 GetBatchStock call, got getStock=%d batch=%d", invClient.getStockCalls, invClient.batchCalls)
	}
	prods := resp["data"].(map[string]interface{})["products"].(map[string]interface{})["products"].([]interface{})
	byID := make(map[string]map[string]interface{})
	for _, raw := range prods {
		p := raw.(map[string]interface{})
		byID[p["id"].(string)] = p
	}
	if int(byID["prod-with-vars"]["availableQuantity"].(float64)) != 10 {
		t.Fatalf("expected prod-with-vars availableQuantity=10, got %v", byID["prod-with-vars"]["availableQuantity"])
	}
	if int(byID["prod-no-vars"]["availableQuantity"].(float64)) != 19 {
		t.Fatalf("expected prod-no-vars availableQuantity=19, got %v", byID["prod-no-vars"]["availableQuantity"])
	}
	if int(byID["prod-missing-inv"]["availableQuantity"].(float64)) != 0 || byID["prod-missing-inv"]["status"] != "PUBLISHED" {
		t.Fatalf("expected prod-missing-inv availableQuantity=0 and status=PUBLISHED, got %+v", byID["prod-missing-inv"])
	}
	vars := byID["prod-with-vars"]["variants"].([]interface{})
	for _, rv := range vars {
		v := rv.(map[string]interface{})
		if v["id"] == "var-2" {
			if int(v["availableQuantity"].(float64)) != 3 || int(v["lowStockThreshold"].(float64)) != 4 || v["status"] != "LOW_STOCK" {
				t.Fatalf("expected var-2 avail=3 threshold=4 LOW_STOCK, got %+v", v)
			}
		}
	}

	// 2. searchProducts query returns availableQuantity
	searchQ := `query { searchProducts(query: "test") { products { id availableQuantity variants { id availableQuantity } } } }`
	resp = executeGraphQL(t, srv, nil, searchQ, nil)
	if resp["errors"] != nil {
		t.Fatalf("searchProducts query failed: %v", resp["errors"])
	}
	sProds := resp["data"].(map[string]interface{})["searchProducts"].(map[string]interface{})["products"].([]interface{})
	if len(sProds) != 3 {
		t.Fatalf("expected 3 products from searchProducts, got %d", len(sProds))
	}

	// 3. product(id) query returns availableQuantity for both with-variants and without-variants
	singleQ := `query($id: ID!) { product(id: $id) { id availableQuantity variants { id availableQuantity } } }`
	resp = executeGraphQL(t, srv, nil, singleQ, map[string]interface{}{"id": "prod-no-vars"})
	if resp["errors"] != nil {
		t.Fatalf("product(id) query failed: %v", resp["errors"])
	}
	singleP := resp["data"].(map[string]interface{})["product"].(map[string]interface{})
	if int(singleP["availableQuantity"].(float64)) != 19 {
		t.Fatalf("expected single product availableQuantity=19, got %v", singleP["availableQuantity"])
	}

	// 4. Inventory service failure degrades gracefully without failing product queries
	invClient.batchErr = status.Error(codes.Unavailable, "inventory down")
	resp = executeGraphQL(t, srv, nil, productsQ, nil)
	if resp["errors"] != nil {
		t.Fatalf("expected graceful degradation when inventory fails, got errors: %v", resp["errors"])
	}
}
