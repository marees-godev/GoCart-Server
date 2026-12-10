package resolvers

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	deliverypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/delivery"
	merchantpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/merchant"
	orderpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/order"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	userpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/user"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/grpcclient"
	"github.com/marees-godev/GoCart-Server/pkg/logger"
	"github.com/marees-godev/GoCart-Server/pkg/middleware"
)

func (r *Resolver) ensureUserProfileExists(ctx context.Context, userID string) {
	if r == nil || r.Clients == nil || r.Clients.UserClient == nil || userID == "" {
		return
	}
	if _, err := r.Clients.UserClient.GetUser(ctx, &userpb.GetUserRequest{Id: userID}); err == nil {
		return
	}

	userCtx, _ := auth.UserFromContext(ctx)
	email := ""
	firstName := "User"
	lastName := "Account"
	if userCtx != nil && userCtx.Email != "" {
		email = userCtx.Email
	}

	if r.Clients.MerchantClient != nil {
		mResp, mErr := r.Clients.MerchantClient.GetMerchant(ctx, &merchantpb.GetMerchantRequest{Id: userID})
		if mErr == nil && mResp != nil && mResp.Merchant != nil {
			if mResp.Merchant.BusinessEmail != "" {
				email = mResp.Merchant.BusinessEmail
			}
			if mResp.Merchant.FirstName != "" {
				firstName = mResp.Merchant.FirstName
			}
			if mResp.Merchant.LastName != "" {
				lastName = mResp.Merchant.LastName
			}
		}
	}

	if (email == "" || firstName == "User") && r.Clients.DeliveryClient != nil {
		dResp, dErr := r.Clients.DeliveryClient.GetPartnerProfile(ctx, &deliverypb.GetPartnerProfileRequest{PartnerId: userID})
		if dErr == nil && dResp != nil && dResp.Profile != nil {
			if dResp.Profile.Email != "" {
				email = dResp.Profile.Email
			}
			if dResp.Profile.CompanyName != "" {
				firstName = dResp.Profile.CompanyName
				lastName = "Partner"
			}
		}
	}

	if email == "" {
		email = userID + "@gocart.internal"
	}

	_, _ = r.Clients.UserClient.CreateUser(ctx, &userpb.CreateUserRequest{
		Id:        userID,
		Email:     email,
		FirstName: firstName,
		LastName:  lastName,
	})
}

func (r *Resolver) authorizeDeliveryPartnerCustomerAddresses(ctx context.Context, userCtx *auth.UserContext, authID, customerUserID string) (map[string]struct{}, error) {
	if r.Clients.DeliveryClient == nil {
		return nil, appErrors.Internal(nil, "delivery service client unavailable")
	}
	orderClient, oErr := r.getOrderClient()
	if oErr != nil {
		return nil, grpcclient.TranslateGRPCError(oErr)
	}
	if orderClient == nil {
		return nil, appErrors.Internal(nil, "order service unavailable")
	}

	partnerID := strings.TrimSpace(userCtx.PartnerID)
	if partnerID == "" {
		partnerID = authID
	}

	internalCtx := context.Background()
	if reqID := middleware.GetRequestID(ctx); reqID != "" {
		internalCtx = logger.WithRequestID(internalCtx, reqID)
	}

	const pageSize int32 = 100
	var offset int32
	var deliveriesChecked int
	authorized := false
	allowedAddressIDs := make(map[string]struct{})

	for {
		listResp, err := r.Clients.DeliveryClient.ListDeliveries(ctx, &deliverypb.ListDeliveriesRequest{
			DeliveryPartner: partnerID,
			Limit:           pageSize,
			Offset:          offset,
		})
		if err != nil {
			return nil, grpcclient.TranslateGRPCError(err)
		}

		deliveries := listResp.GetDeliveries()
		deliveriesChecked += len(deliveries)
		for _, d := range deliveries {
			if d == nil {
				continue
			}

			var matchedCustomer bool
			var orderShippingAddrID string

			if orderID := strings.TrimSpace(d.GetOrderId()); orderID != "" {
				orderResp, err := orderClient.GetOrder(internalCtx, &orderpb.GetOrderRequest{Id: orderID})
				if err == nil && orderResp != nil && orderResp.Order != nil {
					orderShippingAddrID = strings.TrimSpace(orderResp.Order.GetShippingAddressId())
					if strings.EqualFold(strings.TrimSpace(orderResp.Order.UserId), customerUserID) {
						matchedCustomer = true
					}
				}
			}

			if !matchedCustomer {
				if addrUID := extractUserIDFromShippingAddress(d.GetShippingAddress()); addrUID != "" && strings.EqualFold(addrUID, customerUserID) {
					matchedCustomer = true
				}
			}

			if !matchedCustomer {
				continue
			}

			authorized = true
			if addrID := strings.TrimSpace(d.GetShippingAddressId()); addrID != "" {
				allowedAddressIDs[addrID] = struct{}{}
			} else if orderShippingAddrID != "" {
				allowedAddressIDs[orderShippingAddrID] = struct{}{}
			}
		}

		offset += int32(len(deliveries))
		if len(deliveries) == 0 || int64(offset) >= int64(listResp.GetTotal()) {
			break
		}
	}

	if !authorized {
		slog.WarnContext(ctx, "delivery partner address access denied: no matching assigned delivery",
			"auth_id", authID,
			"partner_id", partnerID,
			"customer_user_id", customerUserID,
			"deliveries_checked", deliveriesChecked,
		)
		return nil, appErrors.Forbidden("cannot access addresses of another user without an assigned delivery")
	}
	return allowedAddressIDs, nil
}

