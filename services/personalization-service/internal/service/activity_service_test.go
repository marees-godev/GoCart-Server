package service_test

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	pkgredis "github.com/marees-godev/GoCart-Server/pkg/redis"
	"github.com/marees-godev/GoCart-Server/services/personalization-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/personalization-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/personalization-service/internal/service"
)

type mockActivityRepo struct {
	mu        sync.Mutex
	processed map[string]bool
	saved     []*model.CustomerActivity

	lastUserID    string
	lastSessionID string
	lastLimit     int
	lastOffset    int

	prefsCalls   int
	popularCalls int

	purchased []*dto.PurchasedProduct
	popular   []*dto.PopularProduct
	prefs     []*dto.CustomerPreference
	viewed    []*dto.RecentlyViewedProduct
}

func (m *mockActivityRepo) IsEventProcessed(_ context.Context, eventID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.processed[eventID], nil
}

func (m *mockActivityRepo) SaveActivity(_ context.Context, eventID string, act *model.CustomerActivity) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.processed == nil {
		m.processed = make(map[string]bool)
	}
	m.processed[eventID] = true
	m.saved = append(m.saved, act)
	return nil
}

func (m *mockActivityRepo) GetCustomerActivities(_ context.Context, userID, sessionID string, limit, offset int) ([]*model.CustomerActivity, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastUserID, m.lastSessionID, m.lastLimit, m.lastOffset = userID, sessionID, limit, offset
	return m.saved, len(m.saved), nil
}

func (m *mockActivityRepo) GetRecentlyViewedProducts(_ context.Context, userID, sessionID string, limit, offset int) ([]*dto.RecentlyViewedProduct, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastUserID, m.lastSessionID, m.lastLimit, m.lastOffset = userID, sessionID, limit, offset
	return m.viewed, len(m.viewed), nil
}

func (m *mockActivityRepo) GetCategoryPreference(_ context.Context, userID, sessionID string, limit, offset int) ([]*dto.CustomerPreference, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prefsCalls++
	m.lastUserID, m.lastSessionID, m.lastLimit, m.lastOffset = userID, sessionID, limit, offset
	out := make([]*dto.CustomerPreference, len(m.prefs))
	copy(out, m.prefs)
	return out, nil
}

func (m *mockActivityRepo) GetPurchasedProducts(_ context.Context, userID, sessionID string, limit, offset int) ([]*dto.PurchasedProduct, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastUserID, m.lastSessionID, m.lastLimit, m.lastOffset = userID, sessionID, limit, offset
	return m.purchased, len(m.purchased), nil
}

func (m *mockActivityRepo) GetPopularProducts(_ context.Context, limit, offset int) ([]*dto.PopularProduct, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.popularCalls++
	m.lastLimit, m.lastOffset = limit, offset
	return m.popular, len(m.popular), nil
}

func TestGetPurchasedProducts_ValidationAndPagination(t *testing.T) {
	ctx := context.Background()
	repo := &mockActivityRepo{
		purchased: []*dto.PurchasedProduct{
			{ProductID: "prod-1", LastPurchasedAt: time.Now(), PurchaseCount: 2},
		},
	}
	svc := service.NewPersonalizationService(repo, nil, nil)

	if _, _, err := svc.GetPurchasedProducts(ctx, "", "", 10, 0); err == nil {
		t.Fatal("expected error when both userID and sessionID are empty")
	}

	items, total, err := svc.GetPurchasedProducts(ctx, "user-1", "", 0, -5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("expected 1 purchased product, got total = %d, len = %d", total, len(items))
	}
	if repo.lastLimit != 10 || repo.lastOffset != 0 {
		t.Fatalf("expected default limit = 10 offset = 0, got limit = %d offset = %d", repo.lastLimit, repo.lastOffset)
	}

	if _, _, err := svc.GetPurchasedProducts(ctx, "", "sess-1", 200, 5); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repo.lastLimit != 50 || repo.lastOffset != 5 {
		t.Fatalf("expected capped limit = 50 offset = 5, got limit= %d offset = %d", repo.lastLimit, repo.lastOffset)
	}
}

