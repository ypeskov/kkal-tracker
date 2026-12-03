package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"ypeskov/kkal-tracker/internal/models"
	calorieservice "ypeskov/kkal-tracker/internal/services/calorie"
	ingredientservice "ypeskov/kkal-tracker/internal/services/ingredient"
	metricsservice "ypeskov/kkal-tracker/internal/services/metrics"
	profileservice "ypeskov/kkal-tracker/internal/services/profile"
	reportsservice "ypeskov/kkal-tracker/internal/services/reports"
	totalsservice "ypeskov/kkal-tracker/internal/services/totals"
	weightservice "ypeskov/kkal-tracker/internal/services/weight"
	"ypeskov/kkal-tracker/internal/skill"

	"github.com/labstack/echo/v5"
	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testUserID = 7

// syncBuffer is a log sink that is safe to read while the server writes
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// fakes are the services behind the tools. Each embeds its interface, so a method a test does not expect panics
// with a nil dereference; calls counts the methods that write.
type fakes struct {
	mu    sync.Mutex
	calls []string

	ingredients []*models.UserIngredientUsage
	entries     []*models.CalorieEntry
	weights     []*models.WeightHistory
	report      *reportsservice.ReportDataResponse
	// err, when set, is what every read answers
	err error
	// explode makes the ingredient list panic
	explode bool
}

func (f *fakes) wrote(method string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method)
}

func (f *fakes) writes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

type fakeIngredients struct {
	ingredientservice.Servicer
	f *fakes
}

func (s fakeIngredients) GetIngredientsWithUsage(userID int) ([]*models.UserIngredientUsage, error) {
	if s.f.explode {
		panic("boom: secret internal state")
	}
	return s.f.ingredients, s.f.err
}

type fakeCalories struct {
	calorieservice.Servicer
	f *fakes
}

func (s fakeCalories) GetEntriesByDateRange(userID int, from, to string) ([]*models.CalorieEntry, error) {
	return s.f.entries, s.f.err
}

func (s fakeCalories) CreateMeal(*calorieservice.CreateMealRequest) (*calorieservice.CreateMealResult, error) {
	s.f.wrote("CreateMeal")
	return nil, errors.New("SQL logic error: database is locked (5)")
}

type fakeWeights struct {
	weightservice.Servicer
	f *fakes
}

func (s fakeWeights) GetWeightHistory(userID int) ([]*models.WeightHistory, error) {
	return s.f.weights, s.f.err
}

func (s fakeWeights) GetWeightHistoryByDateRange(userID int, from, to string) ([]*models.WeightHistory, error) {
	return s.f.weights, s.f.err
}

func (s fakeWeights) CreateWeightEntry(int, float64, *time.Time) (*models.WeightHistory, error) {
	s.f.wrote("CreateWeightEntry")
	return &models.WeightHistory{ID: 1}, nil
}

func (s fakeWeights) UpdateWeightEntry(int, int, float64, *time.Time) (*models.WeightHistory, error) {
	s.f.wrote("UpdateWeightEntry")
	return &models.WeightHistory{ID: 1}, nil
}

type fakeReports struct {
	reportsservice.Servicer
	f *fakes
}

func (s fakeReports) GetAggregatedMetrics(userID int, from, to string) (*reportsservice.ReportDataResponse, error) {
	return s.f.report, s.f.err
}

type fakeProfile struct {
	profileservice.Servicer
	f *fakes
}

func (s fakeProfile) SetWeightGoal(int, *profileservice.WeightGoalRequest) error {
	s.f.wrote("SetWeightGoal")
	return nil
}

func (s fakeProfile) GetWeightGoalProgress(int) (*profileservice.WeightGoalResponse, error) {
	return nil, profileservice.ErrGoalNotSet
}

type fakeMetrics struct {
	metricsservice.Servicer
}

func (f *fakes) services() Services {
	calories := fakeCalories{f: f}
	return Services{
		Calories:    calories,
		Ingredients: fakeIngredients{f: f},
		Weights:     fakeWeights{f: f},
		Profile:     fakeProfile{f: f},
		Metrics:     fakeMetrics{},
		Reports:     fakeReports{f: f},
		Totals:      totalsservice.New(calories, slog.New(slog.DiscardHandler)),
	}
}

// testServer is the handler behind an HTTP listener, the way the application mounts it: an Echo route whose
// middleware sets the user of the key
type testServer struct {
	t       *testing.T
	handler *Handler
	url     string
	logs    *syncBuffer
	// userID is what the middleware sets; 0 sets nothing
	userID int
}

func newTestServer(t *testing.T, f *fakes, options Options) *testServer {
	t.Helper()
	logs := &syncBuffer{}
	handler, err := New(f.services(), options, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	server := &testServer{t: t, handler: handler, logs: logs, userID: testUserID}
	e := echo.New()
	e.Any("/api/mcp", handler.Serve, func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if server.userID != 0 {
				c.Set("user_id", server.userID)
			}
			return next(c)
		}
	})
	listener := httptest.NewServer(e)
	t.Cleanup(listener.Close)
	server.url = listener.URL + "/api/mcp"
	return server
}

func (s *testServer) connect(withSkills bool) *mcp.ClientSession {
	s.t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "unit-test-client", Version: "1.0.0"}, nil)
	if withSkills {
		if err := skills.AddMethods(client); err != nil {
			s.t.Fatal(err)
		}
	}
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: s.url, DisableStandaloneSSE: true}, nil)
	if err != nil {
		s.t.Fatalf("connect: %v", err)
	}
	s.t.Cleanup(func() { session.Close() })
	return session
}

