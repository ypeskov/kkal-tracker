package metrics

import (
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"ypeskov/kkal-tracker/internal/models"
	"ypeskov/kkal-tracker/internal/repositories"
)

// The stubs answer only what GetHealthMetrics reads: the user and the weight history, latest first
type userStub struct {
	repositories.UserRepository
	user *models.User
}

func (s userStub) GetByID(int) (*models.User, error) { return s.user, nil }

type weightStub struct {
	repositories.WeightHistoryRepository
	weights []*models.WeightHistory
}

func (s weightStub) GetByUserID(int) ([]*models.WeightHistory, error) { return s.weights, nil }

func ptr[T any](value T) *T { return &value }

// The source of the activity level says whose multiplier is in the TDEE, and never reaches the JSON of the routes
func TestHealthMetricsActivityLevelSource(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// 146.4 kg, 180 cm, 40 years, male: a BMR of 2394
	weights := []*models.WeightHistory{{ID: 1, UserID: 1, Weight: 146.4}}

	tests := []struct {
		name          string
		age           *int
		activityLevel *string
		wantTDEE      bool
		wantLevel     string
		wantSource    ActivityLevelSource
		wantJSON      string
	}{
		{
			name: "no activity level: sedentary is assumed", age: ptr(40),
			wantTDEE: true, wantLevel: "sedentary", wantSource: ActivitySourceDefault,
			wantJSON: `{"bmi":45.2,"bmi_category":"obese_class_3","bmr":2394,"tdee":2872.7999999999997,"activity_level":"sedentary","health_status":"significantly_above_healthy_weight"}`,
		},
		{
			name: "the level of the profile", age: ptr(40), activityLevel: ptr("moderate"),
			wantTDEE: true, wantLevel: "moderate", wantSource: ActivitySourceProfile,
			wantJSON: `{"bmi":45.2,"bmi_category":"obese_class_3","bmr":2394,"tdee":3710.7000000000003,"activity_level":"moderate","health_status":"significantly_above_healthy_weight"}`,
		},
		{
			name: "sedentary chosen by the user", age: ptr(40), activityLevel: ptr("sedentary"),
			wantTDEE: true, wantLevel: "sedentary", wantSource: ActivitySourceProfile,
			wantJSON: `{"bmi":45.2,"bmi_category":"obese_class_3","bmr":2394,"tdee":2872.7999999999997,"activity_level":"sedentary","health_status":"significantly_above_healthy_weight"}`,
		},
		{
			// The level keeps showing the stored text, as before, but the TDEE is the sedentary one
			name: "a stored level without a multiplier", age: ptr(40), activityLevel: ptr("couch"),
			wantTDEE: true, wantLevel: "couch", wantSource: ActivitySourceDefault,
			wantJSON: `{"bmi":45.2,"bmi_category":"obese_class_3","bmr":2394,"tdee":2872.7999999999997,"activity_level":"couch","health_status":"significantly_above_healthy_weight"}`,
		},
		{
			name: "no age: no TDEE, no level and no source", activityLevel: ptr("moderate"),
			wantJSON: `{"bmi":45.2,"bmi_category":"obese_class_3","health_status":"significantly_above_healthy_weight"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user := &models.User{ID: 1, Age: tt.age, Height: ptr(180.0), Gender: ptr("male"), ActivityLevel: tt.activityLevel}
			service := New(userStub{user: user}, weightStub{weights: weights}, logger)

			metrics, err := service.GetHealthMetrics(1)
			if err != nil {
				t.Fatalf("GetHealthMetrics: %v", err)
			}
			// The value of the TDEE is checked in the JSON below
			if (metrics.TDEE != nil) != tt.wantTDEE {
				t.Errorf("tdee = %v, want one: %v", metrics.TDEE, tt.wantTDEE)
			}
			if metrics.ActivityLevel != tt.wantLevel || metrics.ActivityLevelSource != tt.wantSource {
				t.Errorf("activity level = %q from %q, want %q from %q",
					metrics.ActivityLevel, metrics.ActivityLevelSource, tt.wantLevel, tt.wantSource)
			}
			// The JSON of the routes is what it was before the source existed
			encoded, err := json.Marshal(metrics)
			if err != nil {
				t.Fatal(err)
			}
			if string(encoded) != tt.wantJSON {
				t.Errorf("JSON = %s\nwant   %s", encoded, tt.wantJSON)
			}
		})
	}
}
