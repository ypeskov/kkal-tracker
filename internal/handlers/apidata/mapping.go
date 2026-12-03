package apidata

import "ypeskov/kkal-tracker/internal/models"

// The DTO mapping of the /api/v1 routes, for the MCP tools: they answer with the same fields as these routes

// ToFoodEntry maps a diary entry to its /api/v1 form
func ToFoodEntry(entry *models.CalorieEntry) FoodEntry {
	return mapFoodEntry(entry)
}

// ToFoodEntries maps diary entries to their /api/v1 form; the result is never nil
func ToFoodEntries(entries []*models.CalorieEntry) []FoodEntry {
	return mapFoodEntries(entries)
}

// ToIngredientInfo maps an ingredient to its /api/v1 form
func ToIngredientInfo(ingredient *models.UserIngredient) IngredientInfo {
	return mapIngredient(ingredient)
}

// ToIngredientItem maps an ingredient with its usage statistics to a row of the /api/v1 ingredient list
func ToIngredientItem(ingredient *models.UserIngredientUsage) IngredientItem {
	return mapIngredientItem(ingredient)
}
