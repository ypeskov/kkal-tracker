package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/middleware"
	"ypeskov/kkal-tracker/internal/models"
	authservice "ypeskov/kkal-tracker/internal/services/auth"

	"github.com/labstack/echo/v5"
)

// sessionRouter serves the auth routes through Echo, so that error answers are rendered as the client sees them
type sessionRouter struct {
	e       *echo.Echo
	service *fakeAuthService
	logs    *bytes.Buffer
}

func newSessionRouter(t *testing.T, secureCookies bool) *sessionRouter {
	t.Helper()
	return newLimitedSessionRouter(t, secureCookies, RefreshLimits{})
}

func newLimitedSessionRouter(t *testing.T, secureCookies bool, limits RefreshLimits) *sessionRouter {
	t.Helper()

	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	service := &fakeAuthService{logoutEnded: true}
	h := NewHandler(service, secureCookies, limits, logger)

	e := echo.New()
	e.Validator = middleware.NewValidator()
	group := e.Group("/api/auth")
	h.RegisterRoutes(group, middleware.NewAuthMiddleware(nil, logger),
		func(next echo.HandlerFunc) echo.HandlerFunc { return next })
	h.RegisterSessionRoutes(group)
	return &sessionRouter{e: e, service: service, logs: logs}
}

// request sends a POST; cookie is the refresh cookie value (none when empty), headers are extra request headers
func (r *sessionRouter) request(path, body, cookie string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.RemoteAddr = "203.0.113.7:1234"
	if body != "" {
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: RefreshCookieName, Value: cookie})
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	r.e.ServeHTTP(rec, req)
	return rec
}

// refreshCookieOf returns the refresh cookie set by the response, nil when there is none
func refreshCookieOf(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	var found *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == RefreshCookieName {
			if found != nil {
				t.Fatalf("more than one refresh cookie: %v", rec.Header().Values("Set-Cookie"))
			}
			found = cookie
		}
	}
	return found
}

// expectCookieAttributes checks the attributes every refresh cookie has, whether set or cleared
func expectCookieAttributes(t *testing.T, rec *httptest.ResponseRecorder, secure bool) *http.Cookie {
	t.Helper()
	cookie := refreshCookieOf(t, rec)
	if cookie == nil {
		t.Fatalf("no refresh cookie in %v", rec.Header().Values("Set-Cookie"))
	}
	raw := rec.Header().Get("Set-Cookie")
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/api/auth" ||
		cookie.Domain != "" || cookie.Secure != secure || strings.Contains(raw, "Domain") {
		t.Errorf("cookie = %q, want HttpOnly; SameSite=Strict; Path=/api/auth; no Domain; Secure=%v", raw, secure)
	}
	return cookie
}

// expectClearedCookie checks that the response removes the refresh cookie
func expectClearedCookie(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	cookie := expectCookieAttributes(t, rec, true)
	if cookie.Value != "" || cookie.MaxAge >= 0 || !cookie.Expires.Before(time.Now()) {
		t.Errorf("cookie = %q, want an empty value, Max-Age=0 and an expiry in the past", rec.Header().Get("Set-Cookie"))
	}
}

func expectNoStore(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

func expectInvalidSession(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body: %s", rec.Code, rec.Body.String())
	}
	if body := strings.TrimSpace(rec.Body.String()); body != `{"message":"Invalid session"}` {
		t.Errorf("body = %s, want the generic invalid session message", body)
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != "" {
		t.Errorf("WWW-Authenticate = %q, want none", got)
	}
	expectClearedCookie(t, rec)
	expectNoStore(t, rec)
}

func decodeSession(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %v; body: %s", err, rec.Body.String())
	}
	return body
}

