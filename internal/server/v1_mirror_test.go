package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// apiUser is a signed-up user: the session token of the website and an API key
type apiUser struct {
	token, apiKey string
}

// key makes the client send only the user's API key, like an external agent
func (u apiUser) key(client *smokeClient) {
	client.token, client.apiKey = "", u.apiKey
}

// session makes the client send only the user's session token, like the website
func (u apiUser) session(client *smokeClient) {
	client.token, client.apiKey = u.token, ""
}

// signUpUser registers and activates a user and returns the credentials; the client keeps sending both
func signUpUser(t *testing.T, client *smokeClient, smtpServer *fakeSMTPServer, email string) apiUser {
	t.Helper()
	signUp(t, client, smtpServer, email)
	return apiUser{token: client.token, apiKey: client.apiKey}
}

// withoutRateLimit gives every request of the client its own address, so that a long scenario stays below the
// per-IP limit of /api/v1. The limit itself is checked in TestV1RateLimitCoversTheNewRoutes.
func withoutRateLimit(client *smokeClient) {
	inner := client.handler
	var requests atomic.Int64
	client.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		r.RemoteAddr = fmt.Sprintf("198.18.%d.%d:1234", n/250%250, n%250+1)
		inner.ServeHTTP(w, r)
	})
}

// newV1Environment is newSmokeEnvironment without the request limit and with one signed-up user
func newV1Environment(t *testing.T, email string) (*smokeClient, *fakeSMTPServer, apiUser) {
	t.Helper()
	client, smtpServer := newSmokeEnvironment(t)
	withoutRateLimit(client)
	return client, smtpServer, signUpUser(t, client, smtpServer, email)
}

// janWeighIns are the weigh-ins of the acceptance scenario, oldest first
var janWeighIns = []struct {
	weight float64
	date   string
}{{82, "2026-01-10"}, {80.5, "2026-01-15"}, {79, "2026-01-20"}}

// completeProfile is a valid body of the web PUT /api/profile with every field
func completeProfile(email string) map[string]any {
	return map[string]any{"first_name": "Ann", "last_name": "Lee", "email": email, "age": 40, "height": 180,
		"gender": "male", "language": "en_US", "activity_level": "moderate"}
}

// seedThroughWebsite fills the complete profile and the January weigh-ins of the user with the session routes
func seedThroughWebsite(t *testing.T, client *smokeClient, user apiUser, email string) {
	t.Helper()
	user.session(client)
	client.expect(http.StatusOK, http.MethodPut, "/api/profile", completeProfile(email), nil)
	for _, entry := range janWeighIns {
		client.expect(http.StatusCreated, http.MethodPost, "/api/weight",
			map[string]any{"weight": entry.weight, "recorded_at": entry.date}, nil)
	}
}

var estimatedCompletion = regexp.MustCompile(`"estimated_completion":"[^"]*"`)

// stable removes what differs between two answers for the same data: the estimated completion of a goal without
// a deadline is counted from the time of the request
func stable(body string) string {
	return estimatedCompletion.ReplaceAllString(body, `"estimated_completion":"<now + estimate>"`)
}

// mirrored sends the same request to the /api/v1 route with the API key only and to the web route with the session
// only, and fails unless both answer with the same status and body. The client is left with the API key only.
func mirrored(t *testing.T, client *smokeClient, user apiUser, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	user.session(client)
	web := client.do(method, "/api"+path, body)
	user.key(client)
	v1 := client.do(method, "/api/v1"+path, body)
	if v1.Code != web.Code || stable(v1.Body.String()) != stable(web.Body.String()) {
		t.Errorf("%s %s: /api/v1 answers %d %s, the web route %d %s", method, path,
			v1.Code, v1.Body.String(), web.Code, web.Body.String())
	}
	return v1
}

// mirroredError is mirrored for a request that both routes must reject with the status and the message
func mirroredError(t *testing.T, client *smokeClient, user apiUser, method, path string, body any, wantStatus int, wantParts ...string) {
	t.Helper()
	expectError(t, mirrored(t, client, user, method, path, body), wantStatus, wantParts...)
}

type v1Weight struct {
	ID         int       `json:"id"`
	UserID     int       `json:"user_id"`
	Weight     float64   `json:"weight"`
	RecordedAt time.Time `json:"recorded_at"`
}

// weights lists weigh-ins with the client's current credentials
func weights(t *testing.T, client *smokeClient, path string) []v1Weight {
	t.Helper()
	var entries []v1Weight
	client.expect(http.StatusOK, http.MethodGet, path, nil, &entries)
	return entries
}

func weightValues(entries []v1Weight) []float64 {
	values := make([]float64, 0, len(entries))
	for _, entry := range entries {
		values = append(values, entry.Weight)
	}
	return values
}

// dumpedWeights is the weight part of GET /api/v1/data, which must keep its shape without IDs
func dumpedWeights(t *testing.T, client *smokeClient) []map[string]any {
	t.Helper()
	var dump struct {
		Weight []map[string]any `json:"weight"`
	}
	client.expect(http.StatusOK, http.MethodGet, "/api/v1/data?type=weight&from=2026-01-01&to=2026-01-31", nil, &dump)
	return dump.Weight
}

