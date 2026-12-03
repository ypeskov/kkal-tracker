package mcpserver

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ypeskov/kkal-tracker/internal/handlers/apidata"
	"ypeskov/kkal-tracker/internal/models"
	calorieservice "ypeskov/kkal-tracker/internal/services/calorie"
	ingredientservice "ypeskov/kkal-tracker/internal/services/ingredient"
	totalsservice "ypeskov/kkal-tracker/internal/services/totals"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The messages of the /api/v1 routes for the same failures
const (
	failedToFetch            = "Failed to fetch data"
	failedToSaveFood         = "Failed to save food"
	failedToUpdateFood       = "Failed to update food"
	failedToDeleteFood       = "Failed to delete food"
	failedToCreateIngredient = "Failed to create ingredient"
	failedToUpdateIngredient = "Failed to update ingredient"
	failedToDeleteIngredient = "Failed to delete ingredient"
	foodEntryNotFound        = "Food entry not found"
	ingredientNotFound       = "Ingredient not found"

	ingredientsHeader = "id\tname\tkcal_per_100g\tfats\tcarbs\tproteins\tfiber\ttimes_used\tlast_used"
	// incompleteNoticeReserve is the room kept for the last line of an incomplete ingredient list
	incompleteNoticeReserve = 400
)

// --- list_ingredients

type listIngredientsArgs struct {
	Offset *int `json:"offset,omitempty" jsonschema:"Number of rows to skip, default 0. Use it only to fetch the rest of a list whose last line says it is incomplete."`
}

var listIngredientsTool = define(`
The user's ingredient list. Call it before logging food and match every food of the user against it; the id of a row is the ingredient_id of {tool:add}.
Result: a tab-separated table, most used first: id, name, kcal_per_100g, fats, carbs, proteins, fiber (grams per 100 g), times_used, last_used (YYYY-MM-DD). "-" means unknown, which is not 0.
A very long list comes in parts: its last line then says that the list is incomplete and how many rows are shown. Call the tool again with offset until you have every row, and do not treat a food as new before that.`,
	func(c *call, in listIngredientsArgs) *mcp.CallToolResult {
		offset := 0
		if in.Offset != nil {
			offset = *in.Offset
		}
		if offset < 0 {
			return errorResult("offset must be 0 or greater")
		}
		ingredients, err := c.h.services.Ingredients.GetIngredientsWithUsage(c.userID)
		if err != nil {
			return c.fail(failedToFetch, err)
		}
		return textResult(ingredientsTable(ingredients, offset, c.h.maxResultBytes))
	})