func TestLoginAnswerAndCookie(t *testing.T) {
	for _, secure := range []bool{true, false} {
		router := newSessionRouter(t, secure)

		rec := router.request("/api/auth/login", `{"email":"user@example.com","password":"secret"}`, "", nil)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
		body := decodeSession(t, rec)
		user, _ := body["user"].(map[string]any)
		if body["token"] != "access-token" || user["id"] != float64(7) || user["email"] != "user@example.com" {
			t.Errorf("body = %v, want token and user {id, email}", body)
		}
		cookie := expectCookieAttributes(t, rec, secure)
		if cookie.Value != "refresh-token" || cookie.MaxAge != 30*24*60*60 {
			t.Errorf("cookie = %q, want the refresh token with Max-Age of 30 days", rec.Header().Get("Set-Cookie"))
		}
		expectNoStore(t, rec)
	}
}

func TestLoginPassesTheBrowserCookieToTheService(t *testing.T) {
	router := newSessionRouter(t, true)

	router.request("/api/auth/login", `{"email":"user@example.com","password":"secret"}`, "old-session", nil)

	if router.service.loginCookie != "old-session" {
		t.Errorf("login cookie passed to the service = %q, want old-session", router.service.loginCookie)
	}
}

func TestFailedLoginSetsNoCookie(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		loginErr error
		want     int
	}{
		{"invalid body", `{"email":"x"}`, nil, http.StatusBadRequest},
		{"invalid credentials", `{"email":"user@example.com","password":"wrong"}`, authservice.ErrInvalidCredentials, http.StatusUnauthorized},
		{"not activated", `{"email":"user@example.com","password":"secret"}`, authservice.ErrUserNotActivated, http.StatusForbidden},
		{"storage failure", `{"email":"user@example.com","password":"secret"}`, errors.New("disk I/O error"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newSessionRouter(t, true)
			router.service.loginErr = tt.loginErr

			rec := router.request("/api/auth/login", tt.body, "", nil)

			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
			if cookie := refreshCookieOf(t, rec); cookie != nil {
				t.Errorf("failed login set a cookie: %q", rec.Header().Get("Set-Cookie"))
			}
			if strings.Contains(rec.Body.String(), "disk") {
				t.Errorf("body exposes the internal error: %s", rec.Body.String())
			}
			expectNoStore(t, rec)
		})
	}
}

func TestRefreshWithRotation(t *testing.T) {
	for _, secure := range []bool{true, false} {
		router := newSessionRouter(t, secure)
		router.service.refreshResult = &authservice.SessionTokens{
			User:            &models.User{ID: 7, Email: "user@example.com"},
			AccessToken:     "new-access",
			RefreshToken:    "new-refresh",
			RefreshTokenTTL: 36 * time.Hour,
		}

		rec := router.request("/api/auth/refresh", "", "old-refresh", nil)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
		if len(router.service.refreshCalls) != 1 || router.service.refreshCalls[0] != "old-refresh" {
			t.Errorf("refresh calls = %q, want the cookie value", router.service.refreshCalls)
		}
		body := decodeSession(t, rec)
		user, _ := body["user"].(map[string]any)
		if body["token"] != "new-access" || user["id"] != float64(7) || user["email"] != "user@example.com" {
			t.Errorf("body = %v", body)
		}
		cookie := expectCookieAttributes(t, rec, secure)
		if cookie.Value != "new-refresh" || cookie.MaxAge != 36*60*60 {
			t.Errorf("cookie = %q, want the new token with the remaining lifetime", rec.Header().Get("Set-Cookie"))
		}
		expectNoStore(t, rec)
	}
}

func TestRefreshInGraceWindowSetsNoCookie(t *testing.T) {
	router := newSessionRouter(t, true)
	router.service.refreshResult = &authservice.SessionTokens{
		User:        &models.User{ID: 7, Email: "user@example.com"},
		AccessToken: "new-access",
	}

	rec := router.request("/api/auth/refresh", "", "previous-refresh", nil)

	if rec.Code != http.StatusOK || decodeSession(t, rec)["token"] != "new-access" {
		t.Fatalf("status = %d, body = %s; want 200 with the access token", rec.Code, rec.Body.String())
	}
	if values := rec.Header().Values("Set-Cookie"); len(values) != 0 {
		t.Errorf("Set-Cookie = %q, want none in the grace window", values)
	}
	expectNoStore(t, rec)
}

