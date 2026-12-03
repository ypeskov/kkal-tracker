// Package totals adds up the calories, macros and fibre of a diary day and of one meal of it.
//
// It is the server-side twin of the totals command of the skill client (skills/kkal-tracker-food-log/scripts/
// kkal_client.py, cmd_totals): the same input gives the same result, which a test checks against the client.
package totals

import (
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strconv"

	"ypeskov/kkal-tracker/internal/models"
	calorieservice "ypeskov/kkal-tracker/internal/services/calorie"
)

const (
	CheckOK       = "ok"
	CheckMismatch = "mismatch"
)

// MaxMealEntryIDs limits the entry IDs of one meal. One stored meal has at most calorieservice.MaxMealItems
// entries; the factor leaves room for a meal that was logged in several parts.
const MaxMealEntryIDs = 4 * calorieservice.MaxMealItems

var (
	// ErrExpectedMealWithoutEntries means that calories of a meal are expected but the meal is not named
	ErrExpectedMealWithoutEntries = errors.New("expect_meal_kcal needs the entry IDs of the meal in meal_entry_ids")
	// ErrTooManyMealEntries means that more entry IDs were passed than a meal can have
	ErrTooManyMealEntries = fmt.Errorf("meal_entry_ids must contain at most %d IDs", MaxMealEntryIDs)
)

// EntryLister is the part of the calorie service the totals are built on
type EntryLister interface {
	GetEntriesByDateRange(userID int, dateFrom, dateTo string) ([]*models.CalorieEntry, error)
}

type Service struct {
	entries EntryLister
	logger  *slog.Logger
}

func New(entries EntryLister, logger *slog.Logger) *Service {
	return &Service{entries: entries, logger: logger.With("service", "totals")}
}

// GetTotals returns the totals of the user's diary day req.Day and of the meal req.MealEntryIDs.
// The day must be a valid YYYY-MM-DD date: the caller checks it.
func (s *Service) GetTotals(userID int, req *Request) (*Result, error) {
	if req.ExpectMealKcal != nil && len(req.MealEntryIDs) == 0 {
		return nil, ErrExpectedMealWithoutEntries
	}
	if len(req.MealEntryIDs) > MaxMealEntryIDs {
		return nil, ErrTooManyMealEntries
	}

	entries, err := s.entries.GetEntriesByDateRange(userID, req.Day, req.Day)
	if err != nil {
		return nil, err
	}
	return Calculate(req, entries), nil
}

// Calculate builds the totals from the entries of the day
func Calculate(req *Request, entries []*models.CalorieEntry) *Result {
	// The requested IDs without duplicates, in the requested order
	var mealIDs []int
	requested := make(map[int]struct{}, len(req.MealEntryIDs))
	for _, id := range req.MealEntryIDs {
		if _, seen := requested[id]; !seen {
			requested[id] = struct{}{}
			mealIDs = append(mealIDs, id)
		}
	}
	inMeal := func(id int) bool { _, ok := requested[id]; return ok }
	found := make(map[int]bool, len(entries))
	for _, entry := range entries {
		found[entry.ID] = true
	}

	result := &Result{
		Day:            req.Day,
		MissingMealIDs: []int{},
		WithoutMacros:  []EntryRef{},
		WithoutFiber:   []EntryRef{},
	}

	if len(mealIDs) > 0 {
		var mealEntries []*models.CalorieEntry
		for _, entry := range entries {
			if inMeal(entry.ID) {
				mealEntries = append(mealEntries, entry)
			}
		}
		row := sum(mealEntries)
		meal := &MealRow{EntryIDs: []int{}, Kcal: row.kcal, Fats: row.fats, Carbs: row.carbs, Proteins: row.proteins, Fiber: row.fiber}
		for _, id := range mealIDs {
			if found[id] {
				meal.EntryIDs = append(meal.EntryIDs, id)
			} else {
				result.MissingMealIDs = append(result.MissingMealIDs, id)
			}
		}
		result.Meal = meal
	}

	day := sum(entries)
	result.DayTotal = DayRow{Entries: len(entries), Kcal: day.kcal, Fats: day.fats, Carbs: day.carbs, Proteins: day.proteins, Fiber: day.fiber}

	for _, entry := range entries {
		ref := EntryRef{ID: entry.ID, Food: entry.Food, InMeal: inMeal(entry.ID)}
		if entry.Fats == nil && entry.Carbs == nil && entry.Proteins == nil {
			result.WithoutMacros = append(result.WithoutMacros, ref)
		}
		// Fibre 0 is a known value: only the entries without any fibre value understate the fibre totals
		if entry.Fiber == nil {
			result.WithoutFiber = append(result.WithoutFiber, ref)
		}
	}

	if req.ExpectMealKcal != nil && result.Meal != nil {
		result.Check.Meal = check(result.Meal.Kcal == *req.ExpectMealKcal && len(result.MissingMealIDs) == 0)
	}
	if req.ExpectDayKcal != nil {
		result.Check.Day = check(result.DayTotal.Kcal == *req.ExpectDayKcal)
	}
	return result
}

func check(ok bool) *string {
	verdict := CheckMismatch
	if ok {
		verdict = CheckOK
	}
	return &verdict
}

type row struct {
	kcal, fats, carbs, proteins, fiber int
}

// sum adds up the stored calories of the entries and the grams of each nutrient: value per 100 g × weight / 100,
// an unknown value counting as 0. The grams are summed exactly and rounded once, at the end.
func sum(entries []*models.CalorieEntry) row {
	var result row
	fats, carbs, proteins, fiber := new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat)
	for _, entry := range entries {
		result.kcal += entry.Calories
		weight := decimal(entry.Weight)
		for _, nutrient := range []struct {
			total *big.Rat
			value *float64
		}{{fats, entry.Fats}, {carbs, entry.Carbs}, {proteins, entry.Proteins}, {fiber, entry.Fiber}} {
			if nutrient.value != nil {
				nutrient.total.Add(nutrient.total, new(big.Rat).Mul(decimal(*nutrient.value), weight))
			}
		}
	}
	result.fats, result.carbs, result.proteins, result.fiber = grams(fats), grams(carbs), grams(proteins), grams(fiber)
	return result
}

// decimal is the exact value of the shortest decimal form of f, the number the user entered: 0.1 is one tenth,
// not the binary fraction next to it, so 12.5 g stays a half and is not rounded the wrong way
func decimal(f float64) *big.Rat {
	value, ok := new(big.Rat).SetString(strconv.FormatFloat(f, 'f', -1, 64))
	if !ok {
		// NaN and infinities cannot be stored; they count as nothing
		return new(big.Rat)
	}
	return value
}

var (
	hundred = big.NewRat(100, 1)
	half    = big.NewRat(1, 2)
)

// grams turns the sum of value × weight into grams (÷ 100), rounded half up to a whole number: 12.5 → 13
func grams(sumOfProducts *big.Rat) int {
	value := new(big.Rat).Quo(sumOfProducts, hundred)
	value.Add(value, half)
	// Floor division: the denominator of a Rat is positive
	floor := new(big.Int).Div(value.Num(), value.Denom())
	return int(floor.Int64())
}
