package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/config"
	"ypeskov/kkal-tracker/internal/handlers/mcpserver"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var mcpAddressCounter atomic.Int64

// freshAddress returns a client address no other request used, so that a request is not counted against the
// per-IP bucket of another one
func freshAddress() string {
	n := mcpAddressCounter.Add(1)
	return fmt.Sprintf("198.51.%d.%d:1234", n/250%250, n%250+1)
}

// from sends a request from its own client address
func from(headers map[string]string) map[string]string {
	result := map[string]string{"RemoteAddr": freshAddress()}
	for name, value := range headers {
		result[name] = value
	}
	return result
}

func expectJSONBody(t *testing.T, label string, rec *httptest.ResponseRecorder, wantStatus int, wantBody string) {
	t.Helper()
	if rec.Code != wantStatus || strings.TrimSpace(rec.Body.String()) != wantBody {
		t.Errorf("%s: %d %s, want %d %s", label, rec.Code, strings.TrimSpace(rec.Body.String()), wantStatus, wantBody)
	}
}

// oauthSignals are the words by which a client could conclude that the server speaks OAuth
var oauthSignals = []string{"resource_metadata", "authorization_server", "authorization_endpoint", "token_endpoint",
	"registration_endpoint", "issuer", "oauth"}

func expectNoOAuthSignal(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if header := rec.Header().Get("WWW-Authenticate"); header != "" {
		t.Errorf("%s: WWW-Authenticate = %q, want no such header", label, header)
	}
	body := strings.ToLower(rec.Body.String())
	for _, signal := range oauthSignals {
		if strings.Contains(body, signal) {
			t.Errorf("%s: the answer contains %q: %s", label, signal, rec.Body.String())
		}
	}
}

// --- Authentication

func TestMCPAuthentication(t *testing.T) {
	_, client, user, _ := newMCPUsers(t, discardLogger(), nil)
	key := user.apiKey

	// A second key of the user, revoked; a third one, expired
	user.session(client)
	var revoked, expired struct {
		ID  int    `json:"id"`
		Key string `json:"key"`
	}
	client.expect(http.StatusCreated, http.MethodPost, "/api/api-keys", map[string]any{"name": "revoked"}, &revoked)
	client.expect(http.StatusOK, http.MethodPost, fmt.Sprintf("/api/api-keys/%d/revoke", revoked.ID), nil, nil)
	client.expect(http.StatusCreated, http.MethodPost, "/api/api-keys", map[string]any{"name": "expired", "expiry_days": 1}, &expired)
	if _, err := client.db.Exec("UPDATE api_keys SET expires_at = ? WHERE id = ?", time.Now().Add(-time.Hour).UTC(), expired.ID); err != nil {
		t.Fatal(err)
	}

	accepted := []struct {
		name    string
		headers map[string]string
	}{
		{"X-API-Key", map[string]string{"X-API-Key": key}},
		{"Authorization: Bearer", map[string]string{"Authorization": "Bearer " + key}},
		// A connector sends the header value exactly as the user entered it
		{"X-API-Key with whitespace around", map[string]string{"X-API-Key": " " + key + "  "}},
		{"valid X-API-Key with a garbage Bearer", map[string]string{"X-API-Key": key, "Authorization": "Bearer garbage"}},
		{"valid X-API-Key with a session token as Bearer", map[string]string{"X-API-Key": key, "Authorization": "Bearer " + user.token}},
	}
	for _, tt := range accepted {
		for _, body := range []string{initializeBody, pingBody} {
			rec := rawMCP(client, http.MethodPost, from(tt.headers), body)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result"`) {
				t.Errorf("%s: %d %s, want an MCP result", tt.name, rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), key) {
				t.Errorf("%s: the answer contains the key", tt.name)
			}
		}
	}

	rejected := []struct {
		name     string
		headers  map[string]string
		wantBody string
	}{
		{"no key", nil, apiKeyRequired},
		{"invalid key", map[string]string{"X-API-Key": strings.Repeat("0", 64)}, invalidAPIKey},
		{"invalid Bearer key", map[string]string{"Authorization": "Bearer " + strings.Repeat("0", 64)}, invalidAPIKey},
		{"revoked key", map[string]string{"X-API-Key": revoked.Key}, invalidAPIKey},
		{"revoked key as Bearer", map[string]string{"Authorization": "Bearer " + revoked.Key}, invalidAPIKey},
		{"expired key", map[string]string{"X-API-Key": expired.Key}, invalidAPIKey},
		// A session of the website is not a key
		{"session token as Bearer", map[string]string{"Authorization": "Bearer " + user.token}, invalidAPIKey},
		{"session token in X-API-Key", map[string]string{"X-API-Key": user.token}, invalidAPIKey},
		// Authorization only in the Bearer form
		{"bare key in Authorization", map[string]string{"Authorization": key}, apiKeyRequired},
		{"invalid X-API-Key with a valid Bearer", map[string]string{"X-API-Key": "wrong", "Authorization": "Bearer " + key}, invalidAPIKey},
		{"empty headers", map[string]string{"X-API-Key": "  ", "Authorization": "Bearer "}, apiKeyRequired},
	}
	for _, tt := range rejected {
		// Every method: an unauthenticated request never reaches the MCP transport
		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete, http.MethodPut} {
			rec := rawMCP(client, method, from(tt.headers), initializeBody)
			label := tt.name + " " + method
			expectJSONBody(t, label, rec, http.StatusUnauthorized, tt.wantBody)
			expectNoOAuthSignal(t, label, rec)
			if strings.Contains(rec.Body.String(), "jsonrpc") || strings.Contains(rec.Body.String(), "protocolVersion") {
				t.Errorf("%s: MCP processing happened: %s", label, rec.Body.String())
			}
		}
	}

	// With a valid key the transport answers the methods it does not serve
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		for name, headers := range map[string]map[string]string{"X-API-Key": {"X-API-Key": key}, "Bearer": {"Authorization": "Bearer " + key}} {
			if rec := rawMCP(client, method, from(headers), ""); rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s with %s: status %d, want 405", method, name, rec.Code)
			}
		}
	}

	// /api/v1 is unchanged: the key only in X-API-Key
	client.token, client.apiKey = "", ""
	for name, headers := range map[string]map[string]string{
		"key as Bearer":           {"Authorization": "Bearer " + key},
		"session token as Bearer": {"Authorization": "Bearer " + user.token},
		"key with whitespace":     {"X-API-Key": key + " x"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/profile", nil)
		req.RemoteAddr = freshAddress()
		for header, value := range headers {
			req.Header.Set(header, value)
		}
		rec := httptest.NewRecorder()
		client.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("/api/v1 with %s: status %d, want 401", name, rec.Code)
		}
	}
	user.key(client)
	client.expect(http.StatusOK, http.MethodGet, "/api/v1/profile", nil, nil)
}

