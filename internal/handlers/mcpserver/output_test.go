package mcpserver

import (
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/models"
	metricsservice "ypeskov/kkal-tracker/internal/services/metrics"
	profileservice "ypeskov/kkal-tracker/internal/services/profile"
	reportsservice "ypeskov/kkal-tracker/internal/services/reports"
)

func encoded(t *testing.T, value any) string {
	t.Helper()
	text, err := encodeJSON(value)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func TestRounded(t *testing.T) {
	for _, tt := range []struct {
		value    float64
		decimals int
		want     string
	}{
		{2872.7999999999997, 0, "2873"},
		{3710.7000000000003, 0, "3711"},
		{144.17000000000002, 2, "144.17"},
		{147.51666666666665, 2, "147.52"},
		{-0.05500000000000114, 4, "-0.055"},
		{-0.054999999999999716, 4, "-0.055"},
		// 100 g per week keeps its pace
		{-0.1 / 7, 4, "-0.0143"},
		{80.23333333333333, 2, "80.23"},
		{-1.0999999999999943, 2, "-1.1"},
		{79, 2, "79"},
		// A small negative number is zero, not the negative zero that would be printed as -0
		{-2.842170943040401e-15, 4, "0"},
		{-0.004, 2, "0"},
		{-0.4, 0, "0"},
		{0, 2, "0"},
	} {
		if got := encoded(t, rounded(tt.value, tt.decimals)); got != tt.want {
			t.Errorf("rounded(%v, %d) = %s, want %s", tt.value, tt.decimals, got, tt.want)
		}
	}
	if roundedPtr(nil, 2) != nil {
		t.Error("roundedPtr(nil) is not nil")
	}
}

// A weigh-in of a tool answer has the four fields and never the user's id
func TestWeighInHasNoUserID(t *testing.T) {
	recordedAt := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	createdAt := time.Date(2019, 12, 31, 8, 30, 0, 0, time.UTC)
	entry := &models.WeightHistory{ID: 7, UserID: 42, Weight: 80.123, RecordedAt: recordedAt, CreatedAt: createdAt}

	const want = `{"id":7,"weight":80.123,"recorded_at":"2020-01-01T00:00:00Z","created_at":"2019-12-31T08:30:00Z"}`
	if got := encoded(t, toWeighIn(entry)); got != want {
		t.Errorf("weigh-in = %s\nwant      %s", got, want)
	}
	if got := encoded(t, toWeighIns([]*models.WeightHistory{entry})); got != "["+want+"]" {
		t.Errorf("weigh-ins = %s", got)
	}
	if got := encoded(t, toWeighIns(nil)); got != "[]" {
		t.Errorf("an empty history = %s, want []", got)
	}
}

func TestHealthMetricsOutput(t *testing.T) {
	bmi, bmr, tdee := 45.2, 2394.0, 2872.7999999999997
	metrics := &metricsservice.HealthMetrics{BMI: &bmi, BMICategory: "obese_class_3", BMR: &bmr, TDEE: &tdee,
		ActivityLevel: "sedentary", ActivityLevelSource: metricsservice.ActivitySourceDefault, HealthStatus: "significantly_above_healthy_weight"}

	const want = `{"bmi":45.2,"bmi_category":"obese_class_3","bmr":2394,"tdee":2873,"activity_level":"sedentary",` +
		`"activity_level_source":"default","health_status":"significantly_above_healthy_weight"}`
	if got := encoded(t, toHealthMetrics(metrics)); got != want {
		t.Errorf("metrics = %s\nwant    %s", got, want)
	}
	if tdee != 2872.7999999999997 {
		t.Error("the value of the service was changed")
	}
	// Without a TDEE there is neither a level nor its source
	if got := encoded(t, toHealthMetrics(&metricsservice.HealthMetrics{HealthStatus: "incomplete_data"})); got != `{"health_status":"incomplete_data"}` {
		t.Errorf("incomplete metrics = %s", got)
	}
}

// The calculated numbers of the goal are rounded, the stored ones are not, and the answer of the service is not touched
func TestGoalProgressOutput(t *testing.T) {
	deficit := 1234.4999
	progress := &profileservice.WeightGoalResponse{
		TargetWeight: 140.125, InitialWeightAtGoal: 147.512, CurrentWeight: 146.437, ProgressPercent: 14.5,
		WeightToGo: 6.400000000000006, WeightLost: 1.0999999999999943, DailyDeficitNeeded: &deficit,
		Trend: &profileservice.WeightTrend{StartWeight: 147.51666666666665, KgPerDay: -0.054999999999999716},
	}
	got := toGoalProgress(progress)

	if got.TargetWeight != 140.125 || got.InitialWeightAtGoal != 147.512 || got.CurrentWeight != 146.437 {
		t.Errorf("stored weights = %v, %v, %v; want them as stored", got.TargetWeight, got.InitialWeightAtGoal, got.CurrentWeight)
	}
	if got.WeightToGo != 6.4 || got.WeightLost != 1.1 || *got.DailyDeficitNeeded != 1234 || got.Trend.StartWeight != 147.52 || got.Trend.KgPerDay != -0.055 {
		t.Errorf("rounded progress = %s", encoded(t, got))
	}
	if progress.Trend.StartWeight != 147.51666666666665 || *progress.DailyDeficitNeeded != 1234.4999 || progress.WeightToGo != 6.400000000000006 {
		t.Errorf("the answer of the service was changed: %s", encoded(t, progress))
	}

	// The pace keeps 4 decimals: 100 g per week is 0.0143 kg per day, not 0.014. A start weight has 2.
	weekly := toGoalProgress(&profileservice.WeightGoalResponse{TargetWeight: 75,
		Trend: &profileservice.WeightTrend{StartWeight: 80.12345, KgPerDay: -0.1 / 7}})
	if weekly.Trend.KgPerDay != -0.0143 || weekly.Trend.StartWeight != 80.12 ||
		encoded(t, weekly.Trend) != `{"start_weight":80.12,"kg_per_day":-0.0143}` {
		t.Errorf("trend of 100 g per week = %s, want kg_per_day -0.0143 and start_weight 80.12", encoded(t, weekly.Trend))
	}

	// No trend and no deficit stay absent
	bare := toGoalProgress(&profileservice.WeightGoalResponse{TargetWeight: 75})
	if bare.Trend != nil || bare.DailyDeficitNeeded != nil {
		t.Errorf("a goal without a trend and a deadline = %s", encoded(t, bare))
	}
}

// Only an average of several weigh-ins is rounded: one weigh-in of a day is a stored value
func TestReportWeightsOutput(t *testing.T) {
	points := []reportsservice.WeightDataPoint{
		{Date: "2026-02-01", Weight: 80.23333333333333, Entries: 3},
		{Date: "2026-02-02", Weight: 80.125, Entries: 1},
	}
	const want = `[{"date":"2026-02-01","weight":80.23},{"date":"2026-02-02","weight":80.125}]`
	if got := encoded(t, toReportWeights(points)); got != want {
		t.Errorf("report weights = %s, want %s", got, want)
	}
	if points[0].Weight != 80.23333333333333 {
		t.Error("the answer of the service was changed")
	}
}
