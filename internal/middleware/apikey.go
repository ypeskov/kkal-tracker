package middleware

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	apikeyservice "ypeskov/kkal-tracker/internal/services/apikey"

	"github.com/labstack/echo/v5"
)

type APIKeyMiddleware struct {
	apiKeyService apikeyservice.Servicer
	logger        *slog.Logger
}

func NewAPIKeyMiddleware(apiKeyService apikeyservice.Servicer, logger *slog.Logger) *APIKeyMiddleware {
	return &APIKeyMiddleware{
		apiKeyService: apiKeyService,
		logger:        logger,
	}
}

func (m *APIKeyMiddleware) RequireAPIKey(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		rawKey := c.Request().Header.Get("X-API-Key")
		if rawKey == "" {
			return echo.NewHTTPError(http.StatusUnauthorized, "API key required")
		}

		apiKey, err := m.apiKeyService.ValidateKey(rawKey)
		if err != nil {
			m.logger.Debug("API key validation failed", "error", err)
			return echo.NewHTTPError(http.StatusUnauthorized, "Invalid or expired API key")
		}

		c.Set("user_id", apiKey.UserID)

		return next(c)
	}
}

// RequireAPIKeyOrBearer is RequireAPIKey for a route whose clients cannot all send X-API-Key (the MCP endpoint):
// the key is taken from "X-API-Key: <key>" or from "Authorization: Bearer <key>"; when both are sent, X-API-Key
// decides. Whitespace around the key is ignored: a client may send the value exactly as a user pasted it.
//
// A key that could not be checked at all (a storage failure) is a 500, not a 401.
//
// rejected runs for every request that fails the check, before the 401 is answered; when it returns an error,
// that error is the answer. It is the hook of the rate limiter of failed checks, which must not count the
// requests that carry a valid key.
//
// The 401 has no WWW-Authenticate header on purpose: with one, an MCP client would start an OAuth flow.
func (m *APIKeyMiddleware) RequireAPIKeyOrBearer(rejected func(c *echo.Context) error) echo.MiddlewareFunc {
	deny := func(c *echo.Context, message string) error {
		if rejected != nil {
			if err := rejected(c); err != nil {
				return err
			}
		}
		return echo.NewHTTPError(http.StatusUnauthorized, message)
	}

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			rawKey := keyFromHeaders(c.Request().Header)
			if rawKey == "" {
				return deny(c, "API key required")
			}

			apiKey, err := m.apiKeyService.ValidateKey(rawKey)
			switch {
			case err == nil:
			case errors.Is(err, apikeyservice.ErrKeyInvalid), errors.Is(err, apikeyservice.ErrKeyRevoked),
				errors.Is(err, apikeyservice.ErrKeyExpired):
				m.logger.Debug("API key validation failed", "error", err)
				return deny(c, "Invalid or expired API key")
			default:
				// The key could not be checked (e.g. the database did not answer): this says nothing about
				// the key, so it is neither a 401, which tells a client to replace its key, nor a failed
				// attempt for the rate limiter
				m.logger.Error("API key check failed", "error", err, "path", c.Path())
				return echo.NewHTTPError(http.StatusInternalServerError, "Internal server error")
			}

			c.Set("user_id", apiKey.UserID)

			return next(c)
		}
	}
}

// keyFromHeaders returns the key of X-API-Key or, when that header is absent or empty, of "Authorization: Bearer"
func keyFromHeaders(header http.Header) string {
	if key := strings.TrimSpace(header.Get("X-API-Key")); key != "" {
		return key
	}
	scheme, key, found := strings.Cut(strings.TrimSpace(header.Get(echo.HeaderAuthorization)), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(key)
}
