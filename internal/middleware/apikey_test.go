package middleware

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ypeskov/kkal-tracker/internal/models"
	apikeyservice "ypeskov/kkal-tracker/internal/services/apikey"

	"github.com/labstack/echo/v5"
)

const validKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// oneKeyService knows a single key; every other method of the service must not be called
type oneKeyService struct {
	apikeyservice.Servicer
	validated []string
	// failure, when set, is what every check answers
	failure error
}

func (s *oneKeyService) ValidateKey(rawKey string) (*models.APIKey, error) {
	s.validated = append(s.validated, rawKey)
	if s.failure != nil {
		return nil, s.failure
	}
	if rawKey != validKey {
		return nil, apikeyservice.ErrKeyInvalid
	}
	return &models.APIKey{ID: 1, UserID: 42}, nil
}

func TestRequireAPIKeyOrBearer(t *testing.T) {
	tests := []struct {
		name        string
		headers     map[string]string
		wantStatus  int
		wantMessage string
	}{
		{"X-API-Key", map[string]string{"X-API-Key": validKey}, http.StatusOK, ""},
		{"x-api-key in any case", map[string]string{"x-api-key": validKey}, http.StatusOK, ""},
		// A connector sends the value exactly as the user pasted it
		{"X-API-Key with whitespace around", map[string]string{"X-API-Key": "  " + validKey + " \t"}, http.StatusOK, ""},
		{"Bearer", map[string]string{"Authorization": "Bearer " + validKey}, http.StatusOK, ""},
		{"bearer in lower case", map[string]string{"Authorization": "bearer " + validKey}, http.StatusOK, ""},
		{"Bearer with extra spaces", map[string]string{"Authorization": "Bearer   " + validKey + " "}, http.StatusOK, ""},
		// X-API-Key decides when both are sent
		{"valid X-API-Key and garbage Bearer", map[string]string{"X-API-Key": validKey, "Authorization": "Bearer garbage"}, http.StatusOK, ""},
		{"invalid X-API-Key and valid Bearer", map[string]string{"X-API-Key": "wrong", "Authorization": "Bearer " + validKey},
			http.StatusUnauthorized, "Invalid or expired API key"},
		{"empty X-API-Key falls back to Bearer", map[string]string{"X-API-Key": " ", "Authorization": "Bearer " + validKey}, http.StatusOK, ""},

		{"no key", nil, http.StatusUnauthorized, "API key required"},
		{"invalid X-API-Key", map[string]string{"X-API-Key": "wrong"}, http.StatusUnauthorized, "Invalid or expired API key"},
		{"invalid Bearer", map[string]string{"Authorization": "Bearer wrong"}, http.StatusUnauthorized, "Invalid or expired API key"},
		// Authorization is accepted in the Bearer form only
		{"bare key in Authorization", map[string]string{"Authorization": validKey}, http.StatusUnauthorized, "API key required"},
		{"Basic scheme", map[string]string{"Authorization": "Basic " + validKey}, http.StatusUnauthorized, "API key required"},
		{"Bearer without a key", map[string]string{"Authorization": "Bearer "}, http.StatusUnauthorized, "API key required"},
		{"scheme glued to the key", map[string]string{"Authorization": "Bearer" + validKey}, http.StatusUnauthorized, "API key required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &oneKeyService{}
			rejections := 0
			middleware := NewAPIKeyMiddleware(service, slog.New(slog.DiscardHandler)).RequireAPIKeyOrBearer(func(*echo.Context) error {
				rejections++
				return nil
			})

			e := echo.New()
			var userID any
			e.POST("/mcp", func(c *echo.Context) error {
				userID = c.Get("user_id")
				return c.NoContent(http.StatusOK)
			}, middleware)

			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			for name, value := range tt.headers {
				req.Header.Set(name, value)
			}
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantStatus == http.StatusOK {
				if userID != 42 || rejections != 0 {
					t.Errorf("user_id = %v, rejections = %d; want 42 and none", userID, rejections)
				}
				// The key reaches the service without the whitespace and without the scheme
				if len(service.validated) != 1 || service.validated[0] != validKey {
					t.Errorf("validated keys = %q, want the key once", service.validated)
				}
				return
			}
			if want := `{"message":"` + tt.wantMessage + `"}`; strings.TrimSpace(rec.Body.String()) != want {
				t.Errorf("body = %s, want %s", rec.Body.String(), want)
			}
			// A 401 with WWW-Authenticate would start an OAuth flow in an MCP client
			if header := rec.Header().Get("WWW-Authenticate"); header != "" {
				t.Errorf("WWW-Authenticate = %q, want none", header)
			}
			if userID != nil || rejections != 1 {
				t.Errorf("the handler ran (user %v) or the rejection hook ran %d times, want once", userID, rejections)
			}
		})
	}
}

