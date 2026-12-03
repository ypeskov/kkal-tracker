package mcpserver

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/models"
	reportsservice "ypeskov/kkal-tracker/internal/services/reports"
)

func floatPtr(v float64) *float64 { return &v }

// manyIngredients builds n ingredients with Cyrillic names, in an order that is not the order of the table
func manyIngredients(n int) []*models.UserIngredientUsage {
	ingredients := make([]*models.UserIngredientUsage, n)
	for i := range n {
		lastUsed := fmt.Sprintf("2026-%02d-%02d", i%12+1, i%28+1)
		ingredient := &models.UserIngredientUsage{
			UserIngredient: models.UserIngredient{
				ID: i + 1, Name: fmt.Sprintf("Продукт номер %04d (вес сырой)", n-i), KcalPer100g: float64(50 + i%800),
				Fats: floatPtr(float64(i%40) + 0.5), Proteins: floatPtr(float64(i % 30)),
			},
			TimesUsed: i % 17,
			LastUsed:  &lastUsed,
		}
		if i%3 == 0 {
			ingredient.Carbs, ingredient.Fiber = floatPtr(12.25), floatPtr(0)
		}
		if i%5 == 0 {
			ingredient.LastUsed, ingredient.TimesUsed = nil, 0
		}
		ingredients[i] = ingredient
	}
	return ingredients
}

var incompleteNotice = regexp.MustCompile(`^# INCOMPLETE LIST: (\d+) of (\d+) ingredients are shown \(rows (\d+)-(\d+)\)\. ` +
	`Call this tool again with offset=(\d+) for the next rows, until the list is complete\. ` +
	`Do not treat a food as new before you have checked the remaining rows\.$`)

// page splits a table into its rows and the numbers of its last line (nil when the list is complete)
func page(t *testing.T, table string) (rows []string, notice []int) {
	t.Helper()
	lines := strings.Split(table, "\n")
	if lines[0] != ingredientsHeader {
		t.Fatalf("header = %q", lines[0])
	}
	for i, line := range lines[1:] {
		if match := incompleteNotice.FindStringSubmatch(line); match != nil {
			if i != len(lines)-2 {
				t.Fatalf("the notice is not the last line")
			}
			for _, number := range match[1:] {
				value, _ := strconv.Atoi(number)
				notice = append(notice, value)
			}
			continue
		}
		// Whole rows only: nine columns, never a cut one
		if strings.Count(line, "\t") != 8 || strings.HasPrefix(line, "#") {
			t.Fatalf("row %q is not a whole row", line)
		}
		rows = append(rows, line)
	}
	return rows, notice
}

// The table of the skill client: most used first, then by name ignoring case; "-" for unknown; no trailing .0
func TestIngredientsTableMatchesTheClientFormat(t *testing.T) {
	used := "2026-10-02"
	ingredients := []*models.UserIngredientUsage{
		{UserIngredient: models.UserIngredient{ID: 94, Name: "хлеб ржаной", KcalPer100g: 250, Fats: floatPtr(1), Carbs: floatPtr(50), Proteins: floatPtr(8)}, TimesUsed: 40},
		{UserIngredient: models.UserIngredient{ID: 75, Name: "Помидор", KcalPer100g: 20, Fats: floatPtr(0.2), Carbs: floatPtr(4.2), Proteins: floatPtr(0.6), Fiber: floatPtr(1.2)}, TimesUsed: 314, LastUsed: &used},
		{UserIngredient: models.UserIngredient{ID: 3, Name: "Яблоко", KcalPer100g: 52.5, Fiber: floatPtr(0)}, TimesUsed: 40},
		{UserIngredient: models.UserIngredient{ID: 4, Name: "Tab\tand\nbreak", KcalPer100g: 0.123456789}},
		{UserIngredient: models.UserIngredient{ID: 5, Name: "Абрикос", KcalPer100g: 44}, TimesUsed: 40},
	}
	want := strings.Join([]string{
		ingredientsHeader,
		"75\tПомидор\t20\t0.2\t4.2\t0.6\t1.2\t314\t2026-10-02",
		"5\tАбрикос\t44\t-\t-\t-\t-\t40\t-",
		"94\tхлеб ржаной\t250\t1\t50\t8\t-\t40\t-",
		"3\tЯблоко\t52.5\t-\t-\t-\t0\t40\t-",
		// A tab or a line break in a name must not make a column or a row
		"4\tTab and break\t0.123457\t-\t-\t-\t-\t0\t-",
	}, "\n")
	if got := ingredientsTable(ingredients, 0, DefaultMaxResultBytes); got != want {
		t.Errorf("table =\n%s\nwant\n%s", got, want)
	}
	// The caller's slice keeps its order
	if ingredients[0].ID != 94 {
		t.Error("the table sorted the caller's slice")
	}
	if got := ingredientsTable(nil, 0, DefaultMaxResultBytes); got != ingredientsHeader {
		t.Errorf("empty table = %q", got)
	}
}