// An ordinary key of the API Keys feature, created the way the Settings → AI block creates it, works on both APIs
func TestMCPUsesOrdinaryAPIKeys(t *testing.T) {
	_, client, user, _ := newMCPUsers(t, discardLogger(), nil)
	user.session(client)
	before := listAPIKeys(t, client)

	const name = "Claude MCP 2026-12-03 14:05 UTC"
	var created struct {
		ID        int             `json:"id"`
		Name      string          `json:"name"`
		Key       string          `json:"key"`
		ExpiresAt json.RawMessage `json:"expires_at"`
	}
	// No expiry_days in the body: that is how the endpoint expresses "no expiry"
	client.expect(http.StatusCreated, http.MethodPost, "/api/api-keys", map[string]any{"name": name}, &created)
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(created.Key) || created.Name != name || string(created.ExpiresAt) != "null" {
		t.Fatalf("created key = %+v (expires_at %s), want a raw key without expiry", created, created.ExpiresAt)
	}

	keys := listAPIKeys(t, client)
	index := slices.IndexFunc(keys, func(k apiKeyListItem) bool { return k.ID == created.ID })
	if len(keys) != len(before)+1 || index < 0 || keys[index].Name != name || keys[index].ExpiresAt != nil || keys[index].IsRevoked {
		t.Fatalf("API keys after the creation = %+v, want the new key listed like any other", keys)
	}

	if rec := rawMCP(client, http.MethodPost, from(map[string]string{"X-API-Key": created.Key}), pingBody); rec.Code != http.StatusOK {
		t.Errorf("the key on /api/mcp: status %d %s", rec.Code, rec.Body.String())
	}
	client.token, client.apiKey = "", created.Key
	client.expect(http.StatusOK, http.MethodGet, "/api/v1/profile", nil, nil)

	// Deleted on the API Keys tab, it stops working on the MCP endpoint at once
	user.session(client)
	client.expect(http.StatusNoContent, http.MethodDelete, fmt.Sprintf("/api/api-keys/%d", created.ID), nil, nil)
	rec := rawMCP(client, http.MethodPost, from(map[string]string{"X-API-Key": created.Key}), pingBody)
	expectJSONBody(t, "deleted key", rec, http.StatusUnauthorized, invalidAPIKey)
}

