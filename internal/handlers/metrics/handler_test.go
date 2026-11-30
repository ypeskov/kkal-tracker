package metrics

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	metricsservice "ypeskov/kkal-tracker/internal/services/metrics"

	"github.com/labstack/echo/v5"
)

// failingMetricsService fails with err
type failingMetricsService struct {
	metricsservice.Servicer
	err error
}

func (f *failingMetricsService) GetHealthMetrics(int) (*metricsservice.HealthMetrics, error) {
	return nil, f.err
}

func TestHealthMetricsHideInternalErrors(t *testing.T) {
	var logs bytes.Buffer
	h := NewMetricsHandler(&failingMetricsService{err: errors.New("SQL logic error: database is locked (5)")},
		slog.New(slog.NewTextHandler(&logs, nil)))

	e := echo.New()
	h.RegisterRoutes(e.Group("", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			c.Set("user_id", 7)
			return next(c)
		}
	}))

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if want := `{"message":"Failed to get health metrics"}`; rec.Code != http.StatusInternalServerError ||
		strings.TrimSpace(rec.Body.String()) != want {
		t.Errorf("response = %d %s, want 500 %s", rec.Code, rec.Body.String(), want)
	}
	for _, part := range []string{"level=ERROR", "database is locked", "user_id=7"} {
		if !strings.Contains(logs.String(), part) {
			t.Errorf("log %q does not contain %q", logs.String(), part)
		}
	}
}
