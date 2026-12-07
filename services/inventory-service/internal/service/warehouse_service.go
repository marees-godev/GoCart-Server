package service

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/inventory-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/inventory-service/internal/model"
)

func parseRequiredUUID(raw, field string) (uuid.UUID, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return uuid.Nil, appErrors.BadRequest(field + " is required")
	}
	id, err := uuid.Parse(cleaned)
	if err != nil {
		return uuid.Nil, appErrors.BadRequest("invalid " + field + " uuid format")
	}
	return id, nil
}

func parseOptionalUUID(raw, field string) (uuid.UUID, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return uuid.Nil, nil
	}
	id, err := uuid.Parse(cleaned)
	if err != nil {
		return uuid.Nil, appErrors.BadRequest("invalid " + field + " uuid format")
	}
	return id, nil
}

func isMerchantUser(ctx context.Context) bool {
	user, ok := auth.UserFromContext(ctx)
	return ok && user != nil && strings.EqualFold(user.Role, auth.RoleMerchant)
}

func (s *inventoryService) verifyStoreOwnership(ctx context.Context, storeID string) error {
	user, ok := auth.UserFromContext(ctx)
	if !ok || user == nil || !strings.EqualFold(user.Role, auth.RoleMerchant) {
		return nil
	}
	if s.productClient == nil {
		return appErrors.Internal(nil, "store verification client unavailable")
	}
	owned, err := s.productClient.VerifyStoreMerchant(ctx, user.UserID, storeID)
	if err != nil {
		return err
	}
	if !owned {
		return appErrors.Forbidden("you do not own this store")
	}
	return nil
}

func (s *inventoryService) verifyMerchantWarehouseOwnership(ctx context.Context, wh *model.Warehouse) error {
	if !isMerchantUser(ctx) {
		return nil
	}
	if wh.StoreID == uuid.Nil {
		return appErrors.Forbidden("you do not own this warehouse")
	}
	return s.verifyStoreOwnership(ctx, wh.StoreID.String())
}

func (s *inventoryService) CreateWarehouse(ctx context.Context, partnerID string, req *dto.CreateWarehouseRequest) (*model.Warehouse, error) {
	if s.whRepo == nil {
		return nil, appErrors.Internal(nil, "warehouse repository is not configured")
	}
	if req == nil {
		return nil, appErrors.BadRequest("warehouse payload is required")
	}

	targetPartner := strings.TrimSpace(partnerID)
	if targetPartner == "" && strings.TrimSpace(req.DeliveryPartnerID) != "" {
		targetPartner = strings.TrimSpace(req.DeliveryPartnerID)
	}
	targetStore := strings.TrimSpace(req.StoreID)

	if targetPartner == "" && targetStore == "" {
		return nil, appErrors.BadRequest("delivery_partner_id or store_id is required")
	}
	if targetPartner != "" && targetStore != "" {
		return nil, appErrors.BadRequest("warehouse must belong to either delivery_partner_id or store_id, not both")
	}

	partnerUUID, err := parseOptionalUUID(targetPartner, "delivery_partner_id")
	if err != nil {
		return nil, err
	}
	storeUUID, err := parseOptionalUUID(targetStore, "store_id")
	if err != nil {
		return nil, err
	}

	if storeUUID != uuid.Nil {
		if err := s.verifyStoreOwnership(ctx, storeUUID.String()); err != nil {
			return nil, err
		}
	} else if isMerchantUser(ctx) {
		return nil, appErrors.BadRequest("store_id is required for merchant warehouses")
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, appErrors.BadRequest("warehouse name is required")
	}
	code := strings.TrimSpace(req.Code)
	if code == "" {
		return nil, appErrors.BadRequest("warehouse code is required")
	}
	city := strings.TrimSpace(req.City)
	if city == "" {
		return nil, appErrors.BadRequest("city is required")
	}
	state := strings.TrimSpace(req.State)
	if state == "" {
		return nil, appErrors.BadRequest("state is required")
	}

	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	now := time.Now().UTC()
	warehouse := &model.Warehouse{
		ID:                uuid.New(),
		DeliveryPartnerID: partnerUUID,
		StoreID:           storeUUID,
		Name:              name,
		Code:              code,
		Street:            strings.TrimSpace(req.Street),
		City:              city,
		State:             state,
		PostalCode:        strings.TrimSpace(req.PostalCode),
		IsActive:          isActive,
		CreatedAt:         now,
		UpdatedAt:         now,
	}

	if err := s.whRepo.CreateWarehouse(ctx, warehouse); err != nil {
		return nil, err
	}
	return warehouse, nil
}