// Keys are created by the two routes that created them before this feature and by nothing else
func TestNoNewCodeCreatesAPIKeys(t *testing.T) {
	root := filepath.Join("..", "..")
	createKeyCall := regexp.MustCompile(`\.CreateKey\(`)
	insertKey := regexp.MustCompile(`(?i)INSERT\s+INTO\s+api_keys`)
	var callers, inserts []string

	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			source, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			relative, _ := filepath.Rel(root, path)
			relative = filepath.ToSlash(relative)
			if createKeyCall.Match(source) {
				callers = append(callers, relative)
			}
			if insertKey.Match(source) {
				inserts = append(inserts, relative)
			}
			// The MCP packages do not even see the API key service
			if strings.Contains(relative, "handlers/mcpserver/") && strings.Contains(string(source), "services/apikey") {
				t.Errorf("%s imports the API key service", relative)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	slices.Sort(callers)
	if want := []string{"internal/handlers/apikey/handler.go", "internal/services/skill/service.go"}; !slices.Equal(callers, want) {
		t.Errorf("CreateKey is called in %v, want exactly %v", callers, want)
	}
	if want := []string{"internal/repositories/queries.go"}; !slices.Equal(inserts, want) {
		t.Errorf("API keys are inserted in %v, want exactly %v", inserts, want)
	}
}

// --- No OAuth signal

func TestMCPServerDoesNotLookLikeAnOAuthServer(t *testing.T) {
	_, client, user, _ := newMCPUsers(t, discardLogger(), nil)
	client.token, client.apiKey = "", ""

	request := func(method, path string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = freshAddress()
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		rec := httptest.NewRecorder()
		client.handler.ServeHTTP(rec, req)
		return rec
	}
	index := request(http.MethodGet, "/", nil)
	if index.Code != http.StatusOK || !strings.Contains(index.Body.String(), `<div id="root">`) {
		t.Fatalf("GET /: status %d, want the frontend index page", index.Code)
	}

	// The discovery paths MCP clients probe, plus one no client is known to use: the whole prefix is covered
	discoveryPaths := []string{
		"/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/api/mcp",
		"/.well-known/oauth-authorization-server",
		"/.well-known/oauth-authorization-server/api/mcp",
		"/.well-known/openid-configuration",
		"/.well-known/openid-configuration/api/mcp",
		"/api/mcp/.well-known/openid-configuration",
		"/api/mcp/.well-known/oauth-protected-resource",
		"/.well-known/something-a-later-client-may-probe",
		"/.well-known/",
	}
	for _, path := range discoveryPaths {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodHead, http.MethodPut, http.MethodDelete} {
			// With and without credentials: nothing is there for anybody
			for _, headers := range []map[string]string{nil, {"X-API-Key": user.apiKey}, {"Authorization": "Bearer " + user.token}} {
				rec := request(method, path, headers)
				label := method + " " + path
				if rec.Code != http.StatusNotFound {
					t.Errorf("%s: status %d, want 404", label, rec.Code)
				}
				if rec.Body.String() == index.Body.String() || strings.Contains(rec.Body.String(), "<html") {
					t.Errorf("%s: the answer is a page of the frontend", label)
				}
				expectNoOAuthSignal(t, label, rec)
			}
		}
	}

	// Everything else outside /api keeps the frontend with its client-side routes
	for _, path := range []string{"/", "/register", "/login", "/reports", "/settings/ai", "/activate/some-token", "/well-known/x", "/.well-knownx"} {
		rec := request(http.MethodGet, path, nil)
		if rec.Code != http.StatusOK || rec.Body.String() != index.Body.String() {
			t.Errorf("GET %s: status %d, want the index page", path, rec.Code)
		}
	}

	// The endpoints an MCP client falls back to when it finds no OAuth metadata (dynamic client registration, the
	// token and the authorization endpoint at the root), and any other method but GET and HEAD on a path of the
	// frontend: a plain 404, never the index page with status 200
	for _, path := range []string{"/register", "/authorize", "/token", "/", "/login", "/reports", "/no/such/page"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			rec := request(method, path, nil)
			label := method + " " + path
			if rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != `{"message":"Not Found"}` {
				t.Errorf("%s: %d %.80s, want the router's 404", label, rec.Code, rec.Body.String())
			}
			expectNoOAuthSignal(t, label, rec)
		}
	}
	// GET and HEAD of the same paths are the frontend as before; /register is its registration page
	for _, path := range []string{"/register", "/authorize", "/token"} {
		if rec := request(http.MethodGet, path, nil); rec.Code != http.StatusOK || rec.Body.String() != index.Body.String() {
			t.Errorf("GET %s: status %d, want the index page", path, rec.Code)
		}
		head, get := request(http.MethodHead, path, nil), request(http.MethodGet, path, nil)
		if head.Code != http.StatusOK || head.Header().Get("Content-Type") != get.Header().Get("Content-Type") {
			t.Errorf("HEAD %s: status %d, Content-Type %q; want the headers of GET", path, head.Code, head.Header().Get("Content-Type"))
		}
	}
	// A file of the frontend: GET and HEAD serve it, another method does not
	asset := regexp.MustCompile(`/assets/[A-Za-z0-9._-]+`).FindString(index.Body.String())
	if asset == "" {
		t.Fatal("the index page references no asset")
	}
	if rec := request(http.MethodGet, asset, nil); rec.Code != http.StatusOK || rec.Body.Len() == 0 || rec.Body.String() == index.Body.String() {
		t.Errorf("GET %s: status %d, want the file", asset, rec.Code)
	}
	if rec := request(http.MethodHead, asset, nil); rec.Code != http.StatusOK {
		t.Errorf("HEAD %s: status %d, want 200", asset, rec.Code)
	}
	if rec := request(http.MethodPost, asset, nil); rec.Code != http.StatusNotFound {
		t.Errorf("POST %s: status %d, want 404", asset, rec.Code)
	}
	// /api keeps its own answers for every method
	if rec := request(http.MethodPost, "/api/auth/login", nil); rec.Code == http.StatusNotFound || rec.Code < 400 {
		t.Errorf("POST /api/auth/login without a body: status %d, want the error of the route", rec.Code)
	}

	// The endpoint itself: 401 without a challenge, for every way of being unauthenticated
	for name, headers := range map[string]map[string]string{
		"no key":        nil,
		"invalid key":   {"X-API-Key": "wrong"},
		"session token": {"Authorization": "Bearer " + user.token},
	} {
		for _, method := range []string{http.MethodPost, http.MethodGet} {
			rec := rawMCP(client, method, from(headers), initializeBody)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s: status %d, want 401", method, name, rec.Code)
			}
			expectNoOAuthSignal(t, method+" "+name, rec)
		}
	}
	// And authenticated: neither the handshake nor the tool list names an authorization server
	for _, body := range []string{initializeBody, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`} {
		rec := rawMCP(client, http.MethodPost, from(map[string]string{"X-API-Key": user.apiKey}), body)
		if rec.Code != http.StatusOK {
			t.Fatalf("authenticated request: status %d %s", rec.Code, rec.Body.String())
		}
		expectNoOAuthSignal(t, "authenticated answer", rec)
	}
}

// --- Rate limiting

// untilLimited repeats send until the first 429 and returns how many requests were served before it. The bucket
// refills with one request per second, so the count may exceed the burst by the seconds that passed.
func untilLimited(t *testing.T, label string, burst int, send func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	started := time.Now()
	for served := 0; served <= burst+30; served++ {
		rec := send()
		if rec.Code != http.StatusTooManyRequests {
			continue
		}
		if tolerance := int(time.Since(started).Seconds()) + 1; served < burst || served > burst+tolerance {
			t.Errorf("%s: limited after %d requests, want after the burst of %d", label, served, burst)
		}
		expectJSONBody(t, label, rec, http.StatusTooManyRequests, tooManyRequests)
		return rec
	}
	t.Fatalf("%s: never limited", label)
	return nil
}

// stillLimited reports whether a bucket that was just emptied refuses a request. The bucket gets one request back
// every second, so on a slow machine the first attempt may be served with it; the next one is then refused again.
func stillLimited(send func() *httptest.ResponseRecorder) (limited bool, last int) {
	for range 4 {
		rec := send()
		if last = rec.Code; last == http.StatusTooManyRequests {
			return true, last
		}
	}
	return false, last
}

func TestMCPRateLimitIsPerUser(t *testing.T) {
	logs := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	_, client, userA, userB := newMCPUsers(t, logger, nil)
	userAID := userIDByEmail(t, client, "mcp-a@example.com")

	// A second key of user A
	userA.session(client)
	var second struct {
		Key string `json:"key"`
	}
	client.expect(http.StatusCreated, http.MethodPost, "/api/api-keys", map[string]any{"name": "second"}, &second)

	ping := func(headers map[string]string) *httptest.ResponseRecorder {
		return rawMCP(client, http.MethodPost, headers, pingBody)
	}
	asA := map[string]string{"X-API-Key": userA.apiKey}

	// All requests come from one client address, like every user of a claude.ai connector
	untilLimited(t, "user A", apiMCPRateBurst, func() *httptest.ResponseRecorder { return ping(asA) })

	// User B from the same address is served at that moment
	if rec := ping(map[string]string{"X-API-Key": userB.apiKey}); rec.Code != http.StatusOK {
		t.Errorf("user B from the address of the limited user A: status %d, want 200", rec.Code)
	}
	// The bucket belongs to the user: another key of A, another header and another address do not help
	for name, headers := range map[string]map[string]string{
		"second key of A":         {"X-API-Key": second.Key},
		"A as Bearer":             {"Authorization": "Bearer " + userA.apiKey},
		"A from another address":  {"X-API-Key": userA.apiKey, "RemoteAddr": mcpOtherClientIP + ":999"},
		"A's second key, far off": {"X-API-Key": second.Key, "RemoteAddr": freshAddress()},
	} {
		if limited, status := stillLimited(func() *httptest.ResponseRecorder { return ping(headers) }); !limited {
			t.Errorf("%s: status %d, want 429: the limit is per user", name, status)
		}
	}

	// Neither bucket of the MCP endpoint is the bucket of /api/v1
	userA.key(client)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/profile", nil)
	req.RemoteAddr = mcpTestClientIP + ":1234"
	req.Header.Set("X-API-Key", userA.apiKey)
	rec := httptest.NewRecorder()
	client.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("/api/v1 of the user limited on /api/mcp, same address: status %d, want 200", rec.Code)
	}

	// Denied requests are logged at warn level with the limiter and the user, never with a key
	output := logs.String()
	want := fmt.Sprintf(`level=WARN msg="Rate limit exceeded" limiter=api-mcp user_id=%d`, userAID)
	if !strings.Contains(output, want) {
		t.Errorf("the log has no line %q", want)
	}
	for _, key := range []string{userA.apiKey, userB.apiKey, second.Key} {
		if strings.Contains(output, key) {
			t.Error("the log contains an API key")
		}
	}
}

func TestMCPFailedAuthenticationIsLimitedPerAddress(t *testing.T) {
	logs := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	_, client, userA, _ := newMCPUsers(t, logger, nil)

	const guess = "1111111111111111111111111111111111111111111111111111111111111111"
	send := func(headers map[string]string) *httptest.ResponseRecorder {
		return rawMCP(client, http.MethodPost, headers, pingBody)
	}
	valid := map[string]string{"X-API-Key": userA.apiKey}

	// Valid requests from the address first: they must not use up the bucket of the failed ones
	for range 5 {
		if rec := send(valid); rec.Code != http.StatusOK {
			t.Fatalf("valid key: status %d", rec.Code)
		}
	}

	limited := untilLimited(t, "invalid keys", apiMCPAuthRateBurst, func() *httptest.ResponseRecorder {
		rec := send(map[string]string{"X-API-Key": guess})
		if rec.Code == http.StatusUnauthorized {
			expectNoOAuthSignal(t, "invalid key", rec)
		}
		return rec
	})
	expectNoOAuthSignal(t, "limited invalid key", limited)

	// A request without any key from that address is limited by the same bucket, on every method
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		if limited, status := stillLimited(func() *httptest.ResponseRecorder { return rawMCP(client, method, nil, pingBody) }); !limited {
			t.Errorf("%s without a key from the limited address: status %d, want 429", method, status)
		}
	}
	// A valid key from the same address is served at that moment: nobody can lock the real users out
	if rec := send(valid); rec.Code != http.StatusOK {
		t.Errorf("valid key from the address limited for failed checks: status %d, want 200", rec.Code)
	}
	// Another address has its own bucket
	if rec := send(from(map[string]string{"X-API-Key": guess})); rec.Code != http.StatusUnauthorized {
		t.Errorf("invalid key from another address: status %d, want 401", rec.Code)
	}
	// /api/v1 from the limited address still answers (401 for the wrong key, not 429)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/profile", nil)
	req.RemoteAddr = mcpTestClientIP + ":1234"
	req.Header.Set("X-API-Key", guess)
	rec := httptest.NewRecorder()
	client.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("/api/v1 from the address limited on /api/mcp: status %d, want 401", rec.Code)
	}

	output := logs.String()
	if want := `level=WARN msg="Rate limit exceeded" limiter=api-mcp-auth remote_ip=` + mcpTestClientIP; !strings.Contains(output, want) {
		t.Errorf("the log has no line %q", want)
	}
	if strings.Contains(output, "limiter=api-mcp user_id") {
		t.Error("a request with a valid key was limited")
	}
	for _, key := range []string{userA.apiKey, guess} {
		if strings.Contains(output, key) {
			t.Error("the log contains a key that was sent")
		}
	}
}

// The reverse: a burst on /api/v1 does not use up either bucket of the MCP endpoint
func TestV1RateLimitDoesNotLimitMCP(t *testing.T) {
	_, client, userA, _ := newMCPUsers(t, discardLogger(), nil)

	untilLimited(t, "/api/v1", apiV1RateBurst, func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/profile", nil)
		req.RemoteAddr = mcpTestClientIP + ":1234"
		req.Header.Set("X-API-Key", userA.apiKey)
		rec := httptest.NewRecorder()
		client.handler.ServeHTTP(rec, req)
		return rec
	})

	if rec := rawMCP(client, http.MethodPost, map[string]string{"X-API-Key": userA.apiKey}, pingBody); rec.Code != http.StatusOK {
		t.Errorf("valid key on /api/mcp after the /api/v1 burst: status %d, want 200", rec.Code)
	}
	if rec := rawMCP(client, http.MethodPost, map[string]string{"X-API-Key": "wrong"}, pingBody); rec.Code != http.StatusUnauthorized {
		t.Errorf("invalid key on /api/mcp after the /api/v1 burst: status %d, want 401", rec.Code)
	}
}

// A JSON-RPC batch carries many calls in one counted request: refused, and none of its calls runs
func TestMCPBatchIsRefused(t *testing.T) {
	_, client, user, _ := newMCPUsers(t, discardLogger(), nil)
	withKey := map[string]string{"X-API-Key": user.apiKey}

	const call = `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"add_weight","arguments":{"weight":80,"date":"2026-03-0%d"}}}`
	batch := "[" + fmt.Sprintf(call, 1, 1) + ",\n" + fmt.Sprintf(call, 2, 2) + "]"
	for name, headers := range map[string]map[string]string{
		"without a protocol version": withKey,
		"old protocol revision":      {"X-API-Key": user.apiKey, "Mcp-Protocol-Version": "2025-03-26"},
		"current protocol revision":  {"X-API-Key": user.apiKey, "Mcp-Protocol-Version": "2026-07-28"},
	} {
		for _, body := range []string{batch, "  \n" + batch} {
			rec := rawMCP(client, http.MethodPost, headers, body)
			expectJSONBody(t, "batch "+name, rec, http.StatusBadRequest, `{"message":"JSON-RPC batches are not supported"}`)
		}
	}
	user.key(client)
	if stored := weights(t, client, "/api/v1/weight"); len(stored) != 0 {
		t.Errorf("a refused batch stored %d weigh-ins", len(stored))
	}
	// Without a key a batch is a failed authentication like any request, not a 400
	if rec := rawMCP(client, http.MethodPost, from(nil), batch); rec.Code != http.StatusUnauthorized {
		t.Errorf("batch without a key: status %d, want 401", rec.Code)
	}

	// The single call is served
	rec := rawMCP(client, http.MethodPost, map[string]string{"X-API-Key": user.apiKey, "Mcp-Protocol-Version": "2025-06-18"}, fmt.Sprintf(call, 3, 3))
	if stored := weights(t, client, "/api/v1/weight"); rec.Code != http.StatusOK || len(stored) != 1 {
		t.Errorf("a single call: status %d, %d weigh-ins stored, want 200 and one", rec.Code, len(stored))
	}
}

// A body above the limit of the HTTP server (1 MB) is refused with 413 and reaches no tool, whether the client
// declares its length or sends it in chunks
func TestMCPOversizedBodyIsRefused(t *testing.T) {
	_, client, user, _ := newMCPUsers(t, discardLogger(), nil)

	padding := strings.Repeat("x", int(maxRequestBodySize))
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"add_weight","arguments":{"weight":80,"date":"2026-03-01"},"pad":"` + padding + `"}}`
	send := func(chunked bool, headers map[string]string, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, mcpPath, strings.NewReader(payload))
		req.RemoteAddr = freshAddress()
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		if chunked {
			// No declared length: the limit can only be found while reading
			req.ContentLength = -1
			req.TransferEncoding = []string{"chunked"}
		}
		rec := httptest.NewRecorder()
		client.handler.ServeHTTP(rec, req)
		return rec
	}
	withKey := map[string]string{"X-API-Key": user.apiKey, "Mcp-Protocol-Version": "2025-06-18"}

	for name, chunked := range map[string]bool{"declared length": false, "chunked": true} {
		rec := send(chunked, withKey, body)
		if rec.Code != http.StatusRequestEntityTooLarge || strings.Contains(rec.Body.String(), "jsonrpc") {
			t.Errorf("oversized body, %s: %d %.120s, want 413", name, rec.Code, rec.Body.String())
		}
		// An oversized batch is refused for its size as well, not run
		if rec := send(chunked, withKey, "["+body+"]"); rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("oversized batch, %s: status %d, want 413", name, rec.Code)
		}
	}
	user.key(client)
	if stored := weights(t, client, "/api/v1/weight"); len(stored) != 0 {
		t.Errorf("an oversized request stored %d weigh-ins", len(stored))
	}

	// The same call inside the limit is served, in both forms
	small := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"add_weight","arguments":{"weight":80,"date":"2026-03-01"}}}`
	for name, chunked := range map[string]bool{"declared length": false, "chunked": true} {
		if rec := send(chunked, withKey, small); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result"`) {
			t.Errorf("a small body, %s: %d %.120s, want the result", name, rec.Code, rec.Body.String())
		}
	}
	if stored := weights(t, client, "/api/v1/weight"); len(stored) != 2 {
		t.Errorf("%d weigh-ins stored by the two small requests, want 2", len(stored))
	}
}

