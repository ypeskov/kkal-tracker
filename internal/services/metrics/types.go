package metrics

// HealthMetrics represents calculated health metrics for a user
type HealthMetrics struct {
	BMI           *float64 `json:"bmi,omitempty"`            // Body Mass Index
	BMICategory   string   `json:"bmi_category,omitempty"`   // BMI category (underweight, normal, overweight, obese)
	BMR           *float64 `json:"bmr,omitempty"`            // Basal Metabolic Rate (calories/day)
	TDEE          *float64 `json:"tdee,omitempty"`           // Total Daily Energy Expenditure (optional)
	ActivityLevel string   `json:"activity_level,omitempty"` // Activity level used for TDEE calculation
	HealthStatus  string   `json:"health_status,omitempty"`  // Overall health status message
	// ActivityLevelSource tells where the level of the TDEE came from; empty without a TDEE. It is not part of
	// the JSON of the routes: the MCP tool get_metrics shows it.
	ActivityLevelSource ActivityLevelSource `json:"-"`
}

// ActivityLevelSource tells a chosen activity level from an assumed one
type ActivityLevelSource string

const (
	// ActivitySourceProfile: the level stored in the profile was used
	ActivitySourceProfile ActivityLevelSource = "profile"
	// ActivitySourceDefault: sedentary was assumed (no level in the profile, or one that has no multiplier)
	ActivitySourceDefault ActivityLevelSource = "default"
)

// ActivityLevel represents different activity levels for TDEE calculation
type ActivityLevel string

const (
	ActivitySedentary     ActivityLevel = "sedentary"      // Little or no exercise
	ActivityLightlyActive ActivityLevel = "lightly_active" // Exercise 1-3 times/week
	ActivityModerate      ActivityLevel = "moderate"       // Exercise 3-5 times/week
	ActivityVeryActive    ActivityLevel = "very_active"    // Exercise 6-7 times/week
	ActivityExtraActive   ActivityLevel = "extra_active"   // Very hard exercise & physical job
)

// ActivityMultipliers maps activity levels to their multipliers for TDEE calculation
var ActivityMultipliers = map[ActivityLevel]float64{
	ActivitySedentary:     1.2,
	ActivityLightlyActive: 1.375,
	ActivityModerate:      1.55,
	ActivityVeryActive:    1.725,
	ActivityExtraActive:   1.9,
}
