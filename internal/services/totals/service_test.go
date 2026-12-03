package totals

import (
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/models"
)

func ptr[T any](v T) *T { return &v }

type fakeEntries struct {
	entries  []*models.CalorieEntry
	err      error
	from, to string
	userID   int
	calls    int
}

func (f *fakeEntries) GetEntriesByDateRange(userID int, from, to string) ([]*models.CalorieEntry, error) {
	f.calls++
	f.userID, f.from, f.to = userID, from, to
	return f.entries, f.err
}

func entry(id int, food string, calories int, weight float64, fats, carbs, proteins, fiber *float64) *models.CalorieEntry {
	return &models.CalorieEntry{ID: id, Food: food, Calories: calories, Weight: weight, Fats: fats, Carbs: carbs, Proteins: proteins, Fiber: fiber}
}

func asJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestGetTotalsReadsOneDayOfTheUser(t *testing.T) {
	entries := &fakeEntries{}
	service := New(entries, slog.New(slog.DiscardHandler))

	result, err := service.GetTotals(42, &Request{Day: "2026-10-13"})
	if err != nil {
		t.Fatal(err)
	}
	if entries.userID != 42 || entries.from != "2026-10-13" || entries.to != "2026-10-13" || entries.calls != 1 {
		t.Errorf("entries were read for user %d from %s to %s in %d calls", entries.userID, entries.from, entries.to, entries.calls)
	}
	// A day without entries: zeros, empty lists (not null), no checks
	want := `{"day":"2026-10-13","meal":null,"day_total":{"entries":0,"kcal":0,"fats":0,"carbs":0,"proteins":0,"fiber":0},` +
		`"missing_meal_ids":[],"without_macros":[],"without_fiber":[],"check":{"meal":null,"day":null}}`
	if got := asJSON(t, result); got != want {
		t.Errorf("result = %s\nwant     %s", got, want)
	}
}

func TestGetTotalsErrors(t *testing.T) {
	entries := &fakeEntries{}
	service := New(entries, slog.New(slog.DiscardHandler))

	// Expected meal calories without a meal: refused before anything is read
	if _, err := service.GetTotals(1, &Request{Day: "2026-10-13", ExpectMealKcal: ptr(500)}); !errors.Is(err, ErrExpectedMealWithoutEntries) || entries.calls != 0 {
		t.Errorf("error = %v after %d reads, want ErrExpectedMealWithoutEntries and no read", err, entries.calls)
	}

	entries.err = errors.New("database is locked")
	if result, err := service.GetTotals(1, &Request{Day: "2026-10-13"}); err == nil || result != nil {
		t.Errorf("GetTotals = %v, %v; want the error of the read", result, err)
	}
}

