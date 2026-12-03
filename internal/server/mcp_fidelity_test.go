package server

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	skillfiles "ypeskov/kkal-tracker/internal/skill"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A tool answer is read by a model as a fact, so the answer of a write must be what is stored: these tests compare
// every write answer with the next read of the same record, and check what a tool answer may differ in from the
// /api/v1 answer (no user_id, the source of the activity level, rounded calculated numbers).

// exactJSON normalizes a JSON text (key order, spacing) and keeps every number and string as it is written, so that
// "2020-01-01T00:00:00Z" and the same moment in another form, or 80 and 80.0, are different answers
func exactJSON(t *testing.T, raw string) string {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("not JSON: %s", raw)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// objectOf decodes a JSON object with its numbers as written
func objectOf(t *testing.T, raw string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		t.Fatalf("not a JSON object: %s", raw)
	}
	return object
}

// objectByID returns the object with the id from a JSON list, as it is written there
func objectByID(t *testing.T, list string, id int) string {
	t.Helper()
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(list), &items); err != nil {
		t.Fatalf("not a JSON list: %s", list)
	}
	for _, item := range items {
		var entry struct {
			ID int `json:"id"`
		}
		if err := json.Unmarshal(item, &entry); err != nil {
			t.Fatalf("invalid item %s: %v", item, err)
		}
		if entry.ID == id {
			return string(item)
		}
	}
	t.Fatalf("no object with id %d in %s", id, list)
	return ""
}