func TestRefreshInvalidSession(t *testing.T) {
	tests := []struct {
		name   string
		cookie string
		err    error
	}{
		{"no cookie", "", authservice.ErrInvalidSession},
		{"unknown token", "garbage", authservice.ErrInvalidSession},
		{"reuse", "rotated", &authservice.RefreshTokenReuseError{UserID: 7, SessionID: 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newSessionRouter(t, true)
			router.service.refreshErr = tt.err

			// A Bearer token does not replace the cookie
			rec := router.request("/api/auth/refresh", "", tt.cookie, map[string]string{"Authorization": "Bearer access"})

			expectInvalidSession(t, rec)
			if len(router.service.refreshCalls) != 1 || router.service.refreshCalls[0] != tt.cookie {
				t.Errorf("refresh calls = %q, want [%q]", router.service.refreshCalls, tt.cookie)
			}
		})
	}
}

func TestRefreshTokenReuseIsLoggedAtWarnLevel(t *testing.T) {
	router := newSessionRouter(t, true)
	router.service.refreshErr = &authservice.RefreshTokenReuseError{UserID: 7, SessionID: 3}

	router.request("/api/auth/refresh", "", "rotated-secret-token", nil)

	var warning map[string]any
	if warnings := warnEntries(t, router); len(warnings) == 1 {
		warning = warnings[0]
	}
	if warning == nil || warning["user_id"] != float64(7) || warning["session_id"] != float64(3) ||
		warning["remote_ip"] != "203.0.113.7" || warning["session_revoked"] != true {
		t.Errorf("warning = %v, want WARN with user_id, session_id and remote_ip; logs: %s", warning, router.logs.String())
	}
	if strings.Contains(router.logs.String(), "rotated-secret-token") {
		t.Errorf("logs contain the refresh token: %s", router.logs.String())
	}
}

// warnEntries returns the WARN lines of the router's log
func warnEntries(t *testing.T, router *sessionRouter) []map[string]any {
	t.Helper()
	var warnings []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(router.logs.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log entry is not JSON: %v", err)
		}
		if entry["level"] == "WARN" {
			warnings = append(warnings, entry)
		}
	}
	return warnings
}

func TestRefreshTokenReuseWithFailedRevocation(t *testing.T) {
	router := newSessionRouter(t, true)
	router.service.refreshErr = &authservice.RefreshTokenReuseError{
		UserID: 7, SessionID: 3, RevokeErr: errors.New("disk I/O error"),
	}

	rec := router.request("/api/auth/refresh", "", "rotated-secret-token", nil)

	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk") {
		t.Fatalf("status = %d, body = %s; want a generic 500", rec.Code, rec.Body.String())
	}
	if values := rec.Header().Values("Set-Cookie"); len(values) != 0 {
		t.Errorf("Set-Cookie = %q, want none on a 500", values)
	}
	warnings := warnEntries(t, router)
	if len(warnings) != 1 || warnings[0]["user_id"] != float64(7) || warnings[0]["session_id"] != float64(3) ||
		warnings[0]["remote_ip"] != "203.0.113.7" || warnings[0]["session_revoked"] != false {
		t.Errorf("warnings = %v, want one with user_id, session_id, remote_ip and session_revoked=false", warnings)
	}
	if strings.Contains(router.logs.String(), "rotated-secret-token") {
		t.Errorf("logs contain the refresh token: %s", router.logs.String())
	}
}

func TestRefreshStorageFailureKeepsTheCookie(t *testing.T) {
	router := newSessionRouter(t, true)
	router.service.refreshErr = errors.New("disk I/O error")

	rec := router.request("/api/auth/refresh", "", "refresh", nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "disk") {
		t.Errorf("body exposes the internal error: %s", rec.Body.String())
	}
	if values := rec.Header().Values("Set-Cookie"); len(values) != 0 {
		t.Errorf("Set-Cookie = %q, want none: a 500 must not log the user out", values)
	}
	expectNoStore(t, rec)
}

