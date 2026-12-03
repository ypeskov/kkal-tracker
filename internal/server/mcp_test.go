package server

import (
	"bytes"
	"context"
	"encoding/json"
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

	"ypeskov/kkal-tracker/internal/config"
	"ypeskov/kkal-tracker/internal/handlers/mcpserver"
	skillfiles "ypeskov/kkal-tracker/internal/skill"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	mcpPath          = "/api/mcp"
	skillsExtension  = "io.modelcontextprotocol/skills"
	mcpSkillURI      = "skill://kkal-tracker-food-log/SKILL.md"
	mcpProtocol      = "2026-07-28"
	tooManyRequests  = `{"message":"Too many requests, please try again later"}`
	apiKeyRequired   = `{"message":"API key required"}`
	invalidAPIKey    = `{"message":"Invalid or expired API key"}`
	mcpTestClientIP  = "203.0.113.50"
	mcpOtherClientIP = "203.0.113.51"
)

// mcpEnv serves the smoke environment over a real listener, the way an MCP client reaches it
type mcpEnv struct {
	t      *testing.T
	client *smokeClient
	url    string

	mu sync.Mutex
	// requests are the MCP methods of the HTTP requests that reached /api/mcp, in order
	requests []string
}

// newMCPEnv starts a listener in front of the handler of client. Every request gets the client address clientIP
// (through X-Forwarded-For from the loopback listener, which the default proxy settings trust), so the rate
// limiters see one stable address instead of an ephemeral port.
func newMCPEnv(t *testing.T, client *smokeClient) *mcpEnv {
	t.Helper()
	env := &mcpEnv{t: t, client: client}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == mcpPath {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var message struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal(body, &message)
			env.mu.Lock()
			env.requests = append(env.requests, r.Method+" "+message.Method)
			env.mu.Unlock()
		}
		if r.Header.Get("X-Forwarded-For") == "" {
			r.Header.Set("X-Forwarded-For", mcpTestClientIP)
		}
		client.handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	env.url = server.URL + mcpPath
	return env
}

// takeRequests returns the MCP requests recorded so far and forgets them
func (e *mcpEnv) takeRequests() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	requests := e.requests
	e.requests = nil
	return requests
}

// headerTransport adds fixed headers to every request of an MCP client
type headerTransport struct {
	headers map[string]string
}

