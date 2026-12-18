package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/marees-godev/GoCart-Server/contracts/events"
	"github.com/marees-godev/GoCart-Server/pkg/kafka"
	pkgredis "github.com/marees-godev/GoCart-Server/pkg/redis"
	"github.com/marees-godev/GoCart-Server/services/personalization-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/personalization-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/personalization-service/internal/repository"
)

type PersonalizationService interface {
	TrackActivity(ctx context.Context, input *dto.TrackActivityInput) error
	ProcessEvent(ctx context.Context, envelope *events.EventEnvelope) error
	GetCustomerActivities(ctx context.Context, userID, sessionID string, limit, offset int) ([]*model.CustomerActivity, int, error)
	GetRecentlyViewedProducts(ctx context.Context, userID, sessionID string, limit, offset int) ([]*dto.RecentlyViewedProduct, int, error)
	GetCategoryPreference(ctx context.Context, userID, sessionID string, limit, offset int) ([]*dto.CustomerPreference, error)
	GetPurchasedProducts(ctx context.Context, userID, sessionID string, limit, offset int) ([]*dto.PurchasedProduct, int, error)
	GetPopularProducts(ctx context.Context, limit, offset int) ([]*dto.PopularProduct, int, error)
}

type personalizationService struct {
	repo     repository.ActivityRepository
	producer *kafka.Producer
	cache    *recommendationCache
	log      *slog.Logger
}

func NewPersonalizationService(repo repository.ActivityRepository, producer *kafka.Producer, log *slog.Logger) PersonalizationService {
	return NewPersonalizationServiceWithCache(repo, producer, nil, CacheConfig{}, log)
}

func NewPersonalizationServiceWithCache(
	repo repository.ActivityRepository,
	producer *kafka.Producer,
	redisClient *pkgredis.Client,
	cacheCfg CacheConfig,
	log *slog.Logger,
) PersonalizationService {
	if log == nil {
		log = slog.Default()
	}
	return &personalizationService{
		repo:     repo,
		producer: producer,
		cache:    newRecommendationCache(redisClient, cacheCfg, log),
		log:      log,
	}
}

func (s *personalizationService) TrackActivity(ctx context.Context, input *dto.TrackActivityInput) error {
	if input == nil {
		return fmt.Errorf("input cannot be nil")
	}

	if input.UserID == "" && input.SessionID == "" {
		return fmt.Errorf("either user_id or session_id must be provided")
	}

	switch input.EventType {
	case events.EventTypeCategoryViewed:
		if input.CategoryID == "" {
			return fmt.Errorf("category_id is required for CategoryViewed")
		}
	case events.EventTypeProductViewed, events.EventTypeProductAddedToCart,
		events.EventTypeProductRemovedFromCart, events.EventTypeProductWishlisted,
		events.EventTypeProductPurchased:
		if input.ProductID == "" {
			return fmt.Errorf("product_id is required for %s", input.EventType)
		}
	case events.EventTypeProductSearched:
		// ProductSearched captures category_id or product_id of the search
	default:
		return fmt.Errorf("unsupported event type: %s", input.EventType)
	}

	payload := events.CustomerActivityEvent{
		UserID:     input.UserID,
		SessionID:  input.SessionID,
		EventType:  input.EventType,
		ProductID:  input.ProductID,
		CategoryID: input.CategoryID,
		Timestamp:  time.Now().UTC(),
	}

	envelope, err := events.NewEventEnvelope(input.EventType, "personalization-service", payload)
	if err != nil {
		return fmt.Errorf("failed to create event envelope: %w", err)
	}

	partitionKey := input.UserID
	if partitionKey == "" {
		partitionKey = input.SessionID
	}

	if s.producer != nil {
		if err := s.producer.Publish(ctx, events.TopicCustomerActivity, partitionKey, envelope); err != nil {
			s.log.Error("Failed to publish event to kafka", "error", err)
			return err
		}
		return nil
	}

	return s.ProcessEvent(ctx, envelope)
}