func TestLogout(t *testing.T) {
	for _, cookie := range []string{"refresh", ""} {
		router := newSessionRouter(t, true)

		rec := router.request("/api/auth/logout", "", cookie, nil)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("cookie %q: status = %d, want 204", cookie, rec.Code)
		}
		if len(router.service.logoutCalls) != 1 || router.service.logoutCalls[0] != cookie {
			t.Errorf("logout calls = %q, want [%q]", router.service.logoutCalls, cookie)
		}
		expectClearedCookie(t, rec)
		expectNoStore(t, rec)
	}
}

func TestLogoutStorageFailure(t *testing.T) {
	router := newSessionRouter(t, true)
	router.service.logoutErr = errors.New("disk I/O error")

	rec := router.request("/api/auth/logout", "", "refresh", nil)

	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk") {
		t.Fatalf("status = %d, body = %s; want a generic 500", rec.Code, rec.Body.String())
	}
	// The browser forgets the session anyway
	expectClearedCookie(t, rec)
}

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	for _, path := range []string{"/api/auth/refresh", "/api/auth/logout"} {
		for _, site := range []string{"cross-site", "same-site", "none"} {
			router := newSessionRouter(t, true)
			router.service.refreshErr = authservice.ErrInvalidSession

			rec := router.request(path, "", "refresh", map[string]string{"Sec-Fetch-Site": site})

			if rec.Code != http.StatusForbidden {
				t.Errorf("%s with Sec-Fetch-Site %s: status = %d, want 403", path, site, rec.Code)
			}
			if len(router.service.refreshCalls)+len(router.service.logoutCalls) != 0 {
				t.Errorf("%s with Sec-Fetch-Site %s reached the service", path, site)
			}
			if values := rec.Header().Values("Set-Cookie"); len(values) != 0 {
				t.Errorf("%s with Sec-Fetch-Site %s: Set-Cookie = %q, want none", path, site, values)
			}
		}
	}
}

func TestSameOriginRequestsAreServed(t *testing.T) {
	for _, headers := range []map[string]string{{"Sec-Fetch-Site": "same-origin"}, nil} {
		router := newSessionRouter(t, true)
		router.service.refreshResult = &authservice.SessionTokens{
			User: &models.User{ID: 7, Email: "user@example.com"}, AccessToken: "access",
		}

		if rec := router.request("/api/auth/refresh", "", "refresh", headers); rec.Code != http.StatusOK {
			t.Errorf("refresh with %v: status = %d, want 200", headers, rec.Code)
		}
		if rec := router.request("/api/auth/logout", "", "refresh", headers); rec.Code != http.StatusNoContent {
			t.Errorf("logout with %v: status = %d, want 204", headers, rec.Code)
		}
	}
}

func TestRefreshCookieAttributesWhenCleared(t *testing.T) {
	// A cleared cookie keeps the attributes of the environment, so that the browser matches and removes it
	router := newSessionRouter(t, false)
	router.service.refreshErr = authservice.ErrInvalidSession

	rec := router.request("/api/auth/refresh", "", "refresh", nil)

	cookie := expectCookieAttributes(t, rec, false)
	if cookie.MaxAge >= 0 {
		t.Errorf("cookie = %q, want it cleared", rec.Header().Get("Set-Cookie"))
	}
}