func (t headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for name, value := range t.headers {
		r.Header.Set(name, value)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// mcpSession is a connected MCP client of one user
type mcpSession struct {
	t *testing.T
	*mcp.ClientSession
}

// connectWith connects an SDK client that sends the given headers. withSkills registers the skills extension on the
// client; a client without it is one that knows only tools and resources.
func (e *mcpEnv) connectWith(headers map[string]string, withSkills bool) (*mcpSession, error) {
	e.t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "kkal-test-client", Version: "1.0.0"}, nil)
	if withSkills {
		if err := skills.AddMethods(client); err != nil {
			e.t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	e.t.Cleanup(cancel)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             e.url,
		HTTPClient:           &http.Client{Transport: headerTransport{headers: headers}, Timeout: 20 * time.Second},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, err
	}
	e.t.Cleanup(func() { session.Close() })
	return &mcpSession{t: e.t, ClientSession: session}, nil
}

// connect connects with the API key in X-API-Key and the skills extension
func (e *mcpEnv) connect(apiKey string) *mcpSession {
	e.t.Helper()
	session, err := e.connectWith(map[string]string{"X-API-Key": apiKey}, true)
	if err != nil {
		e.t.Fatalf("MCP connect failed: %v", err)
	}
	return session
}

// negativeZero finds a JSON number -0 (also -0.0), which is what a rounded small negative number prints as
var negativeZero = regexp.MustCompile(`:-0(\.0+)?[,}\]]`)

// call calls a tool and returns the text of its result and whether it is a tool error
func (s *mcpSession) call(tool string, arguments map[string]any) (text string, isError bool) {
	s.t.Helper()
	if arguments == nil {
		arguments = map[string]any{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		s.t.Fatalf("%s: the call failed on the protocol level: %v", tool, err)
	}
	// One text block and no structured copy: a result is never sent twice
	if len(result.Content) != 1 || result.StructuredContent != nil {
		s.t.Fatalf("%s: result has %d content blocks and structured content %v, want one text block only",
			tool, len(result.Content), result.StructuredContent)
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		s.t.Fatalf("%s: result content is %T, want text", tool, result.Content[0])
	}
	// No tool answer of any test, a result or an error, names the user's id
	if strings.Contains(content.Text, "user_id") {
		s.t.Errorf("%s: the answer exposes user_id: %s", tool, content.Text)
	}
	// Nor a negative zero: a calculated number that rounds to zero is 0
	if negativeZero.MatchString(content.Text) {
		s.t.Errorf("%s: the answer has a negative zero: %s", tool, content.Text)
	}
	if len(content.Text) > mcpserver.DefaultMaxResultBytes {
		s.t.Errorf("%s: result has %d bytes, above the cap of %d", tool, len(content.Text), mcpserver.DefaultMaxResultBytes)
	}
	return content.Text, result.IsError
}

// ok calls a tool that must succeed and decodes its JSON result into out (when not nil)
func (s *mcpSession) ok(tool string, arguments map[string]any, out any) string {
	s.t.Helper()
	text, isError := s.call(tool, arguments)
	if isError {
		s.t.Fatalf("%s %v: tool error: %s", tool, arguments, text)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(text), out); err != nil {
			s.t.Fatalf("%s: result is not the expected JSON: %v; result: %s", tool, err, text)
		}
	}
	return text
}

// fails calls a tool that must answer a tool error containing every part
func (s *mcpSession) fails(tool string, arguments map[string]any, wantParts ...string) string {
	s.t.Helper()
	text, isError := s.call(tool, arguments)
	if !isError {
		s.t.Fatalf("%s %v: succeeded with %s, want a tool error", tool, arguments, text)
	}
	for _, part := range wantParts {
		if !strings.Contains(text, part) {
			s.t.Errorf("%s %v: error %q does not contain %q", tool, arguments, text, part)
		}
	}
	return text
}

// rawMCP sends one HTTP request to the MCP endpoint through the handler and returns the response
func rawMCP(client *smokeClient, method string, headers map[string]string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, mcpPath, strings.NewReader(body))
	req.RemoteAddr = mcpTestClientIP + ":1234"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for name, value := range headers {
		if name == "RemoteAddr" {
			req.RemoteAddr = value
			continue
		}
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	client.handler.ServeHTTP(rec, req)
	return rec
}

// pingBody is the smallest valid MCP request: one HTTP request, no data touched
const pingBody = `{"jsonrpc":"2.0","id":1,"method":"ping"}`

// initializeBody is the handshake of a client of the protocol revision before the stateless one
const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18",` +
	`"capabilities":{},"clientInfo":{"name":"raw","version":"1"}}}`

// newMCPUsers starts the environment with two signed-up users
func newMCPUsers(t *testing.T, logger *slog.Logger, configure func(*config.Config)) (*mcpEnv, *smokeClient, apiUser, apiUser) {
	t.Helper()
	client, smtpServer := newSmokeEnvironmentWith(t, logger, configure)
	// Sign-up and the web routes are not what is measured here: keep them out of the per-IP limits
	userA := signUpUser(t, client, smtpServer, "mcp-a@example.com")
	userB := signUpUser(t, client, smtpServer, "mcp-b@example.com")
	return newMCPEnv(t, client), client, userA, userB
}

// userIDByEmail reads the ID of a user from the database: the auth routes are rate limited per address
func userIDByEmail(t *testing.T, client *smokeClient, email string) int {
	t.Helper()
	var id int
	if err := client.db.QueryRow("SELECT id FROM users WHERE email = ?", email).Scan(&id); err != nil {
		t.Fatalf("user %s: %v", email, err)
	}
	return id
}

type mcpMeal struct {
	Entries []struct {
		ID                int      `json:"id"`
		Food              string   `json:"food"`
		Calories          int      `json:"calories"`
		Weight            float64  `json:"weight"`
		Fiber             *float64 `json:"fiber"`
		IngredientID      *int     `json:"ingredient_id"`
		IngredientCreated bool     `json:"ingredient_created"`
	} `json:"entries"`
	TotalCalories    int    `json:"total_calories"`
	Day              string `json:"day"`
	DayTotalCalories *int   `json:"day_total_calories"`
}

// tableRows splits the ingredient table into its header, its rows by ingredient name and the notice line, if any
func tableRows(t *testing.T, table string) (rows []string, notice string) {
	t.Helper()
	lines := strings.Split(table, "\n")
	if lines[0] != "id\tname\tkcal_per_100g\tfats\tcarbs\tproteins\tfiber\ttimes_used\tlast_used" {
		t.Fatalf("ingredient table header = %q", lines[0])
	}
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, "#") {
			notice = line
			continue
		}
		if strings.Count(line, "\t") != 8 {
			t.Fatalf("ingredient row %q does not have 9 columns", line)
		}
		rows = append(rows, line)
	}
	return rows, notice
}

