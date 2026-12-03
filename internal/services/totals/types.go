package totals

// Request asks for the totals of one diary day and, optionally, of one meal of that day
type Request struct {
	// Day is the diary day, YYYY-MM-DD (UTC)
	Day string
	// MealEntryIDs are the diary entries of the meal; empty means no meal row
	MealEntryIDs []int
	// ExpectMealKcal and ExpectDayKcal are the calories the caller expects, e.g. total_calories and
	// day_total_calories of the answer that stored the meal; nil skips the check
	ExpectMealKcal *int
	ExpectDayKcal  *int
}

// MealRow is the totals of the meal: calories as stored, grams rounded half up to whole numbers
type MealRow struct {
	// EntryIDs are the requested entries found on the day, in the requested order
	EntryIDs []int `json:"entry_ids"`
	Kcal     int   `json:"kcal"`
	Fats     int   `json:"fats"`
	Carbs    int   `json:"carbs"`
	Proteins int   `json:"proteins"`
	Fiber    int   `json:"fiber"`
}

// DayRow is the totals of the whole diary day
type DayRow struct {
	Entries  int `json:"entries"`
	Kcal     int `json:"kcal"`
	Fats     int `json:"fats"`
	Carbs    int `json:"carbs"`
	Proteins int `json:"proteins"`
	Fiber    int `json:"fiber"`
}

// EntryRef names a diary entry whose values are missing from the totals
type EntryRef struct {
	ID     int    `json:"id"`
	Food   string `json:"food"`
	InMeal bool   `json:"in_meal"`
}

// Check tells whether the totals add up to the expected calories: nil when nothing was expected
type Check struct {
	Meal *string `json:"meal"`
	Day  *string `json:"day"`
}

// Result has the shape the totals command of the skill client prints
type Result struct {
	Day  string   `json:"day"`
	Meal *MealRow `json:"meal"`
	// DayTotal covers every entry of the day
	DayTotal DayRow `json:"day_total"`
	// MissingMealIDs are the requested entries that are not on the day
	MissingMealIDs []int `json:"missing_meal_ids"`
	// WithoutMacros are the entries with no fats, carbs and proteins at all; WithoutFiber the ones whose fibre is
	// unknown (fibre 0 is a known value). The totals are understated by them.
	WithoutMacros []EntryRef `json:"without_macros"`
	WithoutFiber  []EntryRef `json:"without_fiber"`
	Check         Check      `json:"check"`
}