func TestV1WeightHistory(t *testing.T) {
	client, _, user := newV1Environment(t, "v1-weight@example.com")
	user.key(client)

	// The empty history is the JSON null, on both routes
	if rec := mirrored(t, client, user, http.MethodGet, "/weight", nil); strings.TrimSpace(rec.Body.String()) != "null" {
		t.Errorf("empty history = %s, want null", rec.Body.String())
	}

	// With a date: the answer is the stored entry, with its ID and on the day that was sent; GET shows the same
	var created v1Weight
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight",
		map[string]any{"weight": 78.4, "recorded_at": "2026-01-25"}, &created)
	if created.ID == 0 || created.Weight != 78.4 || created.RecordedAt.Format(time.RFC3339) != "2026-01-25T00:00:00Z" {
		t.Fatalf("created entry = %+v, want an ID and 78.4 on 2026-01-25", created)
	}
	day := weights(t, client, "/api/v1/weight?from=2026-01-25&to=2026-01-25")
	if len(day) != 1 || day[0].ID != created.ID || day[0].Weight != 78.4 || day[0].RecordedAt.Format("2006-01-02") != "2026-01-25" {
		t.Fatalf("entries of 2026-01-25 = %+v, want entry %d with 78.4 on that day", day, created.ID)
	}

	// Without a date the entry is stored at the current time
	before := time.Now().Add(-time.Second)
	var now v1Weight
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight", map[string]any{"weight": 78}, &now)
	after := time.Now().Add(time.Second)

	for _, entry := range janWeighIns {
		client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight",
			map[string]any{"weight": entry.weight, "recorded_at": entry.date}, nil)
	}

	// The whole history, newest first
	var all []v1Weight
	if err := json.Unmarshal(mirrored(t, client, user, http.MethodGet, "/weight", nil).Body.Bytes(), &all); err != nil {
		t.Fatal(err)
	}
	if got := weightValues(all); !slices.Equal(got, []float64{78, 78.4, 79, 80.5, 82}) {
		t.Fatalf("whole history = %v, want newest first", got)
	}
	if all[0].ID != now.ID || all[0].RecordedAt.Before(before) || all[0].RecordedAt.After(after) {
		t.Errorf("entry without a date = %+v, want entry %d stored at the current time", all[0], now.ID)
	}

	// A range, oldest first, every entry with its ID, weight and time
	const january = "/weight?from=2026-01-01&to=2026-01-31"
	var inRange []v1Weight
	if err := json.Unmarshal(mirrored(t, client, user, http.MethodGet, january, nil).Body.Bytes(), &inRange); err != nil {
		t.Fatal(err)
	}
	if got := weightValues(inRange); !slices.Equal(got, []float64{82, 80.5, 79, 78.4}) {
		t.Fatalf("january = %v, want oldest first", got)
	}
	userID := currentUserIDOf(t, client, user)
	for _, entry := range inRange {
		if entry.ID == 0 || entry.UserID != userID || entry.RecordedAt.IsZero() {
			t.Errorf("entry = %+v, want an ID, the user's own ID and a time", entry)
		}
	}
	// A malformed date is not rejected: the range is empty (the web route behaves the same)
	if rec := mirrored(t, client, user, http.MethodGet, "/weight?from=25.01.2026&to=x", nil); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != "null" {
		t.Errorf("malformed range = %d %s, want 200 null", rec.Code, rec.Body.String())
	}

	// The old dump shows the same weigh-ins in its old shape: weight and recorded_at only
	dump := dumpedWeights(t, client)
	if len(dump) != 4 {
		t.Fatalf("GET /api/v1/data weight = %v, want the 4 entries of january", dump)
	}
	for _, entry := range dump {
		if len(entry) != 2 || entry["weight"] == nil || entry["recorded_at"] == nil {
			t.Errorf("dump entry = %v, want exactly weight and recorded_at", entry)
		}
	}

	// Update replaces both values
	target := inRange[1]
	var updated v1Weight
	rec := client.expect(http.StatusOK, http.MethodPut, fmt.Sprintf("/api/v1/weight/%d", target.ID),
		map[string]any{"weight": 80.1, "recorded_at": "2026-01-16"}, &updated)
	if updated.ID != target.ID || updated.UserID != userID || updated.Weight != 80.1 ||
		updated.RecordedAt.Format("2006-01-02") != "2026-01-16" {
		t.Errorf("update answer = %s, want entry %d with 80.1 on 2026-01-16", rec.Body.String(), target.ID)
	}
	if moved := weights(t, client, "/api/v1/weight?from=2026-01-16&to=2026-01-16"); len(moved) != 1 ||
		moved[0].ID != target.ID || moved[0].Weight != 80.1 {
		t.Errorf("entries of 2026-01-16 = %+v, want the updated entry", moved)
	}
	if old := weights(t, client, "/api/v1/weight?from=2026-01-15&to=2026-01-15"); len(old) != 0 {
		t.Errorf("entries of 2026-01-15 = %+v, want none after the entry moved", old)
	}

	// The website sees what the key wrote, and the key sees what the website writes
	user.session(client)
	if got := weightValues(weights(t, client, "/api"+january)); !slices.Equal(got, []float64{82, 80.1, 79, 78.4}) {
		t.Errorf("website history = %v, want the entries written through /api/v1", got)
	}
	var fromWeb v1Weight
	client.expect(http.StatusCreated, http.MethodPost, "/api/weight",
		map[string]any{"weight": 77.7, "recorded_at": "2026-01-30"}, &fromWeb)
	user.key(client)
	if got := weights(t, client, "/api/v1/weight?from=2026-01-30&to=2026-01-30"); len(got) != 1 || got[0].ID != fromWeb.ID {
		t.Errorf("entries of 2026-01-30 = %+v, want the entry %d written by the website", got, fromWeb.ID)
	}

	// Delete: gone from the list and from the dump
	client.expect(http.StatusNoContent, http.MethodDelete, fmt.Sprintf("/api/v1/weight/%d", fromWeb.ID), nil, nil)
	client.expect(http.StatusNoContent, http.MethodDelete, fmt.Sprintf("/api/v1/weight/%d", target.ID), nil, nil)
	if got := weightValues(weights(t, client, "/api/v1"+january)); !slices.Equal(got, []float64{82, 79, 78.4}) {
		t.Errorf("january after the deletes = %v", got)
	}
	if dump := dumpedWeights(t, client); len(dump) != 3 {
		t.Errorf("GET /api/v1/data weight after the deletes = %v, want 3 entries", dump)
	}
}