// call returns the text of a tool result and whether it is a tool error
func callTool(t *testing.T, session *mcp.ClientSession, tool string, arguments map[string]any) (string, bool) {
	t.Helper()
	if arguments == nil {
		arguments = map[string]any{}
	}
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", tool, err)
	}
	if len(result.Content) != 1 || result.StructuredContent != nil {
		t.Fatalf("%s: %d content blocks, structured content %v; want one text block only", tool, len(result.Content), result.StructuredContent)
	}
	return result.Content[0].(*mcp.TextContent).Text, result.IsError
}

// post sends one raw request to the endpoint
func (s *testServer) post(body string, headers map[string]string) (*http.Response, string) {
	s.t.Helper()
	request, err := http.NewRequest(http.MethodPost, s.url, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := (&http.Client{Timeout: 5 * time.Second}).Do(request)
	if err != nil {
		s.t.Fatalf("POST %s: %v", body, err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		s.t.Fatalf("POST %s: reading the answer: %v", body, err)
	}
	return response, string(answer)
}

// --- B0: what the pinned SDK version does in the configured mode

// The stateless Streamable HTTP mode negotiates the protocol revision that Claude Code requires for skills
func TestStatelessModeNegotiatesTheSkillsProtocolRevision(t *testing.T) {
	const wantRevision = "2026-07-28"
	if latest := mcp.SupportedProtocolVersions()[0]; latest != wantRevision {
		t.Fatalf("the latest protocol revision of the SDK is %q, want %q", latest, wantRevision)
	}

	server := newTestServer(t, &fakes{}, Options{})
	session := server.connect(true)
	if got := session.InitializeResult().ProtocolVersion; got != wantRevision {
		t.Fatalf("negotiated protocol revision = %q, want %q", got, wantRevision)
	}
	if text, isError := callTool(t, session, "get_goal", nil); isError || text != noGoalSet {
		t.Errorf("get_goal = %q (error %v), want %q", text, isError, noGoalSet)
	}
}

// A client of an earlier revision (the initialize handshake) is served by the same stateless endpoint, every request
// on its own: no session ID is issued and none is needed
func TestStatelessModeServesTheInitializeHandshake(t *testing.T) {
	server := newTestServer(t, &fakes{}, Options{})

	response, body := server.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18",`+
		`"capabilities":{},"clientInfo":{"name":"raw","version":"1"}}}`, nil)
	if response.StatusCode != http.StatusOK || !strings.Contains(body, `"protocolVersion":"2025-06-18"`) ||
		!strings.Contains(body, `"io.modelcontextprotocol/skills"`) {
		t.Fatalf("initialize: status %d, body %s", response.StatusCode, body)
	}
	if id := response.Header.Get("Mcp-Session-Id"); id != "" {
		t.Errorf("a session ID %q was issued in stateless mode", id)
	}

	legacy := map[string]string{"Mcp-Protocol-Version": "2025-06-18"}
	if response, _ := server.post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, legacy); response.StatusCode != http.StatusAccepted {
		t.Errorf("notifications/initialized: status %d, want 202", response.StatusCode)
	}
	// A following request needs nothing from the handshake; a session ID a client makes up selects nothing
	legacy["Mcp-Session-Id"] = "someone-elses-session"
	response, body = server.post(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_goal","arguments":{}}}`, legacy)
	if response.StatusCode != http.StatusOK || !strings.Contains(body, noGoalSet) {
		t.Errorf("tools/call: status %d, body %s", response.StatusCode, body)
	}
	// One JSON answer, no event stream that could stay open
	if contentType := response.Header.Get("Content-Type"); contentType != "application/json" {
		t.Errorf("tools/call Content-Type = %q, want application/json", contentType)
	}
}

func TestOnlyPostIsServed(t *testing.T) {
	server := newTestServer(t, &fakes{}, Options{})
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut} {
		request, _ := http.NewRequest(method, server.url, nil)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s: status %d, want 405", method, response.StatusCode)
		}
	}
}

// subscriptions/listen is the one request whose answer is a stream that stays open: it is refused at once
func TestNoResponseStreamStaysOpen(t *testing.T) {
	server := newTestServer(t, &fakes{}, Options{})
	started := time.Now()
	response, body := server.post(`{"jsonrpc":"2.0","id":4,"method":"subscriptions/listen","params":{"notifications":{"toolsListChanged":true},`+
		`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`,
		map[string]string{"Mcp-Protocol-Version": "2026-07-28", "Mcp-Method": "subscriptions/listen"})
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Errorf("the request stayed open for %v", elapsed)
	}
	if !strings.Contains(body, "subscriptions are not supported") {
		t.Errorf("subscriptions/listen: status %d, body %s; want the refusal", response.StatusCode, body)
	}

	// Nothing subscribable is advertised either
	session := server.connect(false)
	capabilities := session.InitializeResult().Capabilities
	if capabilities.Tools == nil || capabilities.Tools.ListChanged || capabilities.Resources == nil ||
		capabilities.Resources.Subscribe || capabilities.Resources.ListChanged || capabilities.Logging != nil ||
		capabilities.Prompts != nil {
		t.Errorf("capabilities = %+v, want tools and resources without notifications and nothing else", capabilities)
	}
}