func extractUserIDFromShippingAddress(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return ""
	}
	for _, k := range []string{"user_id", "userId", "customer_id", "customerId"} {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (r *Resolver) authorizeMerchantCustomerAddresses(ctx context.Context, merchantID, customerUserID string) (map[string]struct{}, error) {
	storeClient, sErr := r.getStoreClient()
	if sErr != nil {
		return nil, grpcclient.TranslateGRPCError(sErr)
	}
	if storeClient == nil {
		return nil, appErrors.Internal(nil, "store service unavailable")
	}
	orderClient, oErr := r.getOrderClient()
	if oErr != nil {
		return nil, grpcclient.TranslateGRPCError(oErr)
	}
	if orderClient == nil {
		return nil, appErrors.Internal(nil, "order service unavailable")
	}

	const pageSize int32 = 100
	var storeOffset int32
	authorized := false
	allowedAddressIDs := make(map[string]struct{})

	for {
		storeResp, err := storeClient.ListStores(ctx, &storepb.ListStoresRequest{
			MerchantId: merchantID,
			Limit:      pageSize,
			Offset:     storeOffset,
		})
		if err != nil {
			return nil, grpcclient.TranslateGRPCError(err)
		}

		stores := storeResp.GetStores()
		for _, st := range stores {
			if st == nil || strings.TrimSpace(st.GetId()) == "" {
				continue
			}
			var orderOffset int32
			for {
				ordResp, err := orderClient.ListStoreOrders(ctx, &orderpb.ListStoreOrdersRequest{
					StoreId: strings.TrimSpace(st.GetId()),
					Limit:   pageSize,
					Offset:  orderOffset,
				})
				if err != nil {
					return nil, grpcclient.TranslateGRPCError(err)
				}

				orders := ordResp.GetOrders()
				for _, ord := range orders {
					if ord == nil || !strings.EqualFold(strings.TrimSpace(ord.GetUserId()), customerUserID) {
						continue
					}
					authorized = true
					if addrID := strings.TrimSpace(ord.GetShippingAddressId()); addrID != "" {
						allowedAddressIDs[addrID] = struct{}{}
					}
				}

				orderOffset += int32(len(orders))
				if len(orders) == 0 || int64(orderOffset) >= int64(ordResp.GetTotal()) {
					break
				}
			}
		}

		storeOffset += int32(len(stores))
		if len(stores) == 0 || int64(storeOffset) >= int64(storeResp.GetTotal()) {
			break
		}
	}

	if !authorized {
		return nil, appErrors.Forbidden("cannot access addresses of another user without a store order")
	}
	return allowedAddressIDs, nil
}
