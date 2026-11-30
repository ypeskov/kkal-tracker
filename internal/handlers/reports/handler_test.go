package reports

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	reportsservice "ypeskov/kkal-tracker/internal/services/reports"

	"github.com/labstack/echo/v5"
)

// failingReportsService fails with err
type failingReportsService struct {
	reportsservice.Servicer
	err error
}

func (f *failingReportsService) GetAggregatedMetrics(int, string, string) (*reportsservice.ReportDataResponse, error) {
	return nil, f.err
}

func TestReportDataHidesInternalErrors(t *testing.T) {
	var logs bytes.Buffer
	h := New(&failingReportsService{err: errors.New("SQL logic error: database is locked (5)")},
		slog.New(slog.NewTextHandler(&logs, nil)))

	e := echo.New()
	h.RegisterRoutes(e.Group("/reports", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			c.Set("user_id", 7)
			return next(c)
		}
	}))

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/reports/data?from=2026-01-01&to=2026-01-31", nil))

	if want := `{"message":"an unexpected error occurred, please try again later"}`; rec.Code != http.StatusInternalServerError ||
		strings.TrimSpace(rec.Body.String()) != want {
		t.Errorf("response = %d %s, want 500 %s", rec.Code, rec.Body.String(), want)
	}
	for _, part := range []string{"level=ERROR", "database is locked"} {
		if !strings.Contains(logs.String(), part) {
			t.Errorf("log %q does not contain %q", logs.String(), part)
		}
	}
}
