package grpc_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	inventorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/inventory"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	inventoryGRPC "github.com/marees-godev/GoCart-Server/services/inventory-service/internal/grpc"
	"github.com/marees-godev/GoCart-Server/services/inventory-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/inventory-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/inventory-service/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type memoryWarehouseRepo struct {
	mu         sync.RWMutex
	warehouses map[uuid.UUID]*model.Warehouse
	invRepo    *memoryInventoryRepo
}

func newMemoryWarehouseRepo() repository.WarehouseRepository {
	return &memoryWarehouseRepo{
		warehouses: make(map[uuid.UUID]*model.Warehouse),
	}
}

func sameWarehouseOwner(a, b *model.Warehouse) bool {
	if a.StoreID != uuid.Nil || b.StoreID != uuid.Nil {
		return a.StoreID != uuid.Nil && a.StoreID == b.StoreID
	}
	return a.DeliveryPartnerID != uuid.Nil && a.DeliveryPartnerID == b.DeliveryPartnerID
}

func (r *memoryWarehouseRepo) CreateWarehouse(ctx context.Context, w *model.Warehouse) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, existing := range r.warehouses {
		if sameWarehouseOwner(existing, w) && existing.Code == w.Code {
			return appErrors.Conflict("warehouse code already exists for this owner")
		}
	}

	if w.ID == uuid.Nil {
		w.ID = uuid.New()
	}
	now := time.Now().UTC()
	if w.CreatedAt.IsZero() {
		w.CreatedAt = now
	}
	if w.UpdatedAt.IsZero() {
		w.UpdatedAt = now
	}
	r.warehouses[w.ID] = w
	return nil
}

func (r *memoryWarehouseRepo) GetWarehouseByID(ctx context.Context, partnerID, id uuid.UUID) (*model.Warehouse, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	w, ok := r.warehouses[id]
	if !ok {
		return nil, appErrors.NotFound("warehouse not found")
	}
	if partnerID != uuid.Nil && w.DeliveryPartnerID != partnerID {
		return nil, appErrors.NotFound("warehouse not found")
	}
	return w, nil
}

func (r *memoryWarehouseRepo) GetWarehousesByPartnerID(ctx context.Context, partnerID uuid.UUID) ([]*model.Warehouse, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var result []*model.Warehouse
	for _, w := range r.warehouses {
		if partnerID == uuid.Nil || w.DeliveryPartnerID == partnerID {
			result = append(result, w)
		}
	}
	return result, nil
}

func (r *memoryWarehouseRepo) GetAvailableWarehouses(ctx context.Context) ([]*model.Warehouse, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var result []*model.Warehouse
	for _, w := range r.warehouses {
		if w.IsActive {
			result = append(result, w)
		}
	}
	return result, nil
}

func (r *memoryWarehouseRepo) UpdateWarehouse(ctx context.Context, w *model.Warehouse) (*model.Warehouse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	existing, ok := r.warehouses[w.ID]
	if !ok {
		return nil, appErrors.NotFound("warehouse not found")
	}
	if w.DeliveryPartnerID != uuid.Nil && existing.DeliveryPartnerID != w.DeliveryPartnerID {
		return nil, appErrors.NotFound("warehouse not found")
	}

	for id, other := range r.warehouses {
		if id != w.ID && sameWarehouseOwner(other, w) && other.Code == w.Code {
			return nil, appErrors.Conflict("warehouse code already exists for this owner")
		}
	}

	w.UpdatedAt = time.Now().UTC()
	r.warehouses[w.ID] = w
	return w, nil
}

func (r *memoryWarehouseRepo) DeleteWarehouse(ctx context.Context, partnerID, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	w, ok := r.warehouses[id]
	if !ok {
		return appErrors.NotFound("warehouse not found")
	}
	if partnerID != uuid.Nil && w.DeliveryPartnerID != partnerID {
		return appErrors.NotFound("warehouse not found")
	}

	delete(r.warehouses, id)
	return nil
}

func (r *memoryWarehouseRepo) GetWarehouseByIDAndStore(ctx context.Context, storeID, id uuid.UUID) (*model.Warehouse, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	w, ok := r.warehouses[id]
	if !ok || (storeID != uuid.Nil && w.StoreID != storeID) {
		return nil, appErrors.NotFound("warehouse not found")
	}
	return w, nil
}

func (r *memoryWarehouseRepo) GetWarehousesByStoreID(ctx context.Context, storeID uuid.UUID) ([]*model.Warehouse, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var list []*model.Warehouse
	for _, w := range r.warehouses {
		if w.StoreID == storeID {
			list = append(list, w)
		}
	}
	return list, nil
}

