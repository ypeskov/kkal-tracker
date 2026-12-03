package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// The two deliveries of the skill work on the same data and must tell the same: the downloaded zip client
// (scripts/kkal_client.py, which adds up the totals itself) and the MCP tools (which do it on the server).

// newParityEnv is one user with the downloaded skill client and an MCP session
func newParityEnv(t *testing.T, email string) (*skillClientEnv, *mcpSession, *smokeClient, apiUser) {
	t.Helper()
	script, client, user := newV1SkillClientEnv(t, email)
	session := newMCPEnv(t, client).connect(user.apiKey)
	return script, session, client, user
}

func TestMCPTotalsMatchTheSkillClient(t *testing.T) {
	script, session, client, user := newParityEnv(t, "mcp-parity@example.com")
	user.key(client)

	item := func(name string, kcal, weight float64, nutrients map[string]float64) map[string]any {
		food := map[string]any{"name": name, "kcal_per_100g": kcal}
		for nutrient, value := range nutrients {
			food[nutrient] = value
		}
		return map[string]any{"new_ingredient": food, "weight": weight, "one_off": true}
	}
	// The day is filled through both deliveries: a meal with the tool, the rest through /api/v1 like the script
	var meal mcpMeal
	session.ok("add_meal", map[string]any{"meal_datetime": "2026-03-10T12:00:00Z", "items": []map[string]any{
		// Fats 12.5 g, carbs 0.5 g, proteins 2.5 g: every sum of the meal ends on a half and is rounded up
		item("Половинки", 100, 50, map[string]float64{"fats": 25, "carbs": 1, "proteins": 5, "fiber": 0}),
		// Fibre 0 is a value: not listed in without_fiber
		item("Свиная шея", 267, 200, map[string]float64{"fats": 22.5, "proteins": 16, "fiber": 0}),
		// 1.15 + 1.35 g of fibre: 2.5 exactly in decimal, less in binary floating point
		item("Хлеб", 250, 100, map[string]float64{"fats": 1, "carbs": 50, "proteins": 8, "fiber": 1.15}),
	}}, &meal)
	a, b, c := meal.Entries[0].ID, meal.Entries[1].ID, meal.Entries[2].ID
	store := func(datetime string, items ...map[string]any) int {
		t.Helper()
		var stored foodAPIMeal
		client.expect(http.StatusCreated, http.MethodPost, "/api/v1/food", map[string]any{"meal_datetime": datetime, "items": items}, &stored)
		return stored.Entries[0].ID
	}
	// No macros at all and no fibre; fibre only; and an entry of the next UTC day that must not count
	coffee := store("2026-03-10T18:00:00Z", item("Кофе", 50, 100, nil))
	bran := store("2026-03-10T19:00:00Z", item("Отруби", 200, 100, map[string]float64{"fiber": 1.35}))
	store("2026-03-11T00:30:00Z", item("Завтра", 100, 100, map[string]float64{"fats": 50}))
	mealKcal, dayKcal := meal.TotalCalories, meal.TotalCalories+50+200

	tests := []struct {
		name       string
		day        string
		mealIDs    []int
		meal, day2 *int
		// what the case is about, checked on the tool's answer
		check func(t *testing.T, totals totalsOutput)
	}{
		{"a meal of three entries, both checks ok", "2026-03-10", []int{a, b, c}, &mealKcal, &dayKcal, func(t *testing.T, totals totalsOutput) {
			checkTotalsRow(t, "meal", totals.Meal, totalsRow{EntryIDs: []int{a, b, c}, Kcal: mealKcal, Fats: 59, Carbs: 51, Proteins: 43, Fiber: 1})
			// Fibre of the day: 1.15 + 1.35 = 2.5, rounded up
			checkTotalsRow(t, "day", &totals.DayTotal, totalsRow{Entries: 5, Kcal: dayKcal, Fats: 59, Carbs: 51, Proteins: 43, Fiber: 3})
			checkResult(t, "meal", totals.Check.Meal, "ok")
			checkResult(t, "day", totals.Check.Day, "ok")
			// Fibre 0 is not listed; the coffee has neither macros nor fibre; the lists follow the order of the day's
			// entries (newest first); in_meal follows the passed IDs
			if !slices.Equal(totals.WithoutFiber, []totalsFood{{coffee, "Кофе", false}}) ||
				!slices.Equal(totals.WithoutMacros, []totalsFood{{bran, "Отруби", false}, {coffee, "Кофе", false}}) {
				t.Errorf("without_fiber = %+v, without_macros = %+v", totals.WithoutFiber, totals.WithoutMacros)
			}
		}},
		{"a wrong expected meal total", "2026-03-10", []int{a, b, c}, ptrInt(mealKcal + 1), &dayKcal, func(t *testing.T, totals totalsOutput) {
			checkResult(t, "meal", totals.Check.Meal, "mismatch")
			checkResult(t, "day", totals.Check.Day, "ok")
		}},
		{"a wrong expected day total", "2026-03-10", []int{a, b, c}, &mealKcal, ptrInt(dayKcal - 1), func(t *testing.T, totals totalsOutput) {
			checkResult(t, "meal", totals.Check.Meal, "ok")
			checkResult(t, "day", totals.Check.Day, "mismatch")
		}},
		{"a meal ID that is not on the day", "2026-03-10", []int{a, 999999, b, c}, &mealKcal, nil, func(t *testing.T, totals totalsOutput) {
			if !slices.Equal(totals.MissingMealIDs, []int{999999}) || !slices.Equal(totals.Meal.EntryIDs, []int{a, b, c}) {
				t.Errorf("missing_meal_ids = %v, entry_ids = %v", totals.MissingMealIDs, totals.Meal.EntryIDs)
			}
			// The calories add up, but an entry is missing
			checkResult(t, "meal", totals.Check.Meal, "mismatch")
			checkResult(t, "day", totals.Check.Day, "")
		}},
		{"duplicate meal IDs", "2026-03-10", []int{c, a, c, a, coffee}, ptrInt(meal.Entries[0].Calories + meal.Entries[2].Calories + 50), nil, func(t *testing.T, totals totalsOutput) {
			if !slices.Equal(totals.Meal.EntryIDs, []int{c, a, coffee}) {
				t.Errorf("entry_ids = %v, want each ID once in the passed order", totals.Meal.EntryIDs)
			}
			checkResult(t, "meal", totals.Check.Meal, "ok")
			if !slices.Equal(totals.WithoutFiber, []totalsFood{{coffee, "Кофе", true}}) {
				t.Errorf("without_fiber = %+v, want the coffee in the meal", totals.WithoutFiber)
			}
		}},
		{"sums of exactly a half", "2026-03-10", []int{a}, nil, nil, func(t *testing.T, totals totalsOutput) {
			checkTotalsRow(t, "meal", totals.Meal, totalsRow{EntryIDs: []int{a}, Kcal: 50, Fats: 13, Carbs: 1, Proteins: 3, Fiber: 0})
			checkResult(t, "meal", totals.Check.Meal, "")
		}},
		{"the day only", "2026-03-10", nil, nil, &dayKcal, func(t *testing.T, totals totalsOutput) {
			if totals.Meal != nil {
				t.Errorf("meal = %+v, want null", totals.Meal)
			}
			checkResult(t, "day", totals.Check.Day, "ok")
		}},
		{"the next day", "2026-03-11", nil, nil, nil, func(t *testing.T, totals totalsOutput) {
			checkTotalsRow(t, "day", &totals.DayTotal, totalsRow{Entries: 1, Kcal: 100, Fats: 50})
		}},
		{"a day without entries", "2026-03-20", nil, nil, ptrInt(0), func(t *testing.T, totals totalsOutput) {
			checkTotalsRow(t, "day", &totals.DayTotal, totalsRow{})
			checkResult(t, "day", totals.Check.Day, "ok")
		}},
		{"a meal that is on another day", "2026-03-20", []int{a, b}, ptrInt(0), nil, func(t *testing.T, totals totalsOutput) {
			if !slices.Equal(totals.MissingMealIDs, []int{a, b}) || len(totals.Meal.EntryIDs) != 0 {
				t.Errorf("missing_meal_ids = %v, entry_ids = %v", totals.MissingMealIDs, totals.Meal.EntryIDs)
			}
			checkResult(t, "meal", totals.Check.Meal, "mismatch")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			arguments := map[string]any{"day": tt.day}
			args := []string{"--day", tt.day}
			if tt.mealIDs != nil {
				arguments["meal_entry_ids"] = tt.mealIDs
				args = append(args, "--meal")
				for _, id := range tt.mealIDs {
					args = append(args, fmt.Sprint(id))
				}
			}
			if tt.meal != nil {
				arguments["expect_meal_kcal"] = *tt.meal
				args = append(args, "--expect-meal-kcal", fmt.Sprint(*tt.meal))
			}
			if tt.day2 != nil {
				arguments["expect_day_kcal"] = *tt.day2
				args = append(args, "--expect-day-kcal", fmt.Sprint(*tt.day2))
			}

			_, fromScript := script.totals(args...)
			var totals totalsOutput
			fromTool := session.ok("get_totals", arguments, &totals)

			// The same JSON, value for value
			if compactJSON(t, fromTool) != compactJSON(t, fromScript) {
				t.Errorf("get_totals = %s\nthe skill client printed %s", fromTool, compactJSON(t, fromScript))
			}
			// And in the same shape: the keys in the order the skill text shows
			if keys := objectKeys(t, []byte(fromTool)); !slices.Equal(keys, objectKeys(t, []byte(fromScript))) {
				t.Errorf("get_totals keys = %q, the skill client prints %q", keys, objectKeys(t, []byte(fromScript)))
			}
			var rows struct {
				Meal     json.RawMessage `json:"meal"`
				DayTotal json.RawMessage `json:"day_total"`
			}
			if err := json.Unmarshal([]byte(fromTool), &rows); err != nil {
				t.Fatal(err)
			}
			if keys := objectKeys(t, rows.DayTotal); !slices.Equal(keys, []string{"entries", "kcal", "fats", "carbs", "proteins", "fiber"}) {
				t.Errorf("day_total keys = %q", keys)
			}
			if string(rows.Meal) != "null" {
				if keys := objectKeys(t, rows.Meal); !slices.Equal(keys, []string{"entry_ids", "kcal", "fats", "carbs", "proteins", "fiber"}) {
					t.Errorf("meal keys = %q", keys)
				}
			}
			tt.check(t, totals)
		})
	}

	// The script refuses the same arguments the tool refuses
	script.rejectedLocally([]string{"totals", "--day", "2026-03-10", "--expect-meal-kcal", "5"}, "--expect-meal-kcal")
	session.fails("get_totals", map[string]any{"day": "2026-03-10", "expect_meal_kcal": 5}, "expect_meal_kcal")
}