func TestEveryRefreshCookieIsPassedInOrder(t *testing.T) {
	cookies := map[string]string{"Cookie": "kkal_refresh=planted; other=x; kkal_refresh=real; kkal_refresh=c; kkal_refresh=d; kkal_refresh=e"}
	const want = "planted|real|c|d" // at most maxRefreshCookies

	router := newSessionRouter(t, true)
	router.service.refreshResult = &authservice.SessionTokens{User: &models.User{ID: 7}, AccessToken: "access"}
	router.request("/api/auth/refresh", "", "", cookies)
	router.request("/api/auth/logout", "", "", cookies)
	router.request("/api/auth/login", `{"email":"user@example.com","password":"secret"}`, "", cookies)

	if len(router.service.refreshCalls) != 1 || router.service.refreshCalls[0] != want {
		t.Errorf("refresh cookies = %q, want %q", router.service.refreshCalls, want)
	}
	if len(router.service.logoutCalls) != 1 || router.service.logoutCalls[0] != want {
		t.Errorf("logout cookies = %q, want %q", router.service.logoutCalls, want)
	}
	if router.service.loginCookie != want {
		t.Errorf("login cookies = %q, want %q", router.service.loginCookie, want)
	}
}

// rejectionCounter counts its calls and refuses from the given call on (0: never)
type rejectionCounter struct {
	calls, refuseFrom int
}

func (r *rejectionCounter) count(*echo.Context) error {
	r.calls++
	if r.refuseFrom > 0 && r.calls >= r.refuseFrom {
		return echo.NewHTTPError(http.StatusTooManyRequests, "Too many requests, please try again later")
	}
	return nil
}

func TestRefreshPassesTheSessionLimitToTheService(t *testing.T) {
	limitAsked := false
	router := newLimitedSessionRouter(t, true, RefreshLimits{SessionAllowed: func(int) bool {
		limitAsked = true
		return true
	}})
	router.service.refreshResult = &authservice.SessionTokens{User: &models.User{ID: 7}, AccessToken: "access"}

	router.request("/api/auth/refresh", "", "refresh", nil)

	if router.service.refreshLimit == nil || !router.service.refreshLimit(3) || !limitAsked {
		t.Error("the handler did not pass its per-session limit to the service")
	}
}

func TestRefreshOverTheSessionLimit(t *testing.T) {
	counter := &rejectionCounter{}
	router := newLimitedSessionRouter(t, true, RefreshLimits{Rejected: counter.count})
	router.service.refreshErr = authservice.ErrRefreshRateLimited

	rec := router.request("/api/auth/refresh", "", "refresh", nil)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if values := rec.Header().Values("Set-Cookie"); len(values) != 0 {
		t.Errorf("Set-Cookie = %q, want none: a 429 must not end the session", values)
	}
	if counter.calls != 0 {
		t.Errorf("a valid session over its limit was counted as rejected %d times", counter.calls)
	}
	expectNoStore(t, rec)
}

func TestRejectedRefreshesAreCountedPerIP(t *testing.T) {
	counter := &rejectionCounter{refuseFrom: 3}
	router := newLimitedSessionRouter(t, true, RefreshLimits{Rejected: counter.count})

	// Valid refreshes, server errors and session limits are not counted
	router.service.refreshResult = &authservice.SessionTokens{User: &models.User{ID: 7}, AccessToken: "access"}
	router.request("/api/auth/refresh", "", "refresh", nil)
	router.service.refreshErr = errors.New("disk I/O error")
	router.request("/api/auth/refresh", "", "refresh", nil)
	router.service.refreshErr = authservice.ErrRefreshRateLimited
	router.request("/api/auth/refresh", "", "refresh", nil)
	if counter.calls != 0 {
		t.Fatalf("counted %d refreshes that were not rejected", counter.calls)
	}

	router.service.refreshErr = authservice.ErrInvalidSession
	for i := range 2 {
		expectInvalidSession(t, router.request("/api/auth/refresh", "", "unknown", nil))
		if counter.calls != i+1 {
			t.Fatalf("rejections counted = %d, want %d", counter.calls, i+1)
		}
	}
	// Over the limit of the IP: 429, and the cookie stays
	rec := router.request("/api/auth/refresh", "", "garbage", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status over the rejection limit = %d, want 429", rec.Code)
	}
	if values := rec.Header().Values("Set-Cookie"); len(values) != 0 {
		t.Errorf("Set-Cookie = %q, want none on a 429", values)
	}
	if header := rec.Header().Get("WWW-Authenticate"); header != "" {
		t.Errorf("WWW-Authenticate = %q, want none", header)
	}
}

