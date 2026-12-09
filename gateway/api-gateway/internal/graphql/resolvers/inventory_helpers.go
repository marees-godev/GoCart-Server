package resolvers

import (
	"context"
	"strings"

	inventorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/inventory"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/grpcclient"
)

func requireAuthUser(ctx context.Context) (*auth.UserContext, error) {
	userCtx, ok := auth.UserFromContext(ctx)
	if !ok || userCtx == nil {
		if u, ok2 := auth.FromContext(ctx); ok2 && u != nil {
			return u, nil
		}
		return nil, appErrors.Unauthorized("authentication required")
	}
	return userCtx, nil
}

func verifyStoreOwnership(ctx context.Context, storeClient storepb.StoreServiceClient, storeID string) (*storepb.Store, error) {
	userCtx, err := requireAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	cleanedStoreID := strings.TrimSpace(storeID)
	if cleanedStoreID == "" {
		return nil, appErrors.BadRequest("storeId is required")
	}
	if storeClient == nil {
		return nil, appErrors.Internal(nil, "store service client unavailable")
	}

	res, err := storeClient.GetStore(ctx, &storepb.GetStoreRequest{Id: cleanedStoreID})
	if err != nil {
		return nil, grpcclient.TranslateGRPCError(err)
	}
	if res == nil || res.Store == nil {
		return nil, appErrors.NotFound("store not found")
	}

	if strings.EqualFold(userCtx.Role, auth.RoleAdmin) {
		return res.Store, nil
	}
	if !strings.EqualFold(userCtx.Role, auth.RoleMerchant) || res.Store.MerchantId != userCtx.UserID {
		return nil, appErrors.Forbidden("you do not own this store")
	}

	return res.Store, nil
}

func resolveMerchantStoreID(ctx context.Context, storeClient storepb.StoreServiceClient, inputStoreID *string) (string, error) {
	userCtx, err := requireAuthUser(ctx)
	if err != nil {
		return "", err
	}

	if inputStoreID != nil && strings.TrimSpace(*inputStoreID) != "" {
		st, err := verifyStoreOwnership(ctx, storeClient, *inputStoreID)
		if err != nil {
			return "", err
		}
		return st.Id, nil
	}

	if strings.EqualFold(userCtx.Role, auth.RoleMerchant) {
		if storeClient == nil {
			return "", appErrors.Internal(nil, "store service client unavailable")
		}
		res, err := storeClient.ListStores(ctx, &storepb.ListStoresRequest{
			MerchantId: userCtx.UserID,
			Limit:      1,
			Offset:     0,
		})
		if err != nil {
			return "", grpcclient.TranslateGRPCError(err)
		}
		if res == nil || len(res.Stores) == 0 || res.Stores[0] == nil {
			return "", appErrors.NotFound("no store found for merchant")
		}
		return res.Stores[0].Id, nil
	}

	return "", appErrors.BadRequest("storeId is required")
}

func resolveWarehouseOwner(ctx context.Context, storeClient storepb.StoreServiceClient, inputPartnerID, inputStoreID *string, requireStoreID bool) (partnerID string, storeID string, err error) {
	userCtx, err := requireAuthUser(ctx)
	if err != nil {
		return "", "", err
	}

	optionalPartnerID := ""
	if inputPartnerID != nil {
		optionalPartnerID = strings.TrimSpace(*inputPartnerID)
	}

	if strings.EqualFold(userCtx.Role, auth.RoleMerchant) {
		if optionalPartnerID != "" {
			return "", "", appErrors.Forbidden("merchants cannot manage delivery partner warehouses")
		}
		if (inputStoreID == nil || strings.TrimSpace(*inputStoreID) == "") && !requireStoreID {
			return "", "", nil
		}
		sID, err := resolveMerchantStoreID(ctx, storeClient, inputStoreID)
		if err != nil {
			return "", "", err
		}
		return "", sID, nil
	}

	if inputStoreID != nil && strings.TrimSpace(*inputStoreID) != "" && strings.EqualFold(userCtx.Role, auth.RoleAdmin) {
		sID, err := resolveMerchantStoreID(ctx, storeClient, inputStoreID)
		if err != nil {
			return "", "", err
		}
		return optionalPartnerID, sID, nil
	}

	pID, err := resolveDeliveryPartnerID(ctx, inputPartnerID)
	if err != nil {
		return "", "", err
	}
	return pID, "", nil
}

func (r *Resolver) getInventoryClient() inventorypb.InventoryServiceClient {
	if r.Clients != nil && r.Clients.InventoryClient != nil {
		return r.Clients.InventoryClient
	}
	if r.ClientMgr != nil && r.ClientMgr.InventoryClient != nil {
		return r.ClientMgr.InventoryClient
	}
	return nil
}