// ingredientsTable renders the compact table the skill client prints (most used first, then by name), starting at
// the row offset. Only whole rows are written; when the rest does not fit into maxBytes, a last line says so.
func ingredientsTable(ingredients []*models.UserIngredientUsage, offset, maxBytes int) string {
	sorted := slices.Clone(ingredients)
	slices.SortStableFunc(sorted, func(a, b *models.UserIngredientUsage) int {
		return cmp.Or(cmp.Compare(b.TimesUsed, a.TimesUsed), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	total := len(sorted)
	offset = min(offset, total)

	var table strings.Builder
	table.WriteString(ingredientsHeader)
	shown := 0
	for _, ingredient := range sorted[offset:] {
		row := ingredientRow(ingredient)
		// The first row is always written, so that every call makes progress
		if shown > 0 && table.Len()+1+len(row)+incompleteNoticeReserve > maxBytes {
			break
		}
		table.WriteString("\n")
		table.WriteString(row)
		shown++
	}

	if next := offset + shown; next < total {
		fmt.Fprintf(&table, "\n# INCOMPLETE LIST: %d of %d ingredients are shown (rows %d-%d). Call this tool again with "+
			"offset=%d for the next rows, until the list is complete. Do not treat a food as new before you have "+
			"checked the remaining rows.", shown, total, offset+1, next, next)
	}
	return table.String()
}

func ingredientRow(ingredient *models.UserIngredientUsage) string {
	lastUsed := "-"
	if ingredient.LastUsed != nil && *ingredient.LastUsed != "" {
		lastUsed = *ingredient.LastUsed
	}
	return strings.Join([]string{
		strconv.Itoa(ingredient.ID), tableCell(ingredient.Name), tableNumber(&ingredient.KcalPer100g),
		tableNumber(ingredient.Fats), tableNumber(ingredient.Carbs), tableNumber(ingredient.Proteins), tableNumber(ingredient.Fiber),
		strconv.Itoa(ingredient.TimesUsed), lastUsed,
	}, "\t")
}

// tableNumber formats a number like the skill client (%g: no trailing .0); an unknown value is "-"
func tableNumber(value *float64) string {
	if value == nil {
		return "-"
	}
	return strconv.FormatFloat(*value, 'g', 6, 64)
}

// tableCell keeps a name inside its cell: a tab or a line break in it would shift the columns or add a row
func tableCell(text string) string {
	return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(text)
}

// --- add_meal

type newIngredientArgs struct {
	Name        string   `json:"name" jsonschema:"Short name of the food, the way the user calls it, in the user's language; at most {maxName} characters."`
	KcalPer100g *float64 `json:"kcal_per_100g,omitempty" jsonschema:"Required. Calories per 100 g, 0-{maxKcal}. Per 100 g, never the calories of the whole portion."`
	Fats        *float64 `json:"fats,omitempty" jsonschema:"Fats, grams per 100 g, 0-{maxNutrient}. Leave out when unknown; 0 is a real zero."`
	Carbs       *float64 `json:"carbs,omitempty" jsonschema:"Carbohydrates, grams per 100 g, 0-{maxNutrient}. Leave out when unknown."`
	Proteins    *float64 `json:"proteins,omitempty" jsonschema:"Proteins, grams per 100 g, 0-{maxNutrient}. Leave out when unknown."`
	Fiber       *float64 `json:"fiber,omitempty" jsonschema:"Dietary fibre, grams per 100 g, 0-{maxNutrient}. Leave out when unknown; 0 for a food without fibre."`
}

type mealItemArgs struct {
	IngredientID  *int               `json:"ingredient_id,omitempty" jsonschema:"id of an ingredient from {tool:ingredients}. Exactly one of ingredient_id and new_ingredient per item. Never invent an id."`
	NewIngredient *newIngredientArgs `json:"new_ingredient,omitempty" jsonschema:"A food that is not in the ingredient list. It is saved to the list unless one_off is true."`
	OneOff        *bool              `json:"one_off,omitempty" jsonschema:"With new_ingredient only: true logs the food without saving it to the ingredient list (a restaurant dish, food at a party)."`
	Weight        float64            `json:"weight" jsonschema:"Weight eaten, in grams: greater than 0, at most {maxItemWeight}."`
	KcalPer100g   *float64           `json:"kcal_per_100g,omitempty" jsonschema:"With ingredient_id only: calories per 100 g (0-{maxKcal}) for this entry instead of the ingredient's value."`
	Fats          *float64           `json:"fats,omitempty" jsonschema:"With ingredient_id only: fats, grams per 100 g (0-{maxNutrient}), for this entry only."`
	Carbs         *float64           `json:"carbs,omitempty" jsonschema:"With ingredient_id only: carbohydrates, grams per 100 g (0-{maxNutrient}), for this entry only."`
	Proteins      *float64           `json:"proteins,omitempty" jsonschema:"With ingredient_id only: proteins, grams per 100 g (0-{maxNutrient}), for this entry only."`
	Fiber         *float64           `json:"fiber,omitempty" jsonschema:"With ingredient_id only: dietary fibre, grams per 100 g (0-{maxNutrient}), for this entry only. For a new food it belongs inside new_ingredient."`
}

type addMealArgs struct {
	MealDatetime *string        `json:"meal_datetime,omitempty" jsonschema:"When the meal was eaten: RFC 3339 with the user's UTC offset, e.g. 2026-10-02T13:30:00+03:00. Leave out for a meal eaten just now."`
	Items        []mealItemArgs `json:"items" jsonschema:"The foods of the meal, 1-{maxItems} items, each with a weight in grams."`
}

var addMealTool = define(`
Log one meal to the food diary: all its foods in one call. Call {tool:ingredients} first: every item is either an existing ingredient (ingredient_id from that list) or a new food (new_ingredient with values per 100 g).
The call is atomic: if one item is rejected nothing is saved, so fix the item and send the whole meal again. The server calculates the calories from weight and kcal_per_100g.
Result: JSON with entries (id, food, calories, weight, kcal_per_100g, the known nutrients per 100 g, ingredient_id, ingredient_created), total_calories of the meal, the diary day (YYYY-MM-DD, UTC) and day_total_calories. Pass day, the entry ids and both totals to {tool:totals}.
A new_ingredient with the name of an existing ingredient is an error that carries existing_ingredient and item_index: use that ingredient_id instead. After a timeout check {tool:entries} before sending the meal again.`,
	func(c *call, in addMealArgs) *mcp.CallToolResult {
		mealDatetime, err := parseMealDatetime(in.MealDatetime)
		if err != nil {
			return c.reject(err)
		}
		request := &calorieservice.CreateMealRequest{UserID: c.userID, Items: make([]calorieservice.MealItem, len(in.Items))}
		if mealDatetime != nil {
			request.MealDatetime = *mealDatetime
		}
		for i, item := range in.Items {
			serviceItem := calorieservice.MealItem{
				IngredientID: item.IngredientID,
				OneOff:       item.OneOff != nil && *item.OneOff,
				Weight:       item.Weight,
				KcalPer100g:  item.KcalPer100g,
				Fats:         item.Fats,
				Carbs:        item.Carbs,
				Proteins:     item.Proteins,
				Fiber:        item.Fiber,
			}
			if item.NewIngredient != nil {
				if item.NewIngredient.KcalPer100g == nil {
					return errorResult(fmt.Sprintf("items[%d]: new_ingredient.kcal_per_100g is required", i))
				}
				serviceItem.NewIngredient = &calorieservice.NewIngredient{
					Name:        item.NewIngredient.Name,
					KcalPer100g: *item.NewIngredient.KcalPer100g,
					Fats:        item.NewIngredient.Fats,
					Carbs:       item.NewIngredient.Carbs,
					Proteins:    item.NewIngredient.Proteins,
					Fiber:       item.NewIngredient.Fiber,
				}
			}
			request.Items[i] = serviceItem
		}

		result, err := c.h.services.Calories.CreateMeal(request)
		if err != nil {
			var itemErr *calorieservice.MealItemError
			var duplicateErr *calorieservice.DuplicateIngredientError
			switch {
			case errors.As(err, &duplicateErr):
				return c.conflict(apidata.DuplicateIngredientResponse{
					Message:            duplicateErr.Error(),
					ItemIndex:          duplicateErr.Index,
					ExistingIngredient: apidata.ToIngredientInfo(duplicateErr.Existing),
				})
			case errors.As(err, &itemErr):
				return c.reject(itemErr)
			case errors.Is(err, calorieservice.ErrEmptyMeal), errors.Is(err, calorieservice.ErrTooManyItems):
				return c.reject(err)
			}
			return c.fail(failedToSaveFood, err)
		}

		response := apidata.CreateFoodResponse{
			Entries:          make([]apidata.CreatedFoodEntry, len(result.Entries)),
			TotalCalories:    result.TotalCalories,
			Day:              result.Day,
			DayTotalCalories: result.DayTotalCalories,
		}
		for i, entry := range result.Entries {
			response.Entries[i] = apidata.CreatedFoodEntry{
				FoodEntry:         apidata.ToFoodEntry(entry.Entry),
				IngredientID:      entry.IngredientID,
				IngredientCreated: entry.IngredientCreated,
			}
		}
		return c.json(response)
	})

// conflict is the tool error of a name conflict: the body of the 409 answer of the matching /api/v1 route
func (c *call) conflict(body any) *mcp.CallToolResult {
	result := c.json(body)
	result.IsError = true
	return result
}

// --- list_entries

type listEntriesArgs struct {
	From *string `json:"from,omitempty" jsonschema:"First diary day, YYYY-MM-DD (the diary keeps days as UTC dates). Default: today (UTC)."`
	To   *string `json:"to,omitempty" jsonschema:"Last diary day, YYYY-MM-DD. Default: the same day as from."`
}

var listEntriesTool = define(`
Food diary entries of a day or a period, with their ids: to check what is logged, or to find the id of an entry to edit or delete.
Result: a JSON list of entries: id, food, calories, weight (g), kcal_per_100g, the known nutrients per 100 g (fats, carbs, proteins, fiber; a missing key means unknown) and meal_datetime. An empty list is [].
For the sums of a day use {tool:totals}. A period with too many entries for one result is an error that names their number: ask for a shorter range.`,
	func(c *call, in listEntriesArgs) *mcp.CallToolResult {
		from, fromSet, err := optionalDay("from", in.From)
		if err != nil {
			return c.reject(err)
		}
		to, toSet, err := optionalDay("to", in.To)
		if err != nil {
			return c.reject(err)
		}
		if !fromSet {
			from = c.h.now().UTC().Format(dayLayout)
		}
		if !toSet {
			to = from
		}

		entries, err := c.h.services.Calories.GetEntriesByDateRange(c.userID, from, to)
		if err != nil {
			return c.fail(failedToFetch, err)
		}
		result := c.json(apidata.ToFoodEntries(entries))
		if resultSize(result) > c.h.maxResultBytes {
			return c.tooLarge(len(entries), fmt.Sprintf("diary entries between %s and %s were", from, to), "Ask for a shorter date range.")
		}
		return result
	})

// --- get_totals

type getTotalsArgs struct {
	Day            string `json:"day" jsonschema:"The diary day, YYYY-MM-DD: the day of the {tool:add} or {tool:edit} answer (the diary keeps days as UTC dates), never a guessed \"today\"."`
	MealEntryIDs   []int  `json:"meal_entry_ids,omitempty" jsonschema:"ids of the entries of the meal just stored, at most {maxMealIDs}. Without them meal is null."`
	ExpectMealKcal *int   `json:"expect_meal_kcal,omitempty" jsonschema:"total_calories of the {tool:add} answer; needs meal_entry_ids. check.meal tells whether the meal adds up to it."`
	ExpectDayKcal  *int   `json:"expect_day_kcal,omitempty" jsonschema:"day_total_calories of the {tool:add} or {tool:edit} answer. check.day tells whether the day adds up to it."`
}

var getTotalsTool = define(`
Calories, fats, carbs, proteins and fibre of one diary day and, with meal_entry_ids, of one meal of it. Call it after {tool:add} and report the meal and the day from these numbers; never add up nutrients yourself.
Result: JSON with day; meal (entry_ids, kcal, fats, carbs, proteins, fiber) or null; day_total (entries, kcal and the same grams); missing_meal_ids; without_macros and without_fiber (entries whose values are unknown, so the totals are understated by them; each with id, food, in_meal); check (meal and day: "ok", "mismatch" or null when nothing was expected).
Grams are whole numbers; an unknown value counts as 0. When a check is "mismatch", show the calories of the {tool:add} answer and say that the grams could not be calculated.`,
	func(c *call, in getTotalsArgs) *mcp.CallToolResult {
		if _, err := parseDay("day", in.Day); err != nil {
			return c.reject(err)
		}
		totals, err := c.h.services.Totals.GetTotals(c.userID, &totalsservice.Request{
			Day:            in.Day,
			MealEntryIDs:   in.MealEntryIDs,
			ExpectMealKcal: in.ExpectMealKcal,
			ExpectDayKcal:  in.ExpectDayKcal,
		})
		if err != nil {
			if errors.Is(err, totalsservice.ErrExpectedMealWithoutEntries) || errors.Is(err, totalsservice.ErrTooManyMealEntries) {
				return c.reject(err)
			}
			return c.fail(failedToFetch, err)
		}
		return c.json(totals)
	})

// --- edit_entry

type editEntryArgs struct {
	ID           int      `json:"id" jsonschema:"id of the diary entry, from the {tool:add} answer or from {tool:entries}."`
	Weight       *float64 `json:"weight,omitempty" jsonschema:"New weight in grams: greater than 0, at most {maxItemWeight}."`
	IngredientID *int     `json:"ingredient_id,omitempty" jsonschema:"Switch the entry to this ingredient of {tool:ingredients}: its name, calories and nutrients replace the entry's, the weight stays."`
	KcalPer100g  *float64 `json:"kcal_per_100g,omitempty" jsonschema:"Calories per 100 g (0-{maxKcal}) for this entry only."`
	Fats         *float64 `json:"fats,omitempty" jsonschema:"Fats, grams per 100 g (0-{maxNutrient}), for this entry only."`
	Carbs        *float64 `json:"carbs,omitempty" jsonschema:"Carbohydrates, grams per 100 g (0-{maxNutrient}), for this entry only."`
	Proteins     *float64 `json:"proteins,omitempty" jsonschema:"Proteins, grams per 100 g (0-{maxNutrient}), for this entry only."`
	Fiber        *float64 `json:"fiber,omitempty" jsonschema:"Dietary fibre, grams per 100 g (0-{maxNutrient}), for this entry only; 0 is a value."`
	MealDatetime *string  `json:"meal_datetime,omitempty" jsonschema:"New time of the meal: RFC 3339 with the user's UTC offset, e.g. 2026-10-02T13:30:00+03:00."`
}

var editEntryTool = define(`
Correct one food diary entry: its weight, its ingredient, its calories or nutrients per 100 g, or its time. Only the arguments you send change, everything else stays, including the meal time; a call with nothing to change is an error. Values sent together with ingredient_id are applied on top of that ingredient's values. A nutrient cannot be reset to unknown.
Result: JSON with entry (as in {tool:entries}), the diary day (YYYY-MM-DD, UTC) and day_total_calories; the calories are recalculated by the server.
The ingredient list is not changed: use {tool:edit-ingredient} for that.`,
	func(c *call, in editEntryArgs) *mcp.CallToolResult {
		mealDatetime, err := parseMealDatetime(in.MealDatetime)
		if err != nil {
			return c.reject(err)
		}
		result, err := c.h.services.Calories.UpdateMealEntry(&calorieservice.UpdateMealEntryRequest{
			EntryID:      in.ID,
			UserID:       c.userID,
			Weight:       in.Weight,
			IngredientID: in.IngredientID,
			KcalPer100g:  in.KcalPer100g,
			Fats:         in.Fats,
			Carbs:        in.Carbs,
			Proteins:     in.Proteins,
			Fiber:        in.Fiber,
			MealDatetime: mealDatetime,
		})
		if err != nil {
			var validationErr *calorieservice.EntryValidationError
			switch {
			case errors.As(err, &validationErr):
				return c.reject(validationErr)
			case errors.Is(err, calorieservice.ErrEntryNotFound):
				return errorResult(foodEntryNotFound)
			}
			return c.fail(failedToUpdateFood, err, "entry_id", in.ID)
		}
		return c.json(apidata.UpdateFoodResponse{
			Entry:            apidata.ToFoodEntry(result.Entry),
			Day:              result.Day,
			DayTotalCalories: result.DayTotalCalories,
		})
	})

// --- delete_entry

type deleteEntryArgs struct {
	ID int `json:"id" jsonschema:"id of the diary entry to delete, from the {tool:add} answer or from {tool:entries}."`
}

var deleteEntryTool = define(`
Delete one food diary entry. This cannot be undone: confirm with the user unless they asked for exactly this (e.g. undoing the meal just logged). The ingredient of the entry stays in the ingredient list.
Result: a confirmation line. For the new totals of the day call {tool:totals} with the entry's day.`,
	func(c *call, in deleteEntryArgs) *mcp.CallToolResult {
		if err := c.h.services.Calories.DeleteEntry(in.ID, c.userID); err != nil {
			if errors.Is(err, calorieservice.ErrEntryNotFound) {
				return errorResult(foodEntryNotFound)
			}
			return c.fail(failedToDeleteFood, err, "entry_id", in.ID)
		}
		return textResult(fmt.Sprintf("Entry %d deleted", in.ID))
	})

// --- add_ingredient

type addIngredientArgs struct {
	Name        string   `json:"name" jsonschema:"Short name of the product, the way the user calls it, in the user's language; at most {maxName} characters."`
	KcalPer100g float64  `json:"kcal_per_100g" jsonschema:"Calories per 100 g, 0-{maxKcal}. Convert label values given per portion to per 100 g."`
	Fats        *float64 `json:"fats,omitempty" jsonschema:"Fats, grams per 100 g, 0-{maxNutrient}. Leave out when unknown; 0 is a real zero."`
	Carbs       *float64 `json:"carbs,omitempty" jsonschema:"Carbohydrates, grams per 100 g, 0-{maxNutrient}. Leave out when unknown."`
	Proteins    *float64 `json:"proteins,omitempty" jsonschema:"Proteins, grams per 100 g, 0-{maxNutrient}. Leave out when unknown."`
	Fiber       *float64 `json:"fiber,omitempty" jsonschema:"Dietary fibre, grams per 100 g, 0-{maxNutrient}. Leave out when unknown; 0 for a product without fibre."`
}

var addIngredientTool = define(`
Add a product to the user's ingredient list without logging anything to the diary, e.g. from a label. To log food that is eaten now use {tool:add} with new_ingredient instead. Check {tool:ingredients} first: the same product may be there under another name.
Result: JSON of the new ingredient: id, name, kcal_per_100g, the known nutrients, times_used.
A name that an ingredient already has (ignoring case and spacing) is an error that carries existing_ingredient; nothing is created.`,
	func(c *call, in addIngredientArgs) *mcp.CallToolResult {
		ingredient, err := c.h.services.Ingredients.AddIngredient(&ingredientservice.AddIngredientRequest{
			UserID:      c.userID,
			Name:        &in.Name,
			KcalPer100g: &in.KcalPer100g,
			Fats:        in.Fats,
			Carbs:       in.Carbs,
			Proteins:    in.Proteins,
			Fiber:       in.Fiber,
		})
		if err != nil {
			if result := c.ingredientError(err); result != nil {
				return result
			}
			return c.fail(failedToCreateIngredient, err)
		}
		return c.json(apidata.ToIngredientItem(ingredient))
	})

// ingredientError maps the domain errors of an ingredient change; nil means an internal failure
func (c *call) ingredientError(err error) *mcp.CallToolResult {
	var validationErr *ingredientservice.ValidationError
	var duplicateErr *ingredientservice.DuplicateIngredientError
	switch {
	case errors.As(err, &validationErr):
		return c.reject(validationErr)
	case errors.As(err, &duplicateErr):
		return c.conflict(apidata.IngredientNameConflictResponse{
			Message:            duplicateErr.Error(),
			ExistingIngredient: apidata.ToIngredientInfo(duplicateErr.Existing),
		})
	case errors.Is(err, sql.ErrNoRows):
		return errorResult(ingredientNotFound)
	}
	return nil
}

// --- edit_ingredient

type editIngredientArgs struct {
	ID          int      `json:"id" jsonschema:"id of the ingredient, from {tool:ingredients}."`
	Name        *string  `json:"name,omitempty" jsonschema:"New name, at most {maxName} characters. Renaming resets the usage statistics of the ingredient."`
	KcalPer100g *float64 `json:"kcal_per_100g,omitempty" jsonschema:"Calories per 100 g, 0-{maxKcal}, for all future entries."`
	Fats        *float64 `json:"fats,omitempty" jsonschema:"Fats, grams per 100 g, 0-{maxNutrient}."`
	Carbs       *float64 `json:"carbs,omitempty" jsonschema:"Carbohydrates, grams per 100 g, 0-{maxNutrient}."`
	Proteins    *float64 `json:"proteins,omitempty" jsonschema:"Proteins, grams per 100 g, 0-{maxNutrient}."`
	Fiber       *float64 `json:"fiber,omitempty" jsonschema:"Dietary fibre, grams per 100 g, 0-{maxNutrient}; 0 is a value."`
}

var editIngredientTool = define(`
Correct an ingredient of the user's list: its name, calories or nutrients per 100 g. Only the arguments you send change; a call with nothing to change is an error. A nutrient cannot be reset to unknown.
Diary entries that are already logged keep their own values and do not change; to correct one entry use {tool:edit}.
Result: JSON with ingredient (id, name, kcal_per_100g, the known nutrients). A name that another ingredient already has is an error that carries existing_ingredient; nothing is changed.`,
	func(c *call, in editIngredientArgs) *mcp.CallToolResult {
		ingredient, err := c.h.services.Ingredients.PatchIngredient(&ingredientservice.PatchIngredientRequest{
			IngredientID: in.ID,
			UserID:       c.userID,
			Name:         in.Name,
			KcalPer100g:  in.KcalPer100g,
			Fats:         in.Fats,
			Carbs:        in.Carbs,
			Proteins:     in.Proteins,
			Fiber:        in.Fiber,
		})
		if err != nil {
			if result := c.ingredientError(err); result != nil {
				return result
			}
			return c.fail(failedToUpdateIngredient, err, "ingredient_id", in.ID)
		}
		return c.json(apidata.UpdateIngredientResponse{Ingredient: apidata.ToIngredientInfo(ingredient)})
	})

// --- delete_ingredient

type deleteIngredientArgs struct {
	ID int `json:"id" jsonschema:"id of the ingredient to delete, from {tool:ingredients}."`
}

var deleteIngredientTool = define(`
Delete an ingredient from the user's list. Only on the user's explicit request, and it cannot be undone: the food can be added again, but with a new id. Diary entries that were logged with it stay as they are and still count.
Result: a confirmation line.`,
	func(c *call, in deleteIngredientArgs) *mcp.CallToolResult {
		if err := c.h.services.Ingredients.DeleteIngredient(c.userID, in.ID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errorResult(ingredientNotFound)
			}
			return c.fail(failedToDeleteIngredient, err, "ingredient_id", in.ID)
		}
		return textResult(fmt.Sprintf("Ingredient %d deleted", in.ID))
	})