// When the MCP server cannot be built at startup the rest of the application runs and the endpoint says so
func TestMCPUnavailableWhenTheServerCannotBeBuilt(t *testing.T) {
	logs := &syncBuffer{}
	original := newMCPHandler
	newMCPHandler = func(mcpserver.Services, mcpserver.Options, *slog.Logger) (*mcpserver.Handler, error) {
		return nil, errors.New("render the skill: broken template")
	}
	t.Cleanup(func() { newMCPHandler = original })

	_, client, user, _ := newMCPUsers(t, slog.New(slog.NewTextHandler(logs, nil)), nil)
	if !strings.Contains(logs.String(), `level=ERROR msg="MCP server cannot be built, /api/mcp is unavailable" error="render the skill: broken template"`) {
		t.Errorf("the failure was not logged: %s", logs.String())
	}

	// After the key check: 503 with a key, 401 without one
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		rec := rawMCP(client, method, from(map[string]string{"X-API-Key": user.apiKey}), pingBody)
		expectJSONBody(t, method+" with a key", rec, http.StatusServiceUnavailable, `{"message":"MCP server is unavailable"}`)
		rec = rawMCP(client, method, from(nil), pingBody)
		expectJSONBody(t, method+" without a key", rec, http.StatusUnauthorized, apiKeyRequired)
		expectNoOAuthSignal(t, method+" without a key", rec)
	}
	// The website, /api/v1 and the setup route do not depend on it
	user.key(client)
	client.expect(http.StatusOK, http.MethodGet, "/api/v1/profile", nil, nil)
	user.session(client)
	client.expect(http.StatusOK, http.MethodGet, "/api/mcp-setup", nil, nil)
	client.token, client.apiKey = "", ""
	if rec := client.do(http.MethodGet, "/", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `<div id="root">`) {
		t.Errorf("GET /: status %d, want the frontend", rec.Code)
	}
}