func ptrInt(v int) *int { return &v }

// One user, both deliveries at once: what one logs the other sees
func TestMCPAndTheSkillClientShareTheData(t *testing.T) {
	script, session, client, user := newParityEnv(t, "mcp-both@example.com")

	// An ingredient list with what the table has to format: unknown values, zeros, decimals, usage, names in two cases
	user.session(client)
	for _, body := range []map[string]any{
		{"name": "яблоко", "kcalPer100g": 52.5},
		{"name": "Яйцо", "kcalPer100g": 157, "fats": 11.5, "carbs": 0.7, "proteins": 12.7, "fiber": 0},
		{"name": "абрикос", "kcalPer100g": 44.123456789, "fiber": 2.1},
		{"name": "Хлеб ржаной", "kcalPer100g": 250, "fats": 1, "carbs": 50, "proteins": 8},
		{"name": "Zucchini", "kcalPer100g": 17, "fats": 0, "carbs": 0, "proteins": 0},
	} {
		createWebIngredient(t, client, body)
	}
	user.key(client)
	bread := listIngredients(t, client)["Хлеб ржаной"].ID

	// A meal logged with the downloaded client is seen by the tools
	payload, _ := json.Marshal(map[string]any{"meal_datetime": "2026-03-10T12:00:00Z", "items": []map[string]any{
		{"ingredient_id": bread, "weight": 100},
		{"new_ingredient": map[string]any{"name": "Сырники", "kcal_per_100g": 220, "fats": 9, "carbs": 20, "proteins": 14, "fiber": 0.5}, "weight": 150},
	}})
	var viaScript foodAPIMeal
	if err := json.Unmarshal([]byte(script.ok("add", "--json", string(payload))), &viaScript); err != nil || len(viaScript.Entries) != 2 {
		t.Fatalf("the client's add: %v, %+v", err, viaScript)
	}
	var entries []struct {
		ID   int    `json:"id"`
		Food string `json:"food"`
	}
	session.ok("list_entries", map[string]any{"from": "2026-03-10"}, &entries)
	if len(entries) != 2 || !slices.ContainsFunc(entries, func(e struct {
		ID   int    `json:"id"`
		Food string `json:"food"`
	}) bool {
		return e.ID == viaScript.Entries[1].ID && e.Food == "Сырники"
	}) {
		t.Errorf("list_entries = %+v, want the two entries the client logged", entries)
	}
	var totals totalsOutput
	session.ok("get_totals", map[string]any{"day": viaScript.Day, "meal_entry_ids": []int{viaScript.Entries[0].ID, viaScript.Entries[1].ID},
		"expect_meal_kcal": viaScript.TotalCalories, "expect_day_kcal": *viaScript.DayTotalCalories}, &totals)
	checkResult(t, "meal", totals.Check.Meal, "ok")
	checkResult(t, "day", totals.Check.Day, "ok")

	// A meal logged with the tool is seen by the downloaded client
	var viaTool mcpMeal
	session.ok("add_meal", map[string]any{"meal_datetime": "2026-03-10T19:00:00Z", "items": []map[string]any{
		{"ingredient_id": bread, "weight": 50},
		{"new_ingredient": map[string]any{"name": "Паста карбонара", "kcal_per_100g": 180, "fiber": 1.5}, "weight": 300, "one_off": true},
	}}, &viaTool)
	script.takeRequests()
	scriptEntries := script.ok("entries", "--from", "2026-03-10", "--to", "2026-03-10")
	if got := session.ok("list_entries", map[string]any{"from": "2026-03-10", "to": "2026-03-10"}, nil); compactJSON(t, got) != compactJSON(t, scriptEntries) ||
		!strings.Contains(scriptEntries, "Паста карбонара") {
		t.Errorf("list_entries = %s\nthe skill client printed %s", got, compactJSON(t, scriptEntries))
	}
	script.takeRequests()
	_, scriptTotals := script.totals("--day", "2026-03-10", "--meal", fmt.Sprint(viaTool.Entries[0].ID), fmt.Sprint(viaTool.Entries[1].ID),
		"--expect-meal-kcal", fmt.Sprint(viaTool.TotalCalories), "--expect-day-kcal", fmt.Sprint(*viaTool.DayTotalCalories))
	toolTotals := session.ok("get_totals", map[string]any{"day": "2026-03-10", "meal_entry_ids": []int{viaTool.Entries[0].ID, viaTool.Entries[1].ID},
		"expect_meal_kcal": viaTool.TotalCalories, "expect_day_kcal": *viaTool.DayTotalCalories}, &totals)
	if compactJSON(t, toolTotals) != compactJSON(t, scriptTotals) || totals.DayTotal.Entries != 4 {
		t.Errorf("get_totals = %s\nthe skill client printed %s", toolTotals, compactJSON(t, scriptTotals))
	}
	checkResult(t, "meal", totals.Check.Meal, "ok")
	checkResult(t, "day", totals.Check.Day, "ok")

	// The ingredient table is the client's table, row for row: the order, "-" for unknown, the number format
	table := session.ok("list_ingredients", nil, nil)
	if fromScript := strings.TrimSuffix(script.ok("ingredients"), "\n"); table != fromScript {
		t.Errorf("list_ingredients =\n%s\nthe skill client printed\n%s", table, fromScript)
	}
	rows, notice := tableRows(t, table)
	if len(rows) != 6 || notice != "" || !strings.HasPrefix(rows[0], fmt.Sprintf("%d\tХлеб ржаной\t250\t1\t50\t8\t-\t2\t2026-03-10", bread)) {
		t.Errorf("ingredient table:\n%s\nwant six rows, the bread first (used twice)", table)
	}
	for _, row := range []string{"\tабрикос\t44.1235\t-\t-\t-\t2.1\t0\t-", "\tZucchini\t17\t0\t0\t0\t-\t0\t-", "\tЯйцо\t157\t11.5\t0.7\t12.7\t0\t0\t-"} {
		if !strings.Contains(table, row) {
			t.Errorf("the ingredient table has no row %q:\n%s", row, table)
		}
	}

	// Weigh-ins and the report: the same lists. The client prints the /api/v1 entries, which have the user_id
	// that a tool answer leaves out.
	session.ok("add_weight", map[string]any{"weight": 79.4, "date": "2026-03-07"}, nil)
	script.ok("add-weight", "--weight", "80.1", "--date", "2026-03-05")
	if got, want := session.ok("list_weights", map[string]any{"all": true}, nil), script.ok("weights", "--all"); compactJSON(t, got) != weighInsAsTool(t, want) {
		t.Errorf("list_weights all = %s\nthe skill client printed %s", got, compactJSON(t, want))
	}
	if got, want := session.ok("list_weights", map[string]any{"from": "2026-03-01", "to": "2026-03-31"}, nil),
		script.ok("weights", "--from", "2026-03-01", "--to", "2026-03-31"); compactJSON(t, got) != weighInsAsTool(t, want) {
		t.Errorf("list_weights of March = %s\nthe skill client printed %s", got, compactJSON(t, want))
	}
	if got, want := session.ok("get_report", map[string]any{"from": "2026-03-01", "to": "2026-03-31"}, nil),
		script.ok("report", "--from", "2026-03-01", "--to", "2026-03-31"); got != compactJSON(t, want) && compactJSON(t, got) != compactJSON(t, want) {
		t.Errorf("get_report = %s\nthe skill client printed %s", got, compactJSON(t, want))
	}
	// The script prints null where the tool says it in words
	if got := strings.TrimSpace(script.ok("goal")); got != "null" {
		t.Errorf("the client's goal = %q, want null", got)
	}
	if got := session.ok("get_goal", nil, nil); got != "No weight goal is set" {
		t.Errorf("get_goal = %q", got)
	}
	// The same version: SKILL_VERSION of the client is the version the MCP skill states
	version := strings.TrimSpace(script.ok("version"))
	if version != templateSkillVersion(t) || !strings.Contains(session.InitializeResult().ServerInfo.Version, version) {
		t.Errorf("client version %q, server version %q", version, session.InitializeResult().ServerInfo.Version)
	}
}