func (r *memoryWarehouseRepo) DeleteStoreWarehouse(ctx context.Context, storeID, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	w, ok := r.warehouses[id]
	if !ok || (storeID != uuid.Nil && w.StoreID != storeID) {
		return appErrors.NotFound("warehouse not found")
	}
	delete(r.warehouses, id)
	return nil
}

func (r *memoryWarehouseRepo) HasActiveInventory(ctx context.Context, warehouseID uuid.UUID) (bool, error) {
	if r.invRepo == nil {
		return false, nil
	}
	r.invRepo.mu.RLock()
	defer r.invRepo.mu.RUnlock()
	whStr := warehouseID.String()
	for _, inv := range r.invRepo.inventories {
		if inv.WarehouseID != nil && *inv.WarehouseID == whStr && (inv.AvailableQuantity > 0 || inv.ReservedQuantity > 0) {
			return true, nil
		}
	}
	return false, nil
}

func (r *memoryWarehouseRepo) HasReservedInventory(ctx context.Context, warehouseID uuid.UUID) (bool, error) {
	if r.invRepo == nil {
		return false, nil
	}
	r.invRepo.mu.RLock()
	defer r.invRepo.mu.RUnlock()
	whStr := warehouseID.String()
	for _, inv := range r.invRepo.inventories {
		if inv.WarehouseID != nil && *inv.WarehouseID == whStr && inv.ReservedQuantity > 0 {
			return true, nil
		}
	}
	return false, nil
}

func setupWarehouseGRPCTestServer() (*inventoryGRPC.InventoryGRPCServer, repository.WarehouseRepository) {
	whRepo := newMemoryWarehouseRepo()
	svc := service.NewInventoryService(nil, nil, whRepo)
	server := inventoryGRPC.NewInventoryGRPCServer(svc)
	return server, whRepo
}

func TestInventoryGRPCServer_WarehouseCRUD(t *testing.T) {
	server, _ := setupWarehouseGRPCTestServer()
	ctx := context.Background()
	partnerID := uuid.NewString()

	// 1. CreateWarehouse
	createReq := &inventorypb.CreateWarehouseRequest{
		DeliveryPartnerId: partnerID,
		Name:              "Dallas Central Hub",
		Code:              "WH-DFW-01",
		Street:            "100 Main St",
		City:              "Dallas",
		State:             "TX",
		PostalCode:        "75001",
		IsActive:          true,
	}

	createResp, err := server.CreateWarehouse(ctx, createReq)
	if err != nil {
		t.Fatalf("CreateWarehouse failed: %v", err)
	}
	if createResp.Warehouse == nil || createResp.Warehouse.Id == "" {
		t.Fatalf("expected created warehouse with id")
	}
	warehouseID := createResp.Warehouse.Id

	// 2. Duplicate code conflict
	_, err = server.CreateWarehouse(ctx, createReq)
	if err == nil {
		t.Fatalf("expected error for duplicate code, got nil")
	}
	st, ok := status.FromError(err)
	if !ok || st.Code() != codes.AlreadyExists {
		t.Errorf("expected AlreadyExists, got %v", st.Code())
	}

	// 3. GetWarehouse
	getResp, err := server.GetWarehouse(ctx, &inventorypb.GetWarehouseRequest{
		DeliveryPartnerId: partnerID,
		Id:                warehouseID,
	})
	if err != nil {
		t.Fatalf("GetWarehouse failed: %v", err)
	}
	if getResp.Warehouse.Name != "Dallas Central Hub" {
		t.Errorf("expected name 'Dallas Central Hub', got %s", getResp.Warehouse.Name)
	}

	// 4. Partner Isolation check
	otherPartnerID := uuid.NewString()
	_, err = server.GetWarehouse(ctx, &inventorypb.GetWarehouseRequest{
		DeliveryPartnerId: otherPartnerID,
		Id:                warehouseID,
	})
	if err == nil {
		t.Fatalf("expected NotFound error for other partner accessing warehouse, got nil")
	}

	// 5. UpdateWarehouse
	newName := "Dallas North Hub"
	updateResp, err := server.UpdateWarehouse(ctx, &inventorypb.UpdateWarehouseRequest{
		DeliveryPartnerId: partnerID,
		Id:                warehouseID,
		Name:              &newName,
	})
	if err != nil {
		t.Fatalf("UpdateWarehouse failed: %v", err)
	}
	if updateResp.Warehouse.Name != newName {
		t.Errorf("expected updated name %s, got %s", newName, updateResp.Warehouse.Name)
	}

	// 6. ListWarehouses for partner
	listResp, err := server.ListWarehouses(ctx, &inventorypb.ListWarehousesRequest{
		DeliveryPartnerId: partnerID,
	})
	if err != nil {
		t.Fatalf("ListWarehouses failed: %v", err)
	}
	if len(listResp.Warehouses) != 1 {
		t.Errorf("expected 1 warehouse, got %d", len(listResp.Warehouses))
	}

	// 7. DeleteWarehouse
	delResp, err := server.DeleteWarehouse(ctx, &inventorypb.DeleteWarehouseRequest{
		DeliveryPartnerId: partnerID,
		Id:                warehouseID,
	})
	if err != nil {
		t.Fatalf("DeleteWarehouse failed: %v", err)
	}
	if !delResp.Success {
		t.Errorf("expected success true, got false")
	}

	// 8. Confirm deleted
	_, err = server.GetWarehouse(ctx, &inventorypb.GetWarehouseRequest{
		DeliveryPartnerId: partnerID,
		Id:                warehouseID,
	})
	if err == nil {
		t.Fatalf("expected NotFound after delete, got nil")
	}
}