// ingredientIDByName finds the id of an ingredient in the table
func ingredientIDByName(t *testing.T, table, name string) int {
	t.Helper()
	rows, _ := tableRows(t, table)
	for _, row := range rows {
		cells := strings.Split(row, "\t")
		if cells[1] == name {
			var id int
			if _, err := fmt.Sscanf(cells[0], "%d", &id); err != nil {
				t.Fatal(err)
			}
			return id
		}
	}
	t.Fatalf("ingredient %q is not in the table", name)
	return 0
}

// --- Integration: the whole journey of one user over MCP

func TestMCPSmokeJourney(t *testing.T) {
	env, client, user, _ := newMCPUsers(t, discardLogger(), nil)
	session := env.connect(user.apiKey)

	// Initialize: the stateless revision that Claude Code needs for skills, and the skills extension
	initialized := session.InitializeResult()
	if initialized.ProtocolVersion != mcpProtocol {
		t.Errorf("negotiated protocol revision = %q, want %q", initialized.ProtocolVersion, mcpProtocol)
	}
	if _, ok := initialized.Capabilities.Extensions[skillsExtension]; !ok {
		t.Errorf("the server does not declare the extension %s: %+v", skillsExtension, initialized.Capabilities.Extensions)
	}
	if initialized.ServerInfo.Name != "kkal-tracker" || initialized.ServerInfo.Title != "Kkal Tracker" {
		t.Errorf("server info = %+v", initialized.ServerInfo)
	}
	// Nothing the server cannot do without a session is advertised
	if tools := initialized.Capabilities.Tools; tools == nil || tools.ListChanged {
		t.Errorf("tools capability = %+v, want tools without list-change notifications", tools)
	}
	if resources := initialized.Capabilities.Resources; resources == nil || resources.Subscribe || resources.ListChanged {
		t.Errorf("resources capability = %+v, want resources without subscriptions", resources)
	}

	// The skill: listed once, readable, and what is read is what was listed
	ctx := context.Background()
	var listed []*skills.Skill
	for skill, err := range skills.List(ctx, session.ClientSession, nil, nil) {
		if err != nil {
			t.Fatalf("skills/list: %v", err)
		}
		listed = append(listed, skill)
	}
	if len(listed) != 1 || listed[0].URI != mcpSkillURI || listed[0].Frontmatter.Name() != "kkal-tracker-food-log" {
		t.Fatalf("skills/list = %+v, want exactly %s", listed, mcpSkillURI)
	}
	got, err := skills.Get(ctx, session.ClientSession, &skills.GetSkillParams{URI: mcpSkillURI})
	if err != nil {
		t.Fatalf("skills/get: %v", err)
	}
	resource, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: mcpSkillURI})
	if err != nil || len(resource.Contents) != 1 {
		t.Fatalf("resources/read: %v, %+v", err, resource)
	}
	skillText := resource.Contents[0].Text
	if resource.Contents[0].MIMEType != "text/markdown" {
		t.Errorf("skill MIME type = %q, want text/markdown", resource.Contents[0].MIMEType)
	}
	if err := skills.VerifySkillMD(got.Skill, []byte(skillText)); err != nil {
		t.Errorf("the skill that was read does not match the listed digest, size or frontmatter: %v", err)
	}
	want, err := skillfiles.RenderMCP(skillfiles.Embedded(), skillfiles.Operations, false)
	if err != nil {
		t.Fatal(err)
	}
	if skillText != string(want.Content) {
		t.Error("the skill that was read is not the MCP rendering of the template")
	}

	// Tools: ingredients → meal → totals → weigh-in
	user.session(client)
	breadID := addIngredient(t, client, "Хлеб ржаной", 250)
	user.key(client)

	table := session.ok("list_ingredients", nil, nil)
	if ingredientIDByName(t, table, "Хлеб ржаной") != breadID {
		t.Errorf("the ingredient table does not list the bread with id %d:\n%s", breadID, table)
	}

	var meal mcpMeal
	session.ok("add_meal", map[string]any{
		"meal_datetime": "2026-03-10T12:00:00Z",
		"items": []map[string]any{
			{"ingredient_id": breadID, "weight": 100},
			{"new_ingredient": map[string]any{"name": "Сырники", "kcal_per_100g": 220, "fats": 9, "carbs": 20, "proteins": 14, "fiber": 0.5}, "weight": 150},
		},
	}, &meal)
	if len(meal.Entries) != 2 || meal.TotalCalories != 580 || meal.Day != "2026-03-10" ||
		meal.DayTotalCalories == nil || *meal.DayTotalCalories != 580 {
		t.Fatalf("add_meal = %+v, want two entries with 580 kcal on 2026-03-10", meal)
	}

	var totals totalsOutput
	session.ok("get_totals", map[string]any{
		"day": meal.Day, "meal_entry_ids": []int{meal.Entries[0].ID, meal.Entries[1].ID},
		"expect_meal_kcal": meal.TotalCalories, "expect_day_kcal": *meal.DayTotalCalories,
	}, &totals)
	// Bread 100 g (Ж 0.2 / У 4.2 / Б 0.6, fibre unknown) + сырники 150 g (Ж 13.5 / У 30 / Б 21 / fibre 0.75)
	mealIDs := []int{meal.Entries[0].ID, meal.Entries[1].ID}
	checkTotalsRow(t, "meal", totals.Meal, totalsRow{EntryIDs: mealIDs, Kcal: 580, Fats: 14, Carbs: 34, Proteins: 22, Fiber: 1})
	checkTotalsRow(t, "day", &totals.DayTotal, totalsRow{Entries: 2, Kcal: 580, Fats: 14, Carbs: 34, Proteins: 22, Fiber: 1})
	if len(totals.WithoutFiber) != 1 || totals.WithoutFiber[0].Food != "Хлеб ржаной" || len(totals.WithoutMacros) != 0 {
		t.Errorf("without_fiber = %+v, without_macros = %+v; want the bread without fibre only", totals.WithoutFiber, totals.WithoutMacros)
	}
	checkResult(t, "check.meal", totals.Check.Meal, "ok")
	checkResult(t, "check.day", totals.Check.Day, "ok")

	var weighIn v1Weight
	session.ok("add_weight", map[string]any{"weight": 79.4, "date": "2026-03-10"}, &weighIn)
	if weighIn.ID == 0 || weighIn.Weight != 79.4 {
		t.Fatalf("add_weight = %+v", weighIn)
	}

	// The same data through /api/v1 (the key) and through the web routes (the session)
	entries := dayEntries(t, client, "2026-03-10")
	if len(entries) != 2 || !strings.Contains(entries[meal.Entries[0].ID], "Хлеб ржаной") || !strings.Contains(entries[meal.Entries[1].ID], "Сырники") {
		t.Errorf("/api/v1 entries of the day = %v, want the two MCP entries", entries)
	}
	if stored := weights(t, client, "/api/v1/weight?from=2026-03-10&to=2026-03-10"); len(stored) != 1 || stored[0].ID != weighIn.ID {
		t.Errorf("/api/v1 weigh-ins of the day = %+v, want the MCP weigh-in", stored)
	}
	user.session(client)
	if web := webEntries(t, client, "2026-03-10"); len(web) != 2 {
		t.Errorf("web diary of the day has %d entries, want 2", len(web))
	}
	if stored := weights(t, client, "/api/weight?from=2026-03-10&to=2026-03-10"); len(stored) != 1 || stored[0].Weight != 79.4 {
		t.Errorf("web weigh-ins of the day = %+v, want 79.4", stored)
	}
	if _, ok := webIngredients(t, client)[*meal.Entries[1].IngredientID]; !ok || !meal.Entries[1].IngredientCreated {
		t.Error("the new ingredient of the MCP meal is not in the web ingredient list")
	}

	// B0.4: what one client start and one meal logging cost against the per-user bucket
	requests := env.takeRequests()
	t.Logf("%d MCP requests for the start, the skill, one meal with totals and one weigh-in: %q", len(requests), requests)
	if len(requests) > apiMCPRateBurst/2 {
		t.Errorf("one start and one meal logging took %d requests, more than half of the burst of %d", len(requests), apiMCPRateBurst)
	}
	if slices.ContainsFunc(requests, func(request string) bool { return !strings.HasPrefix(request, "POST ") }) {
		t.Errorf("the client sent a request that is not a POST: %q", requests)
	}
}