func TestGetPopularProducts_Pagination(t *testing.T) {
	ctx := context.Background()
	repo := &mockActivityRepo{
		popular: []*dto.PopularProduct{
			{ProductID: "prod-top", PopularityScore: 25},
		},
	}
	svc := service.NewPersonalizationService(repo, nil, nil)

	items, total, err := svc.GetPopularProducts(ctx, -1, -2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ProductID != "prod-top" {
		t.Fatalf("unexpected popular products: %+v", items)
	}
	if repo.lastLimit != 10 || repo.lastOffset != 0 {
		t.Fatalf("expected limit=10 offset=0, got limit=%d offset=%d", repo.lastLimit, repo.lastOffset)
	}

	_, _, _ = svc.GetPopularProducts(ctx, 100, 2)
	if repo.lastLimit != 50 || repo.lastOffset != 2 {
		t.Fatalf("expected capped limit=50 offset=2, got limit=%d offset=%d", repo.lastLimit, repo.lastOffset)
	}
}

func TestProcessEvent_IdempotencyAndSave(t *testing.T) {
	ctx := context.Background()
	repo := &mockActivityRepo{processed: make(map[string]bool)}
	svc := service.NewPersonalizationService(repo, nil, slog.New(slog.DiscardHandler))

	env, err := events.NewEventEnvelope(events.EventTypeProductPurchased, "order-service", events.CustomerActivityEvent{
		UserID: "user-1",
		EventType: events.EventTypeProductPurchased,
		ProductID: "prod-1",
		CategoryID: "cat-1",
		Timestamp: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("failed creating envelope: %v", err)
	}

	if err := svc.ProcessEvent(ctx, env); err != nil {
		t.Fatalf("failed ProcessEvent failed: %v", err)
	}
	if err := svc.ProcessEvent(ctx, env); err != nil {
		t.Fatalf("duplicate ProcessEvent failed: %v", err)
	}
	if len(repo.saved) != 1 {
		t.Fatalf("expected 1 saved activity due to idempotency, got %d", len(repo.saved))
	}
}

func TestTrackActivity_DirectSaveWhenProducerNil(t *testing.T) {
	ctx := context.Background()
	repo := &mockActivityRepo{processed: make(map[string]bool)}
	svc := service.NewPersonalizationService(repo, nil, slog.New(slog.DiscardHandler))

	err := svc.TrackActivity(ctx, &dto.TrackActivityInput{
		UserID:     "user-1",
		EventType:  events.EventTypeProductViewed,
		ProductID:  "prod-1",
		CategoryID: "cat-1",
	})
	if err != nil {
		t.Fatalf("TrackActivity failed: %v", err)
	}
	if len(repo.saved) != 1 || *repo.saved[0].ProductID != "prod-1" || repo.saved[0].EventType != "PRODUCT_VIEWED" {
		t.Fatalf("expected direct save of PRODUCT_VIEWED for prod-1, got %+v", repo.saved)
	}
}

func setupTestCache(t *testing.T) (*miniredis.Miniredis, *pkgredis.Client, service.CacheConfig) {
	t.Helper()
	mr := miniredis.RunT(t)
	client, err := pkgredis.New(context.Background(), pkgredis.Config{
		Host: mr.Host(),
		Port: mr.Port(),
	})
	if err != nil {
		t.Fatalf("failed to create test redis client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	return mr, client, service.CacheConfig{
		Enabled:           true,
		PreferencesTTL:    10 * time.Minute,
		RecentlyViewedTTL: 10 * time.Minute,
		PurchasedTTL:      10 * time.Minute,
		PopularTTL:        10 * time.Minute,
		ActivitiesTTL:     5 * time.Minute,
	}
}

func TestRecommendationCache_HitAndMiss(t *testing.T) {
	ctx := context.Background()
	_, client, cacheCfg := setupTestCache(t)

	repo := &mockActivityRepo{
		prefs: []*dto.CustomerPreference{{CategoryID: "cat-1", Score: 9.5}},
	}
	svc := service.NewPersonalizationServiceWithCache(repo, nil, client, cacheCfg, slog.New(slog.DiscardHandler))

	first, err := svc.GetCategoryPreference(ctx, "user-cache-1", "", 10, 0)
	if err != nil {
		t.Fatalf("first GetCategoryPreference failed: %v", err)
	}
	if len(first) != 1 || first[0].CategoryID != "cat-1" {
		t.Fatalf("unexpected first prefs: %+v", first)
	}

	second, err := svc.GetCategoryPreference(ctx, "user-cache-1", "", 10, 0)
	if err != nil {
		t.Fatalf("second GetCategoryPreference failed: %v", err)
	}
	if len(second) != 1 || second[0].CategoryID != "cat-1" {
		t.Fatalf("unexpected second prefs: %+v", second)
	}

	repo.mu.Lock()
	calls := repo.prefsCalls
	repo.mu.Unlock()
	if calls != 1 {
		t.Fatalf("expected repo to be called once (cache hit on second call), got %d", calls)
	}
}

func TestRecommendationCache_InvalidationOnPreferenceChange(t *testing.T) {
	ctx := context.Background()
	_, client, cacheCfg := setupTestCache(t)

	repo := &mockActivityRepo{
		processed: make(map[string]bool),
		prefs:     []*dto.CustomerPreference{{CategoryID: "cat-old", Score: 5.0}},
	}
	svc := service.NewPersonalizationServiceWithCache(repo, nil, client, cacheCfg, slog.New(slog.DiscardHandler))

	initial, err := svc.GetCategoryPreference(ctx, "user-inv-1", "", 10, 0)
	if err != nil || len(initial) != 1 || initial[0].CategoryID != "cat-old" {
		t.Fatalf("unexpected initial prefs: %+v, err=%v", initial, err)
	}

	repo.mu.Lock()
	repo.prefs = []*dto.CustomerPreference{{CategoryID: "cat-new", Score: 12.0}}
	repo.mu.Unlock()

	env, err := events.NewEventEnvelope(events.EventTypeProductPurchased, "order-service", events.CustomerActivityEvent{
		UserID:     "user-inv-1",
		EventType:  events.EventTypeProductPurchased,
		ProductID:  "prod-1",
		CategoryID: "cat-new",
		Timestamp:  time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("failed creating envelope: %v", err)
	}
	if err := svc.ProcessEvent(ctx, env); err != nil {
		t.Fatalf("ProcessEvent failed: %v", err)
	}

	updated, err := svc.GetCategoryPreference(ctx, "user-inv-1", "", 10, 0)
	if err != nil {
		t.Fatalf("updated GetCategoryPreference failed: %v", err)
	}
	if len(updated) != 1 || updated[0].CategoryID != "cat-new" {
		t.Fatalf("expected invalidated/refreshed prefs cat-new, got %+v", updated)
	}
}

func TestRecommendationCache_FallbackWhenRedisUnavailable(t *testing.T) {
	ctx := context.Background()
	mr, client, cacheCfg := setupTestCache(t)

	repo := &mockActivityRepo{
		popular: []*dto.PopularProduct{{ProductID: "prod-pop", PopularityScore: 42}},
	}
	svc := service.NewPersonalizationServiceWithCache(repo, nil, client, cacheCfg, slog.New(slog.DiscardHandler))

	mr.Close()

	items, total, err := svc.GetPopularProducts(ctx, 10, 0)
	if err != nil {
		t.Fatalf("expected fallback to DB when Redis is down, got error: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ProductID != "prod-pop" {
		t.Fatalf("unexpected fallback items: %+v", items)
	}
}