// currentUserIDOf returns the user's ID and leaves the client with the API key only
func currentUserIDOf(t *testing.T, client *smokeClient, user apiUser) int {
	t.Helper()
	user.session(client)
	defer user.key(client)
	return currentUserID(t, client)
}

func TestV1WeightValidation(t *testing.T) {
	client, _, user := newV1Environment(t, "v1-weight-400@example.com")
	user.key(client)

	var entry v1Weight
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight",
		map[string]any{"weight": 80.5, "recorded_at": "2026-01-15"}, &entry)
	entryPath := fmt.Sprintf("/weight/%d", entry.ID)

	for _, method := range []string{http.MethodPost, http.MethodPut} {
		path := "/weight"
		if method == http.MethodPut {
			path = entryPath
		}
		mirroredError(t, client, user, method, path, map[string]any{"weight": 0.5}, http.StatusBadRequest, "Weight", "'min' tag")
		mirroredError(t, client, user, method, path, map[string]any{"weight": 500.1}, http.StatusBadRequest, "Weight", "'max' tag")
		mirroredError(t, client, user, method, path, map[string]any{"recorded_at": "2026-01-25"}, http.StatusBadRequest, "Weight", "'required' tag")
		mirroredError(t, client, user, method, path, rawBody(`{"weight": `), http.StatusBadRequest, "Invalid request body")
		mirroredError(t, client, user, method, path, map[string]any{"weight": 78.4, "recorded_at": "25.01.2026"},
			http.StatusBadRequest, "Invalid date format. Expected YYYY-MM-DD")
	}
	mirroredError(t, client, user, http.MethodPut, "/weight/abc", map[string]any{"weight": 80}, http.StatusBadRequest, "Invalid weight entry ID")
	mirroredError(t, client, user, http.MethodDelete, "/weight/abc", nil, http.StatusBadRequest, "Invalid weight entry ID")

	// Nothing was stored or changed
	all := weights(t, client, "/api/v1/weight")
	if len(all) != 1 || all[0].ID != entry.ID || all[0].Weight != 80.5 || all[0].RecordedAt.Format("2006-01-02") != "2026-01-15" {
		t.Errorf("history after the rejected requests = %+v, want the one untouched entry", all)
	}
}

// F1: an update without recorded_at answers 200 with the time it wrote instead of failing after the write
func TestWeightUpdateWithoutDate(t *testing.T) {
	client, _, user := newV1Environment(t, "v1-weight-f1@example.com")

	for _, route := range []struct {
		prefix string
		auth   func(*smokeClient)
	}{{"/api/weight", user.session}, {"/api/v1/weight", user.key}} {
		route.auth(client)

		var entry v1Weight
		client.expect(http.StatusCreated, http.MethodPost, route.prefix,
			map[string]any{"weight": 80.5, "recorded_at": "2026-01-15"}, &entry)
		path := fmt.Sprintf("%s/%d", route.prefix, entry.ID)

		before := time.Now().Add(-time.Second)
		var updated v1Weight
		rec := client.expect(http.StatusOK, http.MethodPut, path, map[string]any{"weight": 80}, &updated)
		after := time.Now().Add(time.Second)

		if updated.ID != entry.ID || updated.Weight != 80 {
			t.Errorf("%s: answer = %s, want entry %d with 80", route.prefix, rec.Body.String(), entry.ID)
		}
		if updated.RecordedAt.Before(before) || updated.RecordedAt.After(after) {
			t.Errorf("%s: recorded_at = %v, want the time of the update", route.prefix, updated.RecordedAt)
		}

		// The list shows the same weight and the same time
		var stored *v1Weight
		for _, listed := range weights(t, client, route.prefix) {
			if listed.ID == entry.ID {
				stored = &listed
			}
		}
		if stored == nil || stored.Weight != 80 || !stored.RecordedAt.Equal(updated.RecordedAt) {
			t.Errorf("%s: stored entry = %+v, want 80 at the answered time %v", route.prefix, stored, updated.RecordedAt)
		}
		if old := weights(t, client, route.prefix+"?from=2026-01-15&to=2026-01-15"); len(old) != 0 {
			t.Errorf("%s: entries of 2026-01-15 = %+v, want none: the entry moved to now", route.prefix, old)
		}

		client.expect(http.StatusNoContent, http.MethodDelete, path, nil, nil)
	}
}

// F2: a weight entry that does not exist or belongs to another user is a 404, the same one, and nothing changes
func TestWeightChangesOfMissingAndForeignEntries(t *testing.T) {
	client, smtpServer, other := newV1Environment(t, "v1-weight-other@example.com")
	other.session(client)
	var foreign v1Weight
	client.expect(http.StatusCreated, http.MethodPost, "/api/weight",
		map[string]any{"weight": 91, "recorded_at": "2026-01-12"}, &foreign)

	user := signUpUser(t, client, smtpServer, "v1-weight-f2@example.com")
	user.session(client)
	var own v1Weight
	client.expect(http.StatusCreated, http.MethodPost, "/api/weight",
		map[string]any{"weight": 80.5, "recorded_at": "2026-01-15"}, &own)

	const notFound = `{"message":"Weight entry not found"}`
	for _, id := range []int{foreign.ID, 999999} {
		path := fmt.Sprintf("/weight/%d", id)
		for _, request := range []struct {
			method string
			body   any
		}{
			{http.MethodPut, map[string]any{"weight": 70, "recorded_at": "2026-01-20"}},
			{http.MethodPut, map[string]any{"weight": 70}},
			{http.MethodDelete, nil},
		} {
			rec := mirrored(t, client, user, request.method, path, request.body)
			if rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != notFound {
				t.Errorf("%s %s: %d %s, want 404 %s", request.method, path, rec.Code, rec.Body.String(), notFound)
			}
		}
	}

	// Nothing changed: neither the other user's entry nor the user's own
	other.key(client)
	if got := weights(t, client, "/api/v1/weight"); len(got) != 1 || got[0].ID != foreign.ID || got[0].Weight != 91 ||
		got[0].RecordedAt.Format("2006-01-02") != "2026-01-12" {
		t.Errorf("the other user's history = %+v, want the untouched entry %d", got, foreign.ID)
	}
	user.key(client)
	if got := weights(t, client, "/api/v1/weight"); len(got) != 1 || got[0].ID != own.ID || got[0].Weight != 80.5 {
		t.Errorf("the user's history = %+v, want the untouched entry %d", got, own.ID)
	}
}