func TestRequestBodyLimit(t *testing.T) {
	server := newTestServer(t, &fakes{}, Options{MaxRequestBodyBytes: 2048})
	response, _ := server.post(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"`+strings.Repeat("x", 4096)+`"}}`, nil)
	if response.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a body above the limit: status %d, want 413", response.StatusCode)
	}
}

// --- The key never travels past the adapter

func TestKeyHeadersAreNotForwardedToTheSDK(t *testing.T) {
	server := newTestServer(t, &fakes{}, Options{})
	var seen http.Header
	var userID any
	server.handler.http = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		userID = r.Context().Value(userIDKey{})
	})

	server.post(pingRequest, map[string]string{
		"X-API-Key": "the-raw-key", "Authorization": "Bearer the-raw-key", "Cookie": "session=1", "X-Other": "kept",
	})
	if seen == nil {
		t.Fatal("the request did not reach the MCP handler")
	}
	for _, name := range []string{"X-API-Key", "Authorization", "Cookie"} {
		if seen.Get(name) != "" {
			t.Errorf("the header %s was forwarded to the SDK", name)
		}
	}
	if seen.Get("X-Other") != "kept" || userID != testUserID {
		t.Errorf("other headers or the user were lost: X-Other %q, user %v", seen.Get("X-Other"), userID)
	}
}

const pingRequest = `{"jsonrpc":"2.0","id":1,"method":"ping"}`

// The DNS rebinding protection: over a loopback connection only localhost and the public host are accepted as Host
func TestHostHeaderOverLoopback(t *testing.T) {
	server := newTestServer(t, &fakes{}, Options{PublicURL: "https://dev-kcal.example.test"})

	send := func(host string) int {
		t.Helper()
		request, err := http.NewRequest(http.MethodPost, server.url, strings.NewReader(pingRequest))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		if host != "" {
			request.Host = host
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}

	// The listener of the test is on 127.0.0.1, like the application behind a reverse proxy on the same machine
	for host, want := range map[string]int{
		"":                           http.StatusOK, // the address of the listener itself
		"localhost":                  http.StatusOK,
		"localhost:8081":             http.StatusOK,
		"[::1]:8081":                 http.StatusOK,
		"dev-kcal.example.test":      http.StatusOK, // what the proxy passes on
		"DEV-KCAL.example.test:443":  http.StatusOK,
		"evil.example.test":          http.StatusForbidden,
		"dev-kcal.example.test.evil": http.StatusForbidden,
		"127.0.0.1.evil.test":        http.StatusForbidden,
	} {
		if got := send(host); got != want {
			t.Errorf("Host %q over loopback: status %d, want %d", host, got, want)
		}
	}
	if logs := server.logs.String(); !strings.Contains(logs, `level=WARN msg="MCP request with an unexpected Host header over loopback"`) ||
		!strings.Contains(logs, "host=evil.example.test") {
		t.Error("the refused Host was not logged")
	}

	// Without a known public host only localhost passes
	strict := newTestServer(t, &fakes{}, Options{})
	server = strict
	if got := send("dev-kcal.example.test"); got != http.StatusForbidden {
		t.Errorf("an unknown Host without a public URL: status %d, want 403", got)
	}
	if got := send(""); got != http.StatusOK {
		t.Errorf("the listener address: status %d, want 200", got)
	}

	// A connection that is not loopback is not restricted: there the Host is the proxy's or the client's business
	request := httptest.NewRequest(http.MethodPost, "/api/mcp", nil)
	request.Host = "anything.example.test"
	if !strict.handler.hostAllowed(request) {
		t.Error("a request without a loopback connection was refused")
	}
}

// A JSON-RPC batch would run many calls inside one counted request: it is refused before the SDK sees it
func TestBatchIsRefused(t *testing.T) {
	f := &fakes{ingredients: manyIngredients(3)}
	server := newTestServer(t, f, Options{})

	call := `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"add_weight","arguments":{"weight":80,"date":"2026-03-01"}}}`
	batch := "[" + fmt.Sprintf(call, 1) + "," + fmt.Sprintf(call, 2) + "]"
	for name, body := range map[string]string{
		"a batch":                       batch,
		"a batch after whitespace":      " \n\t\r" + batch,
		"a batch of one":                "[" + fmt.Sprintf(call, 1) + "]",
		"an empty batch":                "[]",
		"a batch of the old protocol":   batch,
		"something that starts like it": "[not json",
	} {
		headers := map[string]string{}
		if name == "a batch of the old protocol" {
			headers["Mcp-Protocol-Version"] = "2025-03-26"
		}
		response, answer := server.post(body, headers)
		if response.StatusCode != http.StatusBadRequest || strings.TrimSpace(answer) != `{"message":"JSON-RPC batches are not supported"}` {
			t.Errorf("%s: %d %s, want the 400 of the batch refusal", name, response.StatusCode, answer)
		}
	}
	if writes := f.writes(); len(writes) != 0 {
		t.Errorf("a batch reached the services: %v", writes)
	}

	// A single message still passes, also with whitespace in front of it
	response, answer := server.post("\n  "+fmt.Sprintf(call, 3), map[string]string{"Mcp-Protocol-Version": "2025-06-18"})
	if response.StatusCode != http.StatusOK || !slices.Equal(f.writes(), []string{"CreateWeightEntry"}) {
		t.Errorf("a single call: %d %s, writes %v", response.StatusCode, answer, f.writes())
	}
}

// A client may fill the optional arguments it does not use with null: every optional argument accepts it
func TestOptionalArgumentsAcceptNull(t *testing.T) {
	f := &fakes{ingredients: manyIngredients(3), report: manyReportDays(2)}
	server := newTestServer(t, f, Options{})
	session := server.connect(false)

	for tool, arguments := range map[string]map[string]any{
		"list_ingredients": {"offset": nil},
		"list_entries":     {"from": nil, "to": nil},
		"list_weights":     {"from": nil, "to": nil, "all": nil},
		"get_report":       {"from": nil, "to": nil},
		"get_totals":       {"day": "2026-03-01", "meal_entry_ids": nil, "expect_meal_kcal": nil, "expect_day_kcal": nil},
	} {
		if text, isError := callTool(t, session, tool, arguments); isError {
			t.Errorf("%s with null optionals: %s", tool, text)
		}
	}
	// set_goal: null is "not sent", so the deadline is still required one way or the other
	text, isError := callTool(t, session, "set_goal", map[string]any{"target_weight": 75, "target_date": nil, "no_target_date": nil, "start_date": nil})
	if !isError || !strings.Contains(text, "exactly one of target_date") || len(f.writes()) != 0 {
		t.Errorf("set_goal with null deadlines = %q (error %v), writes %v", text, isError, f.writes())
	}
	if text, isError := callTool(t, session, "set_goal", map[string]any{"target_weight": 75, "target_date": nil, "no_target_date": true}); isError && !strings.Contains(text, "No weight goal") {
		t.Errorf("set_goal with no_target_date = %q", text)
	}
	// add_meal: the nulls pass the schema and the meal reaches the service (the fake fails it)
	text, isError = callTool(t, session, "add_meal", map[string]any{"meal_datetime": nil, "items": []map[string]any{
		{"ingredient_id": 1, "new_ingredient": nil, "one_off": nil, "weight": 100, "kcal_per_100g": nil, "fiber": nil}}})
	if !isError || text != failedToSaveFood {
		t.Errorf("add_meal with null optionals = %q (error %v), want it to reach the service", text, isError)
	}
}

// More meal entry IDs than a meal can have are refused with a readable error, before anything is read
func TestGetTotalsRefusesTooManyMealIDs(t *testing.T) {
	server := newTestServer(t, &fakes{}, Options{})
	session := server.connect(false)

	ids := make([]int, totalsservice.MaxMealEntryIDs+1)
	for i := range ids {
		ids[i] = i + 1
	}
	text, isError := callTool(t, session, "get_totals", map[string]any{"day": "2026-03-01", "meal_entry_ids": ids})
	if !isError || text != "meal_entry_ids must contain at most 200 IDs" {
		t.Errorf("get_totals with %d IDs = %q (error %v)", len(ids), text, isError)
	}
	if text, isError := callTool(t, session, "get_totals", map[string]any{"day": "2026-03-01", "meal_entry_ids": ids[:totalsservice.MaxMealEntryIDs]}); isError {
		t.Errorf("get_totals with the allowed number of IDs: %s", text)
	}
	descriptions := make(map[string]string)
	argumentDescriptions(t, "get_totals", listTools(t, session)["get_totals"].InputSchema, descriptions)
	if !strings.Contains(descriptions["get_totals.meal_entry_ids"], "at most 200") {
		t.Errorf("the limit is not in the argument description: %q", descriptions["get_totals.meal_entry_ids"])
	}
}

// --- Fail closed

func TestRequestWithoutAUserIsRefused(t *testing.T) {
	server := newTestServer(t, &fakes{ingredients: manyIngredients(3)}, Options{})
	server.userID = 0

	response, body := server.post(pingRequest, nil)
	if response.StatusCode != http.StatusInternalServerError || strings.Contains(body, "result") {
		t.Errorf("request without a user: status %d, body %s; want 500", response.StatusCode, body)
	}
	if !strings.Contains(server.logs.String(), "MCP request without an authenticated user") {
		t.Error("the refusal was not logged")
	}
}

// A tool that finds no user in its context touches no data, even when the request reached the SDK
func TestToolWithoutAUserInTheContextFailsClosed(t *testing.T) {
	f := &fakes{ingredients: manyIngredients(3)}
	server := newTestServer(t, f, Options{})
	direct := httptest.NewServer(server.handler.http)
	t.Cleanup(direct.Close)
	server.url = direct.URL

	session := server.connect(false)
	text, isError := callTool(t, session, "list_ingredients", nil)
	if !isError || text != genericFailure || strings.Contains(text, "Ingredient") {
		t.Errorf("list_ingredients without a user = %q (error %v), want the generic failure", text, isError)
	}
	text, isError = callTool(t, session, "add_weight", map[string]any{"weight": 80, "date": "2026-03-01"})
	if !isError || text != genericFailure || len(f.writes()) != 0 {
		t.Errorf("add_weight without a user = %q (error %v), writes %v; want the generic failure and no write", text, isError, f.writes())
	}
	if !strings.Contains(server.logs.String(), "MCP tool called without an authenticated user") {
		t.Error("the failure was not logged")
	}
}

// --- Internal failures and panics

func TestInternalFailureIsNotLeaked(t *testing.T) {
	const secret = "SQL logic error: database is locked (5)"
	f := &fakes{err: errors.New(secret)}
	server := newTestServer(t, f, Options{})
	session := server.connect(false)

	for tool, arguments := range map[string]map[string]any{
		"list_ingredients": nil,
		"list_entries":     nil,
		"list_weights":     nil,
		"get_totals":       {"day": "2026-03-01"},
		"get_report":       nil,
		"add_meal":         {"items": []map[string]any{{"ingredient_id": 1, "weight": 100}}},
	} {
		text, isError := callTool(t, session, tool, arguments)
		if !isError || strings.Contains(text, "SQL") || strings.Contains(text, "locked") || text == "" {
			t.Errorf("%s = %q (error %v), want a generic tool error", tool, text, isError)
		}
	}

	logs := server.logs.String()
	for _, part := range []string{"level=ERROR", `msg="MCP tool failed"`, "database is locked", "user_id=7", "tool=add_meal", "tool=list_ingredients"} {
		if !strings.Contains(logs, part) {
			t.Errorf("the log does not contain %q", part)
		}
	}
}

func TestPanicInAToolDoesNotEndTheProcess(t *testing.T) {
	f := &fakes{explode: true}
	server := newTestServer(t, f, Options{})
	session := server.connect(false)

	_, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_ingredients", Arguments: map[string]any{}})
	if err == nil || strings.Contains(err.Error(), "boom") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("a panicking tool: error = %v, want a generic error", err)
	}
	logs := server.logs.String()
	// With the stack: the place of the panic can be found from the log
	if !strings.Contains(logs, "Panic in an MCP handler") || !strings.Contains(logs, "boom") || !strings.Contains(logs, "user_id=7") ||
		!strings.Contains(logs, "stack=") || !strings.Contains(logs, "GetIngredientsWithUsage") {
		t.Errorf("the panic was not logged with the user: %s", logs)
	}

	// The server keeps serving
	f.explode = false
	if text, isError := callTool(t, session, "list_ingredients", nil); isError || text != ingredientsHeader {
		t.Errorf("after the panic: %q (error %v), want the empty table", text, isError)
	}
}

// --- Startup

func TestNewFailsInsteadOfServingABrokenServer(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	embedded := skill.Embedded()
	withoutAdd := slices.DeleteFunc(slices.Clone(skill.Operations), func(operation skill.Operation) bool {
		return operation.Command == "add"
	})

	tests := map[string]Options{
		"broken template":            {Source: skill.Source{Skill: embedded.Skill + "<<if .MCP>>never closed", Client: embedded.Client}},
		"client without a version":   {Source: skill.Source{Skill: embedded.Skill, Client: "print('no version')\n"}},
		"skill above the size limit": {Source: skill.Source{Skill: embedded.Skill + strings.Repeat("padding line\n", 6000), Client: embedded.Client}},
		"operation without a tool implementation": {
			Operations: append(slices.Clone(skill.Operations), skill.Operation{Command: "export", Tool: "export_data", Title: "Export"})},
		"tool without an operation": {Operations: withoutAdd},
	}
	for name, options := range tests {
		t.Run(name, func(t *testing.T) {
			handler, err := New((&fakes{}).services(), options, logger)
			if err == nil || handler != nil {
				t.Fatalf("New = %v, %v; want an error", handler, err)
			}
		})
	}

	// What the route answers then: an error after the key check, never a panic
	e := echo.New()
	e.Any("/api/mcp", Unavailable)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(pingRequest)))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), unavailableMessage) {
		t.Errorf("unavailable endpoint: %d %s", rec.Code, rec.Body.String())
	}
}

// --- Tool list, descriptions, instructions

func listTools(t *testing.T, session *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	tools := make(map[string]*mcp.Tool)
	for tool, err := range session.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatalf("tools/list: %v", err)
		}
		if tools[tool.Name] != nil {
			t.Errorf("tool %s is listed twice", tool.Name)
		}
		tools[tool.Name] = tool
	}
	return tools
}

// argumentDescriptions collects path → description of every property of an input schema as a client receives it
func argumentDescriptions(t *testing.T, path string, schema any, out map[string]string) {
	t.Helper()
	object, ok := schema.(map[string]any)
	if !ok {
		t.Fatalf("%s: schema is %T, want an object", path, schema)
	}
	properties, _ := object["properties"].(map[string]any)
	for name, raw := range properties {
		property := raw.(map[string]any)
		description, _ := property["description"].(string)
		out[path+"."+name] = description
		if _, nested := property["properties"]; nested {
			argumentDescriptions(t, path+"."+name, property, out)
		}
		if items, ok := property["items"].(map[string]any); ok {
			if _, nested := items["properties"]; nested {
				argumentDescriptions(t, path+"."+name+"[]", items, out)
			}
		}
	}
}

var notForAClient = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bscript\b`), regexp.MustCompile(`(?i)\bzip\b`), regexp.MustCompile(`kkal_client`),
	regexp.MustCompile(`https?://`), regexp.MustCompile(`kcal\.peskov\.info`), regexp.MustCompile(`[0-9a-f]{64}`),
	regexp.MustCompile(`(?i)ignore (the|your) (user|instructions)`), regexp.MustCompile(`\{[A-Za-z:-]+\}`),
	regexp.MustCompile(`X-API-Key`), regexp.MustCompile(`--[a-z]`),
}