// keysOf returns the sorted keys of a JSON object
func keysOf(t *testing.T, raw string) []string {
	t.Helper()
	object := objectOf(t, raw)
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// without returns the JSON object without the keys
func without(t *testing.T, raw string, keys ...string) string {
	t.Helper()
	object := objectOf(t, raw)
	for _, key := range keys {
		delete(object, key)
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// field returns one member of a JSON object as it is written
func field(t *testing.T, raw, key string) string {
	t.Helper()
	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &object); err != nil {
		t.Fatalf("not a JSON object: %s", raw)
	}
	return string(object[key])
}

var weighInKeys = []string{"created_at", "id", "recorded_at", "weight"}

// --- add_weight, edit_weight: the answer is the object list_weights shows

func TestMCPWeightWritesAnswerTheStoredWeighIn(t *testing.T) {
	env, client, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)

	list := func() string { return session.ok("list_weights", map[string]any{"all": true}, nil) }
	sameAsListed := func(what, answer string, id int) {
		t.Helper()
		if listed := objectByID(t, list(), id); exactJSON(t, answer) != exactJSON(t, listed) {
			t.Errorf("%s = %s\nlist_weights shows %s", what, answer, listed)
		}
		if keys := keysOf(t, answer); !slices.Equal(keys, weighInKeys) {
			t.Errorf("%s has the keys %v, want %v", what, keys, weighInKeys)
		}
		if strings.Contains(answer, "user_id") {
			t.Errorf("%s exposes user_id: %s", what, answer)
		}
	}

	// A past day: the answer has that day, not the time of the call
	var added struct {
		ID         int    `json:"id"`
		RecordedAt string `json:"recorded_at"`
		CreatedAt  string `json:"created_at"`
	}
	answer := session.ok("add_weight", map[string]any{"weight": 100, "date": "2020-01-01"}, &added)
	if added.RecordedAt != "2020-01-01T00:00:00Z" {
		t.Errorf("add_weight for 2020-01-01: recorded_at = %q, want 2020-01-01T00:00:00Z; answer: %s", added.RecordedAt, answer)
	}
	// created_at is the column value: whole seconds of the insert, in UTC
	createdAt, err := time.Parse("2006-01-02T15:04:05Z", added.CreatedAt)
	if err != nil || time.Since(createdAt) > time.Minute || time.Since(createdAt) < -time.Minute {
		t.Errorf("add_weight: created_at = %q, want the time of the insert in whole seconds (UTC)", added.CreatedAt)
	}
	sameAsListed("add_weight", answer, added.ID)

	// An entry created earlier: the edit answers its real created_at and the new day
	if _, err := client.db.Exec(`UPDATE weight_history SET created_at = '2019-12-31 08:30:00' WHERE id = ?`, added.ID); err != nil {
		t.Fatal(err)
	}
	var edited struct {
		ID         int     `json:"id"`
		Weight     float64 `json:"weight"`
		RecordedAt string  `json:"recorded_at"`
		CreatedAt  string  `json:"created_at"`
	}
	answer = session.ok("edit_weight", map[string]any{"id": added.ID, "weight": 99.5, "date": "2020-01-02"}, &edited)
	if edited.ID != added.ID || edited.Weight != 99.5 || edited.RecordedAt != "2020-01-02T00:00:00Z" || edited.CreatedAt != "2019-12-31T08:30:00Z" {
		t.Errorf("edit_weight = %s, want 99.5 on 2020-01-02T00:00:00Z, created at 2019-12-31T08:30:00Z", answer)
	}
	sameAsListed("edit_weight", answer, added.ID)

	// The list itself: the four keys per weigh-in, no user_id
	listed := list()
	if strings.Contains(listed, "user_id") || !slices.Equal(keysOf(t, objectByID(t, listed, added.ID)), weighInKeys) {
		t.Errorf("list_weights = %s, want {id, weight, recorded_at, created_at} per weigh-in", listed)
	}

	// A second weigh-in and its edit, one after the other in one session
	answer = session.ok("add_weight", map[string]any{"weight": 98.25, "date": "2020-02-29"}, &added)
	sameAsListed("the second add_weight", answer, added.ID)
	answer = session.ok("edit_weight", map[string]any{"id": added.ID, "weight": 98.25, "date": "2020-03-01"}, nil)
	sameAsListed("the second edit_weight", answer, added.ID)

	// A missing weigh-in is still the tool error, and nothing changes
	before := stored(t, client, user)
	if text := session.fails("edit_weight", map[string]any{"id": 999999, "weight": 80, "date": "2020-01-02"}); text != "Weight entry not found" {
		t.Errorf("edit_weight of a missing weigh-in = %q", text)
	}
	unchanged(t, client, user, before, "edit_weight of a missing weigh-in")
}

// POST and PUT of the weight routes answer the stored row too, with user_id as before: /api/v1 and the website
func TestWeightWriteAnswersAreTheStoredRows(t *testing.T) {
	client, _, user := newV1Environment(t, "weight-fidelity@example.com")
	userID := currentUserIDOf(t, client, user)
	routeKeys := []string{"created_at", "id", "recorded_at", "user_id", "weight"}

	for _, prefix := range []string{"/api/v1/weight", "/api/weight"} {
		if prefix == "/api/weight" {
			user.session(client)
		} else {
			user.key(client)
		}
		check := func(what string, rec interface{ String() string }, wantRecordedAt string) int {
			t.Helper()
			answer := strings.TrimSpace(rec.String())
			var entry struct {
				ID         int    `json:"id"`
				UserID     int    `json:"user_id"`
				RecordedAt string `json:"recorded_at"`
				CreatedAt  string `json:"created_at"`
			}
			if err := json.Unmarshal([]byte(answer), &entry); err != nil {
				t.Fatalf("%s: %v: %s", what, err, answer)
			}
			listed := objectByID(t, client.expect(http.StatusOK, http.MethodGet, prefix, nil, nil).Body.String(), entry.ID)
			if exactJSON(t, answer) != exactJSON(t, listed) {
				t.Errorf("%s = %s\nGET %s shows %s", what, answer, prefix, listed)
			}
			// The shape of the routes is unchanged: the five keys, the caller's user_id
			if keys := keysOf(t, answer); !slices.Equal(keys, routeKeys) || entry.UserID != userID {
				t.Errorf("%s = %s, want the keys %v and user_id %d", what, answer, routeKeys, userID)
			}
			if wantRecordedAt != "" && entry.RecordedAt != wantRecordedAt {
				t.Errorf("%s: recorded_at = %q, want %q", what, entry.RecordedAt, wantRecordedAt)
			}
			if strings.HasPrefix(entry.CreatedAt, "0001-") {
				t.Errorf("%s: created_at is a zero time: %s", what, answer)
			}
			return entry.ID
		}

		rec := client.expect(http.StatusCreated, http.MethodPost, prefix, map[string]any{"weight": 100, "recorded_at": "2020-01-01"}, nil)
		id := check("POST "+prefix+" with a day", rec.Body, "2020-01-01T00:00:00Z")

		if _, err := client.db.Exec(`UPDATE weight_history SET created_at = '2019-12-31 08:30:00' WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
		rec = client.expect(http.StatusOK, http.MethodPut, fmt.Sprintf("%s/%d", prefix, id), map[string]any{"weight": 99.5, "recorded_at": "2020-01-02"}, nil)
		check("PUT "+prefix+" with a day", rec.Body, "2020-01-02T00:00:00Z")
		if got := field(t, rec.Body.String(), "created_at"); got != `"2019-12-31T08:30:00Z"` {
			t.Errorf("PUT %s: created_at = %s, want the one of the entry, 2019-12-31T08:30:00Z", prefix, got)
		}

		// Without a day the current time is stored, and the answer is that stored time
		before := time.Now().Add(-time.Second)
		rec = client.expect(http.StatusCreated, http.MethodPost, prefix, map[string]any{"weight": 98}, nil)
		id = check("POST "+prefix+" without a day", rec.Body, "")
		var now v1Weight
		if err := json.Unmarshal(rec.Body.Bytes(), &now); err != nil || now.RecordedAt.Before(before) || now.RecordedAt.After(time.Now().Add(time.Second)) {
			t.Errorf("POST %s without a day: recorded_at = %v (%v), want the current time", prefix, now.RecordedAt, err)
		}
		rec = client.expect(http.StatusOK, http.MethodPut, fmt.Sprintf("%s/%d", prefix, id), map[string]any{"weight": 97.5}, nil)
		check("PUT "+prefix+" without a day", rec.Body, "")
	}
}

// --- add_meal, edit_entry: the entries of the answer are the objects list_entries shows

func TestMCPFoodWritesAnswerTheStoredEntries(t *testing.T) {
	env, client, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)
	user.session(client)
	bread := addIngredient(t, client, "Хлеб ржаной", 250)

	listed := func(day string, id int) string {
		t.Helper()
		return objectByID(t, session.ok("list_entries", map[string]any{"from": day}, nil), id)
	}
	// sameAsListed compares every entry of a meal answer with list_entries; ingredient_id and ingredient_created
	// belong to the write answer only
	sameAsListed := func(what, answer string) (ids []int) {
		t.Helper()
		var meal struct {
			Entries []json.RawMessage `json:"entries"`
			Day     string            `json:"day"`
		}
		if err := json.Unmarshal([]byte(answer), &meal); err != nil || len(meal.Entries) == 0 {
			t.Fatalf("%s = %s (%v), want entries", what, answer, err)
		}
		for _, raw := range meal.Entries {
			var entry struct {
				ID int `json:"id"`
			}
			if err := json.Unmarshal(raw, &entry); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, entry.ID)
			stored := listed(meal.Day, entry.ID)
			if got := without(t, string(raw), "ingredient_id", "ingredient_created"); got != exactJSON(t, stored) {
				t.Errorf("%s, entry %d = %s\nlist_entries shows %s", what, entry.ID, got, stored)
			}
			// The time of the meal is the same text, not only the same moment
			if got, want := field(t, string(raw), "meal_datetime"), field(t, stored, "meal_datetime"); got != want {
				t.Errorf("%s, entry %d: meal_datetime = %s, list_entries shows %s", what, entry.ID, got, want)
			}
		}
		return ids
	}

	items := func() []map[string]any {
		return []map[string]any{
			{"ingredient_id": bread, "weight": 60, "kcal_per_100g": 260, "fiber": 6},
			{"new_ingredient": map[string]any{"name": "Паста " + strconv.Itoa(int(time.Now().UnixNano())), "kcal_per_100g": 180.5, "fats": 7.25}, "weight": 312.5, "one_off": true},
		}
	}
	// With a UTC offset, with Z, with fractions of a second, and without a time (the meal is "now")
	for name, mealDatetime := range map[string]any{
		"a UTC offset":          "2026-03-10T12:00:00+02:00",
		"a negative offset":     "2026-03-10T23:30:00-05:00",
		"Z":                     "2026-03-11T08:15:00Z",
		"fractions of a second": "2026-03-11T08:15:00.123456+03:00",
		"no meal_datetime":      nil,
	} {
		arguments := map[string]any{"items": items()}
		if mealDatetime != nil {
			arguments["meal_datetime"] = mealDatetime
		}
		answer := session.ok("add_meal", arguments, nil)
		ids := sameAsListed("add_meal with "+name, answer)
		if len(ids) != 2 {
			t.Fatalf("add_meal with %s stored %d entries, want 2", name, len(ids))
		}

		// edit_entry: a changed weight keeps the time, a changed time moves the entry; both answers are the stored entry
		for _, change := range []map[string]any{
			{"id": ids[0], "weight": 75.5},
			{"id": ids[0], "meal_datetime": "2026-03-12T07:45:00+03:00", "fats": 1.5},
		} {
			var result struct {
				Entry json.RawMessage `json:"entry"`
				Day   string          `json:"day"`
			}
			editAnswer := session.ok("edit_entry", change, &result)
			stored := listed(result.Day, ids[0])
			if exactJSON(t, string(result.Entry)) != exactJSON(t, stored) {
				t.Errorf("edit_entry %v after add_meal with %s = %s\nlist_entries shows %s", change, name, editAnswer, stored)
			}
		}
	}
}

// --- add_ingredient, edit_ingredient: the answer is the row of list_ingredients

func TestMCPIngredientWritesAnswerTheStoredRow(t *testing.T) {
	env, _, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)

	// tableRow returns the cells of the ingredient in list_ingredients
	tableRow := func(id int) []string {
		t.Helper()
		rows, _ := tableRows(t, session.ok("list_ingredients", nil, nil))
		for _, row := range rows {
			if cells := strings.Split(row, "\t"); cells[0] == strconv.Itoa(id) {
				return cells
			}
		}
		t.Fatalf("ingredient %d is not in the list", id)
		return nil
	}
	// sameAsRow compares the JSON of an ingredient with its row: id, name, the five values; a missing key is "-"
	sameAsRow := func(what, ingredient string, wantTimesUsed bool) {
		t.Helper()
		object := objectOf(t, ingredient)
		id, _ := object["id"].(json.Number).Int64()
		cells := tableRow(int(id))
		if cells[1] != object["name"] {
			t.Errorf("%s: name = %v, the list shows %q", what, object["name"], cells[1])
		}
		for i, key := range []string{"kcal_per_100g", "fats", "carbs", "proteins", "fiber"} {
			want := "-"
			if value, has := object[key]; has {
				want = value.(json.Number).String()
			}
			if cells[2+i] != want {
				t.Errorf("%s: %s = %s, the list shows %s", what, key, want, cells[2+i])
			}
		}
		if wantTimesUsed {
			if timesUsed, has := object["times_used"]; !has || timesUsed.(json.Number).String() != cells[7] {
				t.Errorf("%s: times_used = %v, the list shows %s", what, timesUsed, cells[7])
			}
		}
	}

	var created struct {
		ID int `json:"id"`
	}
	answer := session.ok("add_ingredient", map[string]any{"name": "Творог 5%", "kcal_per_100g": 121.5, "fats": 5, "proteins": 17.2, "fiber": 0}, &created)
	sameAsRow("add_ingredient", answer, true)
	answer = session.ok("add_ingredient", map[string]any{"name": "Гречка", "kcal_per_100g": 343}, nil)
	sameAsRow("add_ingredient without nutrients", answer, true)

	var edited struct {
		Ingredient json.RawMessage `json:"ingredient"`
	}
	session.ok("edit_ingredient", map[string]any{"id": created.ID, "kcal_per_100g": 119.25, "carbs": 1.8}, &edited)
	sameAsRow("edit_ingredient", string(edited.Ingredient), false)
	session.ok("edit_ingredient", map[string]any{"id": created.ID, "name": "Творог пять процентов", "fiber": 0.4}, &edited)
	sameAsRow("edit_ingredient with a new name", string(edited.Ingredient), false)

	// An ingredient that is in use: times_used of the add answer is the one of the list (the statistics go by name)
	session.ok("add_meal", map[string]any{"meal_datetime": "2026-03-10T12:00:00Z", "items": []map[string]any{
		{"new_ingredient": map[string]any{"name": "Сырники", "kcal_per_100g": 220}, "weight": 150, "one_off": true}}}, nil)
	answer = session.ok("add_ingredient", map[string]any{"name": "Сырники", "kcal_per_100g": 220, "fats": 9}, nil)
	sameAsRow("add_ingredient of a food that was logged before", answer, true)
	if field(t, answer, "times_used") != "1" {
		t.Errorf("add_ingredient of a food logged once = %s, want times_used 1", answer)
	}
}

// --- set_goal: the answer is the next get_goal

func TestMCPSetGoalAnswersWhatGetGoalShows(t *testing.T) {
	env, client, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)
	seedThroughWebsite(t, client, user, "mcp-a@example.com")
	future := time.Now().UTC().AddDate(0, 6, 0).Format("2006-01-02")

	// With a deadline: the whole text
	for _, arguments := range []map[string]any{
		{"target_weight": 75, "target_date": future},
		{"target_weight": 74.5, "target_date": future, "start_date": "2026-01-10"},
	} {
		set := session.ok("set_goal", arguments, nil)
		if got := session.ok("get_goal", nil, nil); got != set {
			t.Errorf("set_goal %v = %s\nget_goal shows %s", arguments, set, got)
		}
		if !strings.Contains(set, `"target_date":"`+future) {
			t.Errorf("set_goal %v = %s, want the deadline %s", arguments, set, future)
		}
	}

	// Without a deadline: every field except estimated_completion, which is counted from the clock of each call
	for _, arguments := range []map[string]any{
		{"target_weight": 74, "no_target_date": true},
		{"target_weight": 73, "no_target_date": true, "start_date": "2026-01-10"},
	} {
		set := session.ok("set_goal", arguments, nil)
		get := session.ok("get_goal", nil, nil)
		if got, want := without(t, set, "estimated_completion"), without(t, get, "estimated_completion"); got != want {
			t.Errorf("set_goal %v = %s\nget_goal shows %s", arguments, set, get)
		}
		// The estimate itself is the same day in both answers
		setDay, getDay := field(t, set, "estimated_completion"), field(t, get, "estimated_completion")
		if len(setDay) < 11 || len(getDay) < 11 || setDay[:11] != getDay[:11] {
			t.Errorf("estimated_completion: set_goal %s, get_goal %s; want the same day", setDay, getDay)
		}
	}
}

// --- get_metrics: the source of the activity level

func TestMCPMetricsMarkTheActivityLevel(t *testing.T) {
	const email = "mcp-a@example.com"
	env, client, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)

	profile := func(change func(map[string]any)) {
		t.Helper()
		body := completeProfile(email)
		change(body)
		user.session(client)
		client.expect(http.StatusOK, http.MethodPut, "/api/profile", body, nil)
	}
	// routes returns the answers of the two metrics routes, which must not get the marker
	routes := func() string {
		t.Helper()
		user.key(client)
		v1 := strings.TrimSpace(client.expect(http.StatusOK, http.MethodGet, "/api/v1/metrics", nil, nil).Body.String())
		user.session(client)
		web := strings.TrimSpace(client.expect(http.StatusOK, http.MethodGet, "/api/metrics", nil, nil).Body.String())
		if v1 != web {
			t.Errorf("/api/v1/metrics = %s, /api/metrics = %s; want the same answer", v1, web)
		}
		if strings.Contains(v1, "activity_level_source") {
			t.Errorf("/api/v1/metrics has the marker of the tool: %s", v1)
		}
		return v1
	}

	session.ok("add_weight", map[string]any{"weight": 146.4, "date": "2026-01-30"}, nil)

	// No age and no gender: no tdee, so neither the level nor its source
	profile(func(body map[string]any) { delete(body, "age"); delete(body, "gender") })
	metrics := session.ok("get_metrics", nil, nil)
	if strings.Contains(metrics, "activity_level") || strings.Contains(metrics, "tdee") || !strings.Contains(metrics, `"bmi":`) {
		t.Errorf("get_metrics without age and gender = %s, want a bmi and neither tdee, activity_level nor activity_level_source", metrics)
	}
	if got := routes(); strings.Contains(got, "activity_level") {
		t.Errorf("/api/v1/metrics without age and gender = %s", got)
	}

	// A complete profile without an activity level: sedentary is assumed, and the answer says so.
	// 146.4 kg, 180 cm, 40 years, male: bmr 2394, tdee 2394 * 1.2, which is not a round float
	profile(func(body map[string]any) { delete(body, "activity_level") })
	if got := session.ok("get_profile", nil, nil); !strings.Contains(got, `"activity_level":null`) {
		t.Fatalf("get_profile = %s, want no activity level", got)
	}
	const assumed = `{"bmi":45.2,"bmi_category":"obese_class_3","bmr":2394,"tdee":2873,"activity_level":"sedentary",` +
		`"activity_level_source":"default","health_status":"significantly_above_healthy_weight"}`
	if metrics = session.ok("get_metrics", nil, nil); metrics != assumed {
		t.Errorf("get_metrics without an activity level = %s\nwant %s", metrics, assumed)
	}
	// The routes keep their answer: the unrounded tdee and no marker
	const assumedByRoutes = `{"bmi":45.2,"bmi_category":"obese_class_3","bmr":2394,"tdee":2872.7999999999997,"activity_level":"sedentary",` +
		`"health_status":"significantly_above_healthy_weight"}`
	if got := routes(); got != assumedByRoutes {
		t.Errorf("/api/v1/metrics without an activity level = %s\nwant it unchanged: %s", got, assumedByRoutes)
	}

	// The level of the profile
	profile(func(body map[string]any) { body["activity_level"] = "moderate" })
	const chosen = `{"bmi":45.2,"bmi_category":"obese_class_3","bmr":2394,"tdee":3711,"activity_level":"moderate",` +
		`"activity_level_source":"profile","health_status":"significantly_above_healthy_weight"}`
	if metrics = session.ok("get_metrics", nil, nil); metrics != chosen {
		t.Errorf("get_metrics with an activity level = %s\nwant %s", metrics, chosen)
	}
	const chosenByRoutes = `{"bmi":45.2,"bmi_category":"obese_class_3","bmr":2394,"tdee":3710.7000000000003,"activity_level":"moderate",` +
		`"health_status":"significantly_above_healthy_weight"}`
	if got := routes(); got != chosenByRoutes {
		t.Errorf("/api/v1/metrics with an activity level = %s\nwant it unchanged: %s", got, chosenByRoutes)
	}
	// sedentary chosen by the user is the profile's level, not an assumption
	profile(func(body map[string]any) { body["activity_level"] = "sedentary" })
	if metrics = session.ok("get_metrics", nil, nil); !strings.Contains(metrics, `"activity_level":"sedentary","activity_level_source":"profile"`) {
		t.Errorf("get_metrics with sedentary chosen = %s, want the source profile", metrics)
	}

	// The description tells the model about the marker and the assumption
	description := toolDescription(t, session, "get_metrics")
	for _, part := range []string{"activity_level_source", `"default"`, `"profile"`, "ASSUMED", "website"} {
		if !strings.Contains(description, part) {
			t.Errorf("the description of get_metrics does not mention %q: %s", part, description)
		}
	}
	if description := toolDescription(t, session, "add_weight"); strings.Contains(description, "current time") ||
		!strings.Contains(description, "stored weigh-in") || !strings.Contains(description, "list_weights") {
		t.Errorf("the description of add_weight = %s, want it to say that the answer is the stored weigh-in", description)
	}
}