func (s *inventoryService) UpdateWarehouse(ctx context.Context, partnerID string, warehouseID string, req *dto.UpdateWarehouseRequest) (*model.Warehouse, error) {
	if s.whRepo == nil {
		return nil, appErrors.Internal(nil, "warehouse repository is not configured")
	}

	partnerUUID, err := parseOptionalUUID(partnerID, "delivery_partner_id")
	if err != nil {
		return nil, err
	}
	warehouseUUID, err := parseRequiredUUID(warehouseID, "warehouse_id")
	if err != nil {
		return nil, err
	}

	var existing *model.Warehouse
	if req != nil && strings.TrimSpace(req.StoreID) != "" {
		storeUUID, parseErr := parseRequiredUUID(req.StoreID, "store_id")
		if parseErr != nil {
			return nil, parseErr
		}
		if err := s.verifyStoreOwnership(ctx, storeUUID.String()); err != nil {
			return nil, err
		}
		existing, err = s.whRepo.GetWarehouseByIDAndStore(ctx, storeUUID, warehouseUUID)
	} else {
		existing, err = s.whRepo.GetWarehouseByID(ctx, partnerUUID, warehouseUUID)
		if err == nil && existing != nil {
			if ownErr := s.verifyMerchantWarehouseOwnership(ctx, existing); ownErr != nil {
				return nil, ownErr
			}
		}
	}
	if err != nil {
		return nil, err
	}

	if req != nil {
		if req.IsActive != nil && !*req.IsActive && existing.IsActive {
			hasReserved, resErr := s.whRepo.HasReservedInventory(ctx, warehouseUUID)
			if resErr != nil {
				return nil, resErr
			}
			if hasReserved {
				return nil, appErrors.Conflict("cannot deactivate warehouse with reserved inventory")
			}
		}
		if req.Name != nil {
			existing.Name = strings.TrimSpace(*req.Name)
		}
		if req.Code != nil {
			existing.Code = strings.TrimSpace(*req.Code)
		}
		if req.Street != nil {
			existing.Street = strings.TrimSpace(*req.Street)
		}
		if req.City != nil {
			existing.City = strings.TrimSpace(*req.City)
		}
		if req.State != nil {
			existing.State = strings.TrimSpace(*req.State)
		}
		if req.PostalCode != nil {
			existing.PostalCode = strings.TrimSpace(*req.PostalCode)
		}
		if req.IsActive != nil {
			existing.IsActive = *req.IsActive
		}
	}
	existing.UpdatedAt = time.Now().UTC()

	return s.whRepo.UpdateWarehouse(ctx, existing)
}

func (s *inventoryService) DeleteWarehouse(ctx context.Context, partnerID string, warehouseID string) error {
	if s.whRepo == nil {
		return appErrors.Internal(nil, "warehouse repository is not configured")
	}

	partnerUUID, err := parseOptionalUUID(partnerID, "delivery_partner_id")
	if err != nil {
		return err
	}
	warehouseUUID, err := parseRequiredUUID(warehouseID, "warehouse_id")
	if err != nil {
		return err
	}

	if isMerchantUser(ctx) {
		wh, err := s.whRepo.GetWarehouseByID(ctx, partnerUUID, warehouseUUID)
		if err != nil {
			return err
		}
		if err := s.verifyMerchantWarehouseOwnership(ctx, wh); err != nil {
			return err
		}
	}

	hasActive, err := s.whRepo.HasActiveInventory(ctx, warehouseUUID)
	if err != nil {
		return err
	}
	if hasActive {
		return appErrors.Conflict("cannot delete warehouse with active or reserved inventory")
	}

	return s.whRepo.DeleteWarehouse(ctx, partnerUUID, warehouseUUID)
}