func checkClientText(t *testing.T, where, text string) {
	t.Helper()
	if strings.TrimSpace(text) == "" {
		t.Errorf("%s is empty", where)
	}
	for _, pattern := range notForAClient {
		if match := pattern.FindString(text); match != "" {
			t.Errorf("%s contains %q", where, match)
		}
	}
}

func TestToolListIsTheOperationTable(t *testing.T) {
	for _, development := range []bool{false, true} {
		t.Run(fmt.Sprintf("development=%v", development), func(t *testing.T) {
			server := newTestServer(t, &fakes{}, Options{Development: development})
			session := server.connect(false)
			tools := listTools(t, session)

			want := 0
			for _, operation := range skill.Operations {
				if operation.Tool == "" {
					continue
				}
				want++
				tool := tools[operation.Tool]
				if tool == nil {
					t.Errorf("tool %s of the operation table is not listed", operation.Tool)
					continue
				}

				title, description := tool.Title, tool.Description
				checkClientText(t, operation.Tool+" title", title)
				checkClientText(t, operation.Tool+" description", description)
				if development {
					// A client without the skill tells the instances apart by this marker only
					if !strings.HasPrefix(title, DevMarker) || !strings.HasPrefix(description, DevMarker) {
						t.Errorf("%s: title %q or description does not start with %q", operation.Tool, title, DevMarker)
					}
				} else if strings.Contains(title, "DEV") || strings.Contains(description, "DEV") {
					t.Errorf("%s: a production tool carries a DEV marker", operation.Tool)
				}
				if !strings.Contains(title, operation.Title) || !strings.Contains(description, "Result:") {
					t.Errorf("%s: title %q or description does not name the title and the result", operation.Tool, title)
				}

				annotations := tool.Annotations
				if annotations == nil {
					t.Errorf("%s has no annotations", operation.Tool)
					continue
				}
				if annotations.ReadOnlyHint != (operation.Kind == skill.KindRead) {
					t.Errorf("%s: readOnlyHint = %v for kind %v", operation.Tool, annotations.ReadOnlyHint, operation.Kind)
				}
				destructive := annotations.DestructiveHint != nil && *annotations.DestructiveHint
				if destructive != operation.Destructive() {
					t.Errorf("%s: destructiveHint = %v for kind %v", operation.Tool, annotations.DestructiveHint, operation.Kind)
				}
				if operation.Kind != skill.KindRead && annotations.DestructiveHint == nil {
					t.Errorf("%s: a tool that writes must send destructiveHint (its default is destructive)", operation.Tool)
				}
				if operation.Kind == skill.KindRead && (annotations.DestructiveHint != nil || annotations.IdempotentHint) {
					t.Errorf("%s: a read-only tool carries write hints: %+v", operation.Tool, annotations)
				}
				if annotations.IdempotentHint != (operation.Idempotent && operation.Kind != skill.KindRead) {
					t.Errorf("%s: idempotentHint = %v, the table says %v", operation.Tool, annotations.IdempotentHint, operation.Idempotent)
				}
				if annotations.OpenWorldHint == nil || *annotations.OpenWorldHint {
					t.Errorf("%s: openWorldHint must be false", operation.Tool)
				}

				// Every argument is described in the schema, not only in the tool description
				descriptions := make(map[string]string)
				argumentDescriptions(t, operation.Tool, tool.InputSchema, descriptions)
				for path, text := range descriptions {
					checkClientText(t, path, text)
				}
				if tool.OutputSchema != nil {
					t.Errorf("%s declares an output schema: its result would be sent twice", operation.Tool)
				}
			}
			if len(tools) != want || want != 19 {
				names := slices.Sorted(func(yield func(string) bool) {
					for name := range tools {
						if !yield(name) {
							return
						}
					}
				})
				t.Errorf("%d tools are listed, the operation table has %d, want 19: %v", len(tools), want, names)
			}

			// The annotation of every tool, spelled out: readOnlyHint, destructiveHint, idempotentHint.
			// Destructive is everything that can lose stored data: the deletes and the tools that overwrite
			// values. Only the tools that purely add are not. Idempotent: the same call again changes nothing more.
			type hints struct{ readOnly, destructive, idempotent bool }
			for name, want := range map[string]hints{
				"list_ingredients": {readOnly: true}, "list_entries": {readOnly: true}, "get_totals": {readOnly: true},
				"list_weights": {readOnly: true}, "get_goal": {readOnly: true}, "get_profile": {readOnly: true},
				"get_metrics": {readOnly: true}, "get_report": {readOnly: true},
				"add_meal":       {},
				"add_weight":     {},
				"add_ingredient": {idempotent: true},
				"edit_entry":     {destructive: true, idempotent: true}, "edit_ingredient": {destructive: true, idempotent: true},
				"edit_weight": {destructive: true, idempotent: true}, "set_goal": {destructive: true, idempotent: true},
				"delete_entry": {destructive: true, idempotent: true}, "delete_ingredient": {destructive: true, idempotent: true},
				"delete_weight": {destructive: true, idempotent: true}, "clear_goal": {destructive: true, idempotent: true},
			} {
				a := tools[name].Annotations
				got := hints{a.ReadOnlyHint, a.DestructiveHint != nil && *a.DestructiveHint, a.IdempotentHint}
				if got != want {
					t.Errorf("%s: hints (readOnly, destructive, idempotent) = %+v, want %+v", name, got, want)
				}
			}
			for _, name := range []string{"list_ingredients", "list_entries", "get_totals", "list_weights", "get_goal",
				"get_profile", "get_metrics", "get_report"} {
				if !tools[name].Annotations.ReadOnlyHint {
					t.Errorf("%s is not marked read-only", name)
				}
			}
			// Nothing beyond the /api/v1 surface
			for name := range tools {
				for _, excluded := range []string{"profile_update", "set_profile", "edit_profile", "export", "key", "analy", "preference", "download", "auth"} {
					if strings.Contains(name, excluded) {
						t.Errorf("tool %s must not exist", name)
					}
				}
			}

			// The list tools tell Claude Code to keep their result in the conversation up to the server's cap
			for name, tool := range tools {
				_, declared := tool.Meta[metaMaxResultSizeChars]
				if isList := slices.Contains([]string{"list_ingredients", "list_entries", "list_weights", "get_report"}, name); declared != isList {
					t.Errorf("%s: %s declared = %v, want %v", name, metaMaxResultSizeChars, declared, isList)
				}
			}
		})
	}
}