// The hook of the failed checks can answer instead of the 401, e.g. with a 429; it never runs for a valid key
func TestRequireAPIKeyOrBearerRejectionHook(t *testing.T) {
	limited := echo.NewHTTPError(http.StatusTooManyRequests, "Too many requests, please try again later")
	middleware := NewAPIKeyMiddleware(&oneKeyService{}, slog.New(slog.DiscardHandler)).RequireAPIKeyOrBearer(func(*echo.Context) error {
		return limited
	})
	e := echo.New()
	e.POST("/mcp", func(c *echo.Context) error { return c.NoContent(http.StatusOK) }, middleware)

	for name, headers := range map[string]map[string]string{"no key": nil, "invalid key": {"X-API-Key": "wrong"}} {
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		for header, value := range headers {
			req.Header.Set(header, value)
		}
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusTooManyRequests {
			t.Errorf("%s: status = %d, want the 429 of the hook", name, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("X-API-Key", validKey)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("valid key: status = %d, want 200: the hook must not run", rec.Code)
	}

	// Without a hook the 401 is answered directly
	plain := NewAPIKeyMiddleware(&oneKeyService{}, slog.New(slog.DiscardHandler)).RequireAPIKeyOrBearer(nil)
	e = echo.New()
	e.POST("/mcp", func(c *echo.Context) error { return c.NoContent(http.StatusOK) }, plain)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no hook, no key: status = %d, want 401", rec.Code)
	}
}

// A key that could not be checked is not a wrong key: 500, no failed attempt counted, nothing of the error shown
func TestRequireAPIKeyOrBearerStorageFailure(t *testing.T) {
	for name, tt := range map[string]struct {
		failure        error
		wantStatus     int
		wantBody       string
		wantRejections int
	}{
		"storage failure": {errors.New("SQL logic error: database is locked (5)"), http.StatusInternalServerError, `{"message":"Internal server error"}`, 0},
		"wrapped failure": {fmt.Errorf("lookup: %w", errors.New("disk I/O error")), http.StatusInternalServerError, `{"message":"Internal server error"}`, 0},
		"invalid key":     {apikeyservice.ErrKeyInvalid, http.StatusUnauthorized, `{"message":"Invalid or expired API key"}`, 1},
		"revoked key":     {apikeyservice.ErrKeyRevoked, http.StatusUnauthorized, `{"message":"Invalid or expired API key"}`, 1},
		"expired key":     {fmt.Errorf("check: %w", apikeyservice.ErrKeyExpired), http.StatusUnauthorized, `{"message":"Invalid or expired API key"}`, 1},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			rejections, handled := 0, false
			middleware := NewAPIKeyMiddleware(&oneKeyService{failure: tt.failure}, slog.New(slog.NewTextHandler(&logs, nil))).
				RequireAPIKeyOrBearer(func(*echo.Context) error {
					rejections++
					return nil
				})
			e := echo.New()
			e.POST("/mcp", func(c *echo.Context) error {
				handled = true
				return c.NoContent(http.StatusOK)
			}, middleware)

			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			req.Header.Set("X-API-Key", validKey)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus || strings.TrimSpace(rec.Body.String()) != tt.wantBody {
				t.Errorf("answer = %d %s, want %d %s", rec.Code, rec.Body.String(), tt.wantStatus, tt.wantBody)
			}
			if rejections != tt.wantRejections || handled || rec.Header().Get("WWW-Authenticate") != "" {
				t.Errorf("rejections = %d (want %d), handler ran = %v, WWW-Authenticate = %q",
					rejections, tt.wantRejections, handled, rec.Header().Get("WWW-Authenticate"))
			}
			if internal := tt.wantStatus == http.StatusInternalServerError; internal != strings.Contains(logs.String(), "level=ERROR") ||
				(internal && !strings.Contains(logs.String(), tt.failure.Error())) || strings.Contains(logs.String(), validKey) {
				t.Errorf("log = %q", logs.String())
			}
		})
	}
}

// RequireAPIKey of /api/v1 is unchanged: X-API-Key only, taken as it is
func TestRequireAPIKeyAcceptsOnlyTheHeader(t *testing.T) {
	service := &oneKeyService{}
	middleware := NewAPIKeyMiddleware(service, slog.New(slog.DiscardHandler))
	e := echo.New()
	e.GET("/v1", func(c *echo.Context) error { return c.NoContent(http.StatusOK) }, middleware.RequireAPIKey)

	for name, tt := range map[string]struct {
		headers map[string]string
		want    int
	}{
		"X-API-Key":   {map[string]string{"X-API-Key": validKey}, http.StatusOK},
		"Bearer key":  {map[string]string{"Authorization": "Bearer " + validKey}, http.StatusUnauthorized},
		"padded key":  {map[string]string{"X-API-Key": validKey + "x"}, http.StatusUnauthorized},
		"no key":      {nil, http.StatusUnauthorized},
		"both, wrong": {map[string]string{"X-API-Key": "wrong", "Authorization": "Bearer " + validKey}, http.StatusUnauthorized},
	} {
		req := httptest.NewRequest(http.MethodGet, "/v1", nil)
		for header, value := range tt.headers {
			req.Header.Set(header, value)
		}
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != tt.want {
			t.Errorf("%s: status = %d, want %d", name, rec.Code, tt.want)
		}
	}
}