func TestInventoryGRPCServer_CreateInventory_WithWarehouseID(t *testing.T) {
	ctx := context.Background()
	invRepo := newMemoryInventoryRepo()
	whRepo := newMemoryWarehouseRepo()
	svc := service.NewInventoryService(invRepo, nil, whRepo)
	server := inventoryGRPC.NewInventoryGRPCServer(svc)

	whResp, err := server.CreateWarehouse(ctx, &inventorypb.CreateWarehouseRequest{
		DeliveryPartnerId: uuid.NewString(),
		Name:              "Partner Hub",
		Code:              "WH-PARTNER-1",
		City:              "Austin",
		State:             "TX",
		IsActive:          true,
	})
	if err != nil {
		t.Fatalf("CreateWarehouse failed: %v", err)
	}
	whID := whResp.Warehouse.Id
	prodID := uuid.NewString()

	resp, err := server.CreateInventory(ctx, &inventorypb.CreateInventoryRequest{
		ProductId:       prodID,
		WarehouseId:     whID,
		InitialQuantity: 50,
		Sku:             "SKU-WH-TEST",
	})
	if err != nil {
		t.Fatalf("CreateInventory with WarehouseId failed: %v", err)
	}
	if resp.Inventory.WarehouseId != whID {
		t.Errorf("expected WarehouseId %s, got %s", whID, resp.Inventory.WarehouseId)
	}

	getResp, err := server.GetInventory(ctx, &inventorypb.GetInventoryRequest{
		InventoryId: resp.Inventory.InventoryId,
	})
	if err != nil {
		t.Fatalf("GetInventory failed: %v", err)
	}
	if getResp.Inventory.WarehouseId != whID {
		t.Errorf("expected fetched WarehouseId %s, got %s", whID, getResp.Inventory.WarehouseId)
	}
}