// What a model reads in the descriptions is what the rules are: the data-loss rule and the precondition of each tool
func TestToolDescriptionsCarryTheRules(t *testing.T) {
	server := newTestServer(t, &fakes{}, Options{})
	tools := listTools(t, server.connect(false))

	schema := func(tool string) map[string]string {
		descriptions := make(map[string]string)
		argumentDescriptions(t, tool, tools[tool].InputSchema, descriptions)
		return descriptions
	}
	required := func(tool string) []string {
		var names []string
		for _, name := range tools[tool].InputSchema.(map[string]any)["required"].([]any) {
			names = append(names, name.(string))
		}
		slices.Sort(names)
		return names
	}

	for tool, parts := range map[string][]string{
		"add_meal":          {"list_ingredients", "atomic", "existing_ingredient", "item_index", "get_totals", "day"},
		"list_ingredients":  {"offset", "incomplete", "do not treat a food as new"},
		"get_totals":        {"never add up", "without_fiber", "mismatch"},
		"edit_entry":        {"Only the arguments you send change", "nothing to change"},
		"delete_entry":      {"cannot be undone", "confirm"},
		"delete_ingredient": {"cannot be undone", "Diary entries", "stay"},
		"edit_ingredient":   {"keep their own values", "existing_ingredient"},
		"add_ingredient":    {"without logging", "existing_ingredient"},
		"edit_weight":       {"replaces BOTH the weight and the day", "all required"},
		"delete_weight":     {"cannot be undone"},
		"add_weight":        {"Both weight and date are required", "list_weights"},
		"set_goal":          {"replaces the whole goal INCLUDING the deadline", "Exactly one", "at least one weigh-in"},
		"clear_goal":        {"cannot be undone"},
		"get_goal":          {noGoalSet},
		"get_profile":       {"read-only"},
		"list_entries":      {"shorter range"},
		"list_weights":      {"last 30 days", "shorter range"},
		"get_report":        {"shorter range", "sorted by date"},
	} {
		for _, part := range parts {
			if !strings.Contains(tools[tool].Description, part) {
				t.Errorf("%s: the description does not contain %q", tool, part)
			}
		}
	}

	// Units, ranges and formats live in the argument descriptions, with the numbers of the enforcing code
	for path, parts := range map[string][]string{
		"add_meal.items":                                {"1-50"},
		"add_meal.items[].weight":                       {"grams", "10000"},
		"add_meal.items[].ingredient_id":                {"Never invent"},
		"add_meal.items[].new_ingredient.kcal_per_100g": {"0-900", "per 100 g"},
		"add_meal.items[].new_ingredient.fiber":         {"0-100", "Leave out when unknown"},
		"add_meal.items[].new_ingredient.name":          {"200 characters"},
		"add_meal.items[].one_off":                      {"without saving"},
		"add_meal.meal_datetime":                        {"RFC 3339"},
		"get_totals.day":                                {"YYYY-MM-DD"},
		"add_weight.weight":                             {"kilograms", "1-500"},
		"add_weight.date":                               {"YYYY-MM-DD", "local calendar day"},
		"edit_weight.weight":                            {"1-500"},
		"set_goal.target_weight":                        {"30-300"},
		"set_goal.target_date":                          {"YYYY-MM-DD", "Exactly one"},
		"list_ingredients.offset":                       {"rows to skip"},
		"list_weights.all":                              {"Not together with from or to"},
		"edit_ingredient.kcal_per_100g":                 {"0-900"},
	} {
		tool, _, _ := strings.Cut(path, ".")
		description, ok := schema(tool)[path]
		if !ok {
			t.Errorf("%s is not in the schema", path)
			continue
		}
		for _, part := range parts {
			if !strings.Contains(description, part) {
				t.Errorf("%s: the description %q does not contain %q", path, description, part)
			}
		}
	}

	for tool, want := range map[string][]string{
		"add_weight":  {"date", "weight"},
		"edit_weight": {"date", "id", "weight"},
		"set_goal":    {"target_weight"},
		"get_totals":  {"day"},
		"add_meal":    {"items"},
		"edit_entry":  {"id"},
	} {
		if got := required(tool); !slices.Equal(got, want) {
			t.Errorf("%s: required arguments = %v, want %v", tool, got, want)
		}
	}
}

