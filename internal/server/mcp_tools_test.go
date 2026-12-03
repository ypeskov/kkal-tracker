package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/config"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// newMCPToolUsers is newMCPUsers for the tests of the tools: the per-IP limits of the other routes are out of the
// way (every request gets its own address); the per-user limit of the MCP endpoint still applies, so a test stays
// below its burst per user
func newMCPToolUsers(t *testing.T, configure func(*config.Config)) (*mcpEnv, *smokeClient, apiUser, apiUser) {
	t.Helper()
	env, client, userA, userB := newMCPUsers(t, discardLogger(), configure)
	withoutRateLimit(client)
	return env, client, userA, userB
}

// stored returns everything the user has, as /api/v1 answers it with the user's key: the ingredient list, the
// diary, the weigh-ins and the goal. Two equal snapshots mean that nothing was stored, changed or deleted.
func stored(t *testing.T, client *smokeClient, user apiUser) string {
	t.Helper()
	token, key := client.token, client.apiKey
	defer func() { client.token, client.apiKey = token, key }()
	user.key(client)

	var snapshot strings.Builder
	for _, path := range []string{
		"/api/v1/ingredients", "/api/v1/data?type=food&from=2000-01-01&to=2100-01-01", "/api/v1/weight", "/api/v1/profile/goal",
	} {
		rec := client.expect(http.StatusOK, http.MethodGet, path, nil, nil)
		// stable: the estimated completion of a goal without a deadline is counted from the time of the request
		snapshot.WriteString(path + " " + stable(strings.TrimSpace(rec.Body.String())) + "\n")
	}
	return snapshot.String()
}

// unchanged fails when the stored data of the user differs from the snapshot taken before
func unchanged(t *testing.T, client *smokeClient, user apiUser, before, after string) {
	t.Helper()
	if got := stored(t, client, user); got != before {
		t.Errorf("%s: the stored data changed:\nbefore: %s\nafter:  %s", after, before, got)
	}
}

var idFields = regexp.MustCompile(`"(id|ingredient_id)":\d+`)

// withoutIDs replaces the IDs of a JSON text, to compare the answers of two users
func withoutIDs(text string) string {
	return idFields.ReplaceAllString(text, `"$1":0`)
}

