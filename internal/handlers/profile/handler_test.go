package profile

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ypeskov/kkal-tracker/internal/middleware"
	profileservice "ypeskov/kkal-tracker/internal/services/profile"

	"github.com/labstack/echo/v5"
)

// failingProfileService fails every call with err and counts the profile updates it was asked for
type failingProfileService struct {
	profileservice.Servicer
	err     error
	updates int
}

func (f *failingProfileService) GetProfile(int) (*profileservice.ProfileResponse, error) {
	return nil, f.err
}

func (f *failingProfileService) UpdateProfile(int, *profileservice.ProfileUpdateRequest) error {
	f.updates++
	return f.err
}

func (f *failingProfileService) SetWeightGoal(int, *profileservice.WeightGoalRequest) error {
	return f.err
}

func (f *failingProfileService) ClearWeightGoal(int) error {
	return f.err
}

func (f *failingProfileService) GetWeightGoalProgress(int) (*profileservice.WeightGoalResponse, error) {
	return nil, f.err
}

// newV1Server serves the API key routes of the profile handler as user 7
func newV1Server(service profileservice.Servicer, logs *bytes.Buffer) *echo.Echo {
	h := NewProfileHandler(service, slog.New(slog.NewTextHandler(logs, nil)))

	e := echo.New()
	e.Validator = middleware.NewValidator()
	h.RegisterV1Routes(e.Group("", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			c.Set("user_id", 7)
			return next(c)
		}
	}))
	return e
}

func serve(e *echo.Echo, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestV1RoutesHideInternalErrors(t *testing.T) {
	internalErr := errors.New("SQL logic error: database is locked (5)")

	for _, tt := range []struct {
		method, path, body, wantMessage string
	}{
		{http.MethodGet, "/profile", "", "Failed to get user profile"},
		{http.MethodGet, "/profile/goal", "", "Failed to get weight goal progress"},
		{http.MethodPut, "/profile/goal", `{"target_weight": 70}`, "Failed to set weight goal"},
		{http.MethodDelete, "/profile/goal", "", "Failed to clear weight goal"},
	} {
		var logs bytes.Buffer
		rec := serve(newV1Server(&failingProfileService{err: internalErr}, &logs), tt.method, tt.path, tt.body)

		if want := fmt.Sprintf(`{"message":%q}`, tt.wantMessage); rec.Code != http.StatusInternalServerError ||
			strings.TrimSpace(rec.Body.String()) != want {
			t.Errorf("%s %s: response = %d %s, want 500 %s", tt.method, tt.path, rec.Code, rec.Body.String(), want)
		}
		for _, part := range []string{"level=ERROR", "database is locked", "user_id=7"} {
			if !strings.Contains(logs.String(), part) {
				t.Errorf("%s %s: log %q does not contain %q", tt.method, tt.path, logs.String(), part)
			}
		}
	}
}

// The API key routes do not include the profile update: the request never reaches the service
func TestV1RoutesDoNotUpdateTheProfile(t *testing.T) {
	var logs bytes.Buffer
	service := &failingProfileService{}
	e := newV1Server(service, &logs)

	body := `{"first_name": "A", "last_name": "B", "email": "a@example.com", "age": 40, "height": 181,
		"gender": "male", "language": "en_US", "activity_level": "moderate"}`
	for _, method := range []string{http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete} {
		rec := serve(e, method, "/profile", body)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s /profile: status = %d, want 404 or 405; body: %s", method, rec.Code, rec.Body.String())
		}
	}
	if service.updates != 0 {
		t.Errorf("the profile was updated %d times through the API key routes", service.updates)
	}

	registered := map[string]bool{}
	for _, route := range e.Router().Routes() {
		// A group with middleware adds its own not-found routes
		if route.Method != echo.RouteNotFound {
			registered[route.Method+" "+route.Path] = true
		}
	}
	want := []string{"GET /profile", "GET /profile/goal", "PUT /profile/goal", "DELETE /profile/goal"}
	if len(registered) != len(want) {
		t.Errorf("routes = %v, want exactly %v", registered, want)
	}
	for _, route := range want {
		if !registered[route] {
			t.Errorf("route %s is not registered; routes: %v", route, registered)
		}
	}
}
