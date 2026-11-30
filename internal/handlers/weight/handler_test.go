package weight

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/middleware"
	"ypeskov/kkal-tracker/internal/models"
	"ypeskov/kkal-tracker/internal/repositories"
	weightservice "ypeskov/kkal-tracker/internal/services/weight"

	"github.com/labstack/echo/v5"
)

// failingWeightService fails every call with err
type failingWeightService struct {
	weightservice.Servicer
	err error
}

func (f *failingWeightService) GetWeightHistoryByDateRange(int, string, string) ([]*models.WeightHistory, error) {
	return nil, f.err
}

func (f *failingWeightService) CreateWeightEntry(int, float64, *time.Time) (*models.WeightHistory, error) {
	return nil, f.err
}

func (f *failingWeightService) UpdateWeightEntry(int, int, float64, *time.Time) (*models.WeightHistory, error) {
	return nil, f.err
}

func (f *failingWeightService) DeleteWeightEntry(int, int) error {
	return f.err
}

// serve sends the request to the weight routes of a handler whose service fails with err, as user 7
func serve(err error, method, path, body string) (*httptest.ResponseRecorder, string) {
	var logs bytes.Buffer
	h := NewHandler(&failingWeightService{err: err}, slog.New(slog.NewTextHandler(&logs, nil)))

	e := echo.New()
	e.Validator = middleware.NewValidator()
	h.RegisterRoutes(e.Group("/weight", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			c.Set("user_id", 7)
			return next(c)
		}
	}))

	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec, logs.String()
}

func TestWeightRoutesHideInternalErrors(t *testing.T) {
	internalErr := errors.New("SQL logic error: database is locked (5)")

	for _, tt := range []struct {
		method, path, body, wantMessage string
	}{
		{http.MethodGet, "/weight?from=2026-01-01&to=2026-01-31", "", "Failed to get weight history"},
		{http.MethodPost, "/weight", `{"weight": 80}`, "Failed to create weight entry"},
		{http.MethodPut, "/weight/42", `{"weight": 80, "recorded_at": "2026-01-15"}`, "Failed to update weight entry"},
		{http.MethodDelete, "/weight/42", "", "Failed to delete weight entry"},
	} {
		rec, logs := serve(internalErr, tt.method, tt.path, tt.body)

		if want := fmt.Sprintf(`{"message":%q}`, tt.wantMessage); rec.Code != http.StatusInternalServerError ||
			strings.TrimSpace(rec.Body.String()) != want {
			t.Errorf("%s: response = %d %s, want 500 %s", tt.method, rec.Code, rec.Body.String(), want)
		}
		for _, part := range []string{"level=ERROR", "database is locked"} {
			if !strings.Contains(logs, part) {
				t.Errorf("%s: log %q does not contain %q", tt.method, logs, part)
			}
		}
	}
}

// The repository's not-found, also when it is wrapped, is a 404 and not an internal error
func TestWeightChangesOfAMissingEntry(t *testing.T) {
	for _, notFound := range []error{repositories.ErrNotFound, fmt.Errorf("update weight entry: %w", repositories.ErrNotFound)} {
		for _, tt := range []struct{ method, body string }{
			{http.MethodPut, `{"weight": 80, "recorded_at": "2026-01-15"}`},
			{http.MethodPut, `{"weight": 80}`},
			{http.MethodDelete, ""},
		} {
			rec, logs := serve(notFound, tt.method, "/weight/42", tt.body)

			if want := `{"message":"Weight entry not found"}`; rec.Code != http.StatusNotFound ||
				strings.TrimSpace(rec.Body.String()) != want {
				t.Errorf("%s %s: response = %d %s, want 404 %s", tt.method, tt.body, rec.Code, rec.Body.String(), want)
			}
			if strings.Contains(logs, "level=ERROR") {
				t.Errorf("%s: a missing entry is logged as an error: %s", tt.method, logs)
			}
		}
	}
}