func (s *inventoryService) DeleteStoreWarehouse(ctx context.Context, storeID string, warehouseID string) error {
	if s.whRepo == nil {
		return appErrors.Internal(nil, "warehouse repository is not configured")
	}

	storeUUID, err := parseRequiredUUID(storeID, "store_id")
	if err != nil {
		return err
	}
	if err := s.verifyStoreOwnership(ctx, storeUUID.String()); err != nil {
		return err
	}

	warehouseUUID, err := parseRequiredUUID(warehouseID, "warehouse_id")
	if err != nil {
		return err
	}

	hasActive, err := s.whRepo.HasActiveInventory(ctx, warehouseUUID)
	if err != nil {
		return err
	}
	if hasActive {
		return appErrors.Conflict("cannot delete warehouse with active or reserved inventory")
	}

	return s.whRepo.DeleteStoreWarehouse(ctx, storeUUID, warehouseUUID)
}

func (s *inventoryService) GetWarehouseByID(ctx context.Context, partnerID string, warehouseID string) (*model.Warehouse, error) {
	if s.whRepo == nil {
		return nil, appErrors.Internal(nil, "warehouse repository is not configured")
	}

	warehouseUUID, err := parseRequiredUUID(warehouseID, "warehouse_id")
	if err != nil {
		return nil, err
	}
	partnerUUID, err := parseOptionalUUID(partnerID, "delivery_partner_id")
	if err != nil {
		return nil, err
	}

	wh, err := s.whRepo.GetWarehouseByID(ctx, partnerUUID, warehouseUUID)
	if err != nil {
		return nil, err
	}
	if err := s.verifyMerchantWarehouseOwnership(ctx, wh); err != nil {
		return nil, err
	}
	return wh, nil
}

func (s *inventoryService) GetStoreWarehouseByID(ctx context.Context, storeID string, warehouseID string) (*model.Warehouse, error) {
	if s.whRepo == nil {
		return nil, appErrors.Internal(nil, "warehouse repository is not configured")
	}

	storeUUID, err := parseRequiredUUID(storeID, "store_id")
	if err != nil {
		return nil, err
	}
	if err := s.verifyStoreOwnership(ctx, storeUUID.String()); err != nil {
		return nil, err
	}

	warehouseUUID, err := parseRequiredUUID(warehouseID, "warehouse_id")
	if err != nil {
		return nil, err
	}

	return s.whRepo.GetWarehouseByIDAndStore(ctx, storeUUID, warehouseUUID)
}

func (s *inventoryService) GetPartnerWarehouses(ctx context.Context, partnerID string) ([]*model.Warehouse, error) {
	if s.whRepo == nil {
		return nil, appErrors.Internal(nil, "warehouse repository is not configured")
	}

	partnerUUID, err := parseOptionalUUID(partnerID, "delivery_partner_id")
	if err != nil {
		return nil, err
	}

	return s.whRepo.GetWarehousesByPartnerID(ctx, partnerUUID)
}

func (s *inventoryService) GetStoreWarehouses(ctx context.Context, storeID string) ([]*model.Warehouse, error) {
	if s.whRepo == nil {
		return nil, appErrors.Internal(nil, "warehouse repository is not configured")
	}

	storeUUID, err := parseRequiredUUID(storeID, "store_id")
	if err != nil {
		return nil, err
	}
	if err := s.verifyStoreOwnership(ctx, storeUUID.String()); err != nil {
		return nil, err
	}

	return s.whRepo.GetWarehousesByStoreID(ctx, storeUUID)
}

func (s *inventoryService) GetAvailableWarehouses(ctx context.Context) ([]*model.Warehouse, error) {
	if s.whRepo == nil {
		return nil, appErrors.Internal(nil, "warehouse repository is not configured")
	}

	return s.whRepo.GetAvailableWarehouses(ctx)
}
