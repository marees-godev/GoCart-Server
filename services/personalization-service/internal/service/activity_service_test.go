package service_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/marees-godev/GoCart-Server/contracts/events"
	"github.com/marees-godev/GoCart-Server/services/personalization-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/personalization-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/personalization-service/internal/service"
)

type mockActivityRepo struct {
	processed map[string]bool
	saved     []*model.CustomerActivity

	lastUserID    string
	lastSessionID string
	lastLimit     int
	lastOffset    int

	purchased []*dto.PurchasedProduct
	popular   []*dto.PopularProduct
	prefs     []*dto.CustomerPreference
	viewed    []*dto.RecentlyViewedProduct
}

func (m *mockActivityRepo) IsEventProcessed(_ context.Context, eventID string) (bool, error) {
	return m.processed[eventID], nil
}

func (m *mockActivityRepo) SaveActivity(_ context.Context, eventID string, act *model.CustomerActivity) error {
	if m.processed == nil {
		m.processed = make(map[string]bool)
	}
	m.processed[eventID] = true
	m.saved = append(m.saved, act)
	return nil
}

func (m *mockActivityRepo) GetCustomerActivities(_ context.Context, userID, sessionID string, limit, offset int) ([]*model.CustomerActivity, int, error) {
	m.lastUserID, m.lastSessionID, m.lastLimit, m.lastOffset = userID, sessionID, limit, offset
	return m.saved, len(m.saved), nil
}

func (m *mockActivityRepo) GetRecentlyViewedProducts(_ context.Context, userID, sessionID string, limit, offset int) ([]*dto.RecentlyViewedProduct, int, error) {
	m.lastUserID, m.lastSessionID, m.lastLimit, m.lastOffset = userID, sessionID, limit, offset
	return m.viewed, len(m.viewed), nil
}

func (m *mockActivityRepo) GetCategoryPreference(_ context.Context, userID, sessionID string, limit, offset int) ([]*dto.CustomerPreference, error) {
	m.lastUserID, m.lastSessionID, m.lastLimit, m.lastOffset = userID, sessionID, limit, offset
	return m.prefs, nil
}

func (m *mockActivityRepo) GetPurchasedProducts(_ context.Context, userID, sessionID string, limit, offset int) ([]*dto.PurchasedProduct, int, error) {
	m.lastUserID, m.lastSessionID, m.lastLimit, m.lastOffset = userID, sessionID, limit, offset
	return m.purchased, len(m.purchased), nil
}

func (m *mockActivityRepo) GetPopularProducts(_ context.Context, limit, offset int) ([]*dto.PopularProduct, int, error) {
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