// compactJSON normalizes a JSON text (key order, spacing), to compare two answers by content
func compactJSON(t *testing.T, raw string) string {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatalf("not JSON: %s", raw)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// --- add_meal

func TestMCPAddMeal(t *testing.T) {
	env, client, userA, userB := newMCPToolUsers(t, nil)
	session := env.connect(userA.apiKey)

	// Both users get the same ingredient; B logs through /api/v1, A through MCP
	ids := make(map[apiUser]int)
	for _, user := range []apiUser{userA, userB} {
		user.session(client)
		ids[user] = addIngredient(t, client, "Хлеб ржаной", 250)
	}
	meal := func(breadID int) map[string]any {
		return map[string]any{
			"meal_datetime": "2026-03-10T12:00:00+02:00",
			"items": []map[string]any{
				{"ingredient_id": breadID, "weight": 60, "kcal_per_100g": 260, "fiber": 6},
				{"new_ingredient": map[string]any{"name": "Сырники", "kcal_per_100g": 220, "fats": 9, "carbs": 20, "proteins": 14, "fiber": 0.5}, "weight": 150},
				{"new_ingredient": map[string]any{"name": "Паста карбонара", "kcal_per_100g": 180}, "weight": 300, "one_off": true},
			},
		}
	}

	userB.key(client)
	viaV1 := client.expect(http.StatusCreated, http.MethodPost, "/api/v1/food", meal(ids[userB]), nil)

	var result mcpMeal
	text := session.ok("add_meal", meal(ids[userA]), &result)
	// The same content as POST /api/v1/food for the same input
	if got, want := withoutIDs(compactJSON(t, text)), withoutIDs(compactJSON(t, viaV1.Body.String())); got != want {
		t.Errorf("add_meal = %s\nwant the /api/v1 answer %s", got, want)
	}
	if len(result.Entries) != 3 || result.TotalCalories != 156+330+540 || result.Day != "2026-03-10" ||
		result.DayTotalCalories == nil || *result.DayTotalCalories != result.TotalCalories {
		t.Fatalf("add_meal = %s, want three entries with 1026 kcal on 2026-03-10", text)
	}
	// One ingredient was created; the one-off food has none
	if !result.Entries[1].IngredientCreated || result.Entries[1].IngredientID == nil ||
		result.Entries[2].IngredientCreated || result.Entries[2].IngredientID != nil || result.Entries[0].IngredientCreated {
		t.Errorf("ingredients of the entries = %+v", result.Entries)
	}
	// Unknown is not zero: the one-off food has no fibre key, the bread has the override
	if !strings.Contains(text, `"fiber":6`) || strings.Count(text, `"fiber"`) != 2 {
		t.Errorf("fibre of the entries in %s: want it for two entries only", text)
	}
	userA.key(client)
	ingredients := listIngredients(t, client)
	if _, ok := ingredients["Сырники"]; !ok || len(ingredients) != len(listIngredientsOf(t, client, userB)) {
		t.Errorf("ingredients of A = %d, want the same list as B with the new food", len(ingredients))
	}
	if _, ok := ingredients["Паста карбонара"]; ok {
		t.Error("the one-off food was saved to the ingredient list")
	}
	if entries := dayEntries(t, client, "2026-03-10"); len(entries) != 3 {
		t.Errorf("the diary day has %d entries, want 3", len(entries))
	}

	// A rejected item: the error names the item and the limit, and nothing of the meal is stored
	before := stored(t, client, userA)
	bread := ids[userA]
	manyItems := make([]map[string]any, 51)
	for i := range manyItems {
		manyItems[i] = map[string]any{"ingredient_id": bread, "weight": 10}
	}
	good := map[string]any{"ingredient_id": bread, "weight": 100}
	newFood := func(values map[string]any) map[string]any {
		food := map[string]any{"name": "Новый продукт", "kcal_per_100g": 100}
		for name, value := range values {
			if value == nil {
				delete(food, name)
			} else {
				food[name] = value
			}
		}
		return map[string]any{"new_ingredient": food, "weight": 100}
	}
	for _, tt := range []struct {
		name      string
		arguments map[string]any
		wantParts []string
	}{
		{"calories above the limit", map[string]any{"items": []map[string]any{good, newFood(map[string]any{"kcal_per_100g": 901})}},
			[]string{"items[1]", "kcal_per_100g", "900"}},
		{"fibre above the limit", map[string]any{"items": []map[string]any{good, good, newFood(map[string]any{"fiber": 101})}},
			[]string{"items[2]", "fiber", "100"}},
		{"weight above the limit", map[string]any{"items": []map[string]any{{"ingredient_id": bread, "weight": 10001}}},
			[]string{"items[0]", "weight", "10000"}},
		{"weight zero", map[string]any{"items": []map[string]any{good, {"ingredient_id": bread, "weight": 0}}},
			[]string{"items[1]", "weight"}},
		{"51 items", map[string]any{"items": manyItems}, []string{"items", "50"}},
		{"no items", map[string]any{"items": []map[string]any{}}, []string{"items", "at least one"}},
		{"fibre next to new_ingredient", map[string]any{"items": []map[string]any{{"new_ingredient": map[string]any{"name": "Новый продукт", "kcal_per_100g": 100}, "weight": 100, "fiber": 3}}},
			[]string{"items[0]", "fiber", "new_ingredient"}},
		{"new_ingredient without calories", map[string]any{"items": []map[string]any{good, newFood(map[string]any{"kcal_per_100g": nil})}},
			[]string{"items[1]: new_ingredient.kcal_per_100g is required"}},
		{"neither an ingredient nor a new food", map[string]any{"items": []map[string]any{{"weight": 100}}},
			[]string{"items[0]", "ingredient_id or new_ingredient"}},
		{"an invented ingredient_id", map[string]any{"items": []map[string]any{good, {"ingredient_id": 999999, "weight": 100}}},
			[]string{"items[1]", "999999"}},
		{"a time that is not RFC 3339", map[string]any{"meal_datetime": "вчера вечером", "items": []map[string]any{good}},
			[]string{"meal_datetime", "RFC 3339"}},
		{"a time without an offset", map[string]any{"meal_datetime": "2026-03-10 12:00", "items": []map[string]any{good}},
			[]string{"meal_datetime", "RFC 3339"}},
	} {
		session.fails("add_meal", tt.arguments, tt.wantParts...)
		unchanged(t, client, userA, before, "add_meal with "+tt.name)
	}
	// Arguments that do not fit the schema are refused before the tool runs
	for name, arguments := range map[string]map[string]any{
		"no items argument":  {},
		"an unknown field":   {"items": []map[string]any{good}, "calories": 500},
		"a weight as text":   {"items": []map[string]any{{"ingredient_id": bread, "weight": "сто"}}},
		"an item without it": {"items": []map[string]any{{"ingredient_id": bread}}},
	} {
		session.fails("add_meal", arguments)
		unchanged(t, client, userA, before, "add_meal with "+name)
	}

	// A new food with the name of an existing ingredient (case and "ё/е" are ignored): the conflict carries what to use
	conflict := session.fails("add_meal", map[string]any{"items": []map[string]any{
		good, {"new_ingredient": map[string]any{"name": "хлеб  РЖАНОЙ", "kcal_per_100g": 240}, "weight": 50},
	}}, "already exists")
	var body struct {
		Message            string `json:"message"`
		ItemIndex          *int   `json:"item_index"`
		ExistingIngredient struct {
			ID          int     `json:"id"`
			Name        string  `json:"name"`
			KcalPer100g float64 `json:"kcal_per_100g"`
		} `json:"existing_ingredient"`
	}
	if err := json.Unmarshal([]byte(conflict), &body); err != nil || body.ItemIndex == nil || *body.ItemIndex != 1 ||
		body.ExistingIngredient.ID != bread || body.ExistingIngredient.Name != "Хлеб ржаной" || body.ExistingIngredient.KcalPer100g != 250 {
		t.Errorf("conflict = %s (%v), want item_index 1 and the existing bread", conflict, err)
	}
	unchanged(t, client, userA, before, "add_meal with a name conflict")
}

// listIngredientsOf lists the ingredients of user through /api/v1
func listIngredientsOf(t *testing.T, client *smokeClient, user apiUser) map[string]foodAPIIngredient {
	t.Helper()
	token, key := client.token, client.apiKey
	defer func() { client.token, client.apiKey = token, key }()
	user.key(client)
	return listIngredients(t, client)
}

// --- list_entries, edit_entry, delete_entry

func TestMCPEntries(t *testing.T) {
	env, client, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)
	user.session(client)
	bread := addIngredient(t, client, "Хлеб ржаной", 250)
	chicken := addIngredient(t, client, "Курица", 165)

	today := time.Now().UTC().Format("2006-01-02")
	add := func(datetime string, weight float64) int {
		t.Helper()
		arguments := map[string]any{"items": []map[string]any{{"ingredient_id": bread, "weight": weight}}}
		if datetime != "" {
			arguments["meal_datetime"] = datetime
		}
		var meal mcpMeal
		session.ok("add_meal", arguments, &meal)
		return meal.Entries[0].ID
	}
	now := add("", 100)
	march1 := add("2026-03-01T08:00:00Z", 50)
	march3 := add("2026-03-03T08:00:00Z", 70)

	type entry struct {
		ID           int       `json:"id"`
		Food         string    `json:"food"`
		Calories     int       `json:"calories"`
		Weight       float64   `json:"weight"`
		KcalPer100g  float64   `json:"kcal_per_100g"`
		Fats         *float64  `json:"fats"`
		Fiber        *float64  `json:"fiber"`
		MealDatetime time.Time `json:"meal_datetime"`
	}
	list := func(arguments map[string]any) []int {
		t.Helper()
		var entries []entry
		session.ok("list_entries", arguments, &entries)
		var ids []int
		for _, e := range entries {
			ids = append(ids, e.ID)
		}
		return ids
	}

	// Without dates: today (UTC); with from only: that day; with both: the range
	if ids := list(nil); !slices.Equal(ids, []int{now}) {
		t.Errorf("list_entries without dates = %v, want today's entry %d", ids, now)
	}
	if ids := list(map[string]any{"from": "2026-03-01"}); !slices.Equal(ids, []int{march1}) {
		t.Errorf("list_entries from 2026-03-01 = %v, want %d", ids, march1)
	}
	if ids := list(map[string]any{"from": "2026-03-01", "to": "2026-03-03"}); len(ids) != 2 || !slices.Contains(ids, march1) || !slices.Contains(ids, march3) {
		t.Errorf("list_entries of the range = %v, want %d and %d", ids, march1, march3)
	}
	if text := session.ok("list_entries", map[string]any{"from": "2026-02-01"}, nil); text != "[]" {
		t.Errorf("list_entries of an empty day = %s, want []", text)
	}
	// The same entries as /api/v1
	user.key(client)
	var viaV1 struct {
		Food json.RawMessage `json:"food"`
	}
	client.expect(http.StatusOK, http.MethodGet, "/api/v1/data?type=food&from=2026-03-01&to=2026-03-03", nil, &viaV1)
	if got := session.ok("list_entries", map[string]any{"from": "2026-03-01", "to": "2026-03-03"}, nil); compactJSON(t, got) != compactJSON(t, string(viaV1.Food)) {
		t.Errorf("list_entries = %s\nwant the /api/v1 list %s", got, viaV1.Food)
	}
	for _, arguments := range []map[string]any{{"from": "01.03.2026"}, {"from": "2026-03-01", "to": "2026-02-30"}, {"to": "today"}} {
		session.fails("list_entries", arguments, "YYYY-MM-DD")
	}

	// edit_entry changes only what is sent
	var edited struct {
		Entry            entry  `json:"entry"`
		Day              string `json:"day"`
		DayTotalCalories *int   `json:"day_total_calories"`
	}
	session.ok("edit_entry", map[string]any{"id": march1, "weight": 150}, &edited)
	if edited.Entry.Weight != 150 || edited.Entry.Calories != 375 || edited.Entry.Food != "Хлеб ржаной" || edited.Day != "2026-03-01" ||
		edited.DayTotalCalories == nil || *edited.DayTotalCalories != 375 || !edited.Entry.MealDatetime.Equal(time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("edit_entry weight = %+v", edited)
	}
	session.ok("edit_entry", map[string]any{"id": march1, "ingredient_id": chicken}, &edited)
	if edited.Entry.Food != "Курица" || edited.Entry.KcalPer100g != 165 || edited.Entry.Weight != 150 {
		t.Errorf("edit_entry ingredient_id = %+v, want the chicken with the same weight", edited.Entry)
	}
	session.ok("edit_entry", map[string]any{"id": march1, "kcal_per_100g": 170, "fats": 3, "carbs": 0, "proteins": 31, "fiber": 0}, &edited)
	if edited.Entry.KcalPer100g != 170 || edited.Entry.Fats == nil || *edited.Entry.Fats != 3 || edited.Entry.Fiber == nil || *edited.Entry.Fiber != 0 ||
		edited.Entry.Calories != 255 {
		t.Errorf("edit_entry values = %+v", edited.Entry)
	}
	session.ok("edit_entry", map[string]any{"id": march1, "meal_datetime": "2026-03-02T23:30:00+02:00"}, &edited)
	if edited.Day != "2026-03-02" || edited.Entry.Weight != 150 || edited.Entry.KcalPer100g != 170 {
		t.Errorf("edit_entry meal_datetime = %+v, want the entry on 2026-03-02 with the other values kept", edited)
	}

	before := stored(t, client, user)
	session.fails("edit_entry", map[string]any{"id": march1}, "nothing to change")
	session.fails("edit_entry", map[string]any{"id": march1, "weight": 10001}, "weight", "10000")
	session.fails("edit_entry", map[string]any{"id": march1, "kcal_per_100g": 901}, "kcal_per_100g", "900")
	session.fails("edit_entry", map[string]any{"id": march1, "fiber": -1}, "fiber")
	session.fails("edit_entry", map[string]any{"id": march1, "meal_datetime": "завтра"}, "meal_datetime")
	session.fails("edit_entry", map[string]any{"id": march1, "ingredient_id": 999999}, "999999")
	if text := session.fails("edit_entry", map[string]any{"id": 999999, "weight": 100}); text != "Food entry not found" {
		t.Errorf("edit_entry of a missing entry = %q", text)
	}
	if text := session.fails("delete_entry", map[string]any{"id": 999999}); text != "Food entry not found" {
		t.Errorf("delete_entry of a missing entry = %q", text)
	}
	session.fails("delete_entry", nil)
	unchanged(t, client, user, before, "rejected edits and deletes")

	// delete_entry deletes and confirms; the ingredient stays
	if text := session.ok("delete_entry", map[string]any{"id": march3}, nil); text != fmt.Sprintf("Entry %d deleted", march3) {
		t.Errorf("delete_entry = %q", text)
	}
	if ids := list(map[string]any{"from": "2026-03-03"}); len(ids) != 0 {
		t.Errorf("entries of the day after the delete = %v", ids)
	}
	if text := session.fails("delete_entry", map[string]any{"id": march3}); text != "Food entry not found" {
		t.Errorf("deleting twice = %q", text)
	}
	if _, ok := listIngredientsOf(t, client, user)["Хлеб ржаной"]; !ok {
		t.Error("deleting an entry deleted its ingredient")
	}
	_ = today
}