// goalBody decodes a goal answer keeping absent and null fields apart
func goalBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var goal map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &goal); err != nil || goal == nil {
		t.Fatalf("goal answer = %d %s, want a JSON object", rec.Code, rec.Body.String())
	}
	return goal
}

func TestV1WeightGoal(t *testing.T) {
	client, _, user := newV1Environment(t, "v1-goal@example.com")
	seedThroughWebsite(t, client, user, "v1-goal@example.com")
	user.key(client)
	const path = "/profile/goal"

	expectNoGoal := func(when string) {
		t.Helper()
		if rec := mirrored(t, client, user, http.MethodGet, path, nil); rec.Code != http.StatusOK ||
			strings.TrimSpace(rec.Body.String()) != "null" {
			t.Errorf("%s: GET goal = %d %s, want 200 null", when, rec.Code, rec.Body.String())
		}
	}
	expectNoGoal("no goal yet")

	// A goal started on a past day takes the weight recorded on that day or before it
	rec := client.expect(http.StatusOK, http.MethodPut, "/api/v1"+path,
		map[string]any{"target_weight": 70, "start_date": "2026-01-17"}, nil)
	goal := goalBody(t, rec)
	if goal["target_weight"] != 70.0 || goal["start_date"] != "2026-01-17" || goal["initial_weight_at_goal"] != 80.5 ||
		goal["current_weight"] != 79.0 || goal["is_gaining"] != false {
		t.Fatalf("new goal = %s", rec.Body.String())
	}
	if _, has := goal["target_date"]; has || goal["days_remaining"] != nil || goal["estimated_completion"] == nil {
		t.Errorf("goal without a deadline = %s, want no target_date, null days_remaining and an estimate", rec.Body.String())
	}
	goalSetAt := goal["goal_set_at"]

	// The website and the key see the same goal
	if seen := goalBody(t, mirrored(t, client, user, http.MethodGet, path, nil)); seen["target_weight"] != 70.0 ||
		seen["goal_set_at"] != goalSetAt {
		t.Errorf("goal read back = %v", seen)
	}
	var profile map[string]any
	user.session(client)
	client.expect(http.StatusOK, http.MethodGet, "/api/profile", nil, &profile)
	user.key(client)
	if profile["target_weight"] != 70.0 || profile["initial_weight_at_goal"] != 80.5 {
		t.Errorf("website profile = %v, want the goal set with the key", profile)
	}

	// An edit with a deadline keeps the start
	rec = client.expect(http.StatusOK, http.MethodPut, "/api/v1"+path,
		map[string]any{"target_weight": 71.5, "target_date": "2099-12-31"}, nil)
	edited := goalBody(t, rec)
	if edited["target_weight"] != 71.5 || !strings.HasPrefix(fmt.Sprint(edited["target_date"]), "2099-12-31") ||
		edited["days_remaining"] == nil || edited["goal_set_at"] != goalSetAt || edited["initial_weight_at_goal"] != 80.5 ||
		edited["start_date"] != "2026-01-17" {
		t.Errorf("edited goal = %s, want the deadline and the original start", rec.Body.String())
	}

	// Every rejected request answers like the web route and leaves the goal as it is
	today := time.Now().UTC().Format("2006-01-02")
	for _, rejected := range []struct {
		body any
		want string
	}{
		{map[string]any{"target_weight": 29.9}, "'min' tag"},
		{map[string]any{"target_weight": 300.1}, "'max' tag"},
		{map[string]any{"target_date": "2099-12-31"}, "'required' tag"},
		{rawBody(`{"target_weight": `), "Invalid request"},
		{map[string]any{"target_weight": 70, "target_date": "2020-01-01"}, "Target date must be in the future"},
		{map[string]any{"target_weight": 70, "start_date": "2099-01-01"}, "Start date must not be in the future"},
		{map[string]any{"target_weight": 70, "target_date": "31.12.2099"}, "Invalid goal parameters"},
		{map[string]any{"target_weight": 70, "start_date": "not-a-date"}, "Invalid goal parameters"},
		{map[string]any{"target_weight": 70, "start_date": today, "target_date": today}, ""},
	} {
		parts := []string{}
		if rejected.want != "" {
			parts = append(parts, rejected.want)
		}
		mirroredError(t, client, user, http.MethodPut, path, rejected.body, http.StatusBadRequest, parts...)
	}
	if unchanged := mirrored(t, client, user, http.MethodGet, path, nil); unchanged.Body.String() != rec.Body.String() {
		t.Errorf("goal after the rejected requests = %s, want it unchanged: %s", unchanged.Body.String(), rec.Body.String())
	}

	// An edit without target_date removes the deadline and keeps the start
	rec = client.expect(http.StatusOK, http.MethodPut, "/api/v1"+path, map[string]any{"target_weight": 71.5}, nil)
	noDeadline := goalBody(t, rec)
	if _, has := noDeadline["target_date"]; has || noDeadline["goal_set_at"] != goalSetAt || noDeadline["initial_weight_at_goal"] != 80.5 {
		t.Errorf("goal without target_date = %s, want no deadline and the original start", rec.Body.String())
	}

	// start_date moves the start and re-reads the initial weight
	rec = client.expect(http.StatusOK, http.MethodPut, "/api/v1"+path,
		map[string]any{"target_weight": 71, "start_date": "2026-01-20"}, nil)
	if moved := goalBody(t, rec); moved["start_date"] != "2026-01-20" || moved["initial_weight_at_goal"] != 79.0 {
		t.Errorf("moved goal = %s, want the start 2026-01-20 from 79", rec.Body.String())
	}

	// Clear, with and without a goal
	client.expect(http.StatusNoContent, http.MethodDelete, "/api/v1"+path, nil, nil)
	expectNoGoal("after clear")
	if rec := mirrored(t, client, user, http.MethodDelete, path, nil); rec.Code != http.StatusNoContent {
		t.Errorf("clear without a goal = %d %s, want 204", rec.Code, rec.Body.String())
	}
	expectNoGoal("after the second clear")
}