// --- Keys and internal errors stay out of logs and answers

func TestMCPKeysAndInternalErrorsDoNotLeak(t *testing.T) {
	logs := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	env, client, user, _ := newMCPUsers(t, logger, nil)
	userID := userIDByEmail(t, client, "mcp-a@example.com")

	// weighIn is a weigh-in of the user, for the edit that must fail below
	var weighIn struct {
		ID int `json:"id"`
	}
	// Both header forms, through the SDK client and raw, with a full round of requests
	for _, headers := range []map[string]string{{"X-API-Key": user.apiKey}, {"Authorization": "Bearer " + user.apiKey}} {
		session, err := env.connectWith(headers, true)
		if err != nil {
			t.Fatalf("connect with %v failed: %v", slices.Collect(func(yield func(string) bool) {
				for name := range headers {
					if !yield(name) {
						return
					}
				}
			}), err)
		}
		session.ok("list_ingredients", nil, nil)
		session.ok("add_weight", map[string]any{"weight": 80, "date": "2026-03-01"}, &weighIn)
		session.fails("add_weight", map[string]any{"weight": 9000, "date": "2026-03-01"}, "weight")
		if _, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: mcpSkillURI}); err != nil {
			t.Fatal(err)
		}
		tools, err := session.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		// Nothing a client receives contains the key
		encoded, _ := json.Marshal([]any{tools, session.InitializeResult()})
		if strings.Contains(string(encoded), user.apiKey) {
			t.Error("the tool list or the initialize result contains the key")
		}
	}
	const guess = "2222222222222222222222222222222222222222222222222222222222222222"
	rawMCP(client, http.MethodPost, from(map[string]string{"X-API-Key": guess}), pingBody)
	rawMCP(client, http.MethodPost, from(map[string]string{"Authorization": "Bearer " + guess}), pingBody)

	// An internal failure: the table of the weigh-ins is gone
	session := env.connect(user.apiKey)
	if _, err := client.db.Exec("ALTER TABLE weight_history RENAME TO weight_history_gone"); err != nil {
		t.Fatal(err)
	}
	for tool, arguments := range map[string]map[string]any{
		"list_weights": {"all": true},
		"add_weight":   {"weight": 80, "date": "2026-03-02"},
		// A failing edit of an existing weigh-in is a failure, not "Weight entry not found"
		"edit_weight": {"id": weighIn.ID, "weight": 81, "date": "2026-03-02"},
		"get_metrics": nil,
	} {
		text := session.fails(tool, arguments)
		if tool == "edit_weight" && text != "Failed to update weight entry" {
			t.Errorf("edit_weight with a failing database = %q, want the generic failure of the route", text)
		}
		for _, internal := range []string{"weight_history", "no such table", "SQL", "sql", "sqlite"} {
			if strings.Contains(text, internal) {
				t.Errorf("%s: the error %q exposes %q", tool, text, internal)
			}
		}
		if !strings.HasPrefix(text, "Failed to ") {
			t.Errorf("%s: error = %q, want the generic message of the route", tool, text)
		}
	}
	// The other tools keep working: the process and the server survived
	session.ok("list_ingredients", nil, nil)

	output := logs.String()
	for _, part := range []string{`msg="MCP tool failed"`, "tool=list_weights", "no such table", fmt.Sprintf("user_id=%d", userID)} {
		if !strings.Contains(output, part) {
			t.Errorf("the log does not contain %q", part)
		}
	}
	for name, key := range map[string]string{"the API key": user.apiKey, "a rejected key": guess} {
		if strings.Contains(output, key) {
			t.Errorf("the log contains %s", name)
		}
	}
	if strings.Count(output, "\n") < 20 {
		t.Fatalf("the log has only %d lines: the debug level was not captured", strings.Count(output, "\n"))
	}
}