// --- add_ingredient, edit_ingredient, delete_ingredient

func TestMCPIngredients(t *testing.T) {
	env, client, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)
	user.session(client)
	bread := addIngredient(t, client, "Хлеб ржаной", 250)

	type ingredient struct {
		ID          int      `json:"id"`
		Name        string   `json:"name"`
		KcalPer100g float64  `json:"kcal_per_100g"`
		Fats        *float64 `json:"fats"`
		Fiber       *float64 `json:"fiber"`
		TimesUsed   *int     `json:"times_used"`
	}
	var created ingredient
	text := session.ok("add_ingredient", map[string]any{"name": "  Хлебцы   ржаные ", "kcal_per_100g": 310, "fats": 2, "carbs": 60, "proteins": 10, "fiber": 14}, &created)
	if created.ID == 0 || created.Name != "Хлебцы ржаные" || created.KcalPer100g != 310 || created.Fiber == nil || *created.Fiber != 14 ||
		created.TimesUsed == nil || *created.TimesUsed != 0 {
		t.Fatalf("add_ingredient = %s", text)
	}
	var sauce ingredient
	text = session.ok("add_ingredient", map[string]any{"name": "Соус терияки", "kcal_per_100g": 120}, &sauce)
	if strings.Contains(text, "fats") || strings.Contains(text, "fiber") {
		t.Errorf("add_ingredient without nutrients = %s, want them absent (unknown is not zero)", text)
	}
	// Nothing went to the diary
	user.key(client)
	if entries := dayEntries(t, client, time.Now().UTC().Format("2006-01-02")); len(entries) != 0 {
		t.Errorf("add_ingredient logged %d entries", len(entries))
	}
	// The row of the list is the created ingredient
	if table := session.ok("list_ingredients", nil, nil); ingredientIDByName(t, table, "Хлебцы ржаные") != created.ID ||
		!strings.Contains(table, fmt.Sprintf("%d\tСоус терияки\t120\t-\t-\t-\t-\t0\t-", sauce.ID)) {
		t.Errorf("the ingredient table does not hold the new ingredients:\n%s", table)
	}

	before := stored(t, client, user)
	conflict := func(text string, wantID int) {
		t.Helper()
		var body struct {
			Message            string `json:"message"`
			ItemIndex          *int   `json:"item_index"`
			ExistingIngredient struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"existing_ingredient"`
		}
		if err := json.Unmarshal([]byte(text), &body); err != nil || body.ExistingIngredient.ID != wantID || body.Message == "" || body.ItemIndex != nil {
			t.Errorf("conflict = %s (%v), want existing_ingredient %d", text, err, wantID)
		}
	}
	conflict(session.fails("add_ingredient", map[string]any{"name": "хлеб ржаной", "kcal_per_100g": 240}), bread)
	conflict(session.fails("edit_ingredient", map[string]any{"id": sauce.ID, "name": "ХЛЕБ РЖАНОЙ"}), bread)
	session.fails("add_ingredient", map[string]any{"name": "Новый", "kcal_per_100g": 901}, "kcal_per_100g", "900")
	session.fails("add_ingredient", map[string]any{"name": "Новый", "kcal_per_100g": 100, "fiber": 101}, "fiber", "100")
	session.fails("add_ingredient", map[string]any{"name": "   ", "kcal_per_100g": 100}, "name")
	session.fails("add_ingredient", map[string]any{"name": strings.Repeat("я", 201), "kcal_per_100g": 100}, "name", "200")
	session.fails("add_ingredient", map[string]any{"name": "Без калорий"}, "kcal_per_100g")
	session.fails("edit_ingredient", map[string]any{"id": sauce.ID}, "nothing to change")
	session.fails("edit_ingredient", map[string]any{"id": sauce.ID, "kcal_per_100g": -1}, "kcal_per_100g")
	session.fails("edit_ingredient", map[string]any{"id": sauce.ID, "proteins": 100.5}, "proteins", "100")
	if text := session.fails("edit_ingredient", map[string]any{"id": 999999, "kcal_per_100g": 100}); text != "Ingredient not found" {
		t.Errorf("edit_ingredient of a missing ingredient = %q", text)
	}
	if text := session.fails("delete_ingredient", map[string]any{"id": 999999}); text != "Ingredient not found" {
		t.Errorf("delete_ingredient of a missing ingredient = %q", text)
	}
	unchanged(t, client, user, before, "rejected ingredient changes")

	// edit_ingredient changes only what is sent
	var edited struct {
		Ingredient ingredient `json:"ingredient"`
	}
	session.ok("edit_ingredient", map[string]any{"id": created.ID, "kcal_per_100g": 300, "fiber": 0}, &edited)
	if edited.Ingredient.Name != "Хлебцы ржаные" || edited.Ingredient.KcalPer100g != 300 || edited.Ingredient.Fiber == nil || *edited.Ingredient.Fiber != 0 ||
		edited.Ingredient.Fats == nil || *edited.Ingredient.Fats != 2 {
		t.Errorf("edit_ingredient = %+v", edited.Ingredient)
	}

	// A logged entry keeps its values when its ingredient changes or goes
	var meal mcpMeal
	session.ok("add_meal", map[string]any{"meal_datetime": "2026-03-10T12:00:00Z", "items": []map[string]any{{"ingredient_id": created.ID, "weight": 100}}}, &meal)
	if text := session.ok("delete_ingredient", map[string]any{"id": created.ID}, nil); text != fmt.Sprintf("Ingredient %d deleted", created.ID) {
		t.Errorf("delete_ingredient = %q", text)
	}
	if _, ok := listIngredientsOf(t, client, user)["Хлебцы ржаные"]; ok {
		t.Error("the ingredient is still in the list")
	}
	if entries := dayEntries(t, client, "2026-03-10"); len(entries) != 1 || !strings.Contains(entries[meal.Entries[0].ID], `"calories":300`) {
		t.Errorf("the diary entry of the deleted ingredient = %v, want it unchanged", entries)
	}
}

// --- list_weights, add_weight, edit_weight, delete_weight

func TestMCPWeights(t *testing.T) {
	env, client, user, other := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)

	// A user without weigh-ins gets an empty list, not null
	otherSession := env.connect(other.apiKey)
	for _, arguments := range []map[string]any{nil, {"all": true}, {"from": "2026-01-01", "to": "2026-12-31"}} {
		if text := otherSession.ok("list_weights", arguments, nil); text != "[]" {
			t.Errorf("list_weights %v of a user without weigh-ins = %s, want []", arguments, text)
		}
	}

	// add_weight needs the weight and the day; nothing is stored otherwise
	before := stored(t, client, user)
	for _, tt := range []struct {
		arguments map[string]any
		wantParts []string
	}{
		{map[string]any{"weight": 80}, []string{"date"}},
		{map[string]any{"date": "2026-03-07"}, []string{"weight"}},
		{map[string]any{}, []string{"date", "weight"}},
		{map[string]any{"weight": 80, "date": "2026-13-01"}, []string{"date", "YYYY-MM-DD"}},
		{map[string]any{"weight": 80, "date": "07.03.2026"}, []string{"date", "YYYY-MM-DD"}},
		{map[string]any{"weight": 80, "date": "2026-02-30"}, []string{"date", "YYYY-MM-DD"}},
		{map[string]any{"weight": 80, "date": ""}, []string{"date", "YYYY-MM-DD"}},
		{map[string]any{"weight": 0, "date": "2026-03-07"}, []string{"weight must be between 1 and 500 kg"}},
		{map[string]any{"weight": 501, "date": "2026-03-07"}, []string{"weight must be between 1 and 500 kg"}},
		{map[string]any{"weight": 0.5, "date": "2026-03-07"}, []string{"weight must be between 1 and 500 kg"}},
		{map[string]any{"weight": "восемьдесят", "date": "2026-03-07"}, []string{"weight"}},
	} {
		session.fails("add_weight", tt.arguments, tt.wantParts...)
	}
	unchanged(t, client, user, before, "rejected add_weight calls")

	// A valid call stores the weigh-in on the day that was passed
	today := time.Now().UTC()
	day := func(daysAgo int) string { return today.AddDate(0, 0, -daysAgo).Format("2006-01-02") }
	add := func(weight float64, date string) int {
		t.Helper()
		var entry v1Weight
		session.ok("add_weight", map[string]any{"weight": weight, "date": date}, &entry)
		if entry.ID == 0 || entry.Weight != weight {
			t.Fatalf("add_weight = %+v", entry)
		}
		return entry.ID
	}
	old := add(82, day(40))
	middle := add(80.5, day(10))
	latest := add(79.4, day(1))

	list := func(arguments map[string]any) []v1Weight {
		t.Helper()
		var entries []v1Weight
		session.ok("list_weights", arguments, &entries)
		return entries
	}
	ids := func(entries []v1Weight) []int {
		var result []int
		for _, entry := range entries {
			result = append(result, entry.ID)
		}
		return result
	}
	// Default: the last 30 days, oldest first
	if got := list(nil); !slices.Equal(ids(got), []int{middle, latest}) || got[1].RecordedAt.Format("2006-01-02") != day(1) {
		t.Errorf("list_weights = %+v, want the weigh-ins of the last 30 days, oldest first, on the days that were passed", got)
	}
	// all: the whole history, newest first
	if got := list(map[string]any{"all": true}); !slices.Equal(ids(got), []int{latest, middle, old}) {
		t.Errorf("list_weights all = %v, want the whole history, newest first", ids(got))
	}
	if got := list(map[string]any{"from": day(45), "to": day(5)}); !slices.Equal(ids(got), []int{old, middle}) {
		t.Errorf("list_weights of a period = %v", ids(got))
	}
	// to alone: the 30 days before it
	if got := list(map[string]any{"to": day(20)}); !slices.Equal(ids(got), []int{old}) {
		t.Errorf("list_weights to = %v, want the weigh-in of 40 days ago", ids(got))
	}
	// The same list as /api/v1, without the user_id of the route
	user.key(client)
	viaV1 := client.expect(http.StatusOK, http.MethodGet, "/api/v1/weight?from="+day(45)+"&to="+day(0), nil, nil)
	if got := session.ok("list_weights", map[string]any{"from": day(45), "to": day(0)}, nil); compactJSON(t, got) != weighInsAsTool(t, viaV1.Body.String()) {
		t.Errorf("list_weights = %s\nwant the /api/v1 list without user_id: %s", got, viaV1.Body.String())
	}
	for _, arguments := range []map[string]any{{"all": true, "from": day(5)}, {"all": true, "to": day(5)}, {"all": true, "from": day(9), "to": day(5)}} {
		session.fails("list_weights", arguments, "all", "from or to")
	}
	session.fails("list_weights", map[string]any{"from": "март"}, "from", "YYYY-MM-DD")

	// edit_weight replaces both values, so it needs all three arguments; a rejected call keeps the entry on its day
	before = stored(t, client, user)
	for _, tt := range []struct {
		arguments map[string]any
		wantParts []string
	}{
		{map[string]any{"id": latest, "weight": 79.8}, []string{"date"}},
		{map[string]any{"id": latest, "date": day(2)}, []string{"weight"}},
		{map[string]any{"weight": 79.8, "date": day(2)}, []string{"id"}},
		{map[string]any{"id": latest, "weight": 79.8, "date": "вчера"}, []string{"date", "YYYY-MM-DD"}},
		{map[string]any{"id": latest, "weight": 600, "date": day(2)}, []string{"weight must be between 1 and 500 kg"}},
	} {
		session.fails("edit_weight", tt.arguments, tt.wantParts...)
	}
	if text := session.fails("edit_weight", map[string]any{"id": 999999, "weight": 80, "date": day(2)}); text != "Weight entry not found" {
		t.Errorf("edit_weight of a missing weigh-in = %q", text)
	}
	if text := session.fails("delete_weight", map[string]any{"id": 999999}); text != "Weight entry not found" {
		t.Errorf("delete_weight of a missing weigh-in = %q", text)
	}
	unchanged(t, client, user, before, "rejected edit_weight and delete_weight calls")

	var edited v1Weight
	session.ok("edit_weight", map[string]any{"id": latest, "weight": 79.8, "date": day(2)}, &edited)
	if edited.ID != latest || edited.Weight != 79.8 || edited.RecordedAt.Format("2006-01-02") != day(2) {
		t.Errorf("edit_weight = %+v, want 79.8 on %s", edited, day(2))
	}

	if text := session.ok("delete_weight", map[string]any{"id": old}, nil); text != fmt.Sprintf("Weight entry %d deleted", old) {
		t.Errorf("delete_weight = %q", text)
	}
	if got := list(map[string]any{"all": true}); !slices.Equal(ids(got), []int{latest, middle}) {
		t.Errorf("weigh-ins after the delete = %v", ids(got))
	}
}

// --- get_goal, set_goal, clear_goal, get_profile, get_metrics, get_report

func TestMCPGoalProfileMetricsReport(t *testing.T) {
	const email = "mcp-a@example.com"
	env, client, user, other := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)
	seedThroughWebsite(t, client, user, email)

	future := time.Now().UTC().AddDate(0, 6, 0).Format("2006-01-02")
	past := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	tomorrow := time.Now().UTC().AddDate(0, 0, 2).Format("2006-01-02")

	// No goal: said in words, not an error
	if text := session.ok("get_goal", nil, nil); text != "No weight goal is set" {
		t.Errorf("get_goal without a goal = %q", text)
	}
	// clear_goal without a goal is no error either
	if text := session.ok("clear_goal", nil, nil); text != "Weight goal cleared" {
		t.Errorf("clear_goal without a goal = %q", text)
	}

	before := stored(t, client, user)
	for _, tt := range []struct {
		arguments map[string]any
		wantParts []string
	}{
		// The deadline must be stated, one way or the other
		{map[string]any{"target_weight": 75}, []string{"exactly one of target_date", "no_target_date"}},
		{map[string]any{"target_weight": 75, "no_target_date": false}, []string{"exactly one of target_date"}},
		{map[string]any{"target_weight": 75, "target_date": future, "no_target_date": true}, []string{"exactly one of target_date"}},
		{map[string]any{"target_date": future}, []string{"target_weight"}},
		{map[string]any{"target_weight": 29, "no_target_date": true}, []string{"target_weight must be between 30 and 300 kg"}},
		{map[string]any{"target_weight": 301, "no_target_date": true}, []string{"target_weight must be between 30 and 300 kg"}},
		{map[string]any{"target_weight": 75, "target_date": past}, []string{"Target date must be in the future"}},
		{map[string]any{"target_weight": 75, "no_target_date": true, "start_date": tomorrow}, []string{"Start date must not be in the future"}},
		{map[string]any{"target_weight": 75, "target_date": "к лету"}, []string{"target_date", "YYYY-MM-DD"}},
		{map[string]any{"target_weight": 75, "no_target_date": true, "start_date": "01.03.2026"}, []string{"start_date", "YYYY-MM-DD"}},
	} {
		session.fails("set_goal", tt.arguments, tt.wantParts...)
	}
	unchanged(t, client, user, before, "rejected set_goal calls")
	if text := session.ok("get_goal", nil, nil); text != "No weight goal is set" {
		t.Errorf("a goal exists after rejected set_goal calls: %s", text)
	}

	// A goal with a deadline; the answer is the progress, as GET /api/v1/profile/goal with its calculated numbers
	// rounded
	type goal struct {
		TargetWeight  float64    `json:"target_weight"`
		TargetDate    *time.Time `json:"target_date"`
		CurrentWeight float64    `json:"current_weight"`
		StartDate     string     `json:"start_date"`
		DaysRemaining *int       `json:"days_remaining"`
	}
	var withDeadline goal
	text := session.ok("set_goal", map[string]any{"target_weight": 75, "target_date": future}, &withDeadline)
	if withDeadline.TargetWeight != 75 || withDeadline.TargetDate == nil || withDeadline.TargetDate.Format("2006-01-02") != future ||
		withDeadline.CurrentWeight != 79 || withDeadline.DaysRemaining == nil {
		t.Errorf("set_goal with a deadline = %s", text)
	}
	user.key(client)
	viaV1 := client.expect(http.StatusOK, http.MethodGet, "/api/v1/profile/goal", nil, nil)
	if got := session.ok("get_goal", nil, nil); compactJSON(t, got) != goalAsTool(t, viaV1.Body.String()) || got != text {
		t.Errorf("get_goal = %s\nwant the /api/v1 answer with rounded numbers: %s", got, viaV1.Body.String())
	}

	// A rejected change leaves the goal with its deadline
	goalBefore := stored(t, client, user)
	session.fails("set_goal", map[string]any{"target_weight": 74}, "exactly one of target_date")
	session.fails("set_goal", map[string]any{"target_weight": 301, "target_date": future}, "between 30 and 300")
	unchanged(t, client, user, goalBefore, "rejected changes of an existing goal")

	// no_target_date on a goal with a deadline removes the deadline
	var withoutDeadline goal
	text = session.ok("set_goal", map[string]any{"target_weight": 74, "no_target_date": true, "start_date": "2026-01-15"}, &withoutDeadline)
	if withoutDeadline.TargetWeight != 74 || withoutDeadline.TargetDate != nil || withoutDeadline.DaysRemaining != nil ||
		withoutDeadline.StartDate != "2026-01-15" || strings.Contains(text, `"target_date"`) {
		t.Errorf("set_goal without a deadline = %s", text)
	}

	if text := session.ok("clear_goal", nil, nil); text != "Weight goal cleared" {
		t.Errorf("clear_goal = %q", text)
	}
	if text := session.ok("get_goal", nil, nil); text != "No weight goal is set" {
		t.Errorf("get_goal after clear_goal = %q", text)
	}

	// A user without a weigh-in cannot set a goal: the message of the route
	otherSession := env.connect(other.apiKey)
	otherSession.fails("set_goal", map[string]any{"target_weight": 75, "no_target_date": true}, "No weight data available")

	// get_profile: the answer of its /api/v1 route. get_metrics: the fields of its route with whole calories, and
	// the source of the activity level (the profile of this user has one)
	viaV1 = client.expect(http.StatusOK, http.MethodGet, "/api/v1/profile", nil, nil)
	if got := session.ok("get_profile", nil, nil); compactJSON(t, got) != compactJSON(t, viaV1.Body.String()) {
		t.Errorf("get_profile = %s\nwant the /api/v1 answer %s", got, viaV1.Body.String())
	}
	viaV1 = client.expect(http.StatusOK, http.MethodGet, "/api/v1/metrics", nil, nil)
	if got := session.ok("get_metrics", nil, nil); compactJSON(t, got) != metricsAsTool(t, viaV1.Body.String(), "profile") {
		t.Errorf("get_metrics = %s\nwant the /api/v1 answer with whole calories and the source profile: %s", got, viaV1.Body.String())
	}
	if profile := session.ok("get_profile", nil, nil); !strings.Contains(profile, `"email":"`+email+`"`) || !strings.Contains(profile, `"height":180`) {
		t.Errorf("get_profile = %s", profile)
	}
	if metrics := session.ok("get_metrics", nil, nil); !strings.Contains(metrics, `"bmi":`) || !strings.Contains(metrics, `"tdee":`) {
		t.Errorf("get_metrics = %s", metrics)
	}
	// No tool changes the profile
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if schema, _ := json.Marshal(tool.InputSchema); strings.Contains(string(schema), "first_name") || strings.Contains(string(schema), "height") {
			t.Errorf("tool %s takes profile fields", tool.Name)
		}
	}

	// get_report: both dates or neither; sorted by date
	session.fails("get_report", map[string]any{"from": "2026-01-01"}, "both from and to")
	session.fails("get_report", map[string]any{"to": "2026-01-31"}, "both from and to")
	session.fails("get_report", map[string]any{"from": "2026-01-01", "to": "31.01.2026"}, "to", "YYYY-MM-DD")
	session.ok("add_meal", map[string]any{"meal_datetime": "2026-01-12T12:00:00Z", "items": []map[string]any{
		{"new_ingredient": map[string]any{"name": "Обед", "kcal_per_100g": 200}, "weight": 500, "one_off": true}}}, nil)
	session.ok("add_meal", map[string]any{"meal_datetime": "2026-01-11T12:00:00Z", "items": []map[string]any{
		{"new_ingredient": map[string]any{"name": "Ужин", "kcal_per_100g": 100}, "weight": 300, "one_off": true}}}, nil)
	var january reportData
	session.ok("get_report", map[string]any{"from": "2026-01-01", "to": "2026-01-31"}, &january)
	weightsByDate, caloriesByDate := january.byDate()
	if len(january.WeightHistory) != 3 || january.WeightHistory[0].Date != "2026-01-10" || january.WeightHistory[2].Date != "2026-01-20" ||
		weightsByDate["2026-01-15"] != 80.5 || len(january.CalorieHistory) != 2 || january.CalorieHistory[0].Date != "2026-01-11" ||
		caloriesByDate["2026-01-12"] != 1000 {
		t.Errorf("get_report of January = %+v, want the three weigh-ins and the two days, sorted by date", january)
	}
	// Without dates: the last 30 days, where this user has nothing
	if text := session.ok("get_report", nil, nil); text != `{"weight_history":[],"calorie_history":[]}` {
		t.Errorf("get_report without dates = %s, want the empty last 30 days", text)
	}
	session.ok("add_weight", map[string]any{"weight": 78, "date": time.Now().UTC().AddDate(0, 0, -3).Format("2006-01-02")}, nil)
	var recent reportData
	session.ok("get_report", nil, &recent)
	if len(recent.WeightHistory) != 1 || recent.WeightHistory[0].Weight != 78 {
		t.Errorf("get_report without dates = %+v, want the weigh-in of three days ago", recent)
	}
}

// --- User isolation

func TestMCPUserIsolation(t *testing.T) {
	env, client, userA, userB := newMCPToolUsers(t, nil)
	seedThroughWebsite(t, client, userB, "mcp-b@example.com")

	// B has an ingredient, a diary entry, weigh-ins and a goal
	userB.session(client)
	ingredientB := addIngredient(t, client, "Секретный продукт Б", 333)
	userB.key(client)
	var mealB foodAPIMeal
	client.expect(http.StatusCreated, http.MethodPost, "/api/v1/food",
		map[string]any{"meal_datetime": "2026-03-10T12:00:00Z", "items": []map[string]any{{"ingredient_id": ingredientB, "weight": 100}}}, &mealB)
	entryB := mealB.Entries[0].ID
	client.expect(http.StatusOK, http.MethodPut, "/api/v1/profile/goal", map[string]any{"target_weight": 70}, nil)
	weightsB := weights(t, client, "/api/v1/weight")
	weightB := weightsB[0].ID
	before := stored(t, client, userB)

	// A, with A's key, has an ingredient with the same number of rows of nothing
	session := env.connect(userA.apiKey)
	if table := session.ok("list_ingredients", nil, nil); strings.Contains(table, "Секретный") {
		t.Errorf("A's ingredient list shows B's ingredient:\n%s", table)
	}
	for tool, arguments := range map[string]map[string]any{
		"list_entries": {"from": "2026-03-10"},
		"list_weights": {"all": true},
	} {
		if text := session.ok(tool, arguments, nil); text != "[]" {
			t.Errorf("%s of A = %s, want nothing of B", tool, text)
		}
	}
	if text := session.ok("get_goal", nil, nil); text != "No weight goal is set" {
		t.Errorf("get_goal of A = %s, want no goal", text)
	}
	if text := session.ok("get_report", map[string]any{"from": "2026-01-01", "to": "2026-12-31"}, nil); text != `{"weight_history":[],"calorie_history":[]}` {
		t.Errorf("get_report of A = %s, want nothing of B", text)
	}
	if text := session.ok("get_profile", nil, nil); strings.Contains(text, "mcp-b@example.com") || !strings.Contains(text, "mcp-a@example.com") {
		t.Errorf("get_profile of A = %s", text)
	}
	var totals totalsOutput
	session.ok("get_totals", map[string]any{"day": "2026-03-10", "meal_entry_ids": []int{entryB}}, &totals)
	if totals.DayTotal.Entries != 0 || totals.DayTotal.Kcal != 0 || !slices.Equal(totals.MissingMealIDs, []int{entryB}) || len(totals.Meal.EntryIDs) != 0 {
		t.Errorf("get_totals of A with B's entry = %+v, want B's entry missing", totals)
	}

	// B's IDs answer exactly like IDs that do not exist
	for _, tt := range []struct {
		tool      string
		arguments func(id int) map[string]any
		foreign   int
	}{
		{"edit_entry", func(id int) map[string]any { return map[string]any{"id": id, "weight": 1} }, entryB},
		{"delete_entry", func(id int) map[string]any { return map[string]any{"id": id} }, entryB},
		{"edit_ingredient", func(id int) map[string]any { return map[string]any{"id": id, "kcal_per_100g": 1} }, ingredientB},
		{"delete_ingredient", func(id int) map[string]any { return map[string]any{"id": id} }, ingredientB},
		{"edit_weight", func(id int) map[string]any { return map[string]any{"id": id, "weight": 50, "date": "2026-01-01"} }, weightB},
		{"delete_weight", func(id int) map[string]any { return map[string]any{"id": id} }, weightB},
	} {
		foreign := session.fails(tt.tool, tt.arguments(tt.foreign), "not found")
		missing := session.fails(tt.tool, tt.arguments(987654), "not found")
		if foreign != missing {
			t.Errorf("%s: another user's ID answers %q, a missing ID %q; they must be the same", tt.tool, foreign, missing)
		}
	}
	// B's ingredient cannot be logged or switched to
	foreign := session.fails("add_meal", map[string]any{"items": []map[string]any{{"ingredient_id": ingredientB, "weight": 100}}}, "items[0]")
	missing := session.fails("add_meal", map[string]any{"items": []map[string]any{{"ingredient_id": 987654, "weight": 100}}}, "items[0]")
	if strings.ReplaceAll(foreign, fmt.Sprint(ingredientB), "N") != strings.ReplaceAll(missing, "987654", "N") || strings.Contains(foreign, "Секретный") {
		t.Errorf("add_meal with another user's ingredient = %q, with a missing one = %q", foreign, missing)
	}

	// The periods and the days where B has data are empty for A
	if text := session.ok("list_weights", map[string]any{"from": "2026-01-01", "to": "2026-01-31"}, nil); text != "[]" {
		t.Errorf("list_weights of A over B's weigh-ins = %s, want nothing of B", text)
	}
	if text := session.ok("list_weights", map[string]any{"to": "2026-01-20"}, nil); text != "[]" {
		t.Errorf("list_weights of A up to B's latest weigh-in = %s, want nothing of B", text)
	}
	// The metrics are A's: A has no height and no weigh-in, B has both
	if text := session.ok("get_metrics", nil, nil); text != `{"health_status":"incomplete_data"}` {
		t.Errorf("get_metrics of A = %s, want incomplete data (B's profile would give a BMI)", text)
	}

	// What A does to A's own goal and data does not touch B
	session.fails("set_goal", map[string]any{"target_weight": 60, "no_target_date": true}, "No weight data available")
	session.ok("clear_goal", nil, nil)
	session.ok("add_weight", map[string]any{"weight": 90, "date": "2026-03-10"}, nil)
	// An ingredient that A adds is A's: B's name is free for A (no conflict with B's ingredient), and B does not get it
	var added struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	session.ok("add_ingredient", map[string]any{"name": "Секретный продукт Б", "kcal_per_100g": 111}, &added)
	session.ok("add_ingredient", map[string]any{"name": "Продукт пользователя А", "kcal_per_100g": 222}, nil)
	if added.ID == ingredientB || added.Name != "Секретный продукт Б" {
		t.Errorf("add_ingredient of A = %+v, want a new ingredient of A, not B's %d", added, ingredientB)
	}
	if table := session.ok("list_ingredients", nil, nil); !strings.Contains(table, "\tСекретный продукт Б\t111\t") ||
		strings.Contains(table, "\t333\t") || !strings.Contains(table, "Продукт пользователя А") {
		t.Errorf("A's ingredient list after adding:\n%s", table)
	}
	if _, ok := listIngredientsOf(t, client, userB)["Продукт пользователя А"]; ok {
		t.Error("B's ingredient list holds the ingredient A added")
	}

	// Nothing a client sends selects another user: a session ID, a made-up user header
	raw := rawMCP(client, http.MethodPost, map[string]string{
		"X-API-Key": userA.apiKey, "Mcp-Session-Id": "session-of-b", "X-User-Id": "2", "Mcp-Protocol-Version": "2025-06-18",
	}, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"list_ingredients","arguments":{"user_id":2}}}`)
	if strings.Contains(raw.Body.String(), "Секретный") {
		t.Errorf("a made-up session or user selected B's data: %s", raw.Body.String())
	}

	unchanged(t, client, userB, before, "the calls of another user")
}

