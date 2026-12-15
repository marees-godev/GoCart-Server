package resolvers

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/99designs/gqlgen/graphql"
	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	maps "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/mappers"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
)

// processUpload converts a multipart graphql.Upload stream into a data URI for service-layer processing.
func processUpload(upload *graphql.Upload) (string, error) {
	if upload == nil || upload.File == nil {
		return "", nil
	}
	data, err := io.ReadAll(upload.File)
	if err != nil {
		return "", err
	}
	contentType := upload.ContentType
	if contentType == "" {
		contentType = "image/png"
	}
	encoded := base64.StdEncoding.EncodeToString(data)
	return fmt.Sprintf("data:%s;base64,%s", contentType, encoded), nil
}

func getAuthUser(ctx context.Context) *auth.UserContext {
	userCtx, ok := auth.UserFromContext(ctx)
	if !ok || userCtx == nil {
		if u, ok2 := auth.FromContext(ctx); ok2 && u != nil {
			return u
		}
		return nil
	}
	return userCtx
}

func verifyOptionalStoreOwnership(ctx context.Context, storeClient storepb.StoreServiceClient, storeID *string) (string, error) {
	if storeID == nil || strings.TrimSpace(*storeID) == "" {
		return "", nil
	}
	cleaned := strings.TrimSpace(*storeID)
	if _, err := verifyStoreOwnership(ctx, storeClient, cleaned); err != nil {
		return "", err
	}
	return cleaned, nil
}

func parseCouponDateInput(raw string, endOfDay bool) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if d, err := time.Parse("2006-01-02", trimmed); err == nil {
		if endOfDay {
			return time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, int(time.Second-1), time.UTC), nil
		}
		return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC), nil
	}
	return time.Parse(time.RFC3339, trimmed)
}

func validateCouponDates(startsAt *string, expiresAt *string, requireExpiry bool) error {
	var expTime *time.Time
	if expiresAt != nil {
		trimmedExp := strings.TrimSpace(*expiresAt)
		if trimmedExp == "" {
			if requireExpiry {
				return appErrors.BadRequest("expiresAt is required")
			}
			return appErrors.BadRequest("expiresAt cannot be empty")
		}
		parsedExp, err := parseCouponDateInput(trimmedExp, true)
		if err != nil {
			return appErrors.BadRequest("invalid expiresAt format: must be RFC3339 or YYYY-MM-DD")
		}
		today := time.Now().UTC().Format("2006-01-02")
		if parsedExp.UTC().Format("2006-01-02") < today {
			return appErrors.BadRequest("expiresAt cannot be in the past")
		}
		expTime = &parsedExp
	} else if requireExpiry {
		return appErrors.BadRequest("expiresAt is required")
	}

	if startsAt != nil && strings.TrimSpace(*startsAt) != "" {
		startTime, err := parseCouponDateInput(*startsAt, false)
		if err != nil {
			return appErrors.BadRequest("invalid startsAt format: must be RFC3339 or YYYY-MM-DD")
		}
		today := time.Now().UTC().Format("2006-01-02")
		if startTime.UTC().Format("2006-01-02") < today {
			return appErrors.BadRequest("startsAt cannot be in the past")
		}
		if expTime != nil && !expTime.After(startTime) {
			localExp := expTime.UTC()
			if !(expTime.Equal(startTime) && localExp.Hour() == 0 && localExp.Minute() == 0 && localExp.Second() == 0) {
				return appErrors.BadRequest("expiresAt must be after startsAt")
			}
		}
	}
	return nil
}

func (r *queryResolver) appendDiscoveryProducts(
	ctx context.Context,
	dst []*model.Product,
	pbProducts []*productpb.Product,
	seen map[string]struct{},
	limit int,
) []*model.Product {
	for _, pbProd := range pbProducts {
		if len(dst) >= limit {
			break
		}
		if pbProd == nil || pbProd.GetId() == "" {
			continue
		}
		if _, exists := seen[pbProd.GetId()]; exists {
			continue
		}
		mapped := maps.MapProduct(pbProd)
		if mapped == nil || mapped.DeletedAt != nil {
			continue
		}
		if mapped.Status != model.ProductStatusPublished && mapped.Status != model.ProductStatusInStock && mapped.Status != model.ProductStatusLowStock {
			continue
		}
		r.syncProductStockWithInventory(ctx, mapped)
		if mapped.Status == model.ProductStatusOutOfStock {
			continue
		}
		seen[pbProd.GetId()] = struct{}{}
		dst = append(dst, mapped)
	}
	return dst
}
