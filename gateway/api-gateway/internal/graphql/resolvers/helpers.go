package resolvers

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/99designs/gqlgen/graphql"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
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

func validateCouponDates(startsAt *string, expiresAt string) error {
	trimmedExp := strings.TrimSpace(expiresAt)
	if trimmedExp == "" {
		return appErrors.BadRequest("expiresAt is required")
	}
	expTime, err := time.Parse(time.RFC3339, trimmedExp)
	if err != nil {
		return appErrors.BadRequest("invalid expiresAt format: must be RFC3339")
	}
	today := time.Now().UTC().Format("2006-01-02")
	if expTime.UTC().Format("2006-01-02") < today {
		return appErrors.BadRequest("expiresAt cannot be in the past")
	}
	if startsAt != nil && strings.TrimSpace(*startsAt) != "" {
		startTime, err := time.Parse(time.RFC3339, strings.TrimSpace(*startsAt))
		if err != nil {
			return appErrors.BadRequest("invalid startsAt format: must be RFC3339")
		}
		if startTime.UTC().Format("2006-01-02") < today {
			return appErrors.BadRequest("startsAt cannot be in the past")
		}
		if !expTime.After(startTime) {
			return appErrors.BadRequest("expiresAt must be after startsAt")
		}
	}
	return nil
}
