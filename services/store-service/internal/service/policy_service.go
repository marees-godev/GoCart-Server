package service

import (
	"context"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/repository"
)

const maxPolicyContentLength = 50000

type PolicyService interface {
	CreatePolicy(ctx context.Context, req dto.CreateStorePolicyRequest) (*model.StorePolicy, error)
	UpdatePolicy(ctx context.Context, req dto.UpdateStorePolicyRequest) (*model.StorePolicy, error)
	DeletePolicy(ctx context.Context, id, storeID, merchantID string) error
	GetPolicy(ctx context.Context, id, storeID, merchantID string) (*model.StorePolicy, error)
	ListStorePolicies(ctx context.Context, storeID, merchantID string) ([]*model.StorePolicy, int, error)
	GetPublicStorePolicies(ctx context.Context, storeID string) ([]*model.StorePolicy, int, error)
	GetPublicStorePolicyByType(ctx context.Context, storeID, policyType string) (*model.StorePolicy, error)
	CreateDefaultPolicy(ctx context.Context, req dto.CreateDefaultPolicyRequest) (*model.StorePolicy, error)
	UpdateDefaultPolicy(ctx context.Context, req dto.UpdateDefaultPolicyRequest) (*model.StorePolicy, error)
	DeleteDefaultPolicy(ctx context.Context, id, adminID string) error
	ListDefaultPolicies(ctx context.Context, adminID string) ([]*model.StorePolicy, int, error)
}

type policyService struct {
	repo      repository.PolicyRepository
	storeRepo repository.StoreRepository
	log       *slog.Logger
}

func NewPolicyService(repo repository.PolicyRepository, storeRepo repository.StoreRepository, log *slog.Logger) PolicyService {
	if log == nil {
		log = slog.Default()
	}
	return &policyService{
		repo:      repo,
		storeRepo: storeRepo,
		log:       log,
	}
}

func (s *policyService) verifyStoreOwnership(ctx context.Context, storeID, merchantID string) (*model.Store, error) {
	cleanedStoreID := strings.TrimSpace(storeID)
	if _, err := uuid.Parse(cleanedStoreID); err != nil {
		return nil, appErrors.BadRequest("invalid store_id uuid format")
	}
	store, err := s.storeRepo.GetByID(ctx, cleanedStoreID)
	if err != nil {
		return nil, err
	}
	if store == nil {
		return nil, appErrors.NotFound("store not found")
	}

	if user, ok := auth.UserFromContext(ctx); ok && user != nil {
		if !strings.EqualFold(user.Role, auth.RoleMerchant) {
			return nil, appErrors.Forbidden("only the store owner merchant can manage store policies")
		}
		if user.UserID == "" || store.MerchantID != user.UserID {
			return nil, appErrors.Forbidden("you do not own this store")
		}
		return store, nil
	}

	actorID := strings.TrimSpace(merchantID)
	if actorID == "" || store.MerchantID != actorID {
		return nil, appErrors.Forbidden("you do not own this store")
	}
	return store, nil
}

func (s *policyService) verifyPolicyAccess(ctx context.Context, id, storeID, merchantID string) (*model.StorePolicy, error) {
	cleanedID := strings.TrimSpace(id)
	if _, err := uuid.Parse(cleanedID); err != nil {
		return nil, appErrors.BadRequest("invalid policy_id uuid format")
	}

	policy, err := s.repo.GetPolicyByID(ctx, cleanedID)
	if err != nil {
		return nil, err
	}
	if policy == nil {
		return nil, appErrors.NotFound("store policy not found")
	}

	if cleanedStoreID := strings.TrimSpace(storeID); cleanedStoreID != "" {
		if _, err := uuid.Parse(cleanedStoreID); err != nil {
			return nil, appErrors.BadRequest("invalid store_id uuid format")
		}
		if policy.StoreID != cleanedStoreID {
			return nil, appErrors.NotFound("store policy not found")
		}
	}

	if _, err := s.verifyStoreOwnership(ctx, policy.StoreID, merchantID); err != nil {
		return nil, err
	}

	return policy, nil
}

func validatePolicyType(raw string) (model.PolicyType, error) {
	pt := model.NormalizePolicyType(raw)
	if !pt.IsValid() {
		return "", appErrors.BadRequest("invalid policy_type: must be one of RETURN_POLICY, REFUND_POLICY, CANCELLATION_POLICY, SHIPPING_POLICY, PRIVACY_POLICY, TERMS_AND_CONDITIONS")
	}
	return pt, nil
}