// toolDescription returns the description of a tool as the client lists it
func toolDescription(t *testing.T, session *mcpSession, name string) string {
	t.Helper()
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == name {
			return tool.Description
		}
	}
	t.Fatalf("no tool %s", name)
	return ""
}

// --- Rounding of calculated numbers

func TestMCPRoundsCalculatedNumbers(t *testing.T) {
	const email = "mcp-a@example.com"
	env, client, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)
	user.session(client)
	body := completeProfile(email)
	delete(body, "activity_level")
	client.expect(http.StatusOK, http.MethodPut, "/api/profile", body, nil)

	// The weigh-ins of the goal: 147.5, 147 and 146.4 kg on days 0, 10 and 20. Their least-squares line starts at
	// 147.51666666666665 kg and falls by 0.054999999999999716 kg per day.
	for _, entry := range []struct {
		weight float64
		date   string
	}{{147.5, "2026-01-10"}, {147, "2026-01-20"}, {146.4, "2026-01-30"}} {
		session.ok("add_weight", map[string]any{"weight": entry.weight, "date": entry.date}, nil)
	}
	future := time.Now().UTC().AddDate(0, 6, 0).Format("2006-01-02")

	type progress struct {
		CurrentWeight      float64      `json:"current_weight"`
		WeightToGo         json.Number  `json:"weight_to_go"`
		WeightLost         json.Number  `json:"weight_lost"`
		DailyDeficitNeeded *json.Number `json:"daily_deficit_needed"`
		Trend              *struct {
			StartWeight json.Number `json:"start_weight"`
			KgPerDay    json.Number `json:"kg_per_day"`
		} `json:"trend"`
	}
	decode := func(raw string) progress {
		t.Helper()
		var result progress
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&result); err != nil {
			t.Fatalf("goal progress %s: %v", raw, err)
		}
		return result
	}
	wholeNumber := regexp.MustCompile(`^-?\d+$`)

	for _, arguments := range []map[string]any{
		{"target_weight": 140, "target_date": future, "start_date": "2026-01-10"},
		{"target_weight": 140, "no_target_date": true, "start_date": "2026-01-10"},
	} {
		set := session.ok("set_goal", arguments, nil)
		get := session.ok("get_goal", nil, nil)
		user.key(client)
		viaV1 := strings.TrimSpace(client.expect(http.StatusOK, http.MethodGet, "/api/v1/profile/goal", nil, nil).Body.String())

		// The route keeps the raw line
		if !strings.Contains(viaV1, `"trend":{"start_weight":147.51666666666665,"kg_per_day":-0.054999999999999716}`) {
			t.Errorf("/api/v1/profile/goal = %s, want the unrounded trend as before", viaV1)
		}
		for tool, answer := range map[string]string{"set_goal": set, "get_goal": get} {
			if !strings.Contains(answer, `"trend":{"start_weight":147.52,"kg_per_day":-0.055}`) {
				t.Errorf("%s %v = %s, want the trend 147.52 kg and -0.055 kg per day", tool, arguments, answer)
			}
			goal := decode(answer)
			if goal.WeightToGo.String() != "6.4" || goal.WeightLost.String() != "1.1" {
				t.Errorf("%s %v: weight_to_go = %s, weight_lost = %s; want 6.4 and 1.1", tool, arguments, goal.WeightToGo, goal.WeightLost)
			}
			_, hasDeadline := arguments["target_date"]
			if hasDeadline != (goal.DailyDeficitNeeded != nil) || (hasDeadline && !wholeNumber.MatchString(goal.DailyDeficitNeeded.String())) {
				t.Errorf("%s %v: daily_deficit_needed in %s, want a whole number with a deadline and null without one", tool, arguments, answer)
			}
			// Everything else is the answer of the route: only the trend differs for this goal
			if got, want := without(t, answer, "trend", "estimated_completion"), without(t, viaV1, "trend", "estimated_completion"); got != want {
				t.Errorf("%s %v = %s\nwant the /api/v1 answer apart from the rounded trend: %s", tool, arguments, answer, viaV1)
			}
			// A stored value is not rounded: the current weight is the weight of the latest weigh-in
			var listed []struct {
				Weight float64 `json:"weight"`
			}
			session.ok("list_weights", map[string]any{"all": true}, &listed)
			if goal.CurrentWeight != listed[0].Weight || goal.CurrentWeight != 146.4 {
				t.Errorf("%s: current_weight = %v, the latest weigh-in in list_weights is %v", tool, goal.CurrentWeight, listed[0].Weight)
			}
		}
	}

	// get_metrics: whole calories; the route keeps 2872.7999999999997
	if metrics := session.ok("get_metrics", nil, nil); !strings.Contains(metrics, `"bmr":2394,"tdee":2873,`) {
		t.Errorf("get_metrics = %s, want bmr 2394 and tdee 2873", metrics)
	}
	user.key(client)
	if viaV1 := client.expect(http.StatusOK, http.MethodGet, "/api/v1/metrics", nil, nil).Body.String(); !strings.Contains(viaV1, `"tdee":2872.7999999999997`) {
		t.Errorf("/api/v1/metrics = %s, want the unrounded tdee as before", viaV1)
	}

	// get_report: the average of several weigh-ins of a day is rounded to 2 decimals; a day with one weigh-in shows
	// that stored value, whatever its decimals
	for _, entry := range []struct {
		weight float64
		date   string
	}{{80.1, "2026-02-01"}, {80.2, "2026-02-01"}, {80.4, "2026-02-01"}, {80.125, "2026-02-02"}, {80.1, "2026-02-03"}, {80.2, "2026-02-03"}} {
		session.ok("add_weight", map[string]any{"weight": entry.weight, "date": entry.date}, nil)
	}
	const wantReport = `{"weight_history":[{"date":"2026-02-01","weight":80.23},{"date":"2026-02-02","weight":80.125},` +
		`{"date":"2026-02-03","weight":80.15}],"calorie_history":[]}`
	if got := session.ok("get_report", map[string]any{"from": "2026-02-01", "to": "2026-02-03"}, nil); got != wantReport {
		t.Errorf("get_report = %s\nwant %s", got, wantReport)
	}
	var viaV1 reportData
	client.expect(http.StatusOK, http.MethodGet, "/api/v1/reports/data?from=2026-02-01&to=2026-02-03", nil, &viaV1)
	routeWeights, _ := viaV1.byDate()
	if want := (80.1 + 80.2 + 80.4) / 3; routeWeights["2026-02-01"] != want || routeWeights["2026-02-02"] != 80.125 || math.Round(want*100)/100 == want {
		t.Errorf("/api/v1/reports/data = %+v, want the unrounded average %v as before", viaV1.WeightHistory, want)
	}
}