// --- Two users at the same time

// Two users call the tools concurrently: each sees and changes only the own data. Meaningful under -race: the
// server is one shared MCP server and the user travels in the context of each request.
func TestMCPConcurrentUsers(t *testing.T) {
	env, client, userA, userB := newMCPToolUsers(t, nil)
	const rounds = 9 // 1 connect + 4 calls per round: below the per-user burst

	type outcome struct {
		label string
		err   error
	}
	run := func(label, own, foreign string, session *mcpSession) error {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		call := func(tool string, arguments map[string]any) (string, error) {
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: arguments})
			if err != nil {
				return "", fmt.Errorf("%s: %w", tool, err)
			}
			text := result.Content[0].(*mcp.TextContent).Text
			if result.IsError {
				return "", fmt.Errorf("%s: tool error: %s", tool, text)
			}
			return text, nil
		}
		for round := range rounds {
			day := fmt.Sprintf("2026-04-%02d", round+1)
			name := fmt.Sprintf("%s %d", own, round)
			if _, err := call("add_meal", map[string]any{"meal_datetime": day + "T12:00:00Z", "items": []map[string]any{
				{"new_ingredient": map[string]any{"name": name, "kcal_per_100g": 100}, "weight": 100}}}); err != nil {
				return err
			}
			if _, err := call("add_weight", map[string]any{"weight": 70 + round, "date": day}); err != nil {
				return err
			}
			table, err := call("list_ingredients", nil)
			if err != nil {
				return err
			}
			entries, err := call("list_entries", map[string]any{"from": "2026-04-01", "to": "2026-04-30"})
			if err != nil {
				return err
			}
			for what, text := range map[string]string{"ingredient list": table, "diary": entries} {
				if strings.Contains(text, foreign) {
					return fmt.Errorf("round %d: the %s of %s shows data of the other user", round, what, label)
				}
				if got := strings.Count(text, own+" "); got != round+1 {
					return fmt.Errorf("round %d: the %s of %s has %d own rows, want %d", round, what, label, got, round+1)
				}
			}
		}
		return nil
	}

	sessionA, sessionB := env.connect(userA.apiKey), env.connect(userB.apiKey)
	results := make(chan outcome, 2)
	go func() {
		results <- outcome{"A", run("A", "Еда пользователя А", "Еда пользователя Б", sessionA)}
	}()
	go func() {
		results <- outcome{"B", run("B", "Еда пользователя Б", "Еда пользователя А", sessionB)}
	}()
	for range 2 {
		if result := <-results; result.err != nil {
			t.Errorf("user %s: %v", result.label, result.err)
		}
	}

	// Afterwards each user has exactly the own rows, also through /api/v1
	for user, own := range map[apiUser]string{userA: "Еда пользователя А", userB: "Еда пользователя Б"} {
		snapshot := stored(t, client, user)
		foreign := "Еда пользователя Б"
		if own == foreign {
			foreign = "Еда пользователя А"
		}
		// One ingredient row and one diary row per round
		if strings.Contains(snapshot, foreign) || strings.Count(snapshot, own+" ") != 2*rounds {
			t.Errorf("%s: %d own rows and foreign rows = %v after the concurrent run", own, strings.Count(snapshot, own+" "), strings.Contains(snapshot, foreign))
		}
		user.key(client)
		if entries := weights(t, client, "/api/v1/weight"); len(entries) != rounds {
			t.Errorf("%s: %d weigh-ins, want %d", own, len(entries), rounds)
		}
	}
}