// A goal needs a weigh-in; one added with the API key is enough
func TestV1WeightGoalNeedsAWeighIn(t *testing.T) {
	client, _, user := newV1Environment(t, "v1-goal-empty@example.com")
	user.key(client)

	mirroredError(t, client, user, http.MethodPut, "/profile/goal", map[string]any{"target_weight": 70},
		http.StatusBadRequest, "No weight data available. Please add a weight entry first.")
	if rec := client.do(http.MethodGet, "/api/v1/profile/goal", nil); strings.TrimSpace(rec.Body.String()) != "null" {
		t.Errorf("goal after the rejected request = %s, want null", rec.Body.String())
	}

	var entry v1Weight
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight", map[string]any{"weight": 80}, &entry)
	rec := client.expect(http.StatusOK, http.MethodPut, "/api/v1/profile/goal", map[string]any{"target_weight": 85}, nil)
	if goal := goalBody(t, rec); goal["initial_weight_at_goal"] != 80.0 || goal["is_gaining"] != true {
		t.Errorf("goal = %s, want a gaining goal from 80", rec.Body.String())
	}

	// A goal whose weigh-ins are all gone cannot show progress
	client.expect(http.StatusNoContent, http.MethodDelete, fmt.Sprintf("/api/v1/weight/%d", entry.ID), nil, nil)
	mirroredError(t, client, user, http.MethodGet, "/profile/goal", nil, http.StatusBadRequest, "No weight data available")
}

func TestV1ProfileIsReadOnly(t *testing.T) {
	const email = "v1-profile@example.com"
	client, _, user := newV1Environment(t, email)
	seedThroughWebsite(t, client, user, email)

	rec := mirrored(t, client, user, http.MethodGet, "/profile", nil)
	const want = `{"first_name":"Ann","last_name":"Lee","email":"v1-profile@example.com","age":40,"height":180,` +
		`"weight":79,"gender":"male","language":"en_US","activity_level":"moderate"}`
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("profile = %d %s, want %s", rec.Code, rec.Body.String(), want)
	}

	// The goal fields appear while a goal is set
	client.expect(http.StatusOK, http.MethodPut, "/api/v1/profile/goal", map[string]any{"target_weight": 70}, nil)
	var withGoal map[string]any
	if err := json.Unmarshal(mirrored(t, client, user, http.MethodGet, "/profile", nil).Body.Bytes(), &withGoal); err != nil ||
		withGoal["target_weight"] != 70.0 || withGoal["goal_set_at"] == nil || withGoal["initial_weight_at_goal"] != 79.0 {
		t.Errorf("profile with a goal = %v (%v)", withGoal, err)
	}
	client.expect(http.StatusNoContent, http.MethodDelete, "/api/v1/profile/goal", nil, nil)

	// No method changes the profile with an API key, with or without a session next to it
	change := completeProfile(email)
	change["height"] = 181
	change["first_name"] = "Changed"
	for _, auth := range []struct {
		name          string
		token, apiKey string
	}{{"key only", "", user.apiKey}, {"key and session", user.token, user.apiKey}} {
		client.token, client.apiKey = auth.token, auth.apiKey
		for _, method := range []string{http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete} {
			rec := client.do(method, "/api/v1/profile", change)
			if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s: %s /api/v1/profile = %d %s, want 404 or 405", auth.name, method, rec.Code, rec.Body.String())
			}
			if contentType := rec.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
				t.Errorf("%s: %s /api/v1/profile Content-Type = %q, want JSON", auth.name, method, contentType)
			}
		}
	}
	if rec := mirrored(t, client, user, http.MethodGet, "/profile", nil); strings.TrimSpace(rec.Body.String()) != want {
		t.Errorf("profile after the attempts = %s, want it unchanged: %s", rec.Body.String(), want)
	}

	// The website still changes it
	user.session(client)
	var changed map[string]any
	client.expect(http.StatusOK, http.MethodPut, "/api/profile", change, &changed)
	if changed["height"] != 181.0 || changed["first_name"] != "Changed" {
		t.Errorf("web profile update = %v, want height 181", changed)
	}
	user.key(client)
	var seen map[string]any
	client.expect(http.StatusOK, http.MethodGet, "/api/v1/profile", nil, &seen)
	if seen["height"] != 181.0 {
		t.Errorf("profile read with the key = %v, want the height changed on the website", seen)
	}
}

