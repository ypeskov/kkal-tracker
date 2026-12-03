package mcpserver

import (
	"math"
	"time"

	"ypeskov/kkal-tracker/internal/models"
	metricsservice "ypeskov/kkal-tracker/internal/services/metrics"
	profileservice "ypeskov/kkal-tracker/internal/services/profile"
	reportsservice "ypeskov/kkal-tracker/internal/services/reports"
)

// The tools answer with the fields of the matching /api/v1 routes, with three differences that exist only here,
// because the reader of a tool answer is a model that repeats what it reads as a fact:
//   - a weigh-in has no user_id
//   - get_metrics says where the activity level of the TDEE came from (activity_level_source)
//   - calculated numbers are rounded; stored values never are, so they equal what the read tools show
// The services and the routes keep their values.

// Decimals of the calculated numbers in a tool answer. Calories are whole numbers.
const (
	// kgDecimals is for calculated weights (a trend start, a daily average, the weight to go)
	kgDecimals = 2
	// kgPerDayDecimals keeps the pace readable per week: 100 g per week is 0.0143 kg per day
	kgPerDayDecimals = 4
)

// rounded rounds a calculated number half away from zero to the given decimals. A small negative number rounds to
// zero, never to the negative zero that JSON would print as -0.
func rounded(value float64, decimals int) float64 {
	scale := math.Pow10(decimals)
	result := math.Round(value*scale) / scale
	if result == 0 {
		return 0
	}
	return result
}

// roundedPtr is rounded for a number that may be absent
func roundedPtr(value *float64, decimals int) *float64 {
	if value == nil {
		return nil
	}
	result := rounded(*value, decimals)
	return &result
}

// weighIn is a weigh-in in a tool answer: models.WeightHistory without the user_id
type weighIn struct {
	ID         int       `json:"id"`
	Weight     float64   `json:"weight"`
	RecordedAt time.Time `json:"recorded_at"`
	CreatedAt  time.Time `json:"created_at"`
}

func toWeighIn(entry *models.WeightHistory) weighIn {
	return weighIn{ID: entry.ID, Weight: entry.Weight, RecordedAt: entry.RecordedAt, CreatedAt: entry.CreatedAt}
}

// toWeighIns maps a history; the result is never nil, so an empty history is [] and not null
func toWeighIns(history []*models.WeightHistory) []weighIn {
	result := make([]weighIn, len(history))
	for i, entry := range history {
		result[i] = toWeighIn(entry)
	}
	return result
}

// healthMetrics is the get_metrics answer: the fields of metricsservice.HealthMetrics with whole calories and
// the source of the activity level
type healthMetrics struct {
	BMI           *float64 `json:"bmi,omitempty"`
	BMICategory   string   `json:"bmi_category,omitempty"`
	BMR           *float64 `json:"bmr,omitempty"`
	TDEE          *float64 `json:"tdee,omitempty"`
	ActivityLevel string   `json:"activity_level,omitempty"`
	// ActivityLevelSource is "profile" or "default"; present exactly when tdee is
	ActivityLevelSource string `json:"activity_level_source,omitempty"`
	HealthStatus        string `json:"health_status,omitempty"`
}

func toHealthMetrics(metrics *metricsservice.HealthMetrics) healthMetrics {
	return healthMetrics{
		// The BMI is rounded to one decimal by the service
		BMI:                 metrics.BMI,
		BMICategory:         metrics.BMICategory,
		BMR:                 roundedPtr(metrics.BMR, 0),
		TDEE:                roundedPtr(metrics.TDEE, 0),
		ActivityLevel:       metrics.ActivityLevel,
		ActivityLevelSource: string(metrics.ActivityLevelSource),
		HealthStatus:        metrics.HealthStatus,
	}
}

// toGoalProgress is the goal progress with its calculated numbers rounded. The type is the one of the routes, so
// the fields and their order cannot drift apart. target_weight, current_weight and initial_weight_at_goal are
// stored values and stay as they are; progress_percent has one decimal from the service.
func toGoalProgress(progress *profileservice.WeightGoalResponse) profileservice.WeightGoalResponse {
	result := *progress
	result.WeightToGo = rounded(progress.WeightToGo, kgDecimals)
	result.WeightLost = rounded(progress.WeightLost, kgDecimals)
	result.DailyDeficitNeeded = roundedPtr(progress.DailyDeficitNeeded, 0)
	if progress.Trend != nil {
		result.Trend = &profileservice.WeightTrend{
			StartWeight: rounded(progress.Trend.StartWeight, kgDecimals),
			KgPerDay:    rounded(progress.Trend.KgPerDay, kgPerDayDecimals),
		}
	}
	return result
}

// toReportWeights rounds the daily averages of the report. A day with one weigh-in shows that stored value.
func toReportWeights(points []reportsservice.WeightDataPoint) []reportsservice.WeightDataPoint {
	result := make([]reportsservice.WeightDataPoint, len(points))
	for i, point := range points {
		if point.Entries > 1 {
			point.Weight = rounded(point.Weight, kgDecimals)
		}
		result[i] = point
	}
	return result
}