// --- Setup information for the Settings → AI block

func TestMCPSetupRoute(t *testing.T) {
	for _, tt := range []struct {
		environment, appURL string
		want                string
	}{
		{"production", "https://kcal.peskov.info",
			`{"url":"https://kcal.peskov.info/api/mcp","connector_name":"Kkal Tracker","server_name":"kkal-tracker"}`},
		{"development", "https://dev-kcal.peskov.info",
			`{"url":"https://dev-kcal.peskov.info/api/mcp","connector_name":"Kkal Tracker DEV","server_name":"kkal-tracker-dev"}`},
	} {
		t.Run(tt.environment, func(t *testing.T) {
			_, client, user, _ := newMCPUsers(t, discardLogger(), func(cfg *config.Config) {
				cfg.Environment, cfg.AppURL = tt.environment, tt.appURL
			})

			user.session(client)
			keysBefore := listAPIKeys(t, client)
			// More calls than the skill-download limiter allows: the route is not behind it
			for range skillDownloadRateBurst + 5 {
				rec := client.expect(http.StatusOK, http.MethodGet, "/api/mcp-setup", nil, nil)
				if got := strings.TrimSpace(rec.Body.String()); got != tt.want {
					t.Fatalf("setup = %s, want %s", got, tt.want)
				}
			}
			// Read-only: no key was created, changed or returned
			if keysAfter := listAPIKeys(t, client); !slices.Equal(keysBefore, keysAfter) {
				t.Errorf("API keys changed from %+v to %+v", keysBefore, keysAfter)
			}

			// GET only
			for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
				if rec := client.do(method, "/api/mcp-setup", map[string]any{"name": "x"}); rec.Code < 400 || rec.Code == http.StatusUnauthorized {
					t.Errorf("%s /api/mcp-setup: status %d, want a method or not-found error", method, rec.Code)
				}
			}
			if keysAfter := listAPIKeys(t, client); !slices.Equal(keysBefore, keysAfter) {
				t.Errorf("API keys changed after non-GET requests")
			}

			// A session is required; an API key is not one
			client.token, client.apiKey = "", ""
			client.expect(http.StatusUnauthorized, http.MethodGet, "/api/mcp-setup", nil, nil)
			user.key(client)
			client.expect(http.StatusUnauthorized, http.MethodGet, "/api/mcp-setup", nil, nil)
		})
	}
}