func TestV1HealthMetrics(t *testing.T) {
	const email = "v1-metrics@example.com"
	client, _, user := newV1Environment(t, email)
	user.key(client)

	// Neither height nor weigh-ins
	const incomplete = `{"health_status":"incomplete_data"}`
	if rec := mirrored(t, client, user, http.MethodGet, "/metrics", nil); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != incomplete {
		t.Errorf("metrics of an empty profile = %d %s, want %s", rec.Code, rec.Body.String(), incomplete)
	}
	// A weigh-in without a height is still incomplete
	var first v1Weight
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight", map[string]any{"weight": 90, "recorded_at": "2026-01-05"}, &first)
	var metrics map[string]any
	client.expect(http.StatusOK, http.MethodGet, "/api/v1/metrics", nil, &metrics)
	if _, has := metrics["bmi"]; has || metrics["health_status"] != "incomplete_data" {
		t.Errorf("metrics without a height = %v, want incomplete_data and no bmi", metrics)
	}
	client.expect(http.StatusNoContent, http.MethodDelete, fmt.Sprintf("/api/v1/weight/%d", first.ID), nil, nil)

	// The complete profile: 79 kg at 180 cm
	seedThroughWebsite(t, client, user, email)
	metrics = nil
	if err := json.Unmarshal(mirrored(t, client, user, http.MethodGet, "/metrics", nil).Body.Bytes(), &metrics); err != nil {
		t.Fatal(err)
	}
	if metrics["bmi"] != 24.4 || metrics["bmi_category"] != "normal" || metrics["activity_level"] != "moderate" ||
		metrics["health_status"] != "healthy_weight" {
		t.Errorf("metrics = %v, want bmi 24.4, normal, moderate, healthy_weight", metrics)
	}
	bmr, _ := metrics["bmr"].(float64)
	tdee, _ := metrics["tdee"].(float64)
	if bmr <= 0 || tdee <= bmr {
		t.Errorf("bmr = %v, tdee = %v; want both, the tdee above the bmr", metrics["bmr"], metrics["tdee"])
	}

	// A new weigh-in changes the values
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight", map[string]any{"weight": 100}, nil)
	var heavier map[string]any
	client.expect(http.StatusOK, http.MethodGet, "/api/v1/metrics", nil, &heavier)
	if heavier["bmi"] != 30.9 || heavier["bmi_category"] == "normal" || heavier["bmr"] == metrics["bmr"] {
		t.Errorf("metrics after a weigh-in of 100 kg = %v, want bmi 30.9 and another bmr", heavier)
	}
}

type reportData struct {
	WeightHistory []struct {
		Date   string  `json:"date"`
		Weight float64 `json:"weight"`
	} `json:"weight_history"`
	CalorieHistory []struct {
		Date     string `json:"date"`
		Calories int    `json:"calories"`
	} `json:"calorie_history"`
}

// byDate returns the report rows as maps: the server lists the days in no particular order
func (r reportData) byDate() (weights map[string]float64, calories map[string]int) {
	weights, calories = map[string]float64{}, map[string]int{}
	for _, row := range r.WeightHistory {
		weights[row.Date] = row.Weight
	}
	for _, row := range r.CalorieHistory {
		calories[row.Date] = row.Calories
	}
	return weights, calories
}

// report reads the report of the path on both routes and fails when they differ in more than the order of the days
func report(t *testing.T, client *smokeClient, user apiUser, path string) reportData {
	t.Helper()
	var web, v1 reportData
	user.session(client)
	client.expect(http.StatusOK, http.MethodGet, "/api"+path, nil, &web)
	user.key(client)
	client.expect(http.StatusOK, http.MethodGet, "/api/v1"+path, nil, &v1)

	webWeights, webCalories := web.byDate()
	v1Weights, v1Calories := v1.byDate()
	if fmt.Sprint(webWeights, webCalories) != fmt.Sprint(v1Weights, v1Calories) ||
		len(v1.WeightHistory) != len(v1Weights) || len(v1.CalorieHistory) != len(v1Calories) {
		t.Errorf("GET %s: /api/v1 answers %+v, the web route %+v", path, v1, web)
	}
	return v1
}

func TestV1Reports(t *testing.T) {
	client, _, user := newV1Environment(t, "v1-reports@example.com")
	seedThroughWebsite(t, client, user, "v1-reports@example.com")
	user.key(client)

	// A second weigh-in on one day, one outside the range, and meals on two days
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight", map[string]any{"weight": 81.5, "recorded_at": "2026-01-15"}, nil)
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight", map[string]any{"weight": 77, "recorded_at": "2026-02-10"}, nil)
	meal := func(datetime string, kcal, weight float64) {
		t.Helper()
		client.expect(http.StatusCreated, http.MethodPost, "/api/v1/food", map[string]any{"meal_datetime": datetime, "items": []any{
			map[string]any{"new_ingredient": map[string]any{"name": "Dish", "kcal_per_100g": kcal}, "weight": weight, "one_off": true}}}, nil)
	}
	meal("2026-01-15T08:00:00Z", 100, 300)
	meal("2026-01-15T19:00:00Z", 200, 250)
	meal("2026-01-20T12:00:00Z", 150, 200)
	meal("2026-02-10T12:00:00Z", 100, 100)

	weightByDay, caloriesByDay := report(t, client, user, "/reports/data?from=2026-01-01&to=2026-01-31").byDate()
	if want := map[string]float64{"2026-01-10": 82, "2026-01-15": 81, "2026-01-20": 79}; fmt.Sprint(weightByDay) != fmt.Sprint(want) {
		t.Errorf("weight_history = %v, want the daily averages %v", weightByDay, want)
	}
	if want := map[string]int{"2026-01-15": 800, "2026-01-20": 300}; fmt.Sprint(caloriesByDay) != fmt.Sprint(want) {
		t.Errorf("calorie_history = %v, want the daily totals %v", caloriesByDay, want)
	}

	// Without parameters, and with only one of them: the last 30 days
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight", map[string]any{"weight": 76}, nil)
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/food", map[string]any{"items": []any{
		map[string]any{"new_ingredient": map[string]any{"name": "Now", "kcal_per_100g": 100}, "weight": 120, "one_off": true}}}, nil)
	for _, path := range []string{"/reports/data", "/reports/data?from=2026-01-01"} {
		recent := report(t, client, user, path)
		if len(recent.WeightHistory) != 1 || recent.WeightHistory[0].Weight != 76 ||
			len(recent.CalorieHistory) != 1 || recent.CalorieHistory[0].Calories != 120 {
			t.Errorf("GET %s = %+v, want only today's weigh-in and meal", path, recent)
		}
	}

	// The old dump and the report live next to each other
	client.expect(http.StatusOK, http.MethodGet, "/api/v1/data?type=both&from=2026-01-01&to=2026-01-31", nil, nil)

	// An empty range has empty lists, not null
	if rec := mirrored(t, client, user, http.MethodGet, "/reports/data?from=2020-01-01&to=2020-01-31", nil); strings.TrimSpace(rec.Body.String()) !=
		`{"weight_history":[],"calorie_history":[]}` {
		t.Errorf("empty report = %s", rec.Body.String())
	}
}

