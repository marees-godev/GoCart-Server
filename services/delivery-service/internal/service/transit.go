package service

import (
	"fmt"
	"strings"
	"time"

	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/config"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/model"
)

const (
	DeliveryTypeSameCity   = "Same-city delivery"
	DeliveryTypeSameState  = "Within the same state"
	DeliveryTypeInterState = "Inter-state delivery"

	TransitEstimateSameCity   = "1–2 days"
	TransitEstimateSameState  = "2–4 days"
	TransitEstimateInterState = "4–7 days"

	DefaultETADisclaimer = "Estimated delivery times are not guaranteed and may vary due to carrier, weather, or transit conditions."
)

type ETARules struct {
	SameCityMinDays      int
	SameCityMaxDays      int
	SameCityTargetDays   int
	SameStateMinDays     int
	SameStateMaxDays     int
	SameStateTargetDays  int
	InterStateMinDays    int
	InterStateMaxDays    int
	InterStateTargetDays int
	OutForDeliveryHours  int
	Disclaimer           string
}

func DefaultETARules() ETARules {
	return ETARules{
		SameCityMinDays:      1,
		SameCityMaxDays:      2,
		SameCityTargetDays:   2,
		SameStateMinDays:     2,
		SameStateMaxDays:     4,
		SameStateTargetDays:  4,
		InterStateMinDays:    4,
		InterStateMaxDays:    7,
		InterStateTargetDays: 7,
		OutForDeliveryHours:  6,
		Disclaimer:           DefaultETADisclaimer,
	}
}

func ETARulesFromConfig(cfg config.ETAConfig) ETARules {
	rules := DefaultETARules()
	if cfg.SameCityMinDays > 0 {
		rules.SameCityMinDays = cfg.SameCityMinDays
	}
	if cfg.SameCityMaxDays > 0 {
		rules.SameCityMaxDays = cfg.SameCityMaxDays
	}
	if cfg.SameCityTargetDays > 0 {
		rules.SameCityTargetDays = cfg.SameCityTargetDays
	}
	if cfg.SameStateMinDays > 0 {
		rules.SameStateMinDays = cfg.SameStateMinDays
	}
	if cfg.SameStateMaxDays > 0 {
		rules.SameStateMaxDays = cfg.SameStateMaxDays
	}
	if cfg.SameStateTargetDays > 0 {
		rules.SameStateTargetDays = cfg.SameStateTargetDays
	}
	if cfg.InterStateMinDays > 0 {
		rules.InterStateMinDays = cfg.InterStateMinDays
	}
	if cfg.InterStateMaxDays > 0 {
		rules.InterStateMaxDays = cfg.InterStateMaxDays
	}
	if cfg.InterStateTargetDays > 0 {
		rules.InterStateTargetDays = cfg.InterStateTargetDays
	}
	if cfg.OutForDeliveryHours > 0 {
		rules.OutForDeliveryHours = cfg.OutForDeliveryHours
	}
	if strings.TrimSpace(cfg.Disclaimer) != "" {
		rules.Disclaimer = strings.TrimSpace(cfg.Disclaimer)
	}
	return rules
}

type TransitRuleResult struct {
	RuleName         string
	DeliveryType     string
	EstimatedTransit string
	MinDays          int
	MaxDays          int
	TargetDate       time.Time
	IsGuaranteed     bool
	Disclaimer       string
}

func formatTransitRange(minDays, maxDays int) string {
	return fmt.Sprintf("%d–%d days", minDays, maxDays)
}

// CalculateTransitDeliveryDate computes SLA target delivery date based on Origin vs Destination
// using the default estimation rules.
func CalculateTransitDeliveryDate(originCity, originState, destCity, destState string, baseTime time.Time) TransitRuleResult {
	return CalculateTransitDeliveryDateWithRules(originCity, originState, destCity, destState, baseTime, DefaultETARules())
}

