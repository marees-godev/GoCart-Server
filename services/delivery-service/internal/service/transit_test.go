package service

import (
	"testing"
	"time"

	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/model"
)

func TestCalculateTransitDeliveryDate(t *testing.T) {
	baseTime := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		originCity   string
		originState  string
		destCity     string
		destState    string
		expectedRule string
		expectedDays int
	}{
		{
			name:         "Same City",
			originCity:   "Seattle",
			originState:  "WA",
			destCity:     "Seattle",
			destState:    "WA",
			expectedRule: "Same-City",
			expectedDays: 2,
		},
		{
			name:         "Same State Different City",
			originCity:   "Seattle",
			originState:  "WA",
			destCity:     "Spokane",
			destState:    "WA",
			expectedRule: "Same-State",
			expectedDays: 4,
		},
		{
			name:         "Inter State",
			originCity:   "Seattle",
			originState:  "WA",
			destCity:     "Portland",
			destState:    "OR",
			expectedRule: "Inter-State",
			expectedDays: 7,
		},
		{
			name:         "Case Insensitive Same City",
			originCity:   "NEW YORK",
			originState:  "NY",
			destCity:     "new york",
			destState:    "ny",
			expectedRule: "Same-City",
			expectedDays: 2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := CalculateTransitDeliveryDate(tc.originCity, tc.originState, tc.destCity, tc.destState, baseTime)
			if res.RuleName != tc.expectedRule {
				t.Errorf("expected rule %s, got %s", tc.expectedRule, res.RuleName)
			}
			expectedDate := baseTime.Add(time.Duration(tc.expectedDays) * 24 * time.Hour)
			if !res.TargetDate.Equal(expectedDate) {
				t.Errorf("expected date %v, got %v", expectedDate, res.TargetDate)
			}
		})
	}
}

func TestResolveProvisionalOrigin(t *testing.T) {
	warehouses := []*model.Warehouse{
		{City: "Seattle", State: "WA"},
		{City: "Los Angeles", State: "CA"},
		{City: "Dallas", State: "TX"},
	}

	t.Run("empty list returns empty strings", func(t *testing.T) {
		city, state := resolveProvisionalOrigin(nil, "Seattle", "WA")
		if city != "" || state != "" {
			t.Errorf("expected empty origin, got %s, %s", city, state)
		}
	})

	t.Run("city match selects specific warehouse", func(t *testing.T) {
		city, state := resolveProvisionalOrigin(warehouses, "los angeles", "ca")
		if city != "Los Angeles" || state != "CA" {
			t.Errorf("expected Los Angeles, CA, got %s, %s", city, state)
		}
	})

	t.Run("state match selects warehouse in same state", func(t *testing.T) {
		city, state := resolveProvisionalOrigin(warehouses, "Houston", "TX")
		if city != "Dallas" || state != "TX" {
			t.Errorf("expected Dallas, TX, got %s, %s", city, state)
		}
	})

	t.Run("no proximity match defaults to first warehouse as provisional origin", func(t *testing.T) {
		city, state := resolveProvisionalOrigin(warehouses, "Miami", "FL")
		if city != "Seattle" || state != "WA" {
			t.Errorf("expected Seattle, WA, got %s, %s", city, state)
		}
	})
}

func TestCalculateTransitDeliveryDateWithRules_ConfigurableAndNonGuaranteed(t *testing.T) {
	baseTime := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	customRules := ETARules{
		SameCityMinDays:      1,
		SameCityMaxDays:      1,
		SameCityTargetDays:   1,
		SameStateMinDays:     2,
		SameStateMaxDays:     3,
		SameStateTargetDays:  3,
		InterStateMinDays:    5,
		InterStateMaxDays:    9,
		InterStateTargetDays: 8,
		OutForDeliveryHours:  4,
		Disclaimer:           "Custom non-guaranteed ETA",
	}

	res := CalculateTransitDeliveryDateWithRules("Austin", "TX", "Dallas", "TX", baseTime, customRules)
	if res.IsGuaranteed {
		t.Fatal("expected IsGuaranteed to be false")
	}
	if res.Disclaimer != "Custom non-guaranteed ETA" {
		t.Errorf("expected custom disclaimer, got %q", res.Disclaimer)
	}
	if res.EstimatedTransit != "2–3 days" {
		t.Errorf("expected 2–3 days, got %q", res.EstimatedTransit)
	}
	if !res.TargetDate.Equal(baseTime.Add(3 * 24 * time.Hour)) {
		t.Errorf("expected target date +3 days, got %v", res.TargetDate)
	}
}

func TestRecalculateETAForStatus(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	rules := DefaultETARules()
	rules.OutForDeliveryHours = 5

	t.Run("OUT_FOR_DELIVERY sets short-window ETA", func(t *testing.T) {
		del := &model.Delivery{Status: model.StatusInTransit}
		eta := RecalculateETAForStatus(del, model.StatusOutForDelivery, "Bengaluru", now, rules)
		if eta == nil || !eta.Equal(now.Add(5*time.Hour)) {
			t.Fatalf("expected ETA +5h, got %v", eta)
		}
	})

	t.Run("missing ETA on IN_TRANSIT is populated gracefully", func(t *testing.T) {
		del := &model.Delivery{
			Status:            model.StatusPickedUp,
			EstimatedDelivery: nil,
			ShippingAddress:   model.ShippingAddress{City: "Chennai", State: "TN"},
		}
		eta := RecalculateETAForStatus(del, model.StatusInTransit, "", now, rules)
		if eta == nil {
			t.Fatal("expected missing ETA to be populated on IN_TRANSIT")
		}
	})

	t.Run("terminal status DELIVERED does not overwrite ETA", func(t *testing.T) {
		existing := now.Add(24 * time.Hour)
		del := &model.Delivery{
			Status:            model.StatusOutForDelivery,
			EstimatedDelivery: &existing,
		}
		eta := RecalculateETAForStatus(del, model.StatusDelivered, "", now, rules)
		if eta != nil {
			t.Fatalf("expected nil ETA override for terminal status, got %v", eta)
		}
	})

	t.Run("min > max in custom rules clamps max to min", func(t *testing.T) {
		badRules := ETARules{
			SameCityMinDays:    5,
			SameCityMaxDays:    2,
			SameCityTargetDays: 5,
		}
		res := CalculateTransitDeliveryDateWithRules("Pune", "MH", "Pune", "MH", now, badRules)
		if res.MaxDays < res.MinDays {
			t.Fatalf("expected MaxDays >= MinDays, got min=%d max=%d", res.MinDays, res.MaxDays)
		}
	})
}
