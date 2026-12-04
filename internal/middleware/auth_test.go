package middleware

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/auth"

	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v5"
)

const testJWTSecret = "a-test-secret-of-at-least-32-bytes!"

// signAccessToken signs an access token of the user as JWTService does, issued at issuedAt with the real lifetime
func signAccessToken(t *testing.T, userID int, issuedAt time.Time) string {
	t.Helper()
	claims := &auth.Claims{
		UserID: userID,
		Email:  "user@example.com",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(issuedAt.Add(auth.AccessTokenTTL)),
			IssuedAt:  jwt.NewNumericDate(issuedAt),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(testJWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func serveRequireAuth(t *testing.T, token string) *httptest.ResponseRecorder {
	t.Helper()
	m := NewAuthMiddleware(auth.NewJWTService(testJWTSecret), slog.New(slog.NewTextHandler(io.Discard, nil)))
	e := echo.New()
	e.GET("/me", func(c *echo.Context) error {
		return c.String(http.StatusOK, "user "+strconv.Itoa(c.Get("user_id").(int)))
	}, m.RequireAuth)

	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

// The access token is refused once its 15 minutes are over: the bound after a logout or a revocation, and the 401
// that makes the frontend refresh
func TestRequireAuthRefusesAnExpiredAccessToken(t *testing.T) {
	now := time.Now()

	valid := serveRequireAuth(t, signAccessToken(t, 7, now.Add(-auth.AccessTokenTTL+10*time.Second)))
	if valid.Code != http.StatusOK || valid.Body.String() != "user 7" {
		t.Errorf("token issued just under 15 minutes ago: status = %d, body = %q; want 200 for user 7",
			valid.Code, valid.Body.String())
	}

	expired := serveRequireAuth(t, signAccessToken(t, 7, now.Add(-auth.AccessTokenTTL-10*time.Second)))
	if expired.Code != http.StatusUnauthorized {
		t.Fatalf("token issued just over 15 minutes ago: status = %d, want 401", expired.Code)
	}
	if body := strings.TrimSpace(expired.Body.String()); body != `{"message":"Invalid token"}` {
		t.Errorf("body = %s, want the generic invalid token message", body)
	}
	if header := expired.Header().Get("WWW-Authenticate"); header != "" {
		t.Errorf("WWW-Authenticate = %q, want none", header)
	}
}

// The tokens JWTService issues live exactly AccessTokenTTL
func TestGeneratedAccessTokenLifetime(t *testing.T) {
	service := auth.NewJWTService(testJWTSecret)
	token, err := service.GenerateToken(7, "user@example.com")
	if err != nil {
		t.Fatal(err)
	}
	claims, err := service.ValidateToken(token)
	if err != nil {
		t.Fatal(err)
	}
	if lifetime := claims.ExpiresAt.Sub(claims.IssuedAt.Time); lifetime != 15*time.Minute {
		t.Errorf("lifetime = %v, want 15m", lifetime)
	}
}