// --- The limits themselves are accepted

// The largest and the smallest allowed values pass: the limits are inclusive, as on /api/v1
func TestMCPInclusiveLimitsAreAccepted(t *testing.T) {
	env, client, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)

	// Weigh-in 1 and 500 kg
	for i, weight := range []float64{1, 500} {
		var entry v1Weight
		session.ok("add_weight", map[string]any{"weight": weight, "date": fmt.Sprintf("2026-03-0%d", i+1)}, &entry)
		if entry.Weight != weight {
			t.Errorf("add_weight %v stored %v", weight, entry.Weight)
		}
		session.ok("edit_weight", map[string]any{"id": entry.ID, "weight": weight, "date": fmt.Sprintf("2026-03-1%d", i)}, &entry)
		if entry.Weight != weight {
			t.Errorf("edit_weight %v stored %v", weight, entry.Weight)
		}
	}
	// Just outside
	session.fails("add_weight", map[string]any{"weight": 0.99, "date": "2026-03-05"}, "between 1 and 500")
	session.fails("add_weight", map[string]any{"weight": 500.01, "date": "2026-03-05"}, "between 1 and 500")

	// Target weight 30 and 300 kg
	for _, target := range []float64{30, 300} {
		var goal struct {
			TargetWeight float64 `json:"target_weight"`
		}
		session.ok("set_goal", map[string]any{"target_weight": target, "no_target_date": true}, &goal)
		if goal.TargetWeight != target {
			t.Errorf("set_goal %v stored %v", target, goal.TargetWeight)
		}
	}
	session.fails("set_goal", map[string]any{"target_weight": 29.99, "no_target_date": true}, "between 30 and 300")
	session.fails("set_goal", map[string]any{"target_weight": 300.01, "no_target_date": true}, "between 30 and 300")

	// A meal of 50 items at the limits of an item: 10000 g, 900 kcal, nutrients 100, a name of 200 characters
	items := make([]map[string]any, 50)
	for i := range items {
		items[i] = map[string]any{"new_ingredient": map[string]any{"name": fmt.Sprintf("Предел %d", i), "kcal_per_100g": 0}, "weight": 1, "one_off": true}
	}
	items[0] = map[string]any{"new_ingredient": map[string]any{
		"name": strings.Repeat("я", 200), "kcal_per_100g": 900, "fats": 100, "carbs": 100, "proteins": 100, "fiber": 100,
	}, "weight": 10000, "one_off": true}
	var meal mcpMeal
	session.ok("add_meal", map[string]any{"meal_datetime": "2026-03-10T12:00:00Z", "items": items}, &meal)
	if len(meal.Entries) != 50 || meal.Entries[0].Calories != 90000 || meal.Entries[0].Weight != 10000 {
		t.Errorf("a meal at the limits: %d entries, first = %+v", len(meal.Entries), meal.Entries[0])
	}
	// The limits of get_totals: as many meal entry IDs as allowed
	ids := make([]int, 200)
	for i := range ids {
		ids[i] = meal.Entries[i%50].ID
	}
	session.ok("get_totals", map[string]any{"day": meal.Day, "meal_entry_ids": ids}, nil)
	user.key(client)
	if entries := dayEntries(t, client, "2026-03-10"); len(entries) != 50 {
		t.Errorf("the diary day has %d entries, want 50", len(entries))
	}
}