// v1Routes are the ten routes this API mirrors; the paths with an ID use the given weight entry
func v1Routes(weightID int) []struct {
	method, path string
	body         any
} {
	entry := fmt.Sprintf("/weight/%d", weightID)
	return []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/weight", nil},
		{http.MethodPost, "/weight", map[string]any{"weight": 60, "recorded_at": "2026-01-02"}},
		{http.MethodPut, entry, map[string]any{"weight": 61, "recorded_at": "2026-01-03"}},
		{http.MethodDelete, entry, nil},
		{http.MethodGet, "/profile/goal", nil},
		{http.MethodPut, "/profile/goal", map[string]any{"target_weight": 60}},
		{http.MethodDelete, "/profile/goal", nil},
		{http.MethodGet, "/profile", nil},
		{http.MethodGet, "/metrics", nil},
		{http.MethodGet, "/reports/data", nil},
	}
}

// state is everything the ten routes can read or change for the user
func state(t *testing.T, client *smokeClient, user apiUser) string {
	t.Helper()
	user.session(client)
	var parts []string
	for _, path := range []string{"/api/weight", "/api/profile", "/api/profile/goal", "/api/metrics"} {
		parts = append(parts, stable(client.expect(http.StatusOK, http.MethodGet, path, nil, nil).Body.String()))
	}
	return strings.Join(parts, "\n")
}

func TestV1RoutesRequireAPIKey(t *testing.T) {
	const email = "v1-auth@example.com"
	client, _, user := newV1Environment(t, email)
	seedThroughWebsite(t, client, user, email)
	client.expect(http.StatusOK, http.MethodPut, "/api/profile/goal", map[string]any{"target_weight": 70}, nil)
	entryID := weights(t, client, "/api/weight")[0].ID

	var revoked struct {
		ID  int    `json:"id"`
		Key string `json:"key"`
	}
	client.expect(http.StatusCreated, http.MethodPost, "/api/api-keys", map[string]any{"name": "old"}, &revoked)
	client.expect(http.StatusOK, http.MethodPost, fmt.Sprintf("/api/api-keys/%d/revoke", revoked.ID), nil, nil)
	before := state(t, client, user)

	for _, route := range v1Routes(entryID) {
		for _, auth := range []struct{ name, token, apiKey string }{
			{"a website session only", user.token, ""},
			{"nothing", "", ""},
			{"an unknown key", "", "invalid-key"},
			{"a revoked key", "", revoked.Key},
		} {
			client.token, client.apiKey = auth.token, auth.apiKey
			if rec := client.do(route.method, "/api/v1"+route.path, route.body); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s /api/v1%s with %s: %d %s, want 401", route.method, route.path, auth.name, rec.Code, rec.Body.String())
			}
		}

		// The web route did not start accepting API keys
		user.key(client)
		if rec := client.do(route.method, "/api"+route.path, route.body); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s /api%s with only an API key: %d %s, want 401", route.method, route.path, rec.Code, rec.Body.String())
		}
	}
	// The profile update of the website does not accept a key either, and the preferences stay closed for keys
	user.key(client)
	client.expect(http.StatusUnauthorized, http.MethodPut, "/api/profile", completeProfile(email), nil)
	client.expect(http.StatusUnauthorized, http.MethodGet, "/api/preferences/reports", nil, nil)

	if after := state(t, client, user); after != before {
		t.Errorf("the rejected requests changed the data:\nbefore: %s\nafter:  %s", before, after)
	}
}

