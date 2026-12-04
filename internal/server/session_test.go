package server

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/auth"
	"ypeskov/kkal-tracker/internal/config"
	authhandler "ypeskov/kkal-tracker/internal/handlers/auth"

	"github.com/golang-jwt/jwt/v5"
)

type sessionAnswer struct {
	Token string `json:"token"`
	User  struct {
		ID    int    `json:"id"`
		Email string `json:"email"`
	} `json:"user"`
}

// newSessionClient is a smoke client that keeps cookies like a browser
func newSessionClient(t *testing.T, configure func(*config.Config)) (*smokeClient, *fakeSMTPServer) {
	t.Helper()
	client, smtpServer := newSmokeEnvironmentWith(t, discardLogger(), configure)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client.jar = jar
	client.spreadIPs = true
	return client, smtpServer
}

// registerAndActivate creates an active user through the API; neither step may start a session
func registerAndActivate(t *testing.T, client *smokeClient, smtpServer *fakeSMTPServer, email, password string) {
	t.Helper()
	register := client.expect(http.StatusCreated, http.MethodPost, "/api/auth/register",
		map[string]string{"email": email, "password": password, "language_code": "en_US"}, nil)
	match := regexp.MustCompile(`/activate/([A-Za-z0-9_-]+)`).FindStringSubmatch(string(smtpServer.lastMessage(t)))
	if match == nil {
		t.Fatal("activation email does not contain an activation link")
	}
	activate := client.expect(http.StatusOK, http.MethodGet, "/api/auth/activate/"+match[1], nil, nil)
	for _, rec := range []*httptest.ResponseRecorder{register, activate} {
		if values := rec.Header().Values("Set-Cookie"); len(values) != 0 {
			t.Errorf("register / activate set a cookie: %q", values)
		}
	}
	if n := sessionCount(t, client); n != 0 {
		t.Errorf("sessions after register and activation = %d, want 0", n)
	}
}

// refreshCookie returns the refresh cookie the response sets, nil when it sets none
func refreshCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == authhandler.RefreshCookieName {
			return cookie
		}
	}
	return nil
}

// jarRefreshToken is the refresh token the client's browser holds now
func jarRefreshToken(t *testing.T, client *smokeClient) string {
	t.Helper()
	for _, cookie := range client.jar.Cookies(smokeURL(t, "/api/auth/refresh")) {
		if cookie.Name == authhandler.RefreshCookieName {
			return cookie.Value
		}
	}
	return ""
}

// postFrom sends a POST from the given client address with the given Cookie header (may be empty)
func postFrom(client *smokeClient, path, remoteAddr, cookieHeader string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.RemoteAddr = remoteAddr
	if cookieHeader != "" {
		req.Header.Set("Cookie", cookieHeader)
	}
	rec := httptest.NewRecorder()
	client.handler.ServeHTTP(rec, req)
	return rec
}