// ProcessEvent is called by the background Kafka consumer to save the event to DB
func (s *personalizationService) ProcessEvent(ctx context.Context, envelope *events.EventEnvelope) error {
	if envelope == nil {
		return nil
	}

	processed, err := s.repo.IsEventProcessed(ctx, envelope.EventID)
	if err != nil {
		s.log.Error("Database error during idempotency check", "error", err, "event_id", envelope.EventID)
		return err
	}
	if processed {
		s.log.Info("Duplicate event skipped", "event_id", envelope.EventID)
		return nil
	}

	// Process all interaction events
	switch envelope.EventType {
	case events.EventTypeProductViewed, events.EventTypeProductSearched,
		events.EventTypeCategoryViewed, events.EventTypeProductAddedToCart,
		events.EventTypeProductRemovedFromCart, events.EventTypeProductWishlisted,
		events.EventTypeProductPurchased:
		var payload events.CustomerActivityEvent
		if err := json.Unmarshal(envelope.Data, &payload); err != nil {
			s.log.Error("Failed to unmarshal CustomerActivityEvent payload", "error", err)
			return nil // Don't retry malformed JSON
		}

		var userPtr *string
		if payload.UserID != "" {
			userPtr = &payload.UserID
		}
		var prodPtr *string
		if payload.ProductID != "" {
			prodPtr = &payload.ProductID
		}
		var catPtr *string
		if payload.CategoryID != "" {
			catPtr = &payload.CategoryID
		}
		var sessPtr *string
		if payload.SessionID != "" {
			sessPtr = &payload.SessionID
		}

		activity := &model.CustomerActivity{
			UserID:     userPtr,
			SessionID:  sessPtr,
			EventType:  mapEventToDBType(envelope.EventType),
			ProductID:  prodPtr,
			CategoryID: catPtr,
		}

		if err := s.repo.SaveActivity(ctx, envelope.EventID, activity); err != nil {
			s.log.Error("Failed to save customer activity", "error", err)
			return err
		}
		s.log.Info("Successfully tracked customer activity", "event_type", envelope.EventType, "session_id", payload.SessionID, "event_id", envelope.EventID)

		if s.cache.enabled() {
			s.cache.invalidateUser(ctx, payload.UserID, payload.SessionID)
			s.refreshUserCacheAsync(payload.UserID, payload.SessionID, envelope.EventType)
		}
	}
	return nil
}

func (s *personalizationService) refreshUserCacheAsync(userID, sessionID, eventType string) {
	if userID == "" && sessionID == "" {
		return
	}

	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.log.Error("Recovered from panic during async cache refresh", "panic", r)
			}
		}()

		refreshCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if _, err := s.GetCategoryPreference(refreshCtx, userID, sessionID, 10, 0); err != nil {
			s.log.WarnContext(refreshCtx, "Failed to refresh category preference cache", "user_id", userID, "session_id", sessionID, "error", err)
		}

		switch eventType {
		case events.EventTypeProductViewed:
			if _, _, err := s.GetRecentlyViewedProducts(refreshCtx, userID, sessionID, 10, 0); err != nil {
				s.log.WarnContext(refreshCtx, "Failed to refresh recently viewed cache", "user_id", userID, "session_id", sessionID, "error", err)
			}
		case events.EventTypeProductPurchased:
			if _, _, err := s.GetPurchasedProducts(refreshCtx, userID, sessionID, 10, 0); err != nil {
				s.log.WarnContext(refreshCtx, "Failed to refresh purchased products cache", "user_id", userID, "session_id", sessionID, "error", err)
			}
		}
	}()
}

func (s *personalizationService) GetCustomerActivities(ctx context.Context, userID, sessionID string, limit, offset int) ([]*model.CustomerActivity, int, error) {
	if userID == "" && sessionID == "" {
		return nil, 0, fmt.Errorf("either user_id or session_id must be provided")
	}

	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	key := s.cache.userKey(ctx, "activities", userID, sessionID, limit, offset)
	res, err := getOrLoad(ctx, s.cache, "customer_activities", key, s.cache.cfg.ActivitiesTTL, func(ctx context.Context) (pagedResult[*model.CustomerActivity], error) {
		items, total, err := s.repo.GetCustomerActivities(ctx, userID, sessionID, limit, offset)
		if err != nil {
			s.log.ErrorContext(ctx, "Failed to query customer activities", "user_id", userID, "session_id", sessionID, "error", err)
			return pagedResult[*model.CustomerActivity]{}, err
		}
		return pagedResult[*model.CustomerActivity]{Items: items, Total: total}, nil
	})
	if err != nil {
		return nil, 0, err
	}
	return res.Items, res.Total, nil
}