func TestInventoryGRPCServer_MerchantStoreWarehouseCRUDAndConstraints(t *testing.T) {
	mockCli := newMockProductClient()
	invRepo := newMemoryInventoryRepo().(*memoryInventoryRepo)
	whRepo := &memoryWarehouseRepo{
		warehouses: make(map[uuid.UUID]*model.Warehouse),
		invRepo:    invRepo,
	}
	svc := service.NewInventoryService(invRepo, mockCli, whRepo)
	server := inventoryGRPC.NewInventoryGRPCServer(svc)

	storeA := uuid.NewString()
	storeB := uuid.NewString()
	merchantA := uuid.NewString()
	merchantB := uuid.NewString()
	mockCli.merchantOwnership[storeA] = merchantA
	mockCli.merchantOwnership[storeB] = merchantB

	ctxA := auth.WithUser(context.Background(), &auth.UserContext{UserID: merchantA, Role: auth.RoleMerchant})
	ctxB := auth.WithUser(context.Background(), &auth.UserContext{UserID: merchantB, Role: auth.RoleMerchant})

	// 1. Non-owner merchant cannot create store warehouse
	if _, err := server.CreateWarehouse(ctxB, &inventorypb.CreateWarehouseRequest{
		StoreId: storeA, Name: "Unauthorized Hub", Code: "UNAUTH-01", City: "Austin", State: "TX", IsActive: true,
	}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("expected PermissionDenied for non-owner CreateWarehouse, got %v", err)
	}

	// 2. XOR ownership: cannot set both StoreId and DeliveryPartnerId
	if _, err := server.CreateWarehouse(ctxA, &inventorypb.CreateWarehouseRequest{
		DeliveryPartnerId: uuid.NewString(), StoreId: storeA, Name: "Dual", Code: "DUAL-01", City: "Austin", State: "TX", IsActive: true,
	}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument when both owners set, got %v", err)
	}

	// 3. Create warehouses in storeA and storeB with same code (both succeed)
	whA, err := server.CreateWarehouse(ctxA, &inventorypb.CreateWarehouseRequest{
		StoreId: storeA, Name: "Store A Hub", Code: "SHARED-01", City: "Austin", State: "TX", IsActive: true,
	})
	if err != nil || whA.Warehouse.StoreId != storeA || whA.Warehouse.DeliveryPartnerId != "" {
		t.Fatalf("CreateWarehouse storeA failed: resp=%+v err=%v", whA, err)
	}
	whB, err := server.CreateWarehouse(ctxB, &inventorypb.CreateWarehouseRequest{
		StoreId: storeB, Name: "Store B Hub", Code: "SHARED-01", City: "Dallas", State: "TX", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateWarehouse storeB failed: %v", err)
	}

	// 4. List and Get own warehouses
	listResp, err := server.ListWarehouses(ctxA, &inventorypb.ListWarehousesRequest{StoreId: storeA})
	if err != nil || len(listResp.Warehouses) != 1 {
		t.Fatalf("ListWarehouses storeA failed: len=%d err=%v", len(listResp.Warehouses), err)
	}
	getResp, err := server.GetWarehouse(ctxA, &inventorypb.GetWarehouseRequest{Id: whA.Warehouse.Id})
	if err != nil || getResp.Warehouse.Id != whA.Warehouse.Id {
		t.Fatalf("GetWarehouse own failed: err=%v", err)
	}

	// 5. Cross-merchant isolation (with or without StoreId)
	if _, err := server.GetWarehouse(ctxB, &inventorypb.GetWarehouseRequest{Id: whA.Warehouse.Id}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("expected PermissionDenied for cross-merchant GetWarehouse, got %v", err)
	}
	updName := "Hijacked"
	if _, err := server.UpdateWarehouse(ctxB, &inventorypb.UpdateWarehouseRequest{Id: whA.Warehouse.Id, Name: &updName}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("expected PermissionDenied for cross-merchant UpdateWarehouse, got %v", err)
	}
	if _, err := server.DeleteWarehouse(ctxB, &inventorypb.DeleteWarehouseRequest{Id: whA.Warehouse.Id}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("expected PermissionDenied for cross-merchant DeleteWarehouse, got %v", err)
	}

	// 6. Update own warehouse
	newName := "Store A Hub Updated"
	updResp, err := server.UpdateWarehouse(ctxA, &inventorypb.UpdateWarehouseRequest{Id: whA.Warehouse.Id, StoreId: storeA, Name: &newName})
	if err != nil || updResp.Warehouse.Name != newName {
		t.Fatalf("UpdateWarehouse failed: %v", err)
	}

	// 7. Create inventory referencing merchant-owned warehouse
	prodA := uuid.NewString()
	mockCli.AddProduct(prodA, storeA, "SKU-A", merchantA)
	invResp, err := server.CreateInventory(ctxA, &inventorypb.CreateInventoryRequest{
		MerchantId: merchantA, ProductId: prodA, WarehouseId: whA.Warehouse.Id, InitialQuantity: 10, Sku: "SKU-A",
	})
	if err != nil || invResp.Inventory.WarehouseId != whA.Warehouse.Id {
		t.Fatalf("CreateInventory in own merchant warehouse failed: %v", err)
	}

	// 8. Cannot create inventory in another merchant's warehouse or non-existent warehouse
	prodA2 := uuid.NewString()
	mockCli.AddProduct(prodA2, storeA, "SKU-A2", merchantA)
	if _, err := server.CreateInventory(ctxA, &inventorypb.CreateInventoryRequest{
		MerchantId: merchantA, ProductId: prodA2, WarehouseId: whB.Warehouse.Id, InitialQuantity: 5, Sku: "SKU-A2",
	}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("expected PermissionDenied for inventory in another merchant's warehouse, got %v", err)
	}
	if _, err := server.CreateInventory(ctxA, &inventorypb.CreateInventoryRequest{
		MerchantId: merchantA, ProductId: prodA2, WarehouseId: uuid.NewString(), InitialQuantity: 5, Sku: "SKU-A3",
	}); status.Code(err) != codes.NotFound {
		t.Fatalf("expected NotFound for non-existent warehouse, got %v", err)
	}

	// 9. Inventory constraint on DeleteWarehouse (active stock blocks delete)
	if _, err := server.DeleteWarehouse(ctxA, &inventorypb.DeleteWarehouseRequest{Id: whA.Warehouse.Id, StoreId: storeA}); status.Code(err) != codes.AlreadyExists {
		t.Fatalf("expected conflict (AlreadyExists) deleting warehouse with active inventory, got %v", err)
	}

	// 10. Inventory constraint on UpdateWarehouse (reserved stock blocks deactivation)
	if _, err := server.ReserveStock(ctxA, &inventorypb.ReserveStockRequest{
		OrderId: uuid.NewString(),
		Items:   []*inventorypb.ReservationItem{{ProductId: prodA, Quantity: 2}},
	}); err != nil {
		t.Fatalf("ReserveStock failed: %v", err)
	}
	inactive := false
	if _, err := server.UpdateWarehouse(ctxA, &inventorypb.UpdateWarehouseRequest{Id: whA.Warehouse.Id, IsActive: &inactive}); status.Code(err) != codes.AlreadyExists {
		t.Fatalf("expected conflict (AlreadyExists) deactivating warehouse with reserved inventory, got %v", err)
	}

	// 11. Empty warehouse whB can be deleted by owner
	if delResp, err := server.DeleteWarehouse(ctxB, &inventorypb.DeleteWarehouseRequest{Id: whB.Warehouse.Id, StoreId: storeB}); err != nil || !delResp.Success {
		t.Fatalf("expected empty warehouse deletion to succeed, got err=%v", err)
	}

	// 12. Merchant cannot use a delivery-partner warehouse for inventory creation
	partnerWh, err := server.CreateWarehouse(context.Background(), &inventorypb.CreateWarehouseRequest{
		DeliveryPartnerId: uuid.NewString(), Name: "DP Hub", Code: "DP-01", City: "Austin", State: "TX", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateWarehouse for delivery partner failed: %v", err)
	}
	if _, err := server.CreateInventory(ctxA, &inventorypb.CreateInventoryRequest{
		MerchantId: merchantA, ProductId: prodA2, WarehouseId: partnerWh.Warehouse.Id, InitialQuantity: 5, Sku: "SKU-DP-REJECT",
	}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("expected PermissionDenied when merchant creates inventory in delivery-partner warehouse, got %v", err)
	}

	// 13. Fail closed when merchant identity is missing for a store warehouse
	if _, err := server.CreateInventory(context.Background(), &inventorypb.CreateInventoryRequest{
		ProductId: prodA2, WarehouseId: whA.Warehouse.Id, InitialQuantity: 5, Sku: "SKU-NO-MERCH",
	}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("expected PermissionDenied when merchant identity is missing for store warehouse, got %v", err)
	}

	// 14. Fail closed when productClient is nil for a store warehouse
	svcNoClient := service.NewInventoryService(invRepo, nil, whRepo)
	serverNoClient := inventoryGRPC.NewInventoryGRPCServer(svcNoClient)
	if _, err := serverNoClient.CreateInventory(ctxA, &inventorypb.CreateInventoryRequest{
		MerchantId: merchantA, ProductId: prodA2, WarehouseId: whA.Warehouse.Id, InitialQuantity: 5, Sku: "SKU-NO-CLIENT",
	}); status.Code(err) != codes.Internal {
		t.Fatalf("expected Internal when store verification client is nil, got %v", err)
	}

	// 15. Fail closed when whRepo is nil and WarehouseId is provided
	svcNoWhRepo := service.NewInventoryService(invRepo, mockCli)
	serverNoWhRepo := inventoryGRPC.NewInventoryGRPCServer(svcNoWhRepo)
	if _, err := serverNoWhRepo.CreateInventory(ctxA, &inventorypb.CreateInventoryRequest{
		MerchantId: merchantA, ProductId: prodA2, WarehouseId: whA.Warehouse.Id, InitialQuantity: 5, Sku: "SKU-NO-WHREPO",
	}); status.Code(err) != codes.Internal {
		t.Fatalf("expected Internal when warehouse repository is nil, got %v", err)
	}
}