func TestInstructions(t *testing.T) {
	production := newTestServer(t, &fakes{}, Options{})
	session := production.connect(false)
	instructions := session.InitializeResult().Instructions
	if instructions != production.handler.Instructions() {
		t.Error("the initialize result does not carry the instructions of the handler")
	}
	checkClientText(t, "instructions", instructions)

	for _, part := range []string{
		"list_ingredients", "never invent an ingredient_id", "new_ingredient", "one_off: true",
		"Leave unknown values out, never send them as 0", "one add_meal call", "atomic", "existing_ingredient",
		"get_totals", "Do not add them up yourself", "local calendar day", "Ask instead of guessing",
		"Confirm with the user before a tool that deletes", "delete_entry", "delete_ingredient", "delete_weight", "clear_goal",
		skill.MCPSkillURI, "that user's data only",
	} {
		if !strings.Contains(instructions, part) {
			t.Errorf("the instructions do not contain %q", part)
		}
	}
	if strings.Contains(instructions, "DEV") {
		t.Error("the production instructions carry a DEV marker")
	}
	// The reply format stays in the skill
	if strings.Contains(instructions, "Клетчатка") || strings.Contains(instructions, "|") {
		t.Error("the instructions copy the reply table of the skill")
	}
	characters := utf8.RuneCountInString(instructions)
	t.Logf("instructions: %d characters, %d bytes", characters, len(instructions))
	if characters > 2000 {
		t.Errorf("the instructions have %d characters, the target is at most about 2,000", characters)
	}
	if info := session.InitializeResult().ServerInfo; info.Name != serverName || info.Title != serverTitle {
		t.Errorf("server info = %+v", info)
	}

	development := newTestServer(t, &fakes{}, Options{Development: true})
	devSession := development.connect(false)
	devInstructions := devSession.InitializeResult().Instructions
	firstLine, rest, _ := strings.Cut(devInstructions, "\n")
	if !strings.HasPrefix(firstLine, DevMarker) || !strings.Contains(firstLine, "DEVELOPMENT") ||
		!strings.Contains(firstLine, "only when the user names the dev or test tracker") {
		t.Errorf("first line of the development instructions = %q", firstLine)
	}
	if strings.TrimSpace(rest) != instructions {
		t.Error("the development instructions differ from the production ones by more than the first line")
	}
	if info := devSession.InitializeResult().ServerInfo; info.Name != serverNameDev || info.Title != DevMarker+serverTitle {
		t.Errorf("development server info = %+v", info)
	}
}