func (s *personalizationService) GetRecentlyViewedProducts(ctx context.Context, userID, sessionID string, limit, offset int) ([]*dto.RecentlyViewedProduct, int, error) {
	if userID == "" && sessionID == "" {
		return nil, 0, fmt.Errorf("either user_id or session_id must be provided")
	}

	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	key := s.cache.userKey(ctx, "recent", userID, sessionID, limit, offset)
	res, err := getOrLoad(ctx, s.cache, "recently_viewed", key, s.cache.cfg.RecentlyViewedTTL, func(ctx context.Context) (pagedResult[*dto.RecentlyViewedProduct], error) {
		items, total, err := s.repo.GetRecentlyViewedProducts(ctx, userID, sessionID, limit, offset)
		if err != nil {
			s.log.ErrorContext(ctx, "Failed to query recently viewed products", "user_id", userID, "session_id", sessionID, "error", err)
			return pagedResult[*dto.RecentlyViewedProduct]{}, err
		}
		return pagedResult[*dto.RecentlyViewedProduct]{Items: items, Total: total}, nil
	})
	if err != nil {
		return nil, 0, err
	}
	return res.Items, res.Total, nil
}

func (s *personalizationService) GetCategoryPreference(ctx context.Context, userID, sessionID string, limit, offset int) ([]*dto.CustomerPreference, error) {
	if userID == "" && sessionID == "" {
		return nil, fmt.Errorf("either user_id or session_id must be provided")
	}

	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	key := s.cache.userKey(ctx, "prefs", userID, sessionID, limit, offset)
	return getOrLoad(ctx, s.cache, "category_preferences", key, s.cache.cfg.PreferencesTTL, func(ctx context.Context) ([]*dto.CustomerPreference, error) {
		prefs, err := s.repo.GetCategoryPreference(ctx, userID, sessionID, limit, offset)
		if err != nil {
			s.log.ErrorContext(ctx, "Failed to query category preferences", "user_id", userID, "session_id", sessionID, "error", err)
			return nil, err
		}
		return prefs, nil
	})
}

func (s *personalizationService) GetPurchasedProducts(ctx context.Context, userID, sessionID string, limit, offset int) ([]*dto.PurchasedProduct, int, error) {
	if userID == "" && sessionID == "" {
		return nil, 0, fmt.Errorf("either user_id or session_id must be provided")
	}

	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	key := s.cache.userKey(ctx, "purchased", userID, sessionID, limit, offset)
	res, err := getOrLoad(ctx, s.cache, "purchased_products", key, s.cache.cfg.PurchasedTTL, func(ctx context.Context) (pagedResult[*dto.PurchasedProduct], error) {
		items, total, err := s.repo.GetPurchasedProducts(ctx, userID, sessionID, limit, offset)
		if err != nil {
			s.log.ErrorContext(ctx, "Failed to query purchased products", "user_id", userID, "session_id", sessionID, "error", err)
			return pagedResult[*dto.PurchasedProduct]{}, err
		}
		return pagedResult[*dto.PurchasedProduct]{Items: items, Total: total}, nil
	})
	if err != nil {
		return nil, 0, err
	}
	return res.Items, res.Total, nil
}

func (s *personalizationService) GetPopularProducts(ctx context.Context, limit, offset int) ([]*dto.PopularProduct, int, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	key := popularCacheKey(limit, offset)
	res, err := getOrLoad(ctx, s.cache, "popular_products", key, s.cache.cfg.PopularTTL, func(ctx context.Context) (pagedResult[*dto.PopularProduct], error) {
		items, total, err := s.repo.GetPopularProducts(ctx, limit, offset)
		if err != nil {
			s.log.ErrorContext(ctx, "Failed to query popular products", "error", err)
			return pagedResult[*dto.PopularProduct]{}, err
		}
		return pagedResult[*dto.PopularProduct]{Items: items, Total: total}, nil
	})
	if err != nil {
		return nil, 0, err
	}
	return res.Items, res.Total, nil
}

func mapEventToDBType(eventType string) string {
	switch eventType {
	case events.EventTypeProductViewed:
		return "PRODUCT_VIEWED"
	case events.EventTypeProductSearched:
		return "PRODUCT_SEARCHED"
	case events.EventTypeCategoryViewed:
		return "CATEGORY_VIEWED"
	case events.EventTypeProductAddedToCart:
		return "PRODUCT_ADDED_TO_CART"
	case events.EventTypeProductRemovedFromCart:
		return "PRODUCT_REMOVED_FROM_CART"
	case events.EventTypeProductWishlisted:
		return "PRODUCT_WISHLISTED"
	case events.EventTypeProductPurchased:
		return "PRODUCT_PURCHASED"
	default:
		return eventType
	}
}