func validatePolicyContent(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", appErrors.BadRequest("policy content is required")
	}
	if utf8.RuneCountInString(trimmed) > maxPolicyContentLength {
		return "", appErrors.BadRequest("policy content exceeds maximum length of 50000 characters")
	}
	return trimmed, nil
}

func (s *policyService) CreatePolicy(ctx context.Context, req dto.CreateStorePolicyRequest) (*model.StorePolicy, error) {
	store, err := s.verifyStoreOwnership(ctx, req.StoreID, req.MerchantID)
	if err != nil {
		return nil, err
	}

	policyType, err := validatePolicyType(req.PolicyType)
	if err != nil {
		return nil, err
	}
	content, err := validatePolicyContent(req.Content)
	if err != nil {
		return nil, err
	}

	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	now := time.Now().UTC()
	policy := &model.StorePolicy{
		ID:         uuid.NewString(),
		StoreID:    store.ID,
		PolicyType: policyType,
		Content:    content,
		IsActive:   isActive,
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	if err := s.repo.CreatePolicy(ctx, policy); err != nil {
		return nil, err
	}
	return policy, nil
}

func (s *policyService) UpdatePolicy(ctx context.Context, req dto.UpdateStorePolicyRequest) (*model.StorePolicy, error) {
	policy, err := s.verifyPolicyAccess(ctx, req.ID, req.StoreID, req.MerchantID)
	if err != nil {
		return nil, err
	}

	if req.PolicyType == nil && req.Content == nil && req.IsActive == nil {
		return nil, appErrors.BadRequest("at least one field (policy_type, content, or is_active) must be provided")
	}

	if req.PolicyType != nil {
		policyType, err := validatePolicyType(*req.PolicyType)
		if err != nil {
			return nil, err
		}
		policy.PolicyType = policyType
	}
	if req.Content != nil {
		content, err := validatePolicyContent(*req.Content)
		if err != nil {
			return nil, err
		}
		policy.Content = content
	}
	if req.IsActive != nil {
		policy.IsActive = *req.IsActive
	}

	policy.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdatePolicy(ctx, policy); err != nil {
		return nil, err
	}
	return policy, nil
}

func (s *policyService) DeletePolicy(ctx context.Context, id, storeID, merchantID string) error {
	policy, err := s.verifyPolicyAccess(ctx, id, storeID, merchantID)
	if err != nil {
		return err
	}
	return s.repo.DeletePolicy(ctx, policy.ID, policy.StoreID)
}

func isPubliclyAccessibleStore(store *model.Store) bool {
	if store == nil {
		return false
	}
	return store.IsPublished && store.ApprovalStatus == model.StoreStatusApproved
}

func isStoreOwner(ctx context.Context, store *model.Store, merchantID string) bool {
	if store == nil {
		return false
	}
	if user, ok := auth.UserFromContext(ctx); ok && user != nil {
		return strings.EqualFold(user.Role, auth.RoleMerchant) && user.UserID != "" && store.MerchantID == user.UserID
	}
	actorID := strings.TrimSpace(merchantID)
	return actorID != "" && store.MerchantID == actorID
}

func (s *policyService) GetPolicy(ctx context.Context, id, storeID, merchantID string) (*model.StorePolicy, error) {
	cleanedID := strings.TrimSpace(id)
	if _, err := uuid.Parse(cleanedID); err != nil {
		return nil, appErrors.BadRequest("invalid policy_id uuid format")
	}

	cleanedStoreID := strings.TrimSpace(storeID)
	if cleanedStoreID != "" {
		if _, err := uuid.Parse(cleanedStoreID); err != nil {
			return nil, appErrors.BadRequest("invalid store_id uuid format")
		}
	}

	policy, err := s.repo.GetPolicyByID(ctx, cleanedID)
	if err != nil {
		return nil, err
	}
	if policy != nil {
		if cleanedStoreID != "" && policy.StoreID != cleanedStoreID {
			return nil, appErrors.NotFound("store policy not found")
		}
		store, storeErr := s.storeRepo.GetByID(ctx, policy.StoreID)
		if storeErr != nil {
			return nil, storeErr
		}
		if store == nil {
			return nil, appErrors.NotFound("store not found")
		}
		if !isStoreOwner(ctx, store, merchantID) {
			if !isPubliclyAccessibleStore(store) || !policy.IsActive {
				return nil, appErrors.NotFound("store policy not found")
			}
		}
		policy.IsDefault = false
		return policy, nil
	}

	defPolicy, err := s.repo.GetDefaultPolicyByID(ctx, cleanedID)
	if err != nil {
		return nil, err
	}
	if defPolicy != nil {
		if !defPolicy.IsActive {
			return nil, appErrors.NotFound("store policy not found")
		}
		defPolicy.IsDefault = true
		if cleanedStoreID != "" {
			store, storeErr := s.storeRepo.GetByID(ctx, cleanedStoreID)
			if storeErr != nil {
				return nil, storeErr
			}
			if store == nil {
				return nil, appErrors.NotFound("store not found")
			}
			if !isStoreOwner(ctx, store, merchantID) && !isPubliclyAccessibleStore(store) {
				return nil, appErrors.NotFound("store policy not found")
			}
			defPolicy.StoreID = store.ID
		}
		return defPolicy, nil
	}

	return nil, appErrors.NotFound("store policy not found")
}

func (s *policyService) mergePoliciesForStore(ctx context.Context, storeID string, activeOnly bool) ([]*model.StorePolicy, int, error) {
	policies, _, err := s.repo.ListPoliciesByStoreID(ctx, storeID)
	if err != nil {
		return nil, 0, err
	}
	defaults, _, err := s.repo.ListDefaultPolicies(ctx)
	if err != nil {
		return nil, 0, err
	}

	customByType := make(map[model.PolicyType]*model.StorePolicy, len(policies))
	merged := make([]*model.StorePolicy, 0, len(policies)+len(defaults))
	for _, p := range policies {
		p.IsDefault = false
		customByType[p.PolicyType] = p
		if activeOnly && !p.IsActive {
			continue
		}
		merged = append(merged, p)
	}
	for _, def := range defaults {
		if _, hasCustom := customByType[def.PolicyType]; hasCustom {
			continue
		}
		if activeOnly && !def.IsActive {
			continue
		}
		def.StoreID = storeID
		def.IsDefault = true
		merged = append(merged, def)
	}
	return merged, len(merged), nil
}

func (s *policyService) ListStorePolicies(ctx context.Context, storeID, merchantID string) ([]*model.StorePolicy, int, error) {
	cleanedStoreID := strings.TrimSpace(storeID)
	if _, err := uuid.Parse(cleanedStoreID); err != nil {
		return nil, 0, appErrors.BadRequest("invalid store_id uuid format")
	}
	store, err := s.storeRepo.GetByID(ctx, cleanedStoreID)
	if err != nil {
		return nil, 0, err
	}
	if store == nil {
		return nil, 0, appErrors.NotFound("store not found")
	}

	owner := isStoreOwner(ctx, store, merchantID)
	if !owner && !isPubliclyAccessibleStore(store) {
		return nil, 0, appErrors.NotFound("store policies not available")
	}

	return s.mergePoliciesForStore(ctx, store.ID, !owner)
}

func (s *policyService) GetPublicStorePolicies(ctx context.Context, storeID string) ([]*model.StorePolicy, int, error) {
	cleanedStoreID := strings.TrimSpace(storeID)
	if _, err := uuid.Parse(cleanedStoreID); err != nil {
		return nil, 0, appErrors.BadRequest("invalid store_id uuid format")
	}
	store, err := s.storeRepo.GetByID(ctx, cleanedStoreID)
	if err != nil {
		return nil, 0, err
	}
	if store == nil || !isPubliclyAccessibleStore(store) {
		return nil, 0, appErrors.NotFound("store policies not available")
	}

	return s.mergePoliciesForStore(ctx, store.ID, true)
}

func (s *policyService) GetPublicStorePolicyByType(ctx context.Context, storeID, rawPolicyType string) (*model.StorePolicy, error) {
	cleanedStoreID := strings.TrimSpace(storeID)
	if _, err := uuid.Parse(cleanedStoreID); err != nil {
		return nil, appErrors.BadRequest("invalid store_id uuid format")
	}
	policyType, err := validatePolicyType(rawPolicyType)
	if err != nil {
		return nil, err
	}

	store, err := s.storeRepo.GetByID(ctx, cleanedStoreID)
	if err != nil {
		return nil, err
	}
	if store == nil || !isPubliclyAccessibleStore(store) {
		return nil, appErrors.NotFound("store policy not available")
	}

	policy, err := s.repo.GetPolicyByStoreAndType(ctx, store.ID, policyType)
	if err != nil {
		return nil, err
	}
	if policy != nil {
		if !policy.IsActive {
			return nil, appErrors.NotFound("store policy not available")
		}
		policy.IsDefault = false
		return policy, nil
	}

	defPolicy, err := s.repo.GetDefaultPolicyByType(ctx, policyType)
	if err != nil {
		return nil, err
	}
	if defPolicy != nil && defPolicy.IsActive {
		defPolicy.StoreID = store.ID
		defPolicy.IsDefault = true
		return defPolicy, nil
	}

	return nil, appErrors.NotFound("store policy not found")
}

func verifyAdminAccess(ctx context.Context, adminID string) (string, error) {
	if user, ok := auth.UserFromContext(ctx); ok && user != nil {
		if !strings.EqualFold(user.Role, auth.RoleAdmin) {
			return "", appErrors.Forbidden("admin access required")
		}
		if user.UserID == "" {
			return "", appErrors.Forbidden("admin access required")
		}
		return user.UserID, nil
	}
	cleaned := strings.TrimSpace(adminID)
	if cleaned == "" {
		return "", appErrors.Forbidden("admin access required")
	}
	return cleaned, nil
}

func (s *policyService) CreateDefaultPolicy(ctx context.Context, req dto.CreateDefaultPolicyRequest) (*model.StorePolicy, error) {
	actorID, err := verifyAdminAccess(ctx, req.AdminID)
	if err != nil {
		return nil, err
	}
	policyType, err := validatePolicyType(req.PolicyType)
	if err != nil {
		return nil, err
	}
	content, err := validatePolicyContent(req.Content)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	var createdBy *string
	if _, parseErr := uuid.Parse(actorID); parseErr == nil {
		createdBy = &actorID
	}

	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	policy := &model.StorePolicy{
		ID:         uuid.NewString(),
		PolicyType: policyType,
		Content:    content,
		IsDefault:  true,
		IsActive:   isActive,
		CreatedBy:  createdBy,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := s.repo.CreateDefaultPolicy(ctx, policy); err != nil {
		return nil, err
	}
	return policy, nil
}

func (s *policyService) UpdateDefaultPolicy(ctx context.Context, req dto.UpdateDefaultPolicyRequest) (*model.StorePolicy, error) {
	if _, err := verifyAdminAccess(ctx, req.AdminID); err != nil {
		return nil, err
	}
	cleanedID := strings.TrimSpace(req.ID)
	if _, err := uuid.Parse(cleanedID); err != nil {
		return nil, appErrors.BadRequest("invalid policy_id uuid format")
	}
	policy, err := s.repo.GetDefaultPolicyByID(ctx, cleanedID)
	if err != nil {
		return nil, err
	}
	if policy == nil {
		return nil, appErrors.NotFound("default policy not found")
	}
	if req.PolicyType == nil && req.Content == nil && req.IsActive == nil {
		return nil, appErrors.BadRequest("at least one field (policy_type, content, or is_active) must be provided")
	}
	if req.PolicyType != nil {
		policyType, err := validatePolicyType(*req.PolicyType)
		if err != nil {
			return nil, err
		}
		policy.PolicyType = policyType
	}
	if req.Content != nil {
		content, err := validatePolicyContent(*req.Content)
		if err != nil {
			return nil, err
		}
		policy.Content = content
	}
	if req.IsActive != nil {
		policy.IsActive = *req.IsActive
	}
	policy.IsDefault = true
	policy.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdateDefaultPolicy(ctx, policy); err != nil {
		return nil, err
	}
	return policy, nil
}

func (s *policyService) DeleteDefaultPolicy(ctx context.Context, id, adminID string) error {
	if _, err := verifyAdminAccess(ctx, adminID); err != nil {
		return err
	}
	cleanedID := strings.TrimSpace(id)
	if _, err := uuid.Parse(cleanedID); err != nil {
		return appErrors.BadRequest("invalid policy_id uuid format")
	}
	return s.repo.DeleteDefaultPolicy(ctx, cleanedID)
}

func (s *policyService) ListDefaultPolicies(ctx context.Context, adminID string) ([]*model.StorePolicy, int, error) {
	if _, err := verifyAdminAccess(ctx, adminID); err != nil {
		return nil, 0, err
	}
	return s.repo.ListDefaultPolicies(ctx)
}