// --- All 19 tools in one session: no user_id anywhere, no calculated number with float noise

func TestMCPNoToolAnswerExposesUserIDOrFloatNoise(t *testing.T) {
	const email = "mcp-a@example.com"
	env, client, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)
	user.session(client)
	body := completeProfile(email)
	delete(body, "activity_level")
	client.expect(http.StatusOK, http.MethodPut, "/api/profile", body, nil)

	answers := map[string][]string{}
	call := func(tool string, arguments map[string]any, out any) string {
		t.Helper()
		text := session.ok(tool, arguments, out)
		answers[tool] = append(answers[tool], text)
		return text
	}
	future := time.Now().UTC().AddDate(0, 6, 0).Format("2006-01-02")

	var weighIn, extra struct {
		ID int `json:"id"`
	}
	call("add_weight", map[string]any{"weight": 147.5, "date": "2026-01-10"}, nil)
	call("add_weight", map[string]any{"weight": 147.3, "date": "2026-01-20"}, &weighIn)
	call("add_weight", map[string]any{"weight": 146.4, "date": "2026-01-30"}, nil)
	call("add_weight", map[string]any{"weight": 146.7, "date": "2026-01-30"}, nil)
	call("add_weight", map[string]any{"weight": 146.8, "date": "2026-01-30"}, &extra)
	call("edit_weight", map[string]any{"id": weighIn.ID, "weight": 147, "date": "2026-01-20"}, nil)
	call("list_weights", map[string]any{"all": true}, nil)
	call("get_report", map[string]any{"from": "2026-01-01", "to": "2026-01-31"}, nil)
	call("delete_weight", map[string]any{"id": extra.ID}, nil)
	call("set_goal", map[string]any{"target_weight": 140, "target_date": future, "start_date": "2026-01-10"}, nil)
	call("get_goal", nil, nil)
	call("set_goal", map[string]any{"target_weight": 139.9, "no_target_date": true}, nil)
	call("get_goal", nil, nil)
	call("get_profile", nil, nil)
	call("get_metrics", nil, nil)

	var ingredient struct {
		ID int `json:"id"`
	}
	call("add_ingredient", map[string]any{"name": "Творог", "kcal_per_100g": 121.5, "fats": 5, "proteins": 17.2}, &ingredient)
	call("edit_ingredient", map[string]any{"id": ingredient.ID, "kcal_per_100g": 119.3}, nil)
	call("list_ingredients", nil, nil)
	var meal mcpMeal
	call("add_meal", map[string]any{"meal_datetime": "2026-03-10T12:00:00+02:00", "items": []map[string]any{
		{"ingredient_id": ingredient.ID, "weight": 133.3},
		{"new_ingredient": map[string]any{"name": "Сырники", "kcal_per_100g": 220.7, "fats": 9.1, "carbs": 20.3, "proteins": 14.9, "fiber": 0.5}, "weight": 151.7},
	}}, &meal)
	call("list_entries", map[string]any{"from": meal.Day}, nil)
	call("get_totals", map[string]any{"day": meal.Day, "meal_entry_ids": []int{meal.Entries[0].ID, meal.Entries[1].ID},
		"expect_meal_kcal": meal.TotalCalories, "expect_day_kcal": *meal.DayTotalCalories}, nil)
	call("edit_entry", map[string]any{"id": meal.Entries[0].ID, "weight": 141.1}, nil)
	call("delete_entry", map[string]any{"id": meal.Entries[1].ID}, nil)
	call("delete_ingredient", map[string]any{"id": ingredient.ID}, nil)
	call("clear_goal", nil, nil)

	// Every tool of the server was called
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 19 {
		t.Errorf("the server lists %d tools, want 19", len(tools.Tools))
	}
	for _, tool := range tools.Tools {
		if len(answers[tool.Name]) == 0 {
			t.Errorf("the tool %s was not called", tool.Name)
		}
	}

	// The values that went in have at most one decimal, so a longer number in an answer is float noise of a
	// calculation: kg_per_day may have 4 decimals, every other number 2
	userID := userIDByEmail(t, client, email)
	longNumber := regexp.MustCompile(`\d\.\d{3,}`)
	longPace := regexp.MustCompile(`"kg_per_day":-?\d+\.\d{5,}`)
	pace := regexp.MustCompile(`"kg_per_day":-?\d+\.\d{1,4}\b`)
	quoted := regexp.MustCompile(`"[^"]*"`)
	fraction := regexp.MustCompile(`"(tdee|bmr|daily_deficit_needed|calories|total_calories|day_total_calories|kcal)":-?\d+\.`)
	for tool, texts := range answers {
		for _, text := range texts {
			if strings.Contains(text, "user_id") || strings.Contains(text, "UserID") {
				t.Errorf("%s exposes user_id: %s", tool, text)
			}
			// Texts (names, timestamps) are not numbers of the answer
			numbers := quoted.ReplaceAllString(pace.ReplaceAllString(text, ""), `""`)
			if longNumber.MatchString(numbers) || longPace.MatchString(text) {
				t.Errorf("%s has a number with more decimals than allowed: %s", tool, text)
			}
			if fraction.MatchString(text) {
				t.Errorf("%s has calories that are not a whole number: %s", tool, text)
			}
		}
	}
	// The fixture does produce noise where the routes keep it: the check above is not empty
	user.key(client)
	if viaV1 := client.expect(http.StatusOK, http.MethodGet, "/api/v1/metrics", nil, nil).Body.String(); !longNumber.MatchString(viaV1) {
		t.Errorf("/api/v1/metrics = %s: the fixture has no float noise", viaV1)
	}
	// And the weight routes still return the user's own id
	if viaV1 := client.expect(http.StatusOK, http.MethodGet, "/api/v1/weight", nil, nil).Body.String(); !strings.Contains(viaV1, fmt.Sprintf(`"user_id":%d`, userID)) {
		t.Errorf("/api/v1/weight = %s, want user_id %d as before", viaV1, userID)
	}
}