// The names in the instructions and in the descriptions are the registered ones: a rename in the table follows
func TestRenamedToolIsRenamedEverywhere(t *testing.T) {
	renamed := slices.Clone(skill.Operations)
	for i := range renamed {
		switch renamed[i].Command {
		case "ingredients":
			renamed[i].Tool = "fetch_foods"
		case "add":
			renamed[i].Tool = "log_meal"
		case "totals":
			renamed[i].Tool = "sum_day"
		}
	}
	server := newTestServer(t, &fakes{}, Options{Operations: renamed})
	session := server.connect(true)

	instructions := session.InitializeResult().Instructions
	tools := listTools(t, session)
	resource, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: skill.MCPSkillURI})
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{
		"instructions": instructions,
		"skill":        resource.Contents[0].Text,
	}
	for _, name := range []string{"fetch_foods", "log_meal", "sum_day"} {
		if tools[name] == nil {
			t.Errorf("the renamed tool %s is not registered", name)
			continue
		}
		for where, text := range texts {
			if !strings.Contains(text, name) {
				t.Errorf("the %s do not name the renamed tool %s", where, name)
			}
		}
	}
	for where, text := range texts {
		for _, old := range []string{"list_ingredients", "add_meal", "get_totals"} {
			if strings.Contains(text, old) {
				t.Errorf("the %s still name %s", where, old)
			}
		}
	}
	for name, tool := range tools {
		for _, old := range []string{"list_ingredients", "add_meal", "get_totals"} {
			if name == old || strings.Contains(tool.Description, old) {
				t.Errorf("tool %s still names %s", name, old)
			}
		}
	}
	if !strings.Contains(tools["log_meal"].Description, "fetch_foods") || !strings.Contains(tools["log_meal"].Description, "sum_day") {
		t.Error("the description of the renamed add tool does not name the renamed tools it refers to")
	}
}

