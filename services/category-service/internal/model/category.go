package model

import (
	"strings"
	"time"
)

const DefaultCategoryIcon = "tag"

var categoryIconMappings = []struct {
	keywords []string
	icon     string
}{
	{keywords: []string{"electronic", "tech", "gadget", "computer", "laptop", "phone", "mobile", "audio"}, icon: "cpu"},
	{keywords: []string{"fashion", "apparel", "clothing", "shirt", "wear", "dress"}, icon: "shirt"},
	{keywords: []string{"footwear", "shoe", "sneaker", "boot"}, icon: "footprints"},
	{keywords: []string{"sport", "fitness", "gym", "outdoor"}, icon: "dumbbell"},
	{keywords: []string{"home", "furniture", "kitchen", "living", "decor", "appliance"}, icon: "home"},
	{keywords: []string{"book", "media", "stationery", "education"}, icon: "book-open"},
	{keywords: []string{"beauty", "cosmetic", "skincare", "health", "wellness", "personal care"}, icon: "sparkles"},
	{keywords: []string{"toy", "game", "gaming"}, icon: "gamepad-2"},
	{keywords: []string{"grocery", "food", "beverage", "snack", "drink"}, icon: "shopping-basket"},
	{keywords: []string{"auto", "car", "vehicle", "motor", "bike"}, icon: "car"},
	{keywords: []string{"jewelry", "jewellery", "watch", "accessory", "accessories"}, icon: "gem"},
	{keywords: []string{"baby", "kid", "infant"}, icon: "baby"},
	{keywords: []string{"pet", "animal"}, icon: "paw-print"},
}

// ResolveCategoryIcon returns the explicit icon when provided, otherwise maps
// the category name to an appropriate icon or falls back to DefaultCategoryIcon.
func ResolveCategoryIcon(name, explicitIcon string) string {
	if trimmed := strings.TrimSpace(explicitIcon); trimmed != "" {
		return trimmed
	}
	lowerName := strings.ToLower(strings.TrimSpace(name))
	if lowerName != "" {
		for _, m := range categoryIconMappings {
			for _, kw := range m.keywords {
				if strings.Contains(lowerName, kw) {
					return m.icon
				}
			}
		}
	}
	return DefaultCategoryIcon
}

type Category struct {
	ID               string     `json:"id"`
	ParentCategoryID *string    `json:"parent_category_id,omitempty"`
	Name             string     `json:"name"`
	Icon             string     `json:"icon"`
	Description      string     `json:"description"`
	IsActive         bool       `json:"is_active"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	DeletedAt        *time.Time `json:"deleted_at,omitempty"`
}