func TestIngredientsTablePaging(t *testing.T) {
	ingredients := manyIngredients(700)
	full := ingredientsTable(ingredients, 0, 10_000_000)
	fullRows, notice := page(t, full)
	if len(fullRows) != 700 || notice != nil {
		t.Fatalf("the uncapped table has %d rows and notice %v", len(fullRows), notice)
	}

	for _, maxBytes := range []int{1500, 4000, 20_000, DefaultMaxResultBytes} {
		t.Run(strconv.Itoa(maxBytes), func(t *testing.T) {
			var collected []string
			offset, pages := 0, 0
			for {
				table := ingredientsTable(ingredients, offset, maxBytes)
				if len(table) > maxBytes {
					t.Fatalf("offset %d: the page has %d bytes, above the cap of %d", offset, len(table), maxBytes)
				}
				rows, notice := page(t, table)
				collected = append(collected, rows...)
				pages++
				if notice == nil {
					break
				}
				// "N of M shown", the rows, and where to continue
				if notice[0] != len(rows) || notice[1] != 700 || notice[2] != offset+1 || notice[3] != offset+len(rows) || notice[4] != offset+len(rows) {
					t.Fatalf("offset %d: notice %v does not describe a page of %d rows", offset, notice, len(rows))
				}
				offset = notice[4]
				if pages > 1000 {
					t.Fatal("paging does not end")
				}
			}
			// All pages together are the full list: no duplicate, no gap, the same order
			if !slices.Equal(collected, fullRows) {
				t.Errorf("%d pages gave %d rows that differ from the %d rows of the full list", pages, len(collected), len(fullRows))
			}
			if maxBytes < len(full) && pages < 2 {
				t.Errorf("the list of %d bytes came in one page under a cap of %d", len(full), maxBytes)
			}
			t.Logf("cap %d: %d pages", maxBytes, pages)
		})
	}

	// Beyond the end: the header and no rows, and no notice
	for _, offset := range []int{700, 701, 100_000} {
		if table := ingredientsTable(ingredients, offset, 4000); table != ingredientsHeader {
			t.Errorf("offset %d = %q, want the header only", offset, table)
		}
	}
	// A list that fits has no last line and is the plain table
	if table := ingredientsTable(manyIngredients(5), 0, 4000); strings.Contains(table, "#") || strings.Count(table, "\n") != 5 {
		t.Errorf("a short list = %q", table)
	}
}

func manyEntries(n int) []*models.CalorieEntry {
	entries := make([]*models.CalorieEntry, n)
	for i := range n {
		entries[i] = &models.CalorieEntry{
			ID: i + 1, UserID: testUserID, Food: fmt.Sprintf("Свиная шея (вес сырой) %d", i), Calories: 267, Weight: 100, KcalPer100g: 267,
			Fats: floatPtr(22.5), Proteins: floatPtr(16), Fiber: floatPtr(0), MealDatetime: time.Date(2026, 3, 1+i%28, 12, 0, 0, 0, time.UTC),
		}
	}
	return entries
}

func manyWeights(n int) []*models.WeightHistory {
	history := make([]*models.WeightHistory, n)
	for i := range n {
		day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i)
		history[i] = &models.WeightHistory{ID: i + 1, UserID: testUserID, Weight: 80 - float64(i)/10, RecordedAt: day, CreatedAt: day}
	}
	return history
}

func manyReportDays(n int) *reportsservice.ReportDataResponse {
	report := &reportsservice.ReportDataResponse{}
	// Newest first: the tool sorts the days
	for i := n - 1; i >= 0; i-- {
		day := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format(dayLayout)
		report.WeightHistory = append(report.WeightHistory, reportsservice.WeightDataPoint{Date: day, Weight: 80.5})
		report.CalorieHistory = append(report.CalorieHistory, reportsservice.CalorieDataPoint{Date: day, Calories: 2100})
	}
	return report
}