// --- A client without the skill

func TestMCPToolsAreUsableWithoutTheSkill(t *testing.T) {
	for _, environment := range []string{"production", "development"} {
		t.Run(environment, func(t *testing.T) {
			development := environment == "development"
			env, client, user, _ := newMCPToolUsers(t, func(cfg *config.Config) { cfg.Environment = environment })
			user.session(client)
			bread := addIngredient(t, client, "Хлеб ржаной", 250)

			// A client that knows nothing about the skills extension
			session, err := env.connectWith(map[string]string{"X-API-Key": user.apiKey}, false)
			if err != nil {
				t.Fatalf("connect: %v", err)
			}
			initialized := session.InitializeResult()

			// The instructions carry the rules under the registered tool names, and where the full rules are
			instructions := initialized.Instructions
			for _, part := range []string{"list_ingredients", "add_meal", "get_totals", mcpSkillURI, "never invent an ingredient_id"} {
				if !strings.Contains(instructions, part) {
					t.Errorf("the instructions do not contain %q", part)
				}
			}
			tools, err := session.ListTools(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(tools.Tools) != 19 {
				t.Errorf("%d tools are listed, want 19", len(tools.Tools))
			}
			texts := map[string]string{"server title": initialized.ServerInfo.Title, "instructions": instructions}
			for _, tool := range tools.Tools {
				if strings.TrimSpace(tool.Description) == "" || strings.TrimSpace(tool.Title) == "" {
					t.Errorf("tool %s has no title or description", tool.Name)
				}
				texts[tool.Name+" title"], texts[tool.Name+" description"] = tool.Title, tool.Description
			}
			// The DEV marker: on everything of a development server, on nothing of a production one
			for where, text := range texts {
				if marked := strings.HasPrefix(text, "[DEV] "); marked != development {
					t.Errorf("%s starts with the DEV marker = %v on a %s server: %.80q", where, marked, environment, text)
				}
				if !development && strings.Contains(text, "DEV") {
					t.Errorf("%s of a production server mentions DEV", where)
				}
			}
			wantName := map[bool]string{false: "kkal-tracker", true: "kkal-tracker-dev"}[development]
			if initialized.ServerInfo.Name != wantName {
				t.Errorf("server name = %q, want %q", initialized.ServerInfo.Name, wantName)
			}

			// The skill is an ordinary resource for such a client: the same name and URI on both servers
			resources, err := session.ListResources(context.Background(), nil)
			if err != nil || len(resources.Resources) != 1 || resources.Resources[0].URI != mcpSkillURI || resources.Resources[0].Name != "kkal-tracker-food-log" {
				t.Fatalf("resources/list = %+v, %v", resources, err)
			}
			read, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: mcpSkillURI})
			if err != nil || len(read.Contents) != 1 {
				t.Fatalf("resources/read: %v", err)
			}
			skillText := read.Contents[0].Text
			if !strings.HasPrefix(skillText, "---\nname: kkal-tracker-food-log\n") || strings.Contains(skillText, "> **DEV skill.**") != development {
				t.Errorf("the skill of a %s server has the wrong name or DEV banner", environment)
			}

			// Logging a meal with the three tools the instructions name
			table := session.ok("list_ingredients", nil, nil)
			var meal mcpMeal
			session.ok("add_meal", map[string]any{"meal_datetime": "2026-03-10T12:00:00Z", "items": []map[string]any{
				{"ingredient_id": ingredientIDByName(t, table, "Хлеб ржаной"), "weight": 100},
				{"new_ingredient": map[string]any{"name": "Сырники", "kcal_per_100g": 220, "fiber": 0.5}, "weight": 150},
			}}, &meal)
			var totals totalsOutput
			session.ok("get_totals", map[string]any{"day": meal.Day, "meal_entry_ids": []int{meal.Entries[0].ID, meal.Entries[1].ID},
				"expect_meal_kcal": meal.TotalCalories, "expect_day_kcal": *meal.DayTotalCalories}, &totals)
			checkResult(t, "meal", totals.Check.Meal, "ok")
			checkResult(t, "day", totals.Check.Day, "ok")
			if totals.DayTotal.Kcal != 580 || totals.DayTotal.Entries != 2 {
				t.Errorf("get_totals = %+v", totals.DayTotal)
			}
			user.key(client)
			if entries := dayEntries(t, client, "2026-03-10"); len(entries) != 2 {
				t.Errorf("the diary day has %d entries, want 2", len(entries))
			}
			_ = bread
		})
	}
}