func TestLogoutThatEndsNoSessionIsCountedPerIP(t *testing.T) {
	counter := &rejectionCounter{refuseFrom: 2}
	router := newLimitedSessionRouter(t, true, RefreshLimits{Rejected: counter.count})

	// A logout that ends a session is not counted
	if rec := router.request("/api/auth/logout", "", "refresh", nil); rec.Code != http.StatusNoContent || counter.calls != 0 {
		t.Fatalf("status = %d, counted = %d; want 204 without counting", rec.Code, counter.calls)
	}

	router.service.logoutEnded = false
	if rec := router.request("/api/auth/logout", "", "unknown", nil); rec.Code != http.StatusNoContent || counter.calls != 1 {
		t.Fatalf("status = %d, counted = %d; want 204 and one count", rec.Code, counter.calls)
	}
	rec := router.request("/api/auth/logout", "", "unknown", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status over the limit = %d, want 429", rec.Code)
	}
	// The browser still forgets the cookie
	expectClearedCookie(t, rec)
}

// Requests without any refresh cookie answer as usual and are never counted against the IP: every visit of a
// logged-out user starts with such a refresh, and they cost no lookup
func TestRequestsWithoutRefreshCookieAreNotCounted(t *testing.T) {
	counter := &rejectionCounter{refuseFrom: 1}
	router := newLimitedSessionRouter(t, true, RefreshLimits{Rejected: counter.count})
	router.service.refreshErr = authservice.ErrInvalidSession
	router.service.logoutEnded = false

	for range 3 {
		expectInvalidSession(t, router.request("/api/auth/refresh", "", "", nil))
		if rec := router.request("/api/auth/logout", "", "", nil); rec.Code != http.StatusNoContent {
			t.Fatalf("logout without a cookie: status = %d, want 204", rec.Code)
		}
	}
	// Another cookie of the request does not count as a refresh cookie
	expectInvalidSession(t, router.request("/api/auth/refresh", "", "", map[string]string{"Cookie": "other=x"}))
	if counter.calls != 0 {
		t.Errorf("requests without a refresh cookie were counted %d times, want 0", counter.calls)
	}

	// A refresh cookie that matches nothing is counted (and refused at once by this counter)
	if rec := router.request("/api/auth/refresh", "", "unknown", nil); rec.Code != http.StatusTooManyRequests || counter.calls != 1 {
		t.Errorf("unknown cookie: status = %d, counted = %d; want 429 and one count", rec.Code, counter.calls)
	}
}

// S3: a retired token presented while its IP is over the rejection limit. The service has already revoked the
// session; the theft warning is logged; the answer is the 429 of the limit, which changes no cookie. The client
// gets the 401 (and the cleared cookie) on its next attempt
func TestReusedTokenOverTheRejectionLimit(t *testing.T) {
	counter := &rejectionCounter{refuseFrom: 1}
	router := newLimitedSessionRouter(t, true, RefreshLimits{Rejected: counter.count})
	router.service.refreshErr = &authservice.RefreshTokenReuseError{UserID: 7, SessionID: 3}

	rec := router.request("/api/auth/refresh", "", "retired-token", nil)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if values := rec.Header().Values("Set-Cookie"); len(values) != 0 {
		t.Errorf("Set-Cookie = %q, want none on a 429", values)
	}
	if counter.calls != 1 {
		t.Errorf("rejections counted = %d, want 1", counter.calls)
	}
	warnings := warnEntries(t, router)
	if len(warnings) != 1 || warnings[0]["session_id"] != float64(3) || warnings[0]["session_revoked"] != true {
		t.Errorf("warnings = %v, want the reuse warning with session_revoked=true", warnings)
	}
}