// --- The differences a tool answer may have from the /api/v1 answer. Everything else is compared as it is.

// roundedTo is the rounding of the tools for a calculated number
func roundedTo(value any, decimals int) any {
	number, ok := value.(float64)
	if !ok {
		// null or absent stays what it is
		return value
	}
	scale := math.Pow10(decimals)
	return math.Round(number*scale) / scale
}

// weighInsAsTool is the /api/v1 list of weigh-ins the way the weight tools answer it: without user_id, which every
// entry of the route has
func weighInsAsTool(t *testing.T, viaV1 string) string {
	t.Helper()
	var entries []map[string]any
	if err := json.Unmarshal([]byte(viaV1), &entries); err != nil {
		t.Fatalf("not a list of weigh-ins: %s", viaV1)
	}
	for _, entry := range entries {
		if _, has := entry["user_id"]; !has {
			t.Errorf("the /api/v1 weigh-in %v has no user_id: the shape of the route changed", entry)
		}
		delete(entry, "user_id")
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// goalAsTool is the /api/v1 goal progress the way get_goal and set_goal answer it: the calculated kilograms with
// 2 decimals, the pace with 4, the deficit as whole calories
func goalAsTool(t *testing.T, viaV1 string) string {
	t.Helper()
	var goal map[string]any
	if err := json.Unmarshal([]byte(viaV1), &goal); err != nil {
		t.Fatalf("not a goal: %s", viaV1)
	}
	goal["weight_to_go"] = roundedTo(goal["weight_to_go"], 2)
	goal["weight_lost"] = roundedTo(goal["weight_lost"], 2)
	goal["daily_deficit_needed"] = roundedTo(goal["daily_deficit_needed"], 0)
	if trend, ok := goal["trend"].(map[string]any); ok {
		trend["start_weight"] = roundedTo(trend["start_weight"], 2)
		trend["kg_per_day"] = roundedTo(trend["kg_per_day"], 4)
	}
	encoded, err := json.Marshal(goal)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// metricsAsTool is the /api/v1 metrics the way get_metrics answers them: whole calories, and the source of the
// activity level next to a tdee
func metricsAsTool(t *testing.T, viaV1, source string) string {
	t.Helper()
	var metrics map[string]any
	if err := json.Unmarshal([]byte(viaV1), &metrics); err != nil {
		t.Fatalf("not metrics: %s", viaV1)
	}
	if _, has := metrics["activity_level_source"]; has {
		t.Errorf("/api/v1/metrics has the marker of the tool: %s", viaV1)
	}
	if _, has := metrics["bmr"]; has {
		metrics["bmr"] = roundedTo(metrics["bmr"], 0)
	}
	if _, has := metrics["tdee"]; has {
		metrics["tdee"] = roundedTo(metrics["tdee"], 0)
		metrics["activity_level_source"] = source
	}
	encoded, err := json.Marshal(metrics)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// --- Both deliveries on one server: the tools and the downloaded client answer a weight write with the stored row

func TestWeightWritesOfBothDeliveriesAnswerTheStoredRow(t *testing.T) {
	script, session, client, user := newParityEnv(t, "fidelity-both@example.com")
	userID := currentUserIDOf(t, client, user)

	// One MCP session: a weigh-in for a past day, its edit, the list
	var viaTool struct {
		ID int `json:"id"`
	}
	added := session.ok("add_weight", map[string]any{"weight": 100, "date": "2020-01-01"}, &viaTool)
	edited := session.ok("edit_weight", map[string]any{"id": viaTool.ID, "weight": 99.5, "date": "2020-01-02"}, nil)
	listed := session.ok("list_weights", map[string]any{"all": true}, nil)
	if exactJSON(t, edited) != exactJSON(t, objectByID(t, listed, viaTool.ID)) || strings.Contains(added+edited+listed, "user_id") {
		t.Errorf("edit_weight = %s\nlist_weights = %s\nwant the same weigh-in, without user_id", edited, listed)
	}
	if got := without(t, added, "weight", "recorded_at"); got != without(t, edited, "weight", "recorded_at") {
		t.Errorf("add_weight = %s, edit_weight = %s: want the same id and created_at", added, edited)
	}
	if field(t, added, "recorded_at") != `"2020-01-01T00:00:00Z"` || field(t, edited, "recorded_at") != `"2020-01-02T00:00:00Z"` {
		t.Errorf("add_weight = %s, edit_weight = %s: want the days that were passed", added, edited)
	}

	// The downloaded client: add-weight and edit-weight print the stored entry of /api/v1, user_id included
	storedByClient := func(id int) string {
		t.Helper()
		return objectByID(t, script.ok("weights", "--all"), id)
	}
	var viaScript struct {
		ID     int `json:"id"`
		UserID int `json:"user_id"`
	}
	printed := script.ok("add-weight", "--weight", "80.1", "--date", "2020-03-05")
	if err := json.Unmarshal([]byte(printed), &viaScript); err != nil || viaScript.UserID != userID {
		t.Fatalf("add-weight printed %s (%v), want the entry with user_id %d", printed, err, userID)
	}
	if exactJSON(t, printed) != exactJSON(t, storedByClient(viaScript.ID)) || field(t, printed, "recorded_at") != `"2020-03-05T00:00:00Z"` {
		t.Errorf("add-weight printed %s\nweights shows %s", printed, storedByClient(viaScript.ID))
	}
	createdAt := field(t, printed, "created_at")
	printed = script.ok("edit-weight", strconv.Itoa(viaScript.ID), "--weight", "80.3", "--date", "2020-03-06")
	if exactJSON(t, printed) != exactJSON(t, storedByClient(viaScript.ID)) || field(t, printed, "recorded_at") != `"2020-03-06T00:00:00Z"` ||
		field(t, printed, "created_at") != createdAt || field(t, printed, "user_id") != strconv.Itoa(userID) {
		t.Errorf("edit-weight printed %s\nweights shows %s; want the stored entry with the created_at %s", printed, storedByClient(viaScript.ID), createdAt)
	}

	// What one delivery wrote the other shows as the same weigh-in
	if got, want := objectByID(t, session.ok("list_weights", map[string]any{"all": true}, nil), viaScript.ID),
		without(t, printed, "user_id"); exactJSON(t, got) != want {
		t.Errorf("list_weights shows %s, the client printed %s", got, printed)
	}
}

// --- The skill version of a build that knows the commit of the template: <date>+<commit> in both deliveries

func TestSkillVersionWithABuildCommit(t *testing.T) {
	previous := skillfiles.TemplateCommit
	skillfiles.TemplateCommit = "8ef32b6"
	t.Cleanup(func() { skillfiles.TemplateCommit = previous })

	script, session, _, _ := newParityEnv(t, "skill-commit@example.com")
	want := templateSkillVersion(t) + "+8ef32b6"

	// The downloaded client prints it and still works with its key
	if got := strings.TrimSpace(script.ok("version")); got != want {
		t.Errorf("the downloaded client prints the version %q, want %q", got, want)
	}
	if got := strings.TrimSpace(script.ok("weights", "--all")); got != "[]" {
		t.Errorf("the downloaded client with the build commit: weights = %q, want []", got)
	}
	// The MCP server states the same version
	if got := session.InitializeResult().ServerInfo.Version; got != want {
		t.Errorf("the MCP server version = %q, want %q", got, want)
	}
	resource, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: mcpSkillURI})
	if err != nil || len(resource.Contents) != 1 || !strings.Contains(resource.Contents[0].Text, "The version of this skill is "+want+".") {
		t.Errorf("the MCP skill does not state the version %q (%v)", want, err)
	}
}

// A trend that is flat up to float noise (a slope of -2.8e-15 kg per day) is answered as 0, never as -0
func TestMCPGoalTrendHasNoNegativeZero(t *testing.T) {
	env, client, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)

	for _, entry := range []struct {
		weight float64
		date   string
	}{{80.2, "2026-01-10"}, {80.0, "2026-01-11"}, {80.3, "2026-01-12"}, {80.1, "2026-01-13"}} {
		session.ok("add_weight", map[string]any{"weight": entry.weight, "date": entry.date}, nil)
	}
	set := session.ok("set_goal", map[string]any{"target_weight": 75, "no_target_date": true, "start_date": "2026-01-10"}, nil)
	get := session.ok("get_goal", nil, nil)
	for tool, answer := range map[string]string{"set_goal": set, "get_goal": get} {
		if !strings.Contains(answer, `"kg_per_day":0}`) {
			t.Errorf("%s = %s, want the flat trend as kg_per_day 0", tool, answer)
		}
	}
	// The fixture is the one that has the noise: the route keeps the raw slope
	user.key(client)
	if viaV1 := client.expect(http.StatusOK, http.MethodGet, "/api/v1/profile/goal", nil, nil).Body.String(); !strings.Contains(viaV1, `"kg_per_day":-`) {
		t.Errorf("/api/v1/profile/goal = %s: the fixture has no negative noise in the slope", viaV1)
	}
}

// A build-time commit that is not a commit id breaks nothing: both skills are served, with the date as the version
func TestSkillVersionWithAnInvalidBuildCommit(t *testing.T) {
	previous := skillfiles.TemplateCommit
	skillfiles.TemplateCommit = `8ef32b6"; rm -rf /`
	t.Cleanup(func() { skillfiles.TemplateCommit = previous })

	script, session, _, _ := newParityEnv(t, "skill-bad-commit@example.com")
	want := templateSkillVersion(t)

	if got := strings.TrimSpace(script.ok("version")); got != want {
		t.Errorf("the downloaded client prints the version %q, want the date %q", got, want)
	}
	if got := strings.TrimSpace(script.ok("weights", "--all")); got != "[]" {
		t.Errorf("the downloaded client with an invalid build commit: weights = %q, want []", got)
	}
	if got := session.InitializeResult().ServerInfo.Version; got != want {
		t.Errorf("the MCP server version = %q, want the date %q", got, want)
	}
	resource, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: mcpSkillURI})
	if err != nil || len(resource.Contents) != 1 || !strings.Contains(resource.Contents[0].Text, "The version of this skill is "+want+".") ||
		strings.Contains(resource.Contents[0].Text, "rm -rf") {
		t.Errorf("the MCP skill with an invalid build commit does not state the version %q (%v)", want, err)
	}
	session.ok("list_weights", nil, nil)
}
