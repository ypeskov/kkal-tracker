package auth

import (
	"errors"
	"net/http"
	"time"

	authservice "ypeskov/kkal-tracker/internal/services/auth"

	"github.com/labstack/echo/v5"
)

const (
	// RefreshCookieName is the cookie of the refresh token. It is sent only to /api/auth, never to the data
	// routes or to /api/mcp
	RefreshCookieName = "kkal_refresh"
	refreshCookiePath = "/api/auth"

	// invalidSessionMessage is the body of every 401 of /refresh: the client cannot tell the reasons apart
	invalidSessionMessage = "Invalid session"

	// maxRefreshCookies bounds the refresh cookies of one request that are looked up
	maxRefreshCookies = 4
)

// RefreshLimits are the rate limits of /refresh and /logout, which are not in the shared per-IP bucket of
// /api/auth: behind the load balancer that bucket is shared by all users, and every open tab refreshes. Neither
// limit ends a session: a 429 changes no cookie and no row. A nil function does not limit
type RefreshLimits struct {
	// Rejected counts a refused request (a refresh answered 401, a logout that ended no session) against its client
	// IP and returns the 429 error once that bucket is empty. Requests of valid sessions are never counted, so a
	// flood without a valid cookie cannot block them. Requests without any refresh cookie are not counted either:
	// they cost no lookup, and every visit of a logged-out user starts with one
	Rejected func(c *echo.Context) error
	// SessionAllowed reports whether a valid session may refresh now
	SessionAllowed func(sessionID int) bool
}

// RegisterSessionRoutes registers /refresh and /logout. g must not carry the shared /api/auth rate limiter:
// the limits of these routes are the RefreshLimits of the handler
func (h *Handler) RegisterSessionRoutes(g *echo.Group) {
	g.POST("/refresh", h.Refresh)
	g.POST("/logout", h.Logout)
}

// Refresh exchanges the refresh cookie for a new access token. No body and no Bearer token: the cookie is the
// credential
func (h *Handler) Refresh(c *echo.Context) error {
	noStore(c)
	if err := rejectCrossSite(c); err != nil {
		return err
	}

	cookies := refreshCookieValues(c)
	tokens, err := h.authService.Refresh(cookies, h.limits.SessionAllowed)
	if err != nil {
		// The theft signal is logged also when revoking the session failed (that one is a 500 below)
		if reuse, ok := errors.AsType[*authservice.RefreshTokenReuseError](err); ok {
			h.logger.Warn("Refresh token reused after rotation",
				"user_id", reuse.UserID, "session_id", reuse.SessionID, "remote_ip", c.RealIP(),
				"session_revoked", reuse.RevokeErr == nil)
		}
		if errors.Is(err, authservice.ErrRefreshRateLimited) {
			return echo.NewHTTPError(http.StatusTooManyRequests, "Too many requests, please try again later")
		}
		if errors.Is(err, authservice.ErrInvalidSession) {
			// Over the rejection limit of the IP the answer is a 429 that changes nothing (the cookie stays)
			if len(cookies) > 0 {
				if limited := h.countRejected(c); limited != nil {
					return limited
				}
			}
			h.clearRefreshCookie(c)
			return echo.NewHTTPError(http.StatusUnauthorized, invalidSessionMessage)
		}
		// A storage failure must not log the user out: the cookie stays
		h.logger.Error("Refresh failed", "error", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "Internal server error")
	}

	// In the grace window there is no new refresh token: the browser keeps (or is about to receive) the current one
	if tokens.RefreshToken != "" {
		h.setRefreshCookie(c, tokens.RefreshToken, tokens.RefreshTokenTTL)
	}
	return c.JSON(http.StatusOK, sessionResponse(tokens))
}

// Logout ends the session of the refresh cookie and clears the cookie. It needs no Bearer token (the access
// token may have expired) and answers 204 also without a cookie or with an unknown one. A storage failure is a
// 500, and the cookie is cleared all the same
func (h *Handler) Logout(c *echo.Context) error {
	noStore(c)
	if err := rejectCrossSite(c); err != nil {
		return err
	}

	// The browser forgets the session whatever the outcome on the server
	h.clearRefreshCookie(c)
	cookies := refreshCookieValues(c)
	ended, err := h.authService.Logout(cookies)
	if err != nil {
		h.logger.Error("Logout failed", "error", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "Internal server error")
	}
	if !ended && len(cookies) > 0 {
		if limited := h.countRejected(c); limited != nil {
			return limited
		}
	}
	return c.NoContent(http.StatusNoContent)
}

// rejectCrossSite refuses a request that the browser marks as not same-origin (Fetch Metadata). It is defence in
// depth behind SameSite=Strict. A request without the header (a non-browser client, an old browser) is served:
// an Origin comparison with APP_URL would break the dev server opened over plain HTTP by IP
func rejectCrossSite(c *echo.Context) error {
	if site := c.Request().Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return echo.NewHTTPError(http.StatusForbidden, "Forbidden")
	}
	return nil
}

// countRejected counts a refused request against the client IP; it returns the 429 error once the IP is over its
// limit, nil otherwise
func (h *Handler) countRejected(c *echo.Context) error {
	if h.limits.Rejected == nil {
		return nil
	}
	return h.limits.Rejected(c)
}

// refreshCookieValues returns the values of every refresh cookie of the request, in the order the browser sent
// them (at most maxRefreshCookies). There can be more than one: a cookie with the same name set for a parent
// domain or a longer path is sent too, and comes first when its path is longer
func refreshCookieValues(c *echo.Context) []string {
	cookies := c.Request().CookiesNamed(RefreshCookieName)
	values := make([]string, 0, min(len(cookies), maxRefreshCookies))
	for _, cookie := range cookies[:min(len(cookies), maxRefreshCookies)] {
		values = append(values, cookie.Value)
	}
	return values
}

// setRefreshCookie stores the refresh token in the browser for the remaining lifetime of the session
func (h *Handler) setRefreshCookie(c *echo.Context, token string, ttl time.Duration) {
	cookie := h.refreshCookie()
	cookie.Value = token
	cookie.MaxAge = max(int(ttl/time.Second), 1)
	c.SetCookie(cookie)
}

// clearRefreshCookie removes the cookie: the same name, path and attributes with an expiry in the past
func (h *Handler) clearRefreshCookie(c *echo.Context) {
	cookie := h.refreshCookie()
	cookie.MaxAge = -1
	cookie.Expires = time.Unix(0, 0)
	c.SetCookie(cookie)
}

// refreshCookie is the refresh cookie without a value. No Domain: the cookie belongs to this host only
func (h *Handler) refreshCookie() *http.Cookie {
	return &http.Cookie{
		Name:     RefreshCookieName,
		Path:     refreshCookiePath,
		HttpOnly: true,
		Secure:   h.secureCookies,
		SameSite: http.SameSiteStrictMode,
	}
}

// noStore keeps the token answers out of every cache
func noStore(c *echo.Context) {
	c.Response().Header().Set(echo.HeaderCacheControl, "no-store")
}

func sessionResponse(tokens *authservice.SessionTokens) LoginResponse {
	return LoginResponse{
		Token: tokens.AccessToken,
		User:  ResponseUser{ID: tokens.User.ID, Email: tokens.User.Email},
	}
}