// The key of one user never reads or changes the data of another one
func TestV1RoutesAreScopedToTheKeyOwner(t *testing.T) {
	const otherEmail, email = "v1-owner-b@example.com", "v1-owner-a@example.com"
	client, smtpServer, other := newV1Environment(t, otherEmail)
	seedThroughWebsite(t, client, other, otherEmail)
	client.expect(http.StatusOK, http.MethodPut, "/api/profile/goal", map[string]any{"target_weight": 75}, nil)
	otherEntryID := weights(t, client, "/api/weight")[0].ID
	other.key(client)
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/food", map[string]any{"meal_datetime": "2026-01-15T12:00:00Z", "items": []any{
		map[string]any{"new_ingredient": map[string]any{"name": "Dish", "kcal_per_100g": 100}, "weight": 500, "one_off": true}}}, nil)
	otherBefore := state(t, client, other)
	otherReport := report(t, client, other, "/reports/data?from=2026-01-01&to=2026-01-31")

	// The new user has nothing: every read is empty although the other user has data
	user := signUpUser(t, client, smtpServer, email)
	user.key(client)
	for path, want := range map[string]string{
		"/weight":                               "null",
		"/weight?from=2026-01-01&to=2026-01-31": "null",
		"/profile/goal":                         "null",
		"/metrics":                              `{"health_status":"incomplete_data"}`,
		"/reports/data?from=2026-01-01&to=2026-01-31": `{"weight_history":[],"calorie_history":[]}`,
	} {
		if rec := client.expect(http.StatusOK, http.MethodGet, "/api/v1"+path, nil, nil); strings.TrimSpace(rec.Body.String()) != want {
			t.Errorf("GET %s of a new user = %s, want %s", path, rec.Body.String(), want)
		}
	}
	var profile map[string]any
	client.expect(http.StatusOK, http.MethodGet, "/api/v1/profile", nil, &profile)
	if profile["email"] != email || profile["first_name"] != nil || profile["weight"] != nil {
		t.Errorf("profile of the new user = %v, want its own empty profile", profile)
	}

	// Every write stays with the key's owner
	for _, route := range v1Routes(otherEntryID) {
		client.do(route.method, "/api/v1"+route.path, route.body)
	}
	if got := weights(t, client, "/api/v1/weight"); len(got) != 1 || got[0].Weight != 60 {
		t.Errorf("the user's history = %+v, want only its own entry", got)
	}

	if after := state(t, client, other); after != otherBefore {
		t.Errorf("the other user's data changed:\nbefore: %s\nafter:  %s", otherBefore, after)
	}
	otherWeights, otherCalories := report(t, client, other, "/reports/data?from=2026-01-01&to=2026-01-31").byDate()
	wantWeights, wantCalories := otherReport.byDate()
	if fmt.Sprint(otherWeights, otherCalories) != fmt.Sprint(wantWeights, wantCalories) {
		t.Errorf("the other user's report changed: %v %v", otherWeights, otherCalories)
	}
}

// Nothing but the mirrored routes appears under /api/v1
func TestV1ExposesNothingElse(t *testing.T) {
	client, _, user := newV1Environment(t, "v1-exposure@example.com")
	user.key(client)

	for _, path := range []string{"/ai/status", "/ai/analyze", "/export", "/preferences/reports", "/api-keys", "/auth/me",
		"/skills/food-log/download", "/calories", "/weight/1/extra", "/profile/goal/extra", "/reports", "/languages"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			rec := client.do(method, "/api/v1"+path, map[string]any{})
			if rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != `{"message":"Not Found"}` {
				t.Errorf("%s /api/v1%s = %d %s, want the JSON 404", method, path, rec.Code, rec.Body.String())
			}
			if contentType := rec.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
				t.Errorf("%s /api/v1%s Content-Type = %q, want JSON", method, path, contentType)
			}
		}
	}
}

// The api-v1 limiter covers the new routes themselves: with a valid key and one client address every route answers
// on its real handler within the burst (a server without the route would answer 404 here), and once the shared
// burst is used up every one of them answers 429
func TestV1RateLimitCoversTheNewRoutes(t *testing.T) {
	// The plain smoke environment: all requests come from one address and the limiter is not bypassed
	client, smtpServer := newSmokeEnvironment(t)
	user := signUpUser(t, client, smtpServer, "v1-limit@example.com")
	user.session(client)
	client.expect(http.StatusCreated, http.MethodPost, "/api/weight", map[string]any{"weight": 80, "recorded_at": "2026-01-15"}, nil)
	user.key(client)

	type route struct {
		method, path string
		body         any
		wantStatus   int
	}
	// One round uses each of the ten routes once and leaves the data as it was; two rounds are exactly the burst
	round := func(entryID int) []route {
		entry := fmt.Sprintf("/api/v1/weight/%d", entryID)
		return []route{
			{http.MethodGet, "/api/v1/weight", nil, http.StatusOK},
			{http.MethodPut, entry, map[string]any{"weight": 61, "recorded_at": "2026-01-03"}, http.StatusOK},
			{http.MethodGet, "/api/v1/profile/goal", nil, http.StatusOK},
			{http.MethodPut, "/api/v1/profile/goal", map[string]any{"target_weight": 60}, http.StatusOK},
			{http.MethodDelete, "/api/v1/profile/goal", nil, http.StatusNoContent},
			{http.MethodGet, "/api/v1/profile", nil, http.StatusOK},
			{http.MethodGet, "/api/v1/metrics", nil, http.StatusOK},
			{http.MethodGet, "/api/v1/reports/data", nil, http.StatusOK},
			{http.MethodDelete, entry, nil, http.StatusNoContent},
		}
	}
	if perRound := len(round(0)) + 1; 2*perRound != apiV1RateBurst {
		t.Fatalf("two rounds are %d requests, the burst is %d: adjust the scenario", 2*perRound, apiV1RateBurst)
	}

	start := time.Now()
	var routes []route
	for range 2 {
		var created v1Weight
		post := route{http.MethodPost, "/api/v1/weight", map[string]any{"weight": 60, "recorded_at": "2026-01-02"}, http.StatusCreated}
		client.expect(post.wantStatus, post.method, post.path, post.body, &created)
		routes = append([]route{post}, round(created.ID)...)
		for _, r := range routes[1:] {
			if rec := client.do(r.method, r.path, r.body); rec.Code != r.wantStatus {
				t.Fatalf("%s %s within the burst: %d %s, want %d", r.method, r.path, rec.Code, rec.Body.String(), r.wantStatus)
			}
		}
	}

	// The burst is used up: the same ten routes, with the same valid key, are limited now. The bucket gets one
	// request back per interval, so a slow run may let that many through, never more
	passed := 0
	for _, r := range routes {
		rec := client.do(r.method, r.path, r.body)
		if rec.Code != http.StatusTooManyRequests {
			passed++
			continue
		}
		expectError(t, rec, http.StatusTooManyRequests, "Too many requests")
	}
	if refilled := int(time.Since(start) / apiV1RateInterval); passed > refilled {
		t.Errorf("%d of the %d requests over the burst were not limited, at most %d could be refilled", passed, len(routes), refilled)
	}
}