// With the cap lowered: the ingredient list is paged, the period lists are refused whole
func TestResultCapWithALoweredCap(t *testing.T) {
	const lowCap = 3000
	f := &fakes{ingredients: manyIngredients(120), entries: manyEntries(40), weights: manyWeights(60), report: manyReportDays(90)}
	server := newTestServer(t, f, Options{MaxResultBytes: lowCap})
	session := server.connect(false)

	// list_ingredients: whole rows, the notice, and offset walks the whole list
	var collected []string
	offset := 0
	for range 200 {
		table, isError := callTool(t, session, "list_ingredients", map[string]any{"offset": offset})
		if isError || len(table) > lowCap {
			t.Fatalf("list_ingredients offset %d: error %v, %d bytes", offset, isError, len(table))
		}
		rows, notice := page(t, table)
		collected = append(collected, rows...)
		if notice == nil {
			break
		}
		if notice[1] != 120 {
			t.Fatalf("notice %v does not name the 120 ingredients", notice)
		}
		offset = notice[4]
	}
	fullRows, _ := page(t, ingredientsTable(f.ingredients, 0, 10_000_000))
	if !slices.Equal(collected, fullRows) {
		t.Errorf("the pages gave %d rows, want the %d rows of the full list in order", len(collected), len(fullRows))
	}
	if table, isError := callTool(t, session, "list_ingredients", map[string]any{"offset": 500}); isError || table != ingredientsHeader {
		t.Errorf("offset beyond the end = %q (error %v), want the header only", table, isError)
	}
	if text, isError := callTool(t, session, "list_ingredients", map[string]any{"offset": -1}); !isError || !strings.Contains(text, "offset") {
		t.Errorf("negative offset = %q (error %v)", text, isError)
	}

	// The period lists: an error with the number of items, and no part of the list
	for _, tt := range []struct {
		tool      string
		arguments map[string]any
		wantParts []string
		forbidden string
	}{
		{"list_entries", map[string]any{"from": "2026-03-01", "to": "2026-03-28"}, []string{"40 diary entries", "2026-03-01", "2026-03-28", "shorter date range"}, "Свиная"},
		{"list_weights", map[string]any{"from": "2026-01-01", "to": "2026-03-01"}, []string{"60 weigh-ins", "shorter date range"}, "recorded_at"},
		{"list_weights", map[string]any{"all": true}, []string{"60 weigh-ins", "from and to"}, "recorded_at"},
		{"get_report", map[string]any{"from": "2020-01-01", "to": "2020-03-30"}, []string{"180 report rows", "shorter date range"}, "calories\":"},
	} {
		text, isError := callTool(t, session, tt.tool, tt.arguments)
		if !isError || len(text) > lowCap {
			t.Errorf("%s %v: error %v, %d bytes; want a tool error under the cap", tt.tool, tt.arguments, isError, len(text))
			continue
		}
		for _, part := range tt.wantParts {
			if !strings.Contains(text, part) {
				t.Errorf("%s %v: error %q does not contain %q", tt.tool, tt.arguments, text, part)
			}
		}
		if strings.Contains(text, tt.forbidden) {
			t.Errorf("%s %v: the error carries a part of the list: %q", tt.tool, tt.arguments, text)
		}
	}

	// get_totals over the same day works: the entries are summed on the server, not sent
	if text, isError := callTool(t, session, "get_totals", map[string]any{"day": "2026-03-01"}); isError || !strings.Contains(text, `"entries":40`) {
		t.Errorf("get_totals = %q (error %v)", text, isError)
	}
}