func TestCalculate(t *testing.T) {
	// Fats 12.5 g exactly (5 × 250 / 100): rounded half up to 13. Carbs: 0.1 × 3 = 0.3 exactly in decimal.
	day := []*models.CalorieEntry{
		entry(1, "Coffee", 4, 200, nil, nil, nil, nil),
		entry(2, "Cheese", 900, 250, ptr(5.0), ptr(0.1), ptr(10.2), ptr(0.0)),
		entry(3, "Bread", 250, 100, ptr(1.0), ptr(50.0), ptr(8.0), nil),
		entry(4, "Butter", 75, 10, ptr(82.5), nil, nil, ptr(0.0)),
	}

	tests := []struct {
		name string
		req  Request
		want string
	}{
		{"day only", Request{Day: "2026-10-13"},
			`{"day":"2026-10-13","meal":null,` +
				`"day_total":{"entries":4,"kcal":1229,"fats":22,"carbs":50,"proteins":34,"fiber":0},"missing_meal_ids":[],` +
				`"without_macros":[{"id":1,"food":"Coffee","in_meal":false}],` +
				`"without_fiber":[{"id":1,"food":"Coffee","in_meal":false},{"id":3,"food":"Bread","in_meal":false}],` +
				`"check":{"meal":null,"day":null}}`},
		{"meal with both checks ok", Request{Day: "2026-10-13", MealEntryIDs: []int{2, 1}, ExpectMealKcal: ptr(904), ExpectDayKcal: ptr(1229)},
			`{"day":"2026-10-13","meal":{"entry_ids":[2,1],"kcal":904,"fats":13,"carbs":0,"proteins":26,"fiber":0},` +
				`"day_total":{"entries":4,"kcal":1229,"fats":22,"carbs":50,"proteins":34,"fiber":0},"missing_meal_ids":[],` +
				`"without_macros":[{"id":1,"food":"Coffee","in_meal":true}],` +
				`"without_fiber":[{"id":1,"food":"Coffee","in_meal":true},{"id":3,"food":"Bread","in_meal":false}],` +
				`"check":{"meal":"ok","day":"ok"}}`},
		{"wrong expectations", Request{Day: "2026-10-13", MealEntryIDs: []int{2}, ExpectMealKcal: ptr(901), ExpectDayKcal: ptr(1)},
			`{"day":"2026-10-13","meal":{"entry_ids":[2],"kcal":900,"fats":13,"carbs":0,"proteins":26,"fiber":0},` +
				`"day_total":{"entries":4,"kcal":1229,"fats":22,"carbs":50,"proteins":34,"fiber":0},"missing_meal_ids":[],` +
				`"without_macros":[{"id":1,"food":"Coffee","in_meal":false}],` +
				`"without_fiber":[{"id":1,"food":"Coffee","in_meal":false},{"id":3,"food":"Bread","in_meal":false}],` +
				`"check":{"meal":"mismatch","day":"mismatch"}}`},
		// A missing ID makes the meal check a mismatch even when the calories add up; duplicates count once
		{"missing and duplicate ids", Request{Day: "2026-10-13", MealEntryIDs: []int{3, 99, 3, 4, 99}, ExpectMealKcal: ptr(325)},
			`{"day":"2026-10-13","meal":{"entry_ids":[3,4],"kcal":325,"fats":9,"carbs":50,"proteins":8,"fiber":0},` +
				`"day_total":{"entries":4,"kcal":1229,"fats":22,"carbs":50,"proteins":34,"fiber":0},"missing_meal_ids":[99],` +
				`"without_macros":[{"id":1,"food":"Coffee","in_meal":false}],` +
				`"without_fiber":[{"id":1,"food":"Coffee","in_meal":false},{"id":3,"food":"Bread","in_meal":true}],` +
				`"check":{"meal":"mismatch","day":null}}`},
		{"meal of unknown entries only", Request{Day: "2026-10-13", MealEntryIDs: []int{77}},
			`{"day":"2026-10-13","meal":{"entry_ids":[],"kcal":0,"fats":0,"carbs":0,"proteins":0,"fiber":0},` +
				`"day_total":{"entries":4,"kcal":1229,"fats":22,"carbs":50,"proteins":34,"fiber":0},"missing_meal_ids":[77],` +
				`"without_macros":[{"id":1,"food":"Coffee","in_meal":false}],` +
				`"without_fiber":[{"id":1,"food":"Coffee","in_meal":false},{"id":3,"food":"Bread","in_meal":false}],` +
				`"check":{"meal":null,"day":null}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := asJSON(t, Calculate(&tt.req, day)); got != tt.want {
				t.Errorf("result = %s\nwant     %s", got, tt.want)
			}
		})
	}
}

// The number of meal entry IDs is bounded, and de-duplicating them is linear
func TestMealEntryIDsAreBoundedAndCheap(t *testing.T) {
	entries := &fakeEntries{}
	service := New(entries, slog.New(slog.DiscardHandler))

	ids := make([]int, MaxMealEntryIDs+1)
	for i := range ids {
		ids[i] = i + 1
	}
	if _, err := service.GetTotals(1, &Request{Day: "2026-10-13", MealEntryIDs: ids}); !errors.Is(err, ErrTooManyMealEntries) ||
		err.Error() != "meal_entry_ids must contain at most 200 IDs" || entries.calls != 0 {
		t.Errorf("error = %v after %d reads, want ErrTooManyMealEntries and no read", err, entries.calls)
	}
	// Duplicates count: the bound is on what was sent
	if result, err := service.GetTotals(1, &Request{Day: "2026-10-13", MealEntryIDs: ids[:MaxMealEntryIDs]}); err != nil ||
		len(result.MissingMealIDs) != MaxMealEntryIDs {
		t.Errorf("the allowed number of IDs: %v", err)
	}

	// Calculate itself (no bound: a pure function) stays fast and ordered on a list far beyond it
	many := make([]int, 0, 400_000)
	for i := range 200_000 {
		many = append(many, 200_000-i, 200_000-i)
	}
	started := time.Now()
	result := Calculate(&Request{Day: "2026-10-13", MealEntryIDs: many}, []*models.CalorieEntry{entry(7, "a", 10, 100, nil, nil, nil, nil)})
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Errorf("de-duplicating 400,000 IDs took %v", elapsed)
	}
	if len(result.MissingMealIDs) != 199_999 || result.MissingMealIDs[0] != 200_000 || result.MissingMealIDs[1] != 199_999 ||
		!reflect.DeepEqual(result.Meal.EntryIDs, []int{7}) || !result.WithoutMacros[0].InMeal {
		t.Errorf("%d missing IDs starting with %v, entry_ids %v", len(result.MissingMealIDs), result.MissingMealIDs[:2], result.Meal.EntryIDs)
	}
}

// The grams are summed exactly and rounded once, half up: binary floating point would get these wrong
func TestGramsAreExactDecimalsRoundedHalfUp(t *testing.T) {
	tests := []struct {
		name    string
		entries []*models.CalorieEntry
		want    int
	}{
		{"12.5 rounds up", []*models.CalorieEntry{entry(1, "a", 0, 250, ptr(5.0), nil, nil, nil)}, 13},
		{"0.5 rounds up", []*models.CalorieEntry{entry(1, "a", 0, 50, ptr(1.0), nil, nil, nil)}, 1},
		{"0.49 rounds down", []*models.CalorieEntry{entry(1, "a", 0, 49, ptr(1.0), nil, nil, nil)}, 0},
		// 1.15 × 100 / 100 + 1.35: 2.5 exactly in decimal, 2.4999999999999996 in binary floating point
		{"a half made of two parts", []*models.CalorieEntry{entry(1, "a", 0, 100, ptr(1.15), nil, nil, nil), entry(2, "b", 0, 100, ptr(1.35), nil, nil, nil)}, 3},
		// 0.1 + 0.2 parts: 0.5 exactly
		{"tenths", []*models.CalorieEntry{entry(1, "a", 0, 10, ptr(1.0), nil, nil, nil), entry(2, "b", 0, 20, ptr(1.0), nil, nil, nil), entry(3, "c", 0, 20, ptr(1.0), nil, nil, nil)}, 1},
		// Rounded once at the end: three times 0.4 is 1.2, not three zeros
		{"rounded once", []*models.CalorieEntry{entry(1, "a", 0, 40, ptr(1.0), nil, nil, nil), entry(2, "b", 0, 40, ptr(1.0), nil, nil, nil), entry(3, "c", 0, 40, ptr(1.0), nil, nil, nil)}, 1},
		{"unknown counts as zero", []*models.CalorieEntry{entry(1, "a", 0, 100, nil, nil, nil, nil), entry(2, "b", 0, 150, ptr(1.0), nil, nil, nil)}, 2},
		{"a fractional weight", []*models.CalorieEntry{entry(1, "a", 0, 33.3, ptr(7.5), nil, nil, nil)}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Calculate(&Request{Day: "2026-01-01"}, tt.entries).DayTotal.Fats; got != tt.want {
				t.Errorf("fats = %d, want %d", got, tt.want)
			}
		})
	}
}

// The calories are the stored ones: nothing is recalculated from weight and calories per 100 g
func TestCaloriesAreTheStoredOnes(t *testing.T) {
	stored := []*models.CalorieEntry{{ID: 1, Food: "a", Calories: 123, Weight: 100, KcalPer100g: 999}}
	result := Calculate(&Request{Day: "2026-01-01", MealEntryIDs: []int{1}}, stored)
	if result.DayTotal.Kcal != 123 || result.Meal.Kcal != 123 {
		t.Errorf("kcal = %d / %d, want the stored 123", result.Meal.Kcal, result.DayTotal.Kcal)
	}
	if !reflect.DeepEqual(result.Meal.EntryIDs, []int{1}) {
		t.Errorf("entry ids = %v", result.Meal.EntryIDs)
	}
}