// postWithCookie sends a POST with exactly this refresh cookie and these headers, bypassing the jar
func postWithCookie(client *smokeClient, path, refreshToken string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.RemoteAddr = client.remoteAddr()
	if refreshToken != "" {
		req.AddCookie(&http.Cookie{Name: authhandler.RefreshCookieName, Value: refreshToken})
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	client.handler.ServeHTTP(rec, req)
	return rec
}

func sessionCount(t *testing.T, client *smokeClient) int {
	t.Helper()
	var n int
	if err := client.db.QueryRow(`SELECT COUNT(*) FROM user_sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func storedTokenHash(t *testing.T, client *smokeClient) string {
	t.Helper()
	var hash string
	if err := client.db.QueryRow(`SELECT token_hash FROM user_sessions`).Scan(&hash); err != nil {
		t.Fatalf("no single session row: %v", err)
	}
	return hash
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func expectInvalidSessionAnswer(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusUnauthorized || strings.TrimSpace(rec.Body.String()) != `{"message":"Invalid session"}` {
		t.Errorf("%s: status = %d, body = %s; want 401 Invalid session", label, rec.Code, rec.Body.String())
	}
	if header := rec.Header().Get("WWW-Authenticate"); header != "" {
		t.Errorf("%s: WWW-Authenticate = %q, want none", label, header)
	}
	if cookie := refreshCookie(rec); cookie == nil || cookie.MaxAge >= 0 {
		t.Errorf("%s: Set-Cookie = %q, want the refresh cookie cleared", label, rec.Header().Values("Set-Cookie"))
	}
}

func TestSmokeSessionJourney(t *testing.T) {
	client, smtpServer := newSessionClient(t, nil)
	const email = "session@example.com"
	const password = "session-password"
	registerAndActivate(t, client, smtpServer, email, password)

	// --- Login: access token, user id, the refresh cookie and its row
	var login sessionAnswer
	loginRec := client.expect(http.StatusOK, http.MethodPost, "/api/auth/login",
		map[string]string{"email": email, "password": password}, &login)
	if login.Token == "" || login.User.ID == 0 || login.User.Email != email {
		t.Fatalf("login answer = %+v", login)
	}
	if cacheControl := loginRec.Header().Get("Cache-Control"); cacheControl != "no-store" {
		t.Errorf("login Cache-Control = %q, want no-store", cacheControl)
	}
	setCookie := loginRec.Header().Get("Set-Cookie")
	for _, attribute := range []string{"Path=/api/auth", "Max-Age=2592000", "HttpOnly", "Secure", "SameSite=Strict"} {
		if !strings.Contains(setCookie, attribute) {
			t.Errorf("login Set-Cookie = %q, want %s", setCookie, attribute)
		}
	}
	if strings.Contains(setCookie, "Domain") {
		t.Errorf("login Set-Cookie = %q, want no Domain", setCookie)
	}
	loginRefresh := jarRefreshToken(t, client)
	if loginRefresh == "" {
		t.Fatal("the browser holds no refresh cookie after the login")
	}
	if hash := storedTokenHash(t, client); hash != sha256Hex(loginRefresh) || strings.Contains(hash, loginRefresh) {
		t.Errorf("stored token hash = %q, want the sha256 of the cookie and never the cookie itself", hash)
	}
	claims, err := auth.NewJWTService(strings.Repeat("s", 32)).ValidateToken(login.Token)
	if err != nil {
		t.Fatalf("login token is not valid: %v", err)
	}
	if lifetime := claims.ExpiresAt.Sub(claims.IssuedAt.Time); lifetime != 15*time.Minute {
		t.Errorf("access token lifetime = %v, want 15m", lifetime)
	}

	// The cookie is scoped to /api/auth and authenticates nothing else
	if cookies := client.jar.Cookies(smokeURL(t, "/api/calories")); len(cookies) != 0 {
		t.Errorf("the browser would send %v to /api/calories", cookies)
	}
	client.token = ""
	client.expect(http.StatusUnauthorized, http.MethodGet, "/api/auth/me", nil, nil)

	// --- Refresh with the current token: a working access token and a rotated cookie
	var refreshed sessionAnswer
	refreshRec := client.expect(http.StatusOK, http.MethodPost, "/api/auth/refresh", nil, &refreshed)
	if refreshed.User.ID != login.User.ID || refreshed.User.Email != email || refreshed.Token == "" {
		t.Errorf("refresh answer = %+v", refreshed)
	}
	if cacheControl := refreshRec.Header().Get("Cache-Control"); cacheControl != "no-store" {
		t.Errorf("refresh Cache-Control = %q, want no-store", cacheControl)
	}
	currentRefresh := jarRefreshToken(t, client)
	if currentRefresh == "" || currentRefresh == loginRefresh {
		t.Fatalf("refresh did not rotate the cookie")
	}
	if hash := storedTokenHash(t, client); hash != sha256Hex(currentRefresh) {
		t.Errorf("stored token hash = %q, want the hash of the rotated token", hash)
	}
	client.token = refreshed.Token
	var me struct {
		ID    int    `json:"id"`
		Email string `json:"email"`
	}
	client.expect(http.StatusOK, http.MethodGet, "/api/auth/me", nil, &me)
	if me.Email != email {
		t.Errorf("/api/auth/me with the refreshed token = %+v", me)
	}

	// A cross-site request is refused and rotates nothing
	crossSite := postWithCookie(client, "/api/auth/refresh", currentRefresh, map[string]string{"Sec-Fetch-Site": "cross-site"})
	if crossSite.Code != http.StatusForbidden {
		t.Errorf("cross-site refresh: status = %d, want 403", crossSite.Code)
	}
	if hash := storedTokenHash(t, client); hash != sha256Hex(currentRefresh) {
		t.Error("a cross-site refresh changed the session")
	}

	// --- The previous token within the grace window: an access token, no new cookie, nothing changed
	grace := postWithCookie(client, "/api/auth/refresh", loginRefresh, nil)
	if grace.Code != http.StatusOK {
		t.Fatalf("previous token in the grace window: status = %d; body: %s", grace.Code, grace.Body.String())
	}
	if values := grace.Header().Values("Set-Cookie"); len(values) != 0 {
		t.Errorf("previous token in the grace window: Set-Cookie = %q, want none", values)
	}
	if hash := storedTokenHash(t, client); hash != sha256Hex(currentRefresh) {
		t.Error("the grace refresh changed the session")
	}

	// --- The previous token after the grace window (the answer of the last refresh was lost): a new rotation
	if _, err := client.db.Exec(`UPDATE user_sessions SET rotated_at = rotated_at - 11000`); err != nil {
		t.Fatal(err)
	}
	recovered := postWithCookie(client, "/api/auth/refresh", loginRefresh, nil)
	recoveredCookie := refreshCookie(recovered)
	if recovered.Code != http.StatusOK || recoveredCookie == nil || recoveredCookie.Value == currentRefresh {
		t.Fatalf("previous token after the grace window: status = %d, Set-Cookie = %q; want 200 with a new cookie",
			recovered.Code, recovered.Header().Values("Set-Cookie"))
	}
	if hash := storedTokenHash(t, client); hash != sha256Hex(recoveredCookie.Value) {
		t.Errorf("stored token hash = %q, want the hash of the new cookie", hash)
	}

	// --- The token that rotation replaced is retired: presenting it is proven reuse, the session ends for everybody
	expectInvalidSessionAnswer(t, "retired token", postWithCookie(client, "/api/auth/refresh", currentRefresh, nil))
	if n := sessionCount(t, client); n != 0 {
		t.Errorf("sessions after the reuse = %d, want 0", n)
	}
	expectInvalidSessionAnswer(t, "current token after the reuse",
		postWithCookie(client, "/api/auth/refresh", recoveredCookie.Value, nil))

	// --- Login again, a second browser, logout of the first
	client.expect(http.StatusOK, http.MethodPost, "/api/auth/login", map[string]string{"email": email, "password": password}, nil)
	secondBrowser := postLogin(t, client, email, password)
	if n := sessionCount(t, client); n != 2 {
		t.Fatalf("sessions of two browsers = %d, want 2", n)
	}
	beforeLogout := jarRefreshToken(t, client)

	logout := client.expect(http.StatusNoContent, http.MethodPost, "/api/auth/logout", nil, nil)
	if cookie := refreshCookie(logout); cookie == nil || cookie.MaxAge >= 0 || !cookie.Secure || !cookie.HttpOnly {
		t.Errorf("logout Set-Cookie = %q, want the refresh cookie cleared", logout.Header().Values("Set-Cookie"))
	}
	if jarRefreshToken(t, client) != "" {
		t.Error("the browser still holds the refresh cookie after the logout")
	}
	expectInvalidSessionAnswer(t, "refresh after logout", postWithCookie(client, "/api/auth/refresh", beforeLogout, nil))
	client.expect(http.StatusUnauthorized, http.MethodPost, "/api/auth/refresh", nil, nil)

	// The other browser is still logged in
	if rec := postWithCookie(client, "/api/auth/refresh", secondBrowser, nil); rec.Code != http.StatusOK {
		t.Errorf("refresh of the other browser after the logout: status = %d, want 200", rec.Code)
	}

	// Logout is idempotent
	client.expect(http.StatusNoContent, http.MethodPost, "/api/auth/logout", nil, nil)
	if rec := postWithCookie(client, "/api/auth/logout", "garbage", nil); rec.Code != http.StatusNoContent {
		t.Errorf("logout with an unknown token: status = %d, want 204", rec.Code)
	}
	if n := sessionCount(t, client); n != 1 {
		t.Errorf("sessions = %d, want the other browser's one", n)
	}
}

// postLogin logs in from another browser (no cookies) and returns its refresh token
func postLogin(t *testing.T, client *smokeClient, email, password string) string {
	t.Helper()
	other := &smokeClient{t: t, handler: client.handler, db: client.db, spreadIPs: true, requests: 1000}
	rec := other.expect(http.StatusOK, http.MethodPost, "/api/auth/login", map[string]string{"email": email, "password": password}, nil)
	cookie := refreshCookie(rec)
	if cookie == nil {
		t.Fatal("login set no refresh cookie")
	}
	return cookie.Value
}

func TestSmokeLoginReplacesTheSessionOfTheBrowser(t *testing.T) {
	client, smtpServer := newSessionClient(t, nil)
	registerAndActivate(t, client, smtpServer, "a@example.com", "password-a")

	client.expect(http.StatusOK, http.MethodPost, "/api/auth/login", map[string]string{"email": "a@example.com", "password": "password-a"}, nil)
	first := jarRefreshToken(t, client)
	client.expect(http.StatusOK, http.MethodPost, "/api/auth/login", map[string]string{"email": "a@example.com", "password": "password-a"}, nil)

	if n := sessionCount(t, client); n != 1 {
		t.Errorf("sessions after a second login in the same browser = %d, want 1", n)
	}
	expectInvalidSessionAnswer(t, "replaced session", postWithCookie(client, "/api/auth/refresh", first, nil))

	// A failed login neither sets a cookie nor creates a row
	failed := client.expect(http.StatusUnauthorized, http.MethodPost, "/api/auth/login",
		map[string]string{"email": "a@example.com", "password": "wrong"}, nil)
	if values := failed.Header().Values("Set-Cookie"); len(values) != 0 {
		t.Errorf("failed login Set-Cookie = %q, want none", values)
	}
	if n := sessionCount(t, client); n != 1 {
		t.Errorf("sessions after a failed login = %d, want 1", n)
	}
}

func TestSmokeDeletingUserDeletesSessions(t *testing.T) {
	client, smtpServer := newSessionClient(t, nil)
	registerAndActivate(t, client, smtpServer, "a@example.com", "password-a")
	client.expect(http.StatusOK, http.MethodPost, "/api/auth/login", map[string]string{"email": "a@example.com", "password": "password-a"}, nil)
	token := jarRefreshToken(t, client)

	if _, err := client.db.Exec(`DELETE FROM users WHERE email = 'a@example.com'`); err != nil {
		t.Fatal(err)
	}
	if n := sessionCount(t, client); n != 0 {
		t.Errorf("sessions of a deleted user = %d, want 0", n)
	}
	expectInvalidSessionAnswer(t, "deleted user", postWithCookie(client, "/api/auth/refresh", token, nil))
}

func TestSmokeSessionCookieInDevelopmentIsNotSecure(t *testing.T) {
	for _, environment := range []string{"development", "production", ""} {
		client, smtpServer := newSessionClient(t, func(cfg *config.Config) { cfg.Environment = environment })
		registerAndActivate(t, client, smtpServer, "a@example.com", "password-a")

		rec := client.expect(http.StatusOK, http.MethodPost, "/api/auth/login",
			map[string]string{"email": "a@example.com", "password": "password-a"}, nil)

		cookie := refreshCookie(rec)
		if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/api/auth" {
			t.Fatalf("ENVIRONMENT=%q: Set-Cookie = %q", environment, rec.Header().Get("Set-Cookie"))
		}
		if wantSecure := environment != "development"; cookie.Secure != wantSecure {
			t.Errorf("ENVIRONMENT=%q: Secure = %v, want %v", environment, cookie.Secure, wantSecure)
		}
	}
}

// The new routes exist only under /api: the frontend answers only GET and HEAD
func TestSessionRoutesOutsideAPIAreNotFound(t *testing.T) {
	client, _ := newSessionClient(t, nil)
	for _, path := range []string{"/refresh", "/logout", "/auth/refresh", "/.well-known/oauth-authorization-server"} {
		method := http.MethodPost
		if strings.HasPrefix(path, "/.well-known") {
			method = http.MethodGet
		}
		if rec := client.do(method, path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: status = %d, want 404", method, path, rec.Code)
		}
	}
}

// The refresh cookie is no credential for the MCP endpoint, and its 401 still carries no WWW-Authenticate
func TestRefreshCookieDoesNotAuthenticateMCP(t *testing.T) {
	client, smtpServer := newSessionClient(t, nil)
	registerAndActivate(t, client, smtpServer, "a@example.com", "password-a")
	client.expect(http.StatusOK, http.MethodPost, "/api/auth/login", map[string]string{"email": "a@example.com", "password": "password-a"}, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(`{}`))
	req.RemoteAddr = client.remoteAddr()
	req.AddCookie(&http.Cookie{Name: authhandler.RefreshCookieName, Value: jarRefreshToken(t, client)})
	rec := httptest.NewRecorder()
	client.handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("/api/mcp with the refresh cookie: status = %d, want 401", rec.Code)
	}
	if header := rec.Header().Get("WWW-Authenticate"); header != "" {
		t.Errorf("/api/mcp: WWW-Authenticate = %q, want none", header)
	}
}

// Two tabs refresh with the same cookie at once: both get an access token, exactly one rotates the cookie
func TestSmokeConcurrentRefreshesRotateOnce(t *testing.T) {
	client, smtpServer := newSessionClient(t, nil)
	registerAndActivate(t, client, smtpServer, "a@example.com", "password-a")
	client.expect(http.StatusOK, http.MethodPost, "/api/auth/login", map[string]string{"email": "a@example.com", "password": "password-a"}, nil)
	token := jarRefreshToken(t, client)

	const tabs = 2
	results := make([]*httptest.ResponseRecorder, tabs)
	var start, done sync.WaitGroup
	start.Add(1)
	for i := range tabs {
		done.Go(func() {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
			req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", i+1)
			req.AddCookie(&http.Cookie{Name: authhandler.RefreshCookieName, Value: token})
			start.Wait()
			results[i] = httptest.NewRecorder()
			client.handler.ServeHTTP(results[i], req)
		})
	}
	start.Done()
	done.Wait()

	var rotated []string
	for i, rec := range results {
		if rec.Code != http.StatusOK {
			t.Fatalf("tab %d: status = %d, want 200; body: %s", i, rec.Code, rec.Body.String())
		}
		if cookie := refreshCookie(rec); cookie != nil {
			rotated = append(rotated, cookie.Value)
		}
	}
	if len(rotated) != 1 {
		t.Fatalf("rotations = %d, want exactly 1", len(rotated))
	}
	if hash := storedTokenHash(t, client); hash != sha256Hex(rotated[0]) {
		t.Errorf("stored token hash = %q, want the hash of the one new cookie", hash)
	}
}

// loggedInCookie registers a user, logs in from a fresh address and returns the refresh token
func loggedInCookie(t *testing.T, client *smokeClient, smtpServer *fakeSMTPServer, email string) string {
	t.Helper()
	registerAndActivate(t, client, smtpServer, email, "password-x")
	return postLogin(t, client, email, "password-x")
}

// Refresh and logout are not in the shared 5 req/s bucket of /api/auth: an exhausted bucket blocks login and /me
// of that address, not the refresh of a valid session
func TestRefreshIsNotInTheSharedAuthBucket(t *testing.T) {
	client, smtpServer := newSessionClient(t, nil)
	token := loggedInCookie(t, client, smtpServer, "a@example.com")
	const address = "192.0.2.50:1234"

	exhausted := false
	for range 20 {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		req.RemoteAddr = address
		rec := httptest.NewRecorder()
		client.handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			exhausted = true
			break
		}
	}
	if !exhausted {
		t.Fatal("the shared /api/auth bucket was not exhausted")
	}

	if rec := postFrom(client, "/api/auth/refresh", address, "kkal_refresh="+token); rec.Code != http.StatusOK {
		t.Errorf("refresh with the shared bucket exhausted: status = %d, want 200", rec.Code)
	}
	if rec := postFrom(client, "/api/auth/logout", address, ""); rec.Code != http.StatusNoContent {
		t.Errorf("logout with the shared bucket exhausted: status = %d, want 204", rec.Code)
	}
}

// A flood of refreshes without a valid cookie from one address is limited there, and a valid refresh of another
// user from the same address (the load balancer hides client addresses) still succeeds
func TestFloodOfInvalidRefreshesDoesNotBlockValidOnes(t *testing.T) {
	client, smtpServer := newSessionClient(t, nil)
	token := loggedInCookie(t, client, smtpServer, "a@example.com")
	const address = "192.0.2.60:1234"

	limited := 0
	for i := range 40 {
		rec := postFrom(client, "/api/auth/refresh", address, fmt.Sprintf("kkal_refresh=garbage-%d", i))
		switch rec.Code {
		case http.StatusTooManyRequests:
			limited++
			if values := rec.Header().Values("Set-Cookie"); len(values) != 0 {
				t.Fatalf("a 429 set a cookie: %q", values)
			}
		case http.StatusUnauthorized:
		default:
			t.Fatalf("invalid refresh %d: status = %d", i, rec.Code)
		}
	}
	if limited == 0 {
		t.Fatal("40 invalid refreshes from one address were not limited")
	}

	rec := postFrom(client, "/api/auth/refresh", address, "kkal_refresh="+token)
	if rec.Code != http.StatusOK || refreshCookie(rec) == nil {
		t.Errorf("valid refresh during the flood: status = %d, want 200 with a new cookie", rec.Code)
	}

	// A logged-out visitor behind the same address (no refresh cookie at all) still gets the plain 401, not 429
	if rec := postFrom(client, "/api/auth/refresh", address, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("refresh without a cookie during the flood: status = %d, want 401", rec.Code)
	}
	if rec := postFrom(client, "/api/auth/logout", address, ""); rec.Code != http.StatusNoContent {
		t.Errorf("logout without a cookie during the flood: status = %d, want 204", rec.Code)
	}
}

// Cookieless refreshes are never counted: a long series of them from one address keeps answering 401
func TestRefreshesWithoutCookieAreNotLimited(t *testing.T) {
	client, _ := newSessionClient(t, nil)
	for i := range authRefreshRejectedRateBurst * 3 {
		if rec := postFrom(client, "/api/auth/refresh", "192.0.2.61:1234", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("refresh %d without a cookie: status = %d, want 401", i, rec.Code)
		}
	}
}

// Valid refreshes are limited per session: over the limit the answer is a 429 that changes nothing, and other
// sessions are not affected
func TestValidRefreshesAreLimitedPerSession(t *testing.T) {
	client, smtpServer := newSessionClient(t, nil)
	token := loggedInCookie(t, client, smtpServer, "a@example.com")
	other := postLogin(t, client, "a@example.com", "password-x")

	limited := false
	for i := range authRefreshSessionRateBurst + 5 {
		rec := postFrom(client, "/api/auth/refresh", fmt.Sprintf("192.0.2.%d:1234", 100+i), "kkal_refresh="+token)
		if rec.Code == http.StatusTooManyRequests {
			if values := rec.Header().Values("Set-Cookie"); len(values) != 0 {
				t.Fatalf("a 429 set a cookie: %q", values)
			}
			limited = true
			break
		}
		cookie := refreshCookie(rec)
		if rec.Code != http.StatusOK || cookie == nil {
			t.Fatalf("refresh %d: status = %d", i, rec.Code)
		}
		token = cookie.Value
	}
	if !limited {
		t.Fatalf("%d refreshes of one session were not limited", authRefreshSessionRateBurst+5)
	}
	var stored int
	if err := client.db.QueryRow(`SELECT COUNT(*) FROM user_sessions WHERE token_hash = ?`, sha256Hex(token)).Scan(&stored); err != nil || stored != 1 {
		t.Errorf("the limited refresh changed the session (current token found %d times, %v)", stored, err)
	}

	if rec := postFrom(client, "/api/auth/refresh", "192.0.2.200:1234", "kkal_refresh="+other); rec.Code != http.StatusOK {
		t.Errorf("refresh of another session: status = %d, want 200", rec.Code)
	}
}

// A cookie of the same name planted for a parent domain or a longer path comes first; the real one still works
func TestPlantedRefreshCookieDoesNotHideTheRealOne(t *testing.T) {
	client, smtpServer := newSessionClient(t, nil)
	token := loggedInCookie(t, client, smtpServer, "a@example.com")

	rec := postFrom(client, "/api/auth/refresh", "192.0.2.70:1234", "kkal_refresh=planted; kkal_refresh="+token)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh with a planted cookie first: status = %d, want 200", rec.Code)
	}
	newToken := refreshCookie(rec).Value

	rec = postFrom(client, "/api/auth/logout", "192.0.2.70:1234", "kkal_refresh=planted; kkal_refresh="+newToken)
	if rec.Code != http.StatusNoContent || sessionCount(t, client) != 0 {
		t.Errorf("logout with a planted cookie first: status = %d, sessions = %d; want 204 and none left",
			rec.Code, sessionCount(t, client))
	}
}

// CORS of the cookie routes: the own origin (APP_URL) is allowed without credentials, a foreign origin is not
// allowed at all. Without an Origin header the middleware writes no CORS header, so every request here sends one
func TestSessionRoutesCORS(t *testing.T) {
	client, _ := newSessionClient(t, nil)
	const appURL = "http://localhost:8080" // cfg.AppURL of the smoke environment

	send := func(method, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/auth/refresh", nil)
		req.RemoteAddr = client.remoteAddr()
		req.Header.Set("Origin", origin)
		if method == http.MethodOptions {
			req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		}
		rec := httptest.NewRecorder()
		client.handler.ServeHTTP(rec, req)
		return rec
	}

	for _, method := range []string{http.MethodPost, http.MethodOptions} {
		own := send(method, appURL)
		if got := own.Header().Get("Access-Control-Allow-Origin"); got != appURL {
			t.Errorf("%s from APP_URL: Access-Control-Allow-Origin = %q, want %q", method, got, appURL)
		}
		if got := own.Header().Get("Access-Control-Allow-Credentials"); got != "" {
			t.Errorf("%s from APP_URL: Access-Control-Allow-Credentials = %q, want none", method, got)
		}
		if method == http.MethodOptions && own.Code != http.StatusNoContent {
			t.Errorf("preflight from APP_URL: status = %d, want 204", own.Code)
		}

		foreign := send(method, "https://evil.example")
		if got := foreign.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("%s from a foreign origin: Access-Control-Allow-Origin = %q, want none", method, got)
		}
		if got := foreign.Header().Get("Access-Control-Allow-Credentials"); got != "" {
			t.Errorf("%s from a foreign origin: Access-Control-Allow-Credentials = %q, want none", method, got)
		}
	}
}

// An access token is refused on a RequireAuth route once its 15 minutes are over, through the wired server
func TestSmokeExpiredAccessTokenIsRefused(t *testing.T) {
	client, smtpServer := newSessionClient(t, nil)
	registerAndActivate(t, client, smtpServer, "a@example.com", "password-a")
	var login sessionAnswer
	client.expect(http.StatusOK, http.MethodPost, "/api/auth/login",
		map[string]string{"email": "a@example.com", "password": "password-a"}, &login)

	sign := func(issuedAt time.Time) string {
		claims := &auth.Claims{
			UserID: login.User.ID,
			Email:  login.User.Email,
			RegisteredClaims: jwt.RegisteredClaims{
				ExpiresAt: jwt.NewNumericDate(issuedAt.Add(auth.AccessTokenTTL)),
				IssuedAt:  jwt.NewNumericDate(issuedAt),
			},
		}
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(strings.Repeat("s", 32)))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	client.token = sign(time.Now().Add(-auth.AccessTokenTTL + 10*time.Second))
	client.expect(http.StatusOK, http.MethodGet, "/api/auth/me", nil, nil)

	client.token = sign(time.Now().Add(-auth.AccessTokenTTL - 10*time.Second))
	rec := client.expect(http.StatusUnauthorized, http.MethodGet, "/api/auth/me", nil, nil)
	if header := rec.Header().Get("WWW-Authenticate"); header != "" {
		t.Errorf("WWW-Authenticate = %q, want none", header)
	}
	client.expect(http.StatusUnauthorized, http.MethodGet, "/api/calories?dateFrom=2026-01-01&dateTo=2026-01-02", nil, nil)
}