// At the real cap no result is longer than the cap, however much data the user has
func TestResultCapAtTheRealCap(t *testing.T) {
	f := &fakes{ingredients: manyIngredients(4000), entries: manyEntries(2000), weights: manyWeights(3000), report: manyReportDays(5000)}
	server := newTestServer(t, f, Options{})
	session := server.connect(false)

	table, isError := callTool(t, session, "list_ingredients", nil)
	rows, notice := page(t, table)
	if isError || len(table) > DefaultMaxResultBytes || notice == nil || notice[1] != 4000 || len(rows) < 800 {
		t.Errorf("list_ingredients: error %v, %d bytes, %d rows, notice %v", isError, len(table), len(rows), notice)
	}
	t.Logf("%d ingredient rows fit into the cap of %d bytes (%d bytes per row on average)", len(rows), DefaultMaxResultBytes, len(table)/max(len(rows), 1))

	for tool, arguments := range map[string]map[string]any{
		"list_entries": {"from": "2026-03-01", "to": "2026-03-28"},
		"list_weights": {"all": true},
		"get_report":   {"from": "2020-01-01", "to": "2033-09-08"},
	} {
		text, isError := callTool(t, session, tool, arguments)
		if !isError || len(text) > 1000 || !strings.Contains(text, "too large") {
			t.Errorf("%s: error %v, %d bytes: %.200s", tool, isError, len(text), text)
		}
	}

	// Just below the cap the same tools answer the whole list
	f.entries, f.weights, f.report = manyEntries(300), manyWeights(700), manyReportDays(1100)
	for tool, arguments := range map[string]map[string]any{
		"list_entries": {"from": "2026-03-01", "to": "2026-03-28"},
		"list_weights": {"all": true},
		"get_report":   {"from": "2020-01-01", "to": "2023-01-04"},
	} {
		text, isError := callTool(t, session, tool, arguments)
		if isError || len(text) > DefaultMaxResultBytes || !json.Valid([]byte(text)) {
			t.Errorf("%s: error %v, %d bytes, valid JSON %v", tool, isError, len(text), json.Valid([]byte(text)))
		}
		t.Logf("%s: %d bytes", tool, len(text))
	}
}

// The last guard: a result above the cap that no tool expected is refused, never cut
func TestCappedRefusesAnOversizedResult(t *testing.T) {
	server := newTestServer(t, &fakes{}, Options{MaxResultBytes: 100})
	c := &call{h: server.handler, userID: testUserID, tool: "some_tool"}

	small := textResult(strings.Repeat("я", 50))
	if got := server.handler.capped(c, small); got != small {
		t.Error("a result of exactly the cap was refused")
	}
	// 51 Cyrillic letters are 102 bytes: counted in bytes, not in characters
	result := server.handler.capped(c, textResult(strings.Repeat("я", 51)))
	if !result.IsError || resultSize(result) > 100 {
		t.Errorf("an oversized result was passed on: %+v", result)
	}
	if !strings.Contains(server.logs.String(), "MCP tool result exceeds the cap") {
		t.Error("the refusal was not logged")
	}
}

// The report is sorted by date and its lists are never null
func TestReportIsSortedAndNeverNull(t *testing.T) {
	f := &fakes{report: manyReportDays(5)}
	server := newTestServer(t, f, Options{})
	session := server.connect(false)

	var report reportsservice.ReportDataResponse
	text, isError := callTool(t, session, "get_report", map[string]any{"from": "2020-01-01", "to": "2020-01-05"})
	if isError || json.Unmarshal([]byte(text), &report) != nil {
		t.Fatalf("get_report = %q (error %v)", text, isError)
	}
	if !slices.IsSortedFunc(report.WeightHistory, func(a, b reportsservice.WeightDataPoint) int { return strings.Compare(a.Date, b.Date) }) ||
		!slices.IsSortedFunc(report.CalorieHistory, func(a, b reportsservice.CalorieDataPoint) int { return strings.Compare(a.Date, b.Date) }) ||
		len(report.WeightHistory) != 5 || report.WeightHistory[0].Date != "2020-01-01" {
		t.Errorf("the report is not sorted by date: %s", text)
	}

	f.report = &reportsservice.ReportDataResponse{}
	if text, isError := callTool(t, session, "get_report", nil); isError || text != `{"weight_history":[],"calorie_history":[]}` {
		t.Errorf("an empty report = %q (error %v)", text, isError)
	}
	f.weights = nil
	if text, isError := callTool(t, session, "list_weights", nil); isError || text != "[]" {
		t.Errorf("an empty weight history = %q (error %v), want []", text, isError)
	}
	f.entries = nil
	if text, isError := callTool(t, session, "list_entries", nil); isError || text != "[]" {
		t.Errorf("an empty diary day = %q (error %v), want []", text, isError)
	}
}
