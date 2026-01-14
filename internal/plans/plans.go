package plans

import "time"

// PlanType represents subscription type
type PlanType string

const (
	Free     PlanType = "free"
	Monthly  PlanType = "monthly"
	Yearly   PlanType = "yearly"
	Lifetime PlanType = "lifetime"
)

// PlanLimits contains all limits for a plan
// This is the SINGLE SOURCE OF TRUTH for all plan-related limits
type PlanLimits struct {
	Links           int           `json:"links"`
	SmartLinks      int           `json:"smart_links"`
	TTL             time.Duration `json:"-"`
	TTLDays         int           `json:"ttl_days"`
	Interstitial    bool          `json:"interstitial"`
	GeoTargeting    bool          `json:"geo_targeting"`
	CustomShortCode bool          `json:"custom_short_code"`
	ExportCSV       bool          `json:"export_csv"`
}

// Plans is the single source of truth for all plan limits
var Plans = map[PlanType]PlanLimits{
	Free: {
		Links:           25,
		SmartLinks:      0,
		TTL:             7 * 24 * time.Hour,
		TTLDays:         7,
		Interstitial:    true,
		GeoTargeting:    false,
		CustomShortCode: false,
		ExportCSV:       true,
	},
	Monthly: {
		Links:           500,
		SmartLinks:      50,
		TTL:             0, // unlimited
		TTLDays:         0,
		Interstitial:    false,
		GeoTargeting:    true,
		CustomShortCode: true,
		ExportCSV:       true,
	},
	Yearly: {
		Links:           500,
		SmartLinks:      50,
		TTL:             0,
		TTLDays:         0,
		Interstitial:    false,
		GeoTargeting:    true,
		CustomShortCode: true,
		ExportCSV:       true,
	},
	Lifetime: {
		Links:           500,
		SmartLinks:      50,
		TTL:             0,
		TTLDays:         0,
		Interstitial:    false,
		GeoTargeting:    true,
		CustomShortCode: true,
		ExportCSV:       true,
	},
}

// GetLimits returns limits for a plan type
func GetLimits(planType PlanType) PlanLimits {
	if limits, ok := Plans[planType]; ok {
		return limits
	}
	return Plans[Free]
}

// GetUserPlanType determines plan type from user subscription data
func GetUserPlanType(subscriptionType string, subscriptionUntil *time.Time) PlanType {
	if subscriptionUntil == nil || subscriptionUntil.Before(time.Now()) {
		return Free
	}
	switch subscriptionType {
	case "monthly":
		return Monthly
	case "yearly":
		return Yearly
	case "lifetime":
		return Lifetime
	default:
		return Free
	}
}

// IsPremium checks if plan has premium features
func IsPremium(planType PlanType) bool {
	return planType != Free
}

// GetPlanName returns human-readable plan name (Russian)
func GetPlanName(planType PlanType) string {
	names := map[PlanType]string{
		Free:     "Бесплатный",
		Monthly:  "Месячный",
		Yearly:   "Годовой",
		Lifetime: "Навсегда",
	}
	if name, ok := names[planType]; ok {
		return name
	}
	return "Бесплатный"
}