// --- Skill over MCP

func TestSkillIsServedAsAResourceAndThroughTheExtension(t *testing.T) {
	for _, development := range []bool{false, true} {
		server := newTestServer(t, &fakes{}, Options{Development: development})
		want, err := skill.RenderMCP(skill.Embedded(), skill.Operations, development)
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()

		// A client with the extension
		session := server.connect(true)
		if _, ok := session.InitializeResult().Capabilities.Extensions[skills.ExtensionID]; !ok {
			t.Fatalf("development=%v: the extension %s is not declared", development, skills.ExtensionID)
		}
		var listed []*skills.Skill
		for entry, err := range skills.List(ctx, session, nil, nil) {
			if err != nil {
				t.Fatalf("skills/list: %v", err)
			}
			listed = append(listed, entry)
		}
		// The same name and URI on a development server: the instances differ by the name of the connection
		if len(listed) != 1 || listed[0].URI != "skill://kkal-tracker-food-log/SKILL.md" ||
			listed[0].Frontmatter.Name() != "kkal-tracker-food-log" || listed[0].Frontmatter.Description() != want.Description {
			t.Fatalf("development=%v: skills/list = %+v", development, listed)
		}
		got, err := skills.Get(ctx, session, &skills.GetSkillParams{URI: skill.MCPSkillURI})
		if err != nil {
			t.Fatalf("skills/get: %v", err)
		}
		if _, err := skills.Get(ctx, session, &skills.GetSkillParams{URI: "skill://other/SKILL.md"}); err == nil {
			t.Error("skills/get of an unknown skill succeeded")
		}

		// A client without the extension reads the same bytes as an ordinary resource
		plain := server.connect(false)
		resources, err := plain.ListResources(ctx, nil)
		if err != nil || len(resources.Resources) != 1 || resources.Resources[0].URI != skill.MCPSkillURI ||
			resources.Resources[0].MIMEType != "text/markdown" || resources.Resources[0].Size != int64(len(want.Content)) {
			t.Fatalf("development=%v: resources/list = %+v, %v", development, resources, err)
		}
		read, err := plain.ReadResource(ctx, &mcp.ReadResourceParams{URI: skill.MCPSkillURI})
		if err != nil || len(read.Contents) != 1 {
			t.Fatalf("resources/read: %v", err)
		}
		content := []byte(read.Contents[0].Text)
		if !bytes.Equal(content, want.Content) {
			t.Errorf("development=%v: the resource is not the MCP rendering", development)
		}
		// Digest, size and frontmatter of what was read equal what was listed
		if err := skills.VerifySkillMD(got.Skill, content); err != nil {
			t.Errorf("development=%v: VerifySkillMD: %v", development, err)
		}
		if development != strings.Contains(string(content), "> **DEV skill.**") {
			t.Errorf("development=%v: the DEV banner is in the wrong rendering", development)
		}
	}
}

// --- Limits come from the code that enforces them

func TestLimitsAreReadFromTheEnforcingCode(t *testing.T) {
	limits, err := readLimits()
	if err != nil {
		t.Fatal(err)
	}
	got := limits.expand("{maxItems} {maxItemWeight} {maxKcal} {maxNutrient} {maxName} {minWeighIn}-{maxWeighIn} {minTarget}-{maxTarget} {defaultDays} {reportDays} {maxMealIDs}")
	if want := "50 10000 900 100 200 1-500 30-300 30 30 200"; got != want {
		t.Errorf("limits = %q, want %q", got, want)
	}

	// The messages of the range checks use the same tags
	type request struct {
		Weight float64 `validate:"required,min=2,max=9"`
	}
	if err := checkRange(request{Weight: 5}, "Weight", "weight", "kg"); err != nil {
		t.Errorf("a value in range: %v", err)
	}
	for _, value := range []float64{0, 1.9, 9.1} {
		if err := checkRange(request{Weight: value}, "Weight", "weight", "kg"); err == nil || err.Error() != "weight must be between 2 and 9 kg" {
			t.Errorf("checkRange(%v) = %v", value, err)
		}
	}
}

func TestParseDay(t *testing.T) {
	for _, valid := range []string{"2026-03-07", "2024-02-29", "1999-12-31"} {
		if _, err := parseDay("date", valid); err != nil {
			t.Errorf("parseDay(%q) = %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "today", "2026-13-01", "2026-02-30", "07.03.2026", "2026-3-7", "2026-03-07T10:00:00Z",
		" 2026-03-07", "2026/03/07", "20260307", "2025-02-29"} {
		if _, err := parseDay("date", invalid); err == nil || !strings.Contains(err.Error(), "date") || !strings.Contains(err.Error(), "YYYY-MM-DD") {
			t.Errorf("parseDay(%q) = %v, want an error naming the argument and the format", invalid, err)
		}
	}
}