// --- get_totals arguments

func TestMCPGetTotalsArguments(t *testing.T) {
	env, client, user, _ := newMCPToolUsers(t, nil)
	session := env.connect(user.apiKey)

	// A day without entries
	want := `{"day":"2026-10-13","meal":null,"day_total":{"entries":0,"kcal":0,"fats":0,"carbs":0,"proteins":0,"fiber":0},` +
		`"missing_meal_ids":[],"without_macros":[],"without_fiber":[],"check":{"meal":null,"day":null}}`
	if got := session.ok("get_totals", map[string]any{"day": "2026-10-13"}, nil); got != want {
		t.Errorf("get_totals = %s\nwant         %s", got, want)
	}

	before := stored(t, client, user)
	session.fails("get_totals", map[string]any{"day": "2026-10-13", "expect_meal_kcal": 500}, "expect_meal_kcal", "meal_entry_ids")
	session.fails("get_totals", map[string]any{"day": "2026-10-13", "meal_entry_ids": []int{}, "expect_meal_kcal": 500}, "expect_meal_kcal")
	for _, day := range []string{"today", "2026-02-30", "13.10.2026", ""} {
		session.fails("get_totals", map[string]any{"day": day}, "day", "YYYY-MM-DD")
	}
	session.fails("get_totals", map[string]any{}, "day")
	session.fails("get_totals", map[string]any{"day": "2026-10-13", "meal_entry_ids": []string{"x"}})
	unchanged(t, client, user, before, "get_totals")
}