// CalculateTransitDeliveryDateWithRules computes an estimated (non-guaranteed) delivery date
// based on Origin vs Destination and configurable estimation rules.
func CalculateTransitDeliveryDateWithRules(originCity, originState, destCity, destState string, baseTime time.Time, rules ETARules) TransitRuleResult {
	if baseTime.IsZero() {
		baseTime = time.Now().UTC()
	}
	defaults := DefaultETARules()
	if rules.SameCityTargetDays <= 0 {
		rules.SameCityTargetDays = defaults.SameCityTargetDays
	}
	if rules.SameCityMinDays <= 0 {
		rules.SameCityMinDays = defaults.SameCityMinDays
	}
	if rules.SameCityMaxDays <= 0 {
		rules.SameCityMaxDays = defaults.SameCityMaxDays
	}
	if rules.SameCityMaxDays < rules.SameCityMinDays {
		rules.SameCityMaxDays = rules.SameCityMinDays
	}
	if rules.SameStateTargetDays <= 0 {
		rules.SameStateTargetDays = defaults.SameStateTargetDays
	}
	if rules.SameStateMinDays <= 0 {
		rules.SameStateMinDays = defaults.SameStateMinDays
	}
	if rules.SameStateMaxDays <= 0 {
		rules.SameStateMaxDays = defaults.SameStateMaxDays
	}
	if rules.SameStateMaxDays < rules.SameStateMinDays {
		rules.SameStateMaxDays = rules.SameStateMinDays
	}
	if rules.InterStateTargetDays <= 0 {
		rules.InterStateTargetDays = defaults.InterStateTargetDays
	}
	if rules.InterStateMinDays <= 0 {
		rules.InterStateMinDays = defaults.InterStateMinDays
	}
	if rules.InterStateMaxDays <= 0 {
		rules.InterStateMaxDays = defaults.InterStateMaxDays
	}
	if rules.InterStateMaxDays < rules.InterStateMinDays {
		rules.InterStateMaxDays = rules.InterStateMinDays
	}
	if strings.TrimSpace(rules.Disclaimer) == "" {
		rules.Disclaimer = defaults.Disclaimer
	}

	oCity := strings.TrimSpace(strings.ToLower(originCity))
	dCity := strings.TrimSpace(strings.ToLower(destCity))
	oState := strings.TrimSpace(strings.ToLower(originState))
	dState := strings.TrimSpace(strings.ToLower(destState))

	if oCity != "" && dCity != "" && oCity == dCity {
		return TransitRuleResult{
			RuleName:         "Same-City",
			DeliveryType:     DeliveryTypeSameCity,
			EstimatedTransit: formatTransitRange(rules.SameCityMinDays, rules.SameCityMaxDays),
			MinDays:          rules.SameCityMinDays,
			MaxDays:          rules.SameCityMaxDays,
			TargetDate:       baseTime.Add(time.Duration(rules.SameCityTargetDays) * 24 * time.Hour),
			IsGuaranteed:     false,
			Disclaimer:       rules.Disclaimer,
		}
	}

	if oState != "" && dState != "" && oState == dState {
		return TransitRuleResult{
			RuleName:         "Same-State",
			DeliveryType:     DeliveryTypeSameState,
			EstimatedTransit: formatTransitRange(rules.SameStateMinDays, rules.SameStateMaxDays),
			MinDays:          rules.SameStateMinDays,
			MaxDays:          rules.SameStateMaxDays,
			TargetDate:       baseTime.Add(time.Duration(rules.SameStateTargetDays) * 24 * time.Hour),
			IsGuaranteed:     false,
			Disclaimer:       rules.Disclaimer,
		}
	}

	return TransitRuleResult{
		RuleName:         "Inter-State",
		DeliveryType:     DeliveryTypeInterState,
		EstimatedTransit: formatTransitRange(rules.InterStateMinDays, rules.InterStateMaxDays),
		MinDays:          rules.InterStateMinDays,
		MaxDays:          rules.InterStateMaxDays,
		TargetDate:       baseTime.Add(time.Duration(rules.InterStateTargetDays) * 24 * time.Hour),
		IsGuaranteed:     false,
		Disclaimer:       rules.Disclaimer,
	}
}

// RecalculateETAForStatus adjusts ETA when delivery conditions or status change and no explicit ETA override is given.
func RecalculateETAForStatus(delivery *model.Delivery, targetStatus model.DeliveryStatus, location string, now time.Time, rules ETARules) *time.Time {
	if delivery == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if rules.OutForDeliveryHours <= 0 {
		rules.OutForDeliveryHours = DefaultETARules().OutForDeliveryHours
	}

	switch targetStatus {
	case model.StatusOutForDelivery:
		eta := now.Add(time.Duration(rules.OutForDeliveryHours) * time.Hour)
		return &eta
	case model.StatusPickedUp, model.StatusInTransit:
		cleanLoc := strings.TrimSpace(location)
		if delivery.EstimatedDelivery != nil && cleanLoc == "" {
			return nil
		}
		originCity, originState := parseCityStateFromLocation(cleanLoc)
		res := CalculateTransitDeliveryDateWithRules(
			originCity,
			originState,
			delivery.ShippingAddress.City,
			delivery.ShippingAddress.State,
			now,
			rules,
		)
		eta := res.TargetDate
		return &eta
	default:
		return nil
	}
}

func parseCityStateFromLocation(location string) (string, string) {
	if location == "" {
		return "", ""
	}
	parts := strings.Split(location, ",")
	if len(parts) >= 2 {
		return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	}
	return strings.TrimSpace(location), ""
}
