package repositories

import "fmt"

const (
	// User queries
	QueryInsertUser            = "insertUser"
	QueryGetUserByEmail        = "getUserByEmail"
	QueryGetUserByID           = "getUserByID"
	QueryCopyGlobalIngredients = "copyGlobalIngredients"
	QueryUpdateUserProfile     = "updateUserProfile"
	QueryAddWeightEntry        = "addWeightEntry"
	QueryActivateUser          = "activateUser"
	QueryDeleteUser            = "deleteUser"
	QuerySetWeightGoal         = "setWeightGoal"
	QueryUpdateWeightGoal      = "updateWeightGoal"
	QueryClearWeightGoal       = "clearWeightGoal"

	// Group of CalorieEntries queries
	QueryInsertCalorieEntry           = "insertCalorieEntry"
	QueryGetCalorieEntryByID          = "getCalorieEntryByID"
	QueryGetCalorieEntriesByUserID    = "getCalorieEntriesByUserID"
	QueryGetCalorieEntriesByDateRange = "getCalorieEntriesByDateRange"
	QueryUpdateCalorieEntry           = "updateCalorieEntry"
	QueryDeleteCalorieEntry           = "deleteCalorieEntry"

	// Weight History queries
	QueryGetWeightHistory                 = "getWeightHistory"
	QueryGetWeightHistoryByDateRange      = "getWeightHistoryByDateRange"
	QueryGetLatestWeightHistory           = "getLatestWeightHistory"
	QueryGetLatestWeightHistoryOnOrBefore = "getLatestWeightHistoryOnOrBefore"
	QueryCreateWeightHistory              = "createWeightHistory"
	QueryUpdateWeightHistory              = "updateWeightHistory"
	QueryDeleteWeightHistory              = "deleteWeightHistory"

	// Ingredient queries
	QueryGetAllUserIngredients       = "getAllUserIngredients"
	QueryGetUserIngredientsWithUsage = "getUserIngredientsWithUsage"
	QueryGetUserIngredientByName     = "getUserIngredientByName"
	QueryGetUserIngredientByID       = "getUserIngredientByID"
	QueryUpdateUserIngredient        = "updateUserIngredient"
	QueryUpdateUserIngredientByName  = "updateUserIngredientByName"
	QueryInsertUserIngredient        = "insertUserIngredient"
	QueryDeleteUserIngredient        = "deleteUserIngredient"
	QueryCopyGlobalIngredientsToUser = "copyGlobalIngredientsToUser"
	QueryCountUserIngredients        = "countUserIngredients"
	QueryInsertGlobalIngredient      = "insertGlobalIngredient"
	QueryInsertGlobalIngredientName  = "insertGlobalIngredientName"
	QueryGetGlobalIngredientByID     = "getGlobalIngredientByID"
	QueryGetGlobalIngredientNames    = "getGlobalIngredientNames"

	// Activation Token queries
	QueryCreateActivationToken         = "createActivationToken"
	QueryGetActivationTokenByToken     = "getActivationTokenByToken"
	QueryDeleteActivationToken         = "deleteActivationToken"
	QueryDeleteExpiredActivationTokens = "deleteExpiredActivationTokens"

	// API Key queries
	QueryCreateAPIKey       = "createAPIKey"
	QueryGetAPIKeyByHash    = "getAPIKeyByHash"
	QueryGetAPIKeysByUserID = "getAPIKeysByUserID"
	QueryRevokeAPIKey       = "revokeAPIKey"
	QueryDeleteAPIKey       = "deleteAPIKey"

	// User preference queries
	QueryGetUserPreference    = "getUserPreference"
	QueryUpsertUserPreference = "upsertUserPreference"

	// User session queries
	QueryCreateUserSession            = "createUserSession"
	QueryGetUserSessionByTokenHash    = "getUserSessionByTokenHash"
	QueryRotateUserSession            = "rotateUserSession"
	QueryRetireUserSessionPrevious    = "retireUserSessionPrevious"
	QueryRotateUserSessionFromPrev    = "rotateUserSessionFromPrevious"
	QueryRetireUserSessionCurrent     = "retireUserSessionCurrent"
	QueryGetUserSessionByRetiredHash  = "getUserSessionByRetiredTokenHash"
	QueryDeleteLeastRecentlyUsed      = "deleteLeastRecentlyUsedUserSessions"
	QueryPruneRetiredTokens           = "pruneUserSessionRetiredTokens"
	QueryDeleteUserSession            = "deleteUserSession"
	QueryDeleteUserSessionByTokenHash = "deleteUserSessionByTokenHash"
	QueryDeleteUserSessionsByUserID   = "deleteUserSessionsByUserID"
	QueryDeleteExpiredUserSessions    = "deleteExpiredUserSessions"
)

// buildKey creates a query key by combining query name and dialect
func buildKey(queryName string, dialect Dialect) string {
	return fmt.Sprintf("%s.%s", queryName, dialect)
}

// getQueries returns the queries map with dynamically built keys
func getQueries() map[string]string {
	return map[string]string{
		// User queries
		//language=SQLite
		buildKey(QueryInsertUser, DialectSQLite): `
		INSERT INTO users (email, password_hash, language, is_active)
		VALUES (?, ?, ?, ?)
		RETURNING id;
	`,
		// language=PostgreSQL
		buildKey(QueryInsertUser, DialectPostgres): `
		INSERT INTO users (email, password_hash, language, is_active)
		VALUES ($1, $2, $3, $4)
		RETURNING id;
	`,

		buildKey(QueryGetUserByEmail, DialectSQLite): `
		SELECT id, email, password_hash, is_active, first_name, last_name, age, height, gender, language, activity_level, 
		       target_weight, target_date, goal_set_at, initial_weight_at_goal, created_at, updated_at
		FROM users
		WHERE email = ?
	`,
		buildKey(QueryGetUserByEmail, DialectPostgres): `
		SELECT id, email, password_hash, is_active, first_name, last_name, age, height, gender, language, activity_level,
		       target_weight, target_date, goal_set_at, initial_weight_at_goal, created_at, updated_at
		FROM users
		WHERE email = $1
	`,

		buildKey(QueryGetUserByID, DialectSQLite): `
		SELECT id, email, password_hash, is_active, first_name, last_name, age, height, gender, language, activity_level,
		       target_weight, target_date, goal_set_at, initial_weight_at_goal, created_at, updated_at
		FROM users
		WHERE id = ?
	`,
		buildKey(QueryGetUserByID, DialectPostgres): `
		SELECT id, email, password_hash, is_active, first_name, last_name, age, height, gender, language, activity_level,
		       target_weight, target_date, goal_set_at, initial_weight_at_goal, created_at, updated_at
		FROM users
		WHERE id = $1
	`,

		buildKey(QueryCopyGlobalIngredients, DialectSQLite): `
		INSERT INTO user_ingredients (user_id, name, kcal_per_100g, fats, carbs, proteins, fiber, global_ingredient_id)
		SELECT ?, gin.name, gi.kcal_per_100g, gi.fats, gi.carbs, gi.proteins, gi.fiber, gi.id
		FROM global_ingredients gi
		JOIN global_ingredient_names gin ON gi.id = gin.ingredient_id
		WHERE gin.language_code = ?
		AND gi.id IN (
			SELECT MIN(gi2.id)
			FROM global_ingredients gi2
			JOIN global_ingredient_names gin2 ON gi2.id = gin2.ingredient_id
			WHERE gin2.language_code = ? AND gin2.name = gin.name
		)
	`,
		buildKey(QueryCopyGlobalIngredients, DialectPostgres): `
		INSERT INTO user_ingredients (user_id, name, kcal_per_100g, fats, carbs, proteins, fiber, global_ingredient_id)
		SELECT DISTINCT ON (gin.name) $1, gin.name, gi.kcal_per_100g, gi.fats, gi.carbs, gi.proteins, gi.fiber, gi.id
		FROM global_ingredients gi
		JOIN global_ingredient_names gin ON gi.id = gin.ingredient_id
		WHERE gin.language_code = $2
		ORDER BY gin.name, gi.id
	`,

		buildKey(QueryUpdateUserProfile, DialectSQLite): `
		UPDATE users
		SET first_name = ?, last_name = ?, email = ?, age = ?, height = ?, gender = ?, language = ?, activity_level = ?, updated_at = datetime('now')
		WHERE id = ?
	`,

		buildKey(QueryUpdateUserProfile, DialectPostgres): `UPDATE users
		SET first_name = $1, last_name = $2, email = $3, age = $4, height = $5,
		    gender = $6, language = $7, activity_level = $8, updated_at = NOW()
		WHERE id = $9
	`,

		buildKey(QueryAddWeightEntry, DialectSQLite): `
		INSERT INTO weight_history (user_id, weight)
		VALUES (?, ?)
	`,
		buildKey(QueryAddWeightEntry, DialectPostgres): `
		INSERT INTO weight_history (user_id, weight)
		VALUES ($1, $2)
	`,

		buildKey(QueryActivateUser, DialectSQLite): `
		UPDATE users
		SET is_active = 1, updated_at = datetime('now')
		WHERE id = ?
	`,
		buildKey(QueryActivateUser, DialectPostgres): `
		UPDATE users
		SET is_active = true, updated_at = NOW()
		WHERE id = $1
	`,

		buildKey(QueryDeleteUser, DialectSQLite): `
		DELETE FROM users WHERE id = ?
	`,
		buildKey(QueryDeleteUser, DialectPostgres): `
		DELETE FROM users WHERE id = $1
	`,

		buildKey(QuerySetWeightGoal, DialectSQLite): `
		UPDATE users
		SET target_weight = ?, target_date = ?, goal_set_at = ?, initial_weight_at_goal = ?, updated_at = datetime('now')
		WHERE id = ?
	`,
		buildKey(QuerySetWeightGoal, DialectPostgres): `
		UPDATE users
		SET target_weight = $1, target_date = $2, goal_set_at = $3, initial_weight_at_goal = $4, updated_at = NOW()
		WHERE id = $5
	`,

		// Changes the target of an existing goal; the start date and the initial weight stay as they were
		buildKey(QueryUpdateWeightGoal, DialectSQLite): `
		UPDATE users
		SET target_weight = ?, target_date = ?, updated_at = datetime('now')
		WHERE id = ? AND goal_set_at IS NOT NULL
	`,
		buildKey(QueryUpdateWeightGoal, DialectPostgres): `
		UPDATE users
		SET target_weight = $1, target_date = $2, updated_at = NOW()
		WHERE id = $3 AND goal_set_at IS NOT NULL
	`,

		buildKey(QueryClearWeightGoal, DialectSQLite): `
		UPDATE users
		SET target_weight = NULL, target_date = NULL, goal_set_at = NULL, initial_weight_at_goal = NULL, updated_at = datetime('now')
		WHERE id = ?
	`,
		buildKey(QueryClearWeightGoal, DialectPostgres): `
		UPDATE users
		SET target_weight = NULL, target_date = NULL, goal_set_at = NULL, initial_weight_at_goal = NULL, updated_at = NOW()
		WHERE id = $1
	`,

		// Weight History queries
		buildKey(QueryGetWeightHistory, DialectSQLite): `
		SELECT id, user_id, weight, recorded_at, created_at
		FROM weight_history
		WHERE user_id = ?
		ORDER BY recorded_at DESC
	`,
		buildKey(QueryGetWeightHistory, DialectPostgres): `
		SELECT id, user_id, weight, recorded_at, created_at
		FROM weight_history
		WHERE user_id = $1
		ORDER BY recorded_at DESC
	`,

		buildKey(QueryGetWeightHistoryByDateRange, DialectSQLite): `
		SELECT id, user_id, weight, recorded_at, created_at
		FROM weight_history
		WHERE user_id = ? AND substr(recorded_at, 1, 10) >= ? AND substr(recorded_at, 1, 10) <= ?
		ORDER BY recorded_at ASC
	`,
		buildKey(QueryGetWeightHistoryByDateRange, DialectPostgres): `
		SELECT id, user_id, weight, recorded_at, created_at
		FROM weight_history
		WHERE user_id = $1 AND DATE(recorded_at) >= $2 AND DATE(recorded_at) <= $3
		ORDER BY recorded_at ASC
	`,

		buildKey(QueryGetLatestWeightHistory, DialectSQLite): `
		SELECT id, user_id, weight, recorded_at, created_at
		FROM weight_history
		WHERE user_id = ?
		ORDER BY recorded_at DESC
		LIMIT 1
	`,
		buildKey(QueryGetLatestWeightHistory, DialectPostgres): `
		SELECT id, user_id, weight, recorded_at, created_at
		FROM weight_history
		WHERE user_id = $1
		ORDER BY recorded_at DESC
		LIMIT 1
	`,

		buildKey(QueryGetLatestWeightHistoryOnOrBefore, DialectSQLite): `
		SELECT id, user_id, weight, recorded_at, created_at
		FROM weight_history
		WHERE user_id = ? AND substr(recorded_at, 1, 10) <= ?
		ORDER BY recorded_at DESC
		LIMIT 1
	`,
		buildKey(QueryGetLatestWeightHistoryOnOrBefore, DialectPostgres): `
		SELECT id, user_id, weight, recorded_at, created_at
		FROM weight_history
		WHERE user_id = $1 AND DATE(recorded_at) <= $2
		ORDER BY recorded_at DESC
		LIMIT 1
	`,

		// The two writes answer with the row as it is stored (RETURNING), so that a write answer equals the next read
		buildKey(QueryCreateWeightHistory, DialectSQLite): `
		INSERT INTO weight_history (user_id, weight, recorded_at)
		VALUES (?, ?, ?)
		RETURNING id, user_id, weight, recorded_at, created_at
	`,
		buildKey(QueryCreateWeightHistory, DialectPostgres): `
		INSERT INTO weight_history (user_id, weight, recorded_at)
		VALUES ($1, $2, $3)
		RETURNING id, user_id, weight, recorded_at, created_at
	`,

		buildKey(QueryUpdateWeightHistory, DialectSQLite): `
		UPDATE weight_history
		SET weight = ?, recorded_at = ?
		WHERE id = ? AND user_id = ?
		RETURNING id, user_id, weight, recorded_at, created_at
	`,
		buildKey(QueryUpdateWeightHistory, DialectPostgres): `
		UPDATE weight_history
		SET weight = $1, recorded_at = $2
		WHERE id = $3 AND user_id = $4
		RETURNING id, user_id, weight, recorded_at, created_at
	`,

		buildKey(QueryDeleteWeightHistory, DialectSQLite): `
		DELETE FROM weight_history
		WHERE id = ? AND user_id = ?
	`,
		buildKey(QueryDeleteWeightHistory, DialectPostgres): `
		DELETE FROM weight_history
		WHERE id = $1 AND user_id = $2
	`,

		// CalorieEntry queries
		buildKey(QueryInsertCalorieEntry, DialectSQLite): `
		INSERT INTO calorie_entries (user_id, food, calories, weight, kcal_per_100g, fats, carbs, proteins, fiber, meal_datetime, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		buildKey(QueryInsertCalorieEntry, DialectPostgres): `
		INSERT INTO calorie_entries (user_id, food, calories, weight, kcal_per_100g, fats, carbs, proteins, fiber, meal_datetime, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`,

		buildKey(QueryGetCalorieEntryByID, DialectSQLite): `
		SELECT id, user_id, food, calories, weight, kcal_per_100g, fats, carbs, proteins, fiber, meal_datetime, updated_at, created_at
		FROM calorie_entries
		WHERE id = ?
	`,
		buildKey(QueryGetCalorieEntryByID, DialectPostgres): `
		SELECT id, user_id, food, calories, weight, kcal_per_100g, fats, carbs, proteins, fiber, meal_datetime, updated_at, created_at
		FROM calorie_entries
		WHERE id = $1
	`,

		buildKey(QueryGetCalorieEntriesByUserID, DialectSQLite): `
		SELECT id, user_id, food, calories, weight, kcal_per_100g, fats, carbs, proteins, fiber, meal_datetime, updated_at, created_at
		FROM calorie_entries
		WHERE user_id = ?
		ORDER BY meal_datetime DESC, created_at DESC
	`,
		buildKey(QueryGetCalorieEntriesByUserID, DialectPostgres): `
		SELECT id, user_id, food, calories, weight, kcal_per_100g, fats, carbs, proteins, fiber, meal_datetime, updated_at, created_at
		FROM calorie_entries
		WHERE user_id = $1
		ORDER BY meal_datetime DESC, created_at DESC
	`,

		buildKey(QueryGetCalorieEntriesByDateRange, DialectSQLite): `
		SELECT id, user_id, food, calories, weight, kcal_per_100g, fats, carbs, proteins, fiber, meal_datetime, updated_at, created_at
		FROM calorie_entries
		WHERE user_id = ? AND (
			strftime('%Y-%m-%d', meal_datetime) BETWEEN ? AND ?
			OR strftime('%Y-%m-%d', substr(meal_datetime, 1, 19)) BETWEEN ? AND ?
		)
		ORDER BY meal_datetime DESC
	`,
		buildKey(QueryGetCalorieEntriesByDateRange, DialectPostgres): `
		SELECT id, user_id, food, calories, weight, kcal_per_100g, fats, carbs, proteins, fiber, meal_datetime, updated_at, created_at
		FROM calorie_entries
		WHERE user_id = $1 AND DATE(meal_datetime) BETWEEN $2 AND $3
		ORDER BY meal_datetime DESC
	`,

		buildKey(QueryUpdateCalorieEntry, DialectSQLite): `
		UPDATE calorie_entries
		SET food = ?, calories = ?, weight = ?, kcal_per_100g = ?, fats = ?, carbs = ?, proteins = ?, fiber = ?, meal_datetime = ?, updated_at = ?
		WHERE id = ? AND user_id = ?
	`,
		buildKey(QueryUpdateCalorieEntry, DialectPostgres): `
		UPDATE calorie_entries
		SET food = $1, calories = $2, weight = $3, kcal_per_100g = $4, fats = $5, carbs = $6, proteins = $7, fiber = $8, meal_datetime = $9, updated_at = $10
		WHERE id = $11 AND user_id = $12
	`,

		buildKey(QueryDeleteCalorieEntry, DialectSQLite): `
		DELETE FROM calorie_entries
		WHERE id = ? AND user_id = ?
	`,
		buildKey(QueryDeleteCalorieEntry, DialectPostgres): `
		DELETE FROM calorie_entries
		WHERE id = $1 AND user_id = $2
	`,

		// Ingredient queries
		buildKey(QueryGetAllUserIngredients, DialectSQLite): `
		SELECT id, user_id, name, kcal_per_100g, fats, carbs, proteins, fiber, global_ingredient_id, created_at, updated_at
		FROM user_ingredients
		WHERE user_id = ?
		ORDER BY name
	`,
		//noinspection SqlDialectInspection,SqlResolve
		buildKey(QueryGetAllUserIngredients, DialectPostgres): `
		SELECT id, user_id, name, kcal_per_100g, fats, carbs, proteins, fiber, global_ingredient_id, created_at, updated_at
		FROM user_ingredients
		WHERE user_id = $1
		ORDER BY name
	`,

		// Usage statistics are matched by name: diary entries keep a copy of the food name, not a reference
		buildKey(QueryGetUserIngredientsWithUsage, DialectSQLite): `
		SELECT i.id, i.user_id, i.name, i.kcal_per_100g, i.fats, i.carbs, i.proteins, i.fiber, i.global_ingredient_id, i.created_at, i.updated_at,
			COALESCE(u.times_used, 0), u.last_used
		FROM user_ingredients i
		LEFT JOIN (
			SELECT food, COUNT(*) AS times_used, substr(MAX(meal_datetime), 1, 10) AS last_used
			FROM calorie_entries
			WHERE user_id = ?
			GROUP BY food
		) u ON u.food = i.name
		WHERE i.user_id = ?
		ORDER BY i.name
	`,
		buildKey(QueryGetUserIngredientsWithUsage, DialectPostgres): `
		SELECT i.id, i.user_id, i.name, i.kcal_per_100g, i.fats, i.carbs, i.proteins, i.fiber, i.global_ingredient_id, i.created_at, i.updated_at,
			COALESCE(u.times_used, 0), u.last_used
		FROM user_ingredients i
		LEFT JOIN (
			SELECT food, COUNT(*) AS times_used, TO_CHAR(MAX(meal_datetime), 'YYYY-MM-DD') AS last_used
			FROM calorie_entries
			WHERE user_id = $1
			GROUP BY food
		) u ON u.food = i.name
		WHERE i.user_id = $1
		ORDER BY i.name
	`,

		buildKey(QueryGetUserIngredientByName, DialectSQLite): `
		SELECT id, user_id, name, kcal_per_100g, fats, carbs, proteins, fiber, global_ingredient_id, created_at, updated_at
		FROM user_ingredients
		WHERE user_id = ? AND name = ?
	`,
		buildKey(QueryGetUserIngredientByName, DialectPostgres): `
		SELECT id, user_id, name, kcal_per_100g, fats, carbs, proteins, fiber, global_ingredient_id, created_at, updated_at
		FROM user_ingredients
		WHERE user_id = $1 AND name = $2
	`,

		buildKey(QueryGetUserIngredientByID, DialectSQLite): `
		SELECT id, user_id, name, kcal_per_100g, fats, carbs, proteins, fiber, global_ingredient_id, created_at, updated_at
		FROM user_ingredients
		WHERE user_id = ? AND id = ?
	`,
		buildKey(QueryGetUserIngredientByID, DialectPostgres): `
		SELECT id, user_id, name, kcal_per_100g, fats, carbs, proteins, fiber, global_ingredient_id, created_at, updated_at
		FROM user_ingredients
		WHERE user_id = $1 AND id = $2
	`,

		buildKey(QueryUpdateUserIngredient, DialectSQLite): `
		UPDATE user_ingredients
		SET name = ?, kcal_per_100g = ?, fats = ?, carbs = ?, proteins = ?, fiber = ?, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = ? AND id = ?
	`,
		buildKey(QueryUpdateUserIngredient, DialectPostgres): `
		UPDATE user_ingredients
		SET name = $1, kcal_per_100g = $2, fats = $3, carbs = $4, proteins = $5, fiber = $6, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $7 AND id = $8
	`,

		buildKey(QueryUpdateUserIngredientByName, DialectSQLite): `
		UPDATE user_ingredients
		SET kcal_per_100g = ?, fats = ?, carbs = ?, proteins = ?, fiber = ?, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = ? AND name = ?
	`,
		buildKey(QueryUpdateUserIngredientByName, DialectPostgres): `
		UPDATE user_ingredients
		SET kcal_per_100g = $1, fats = $2, carbs = $3, proteins = $4, fiber = $5, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $6 AND name = $7
	`,

		buildKey(QueryInsertUserIngredient, DialectSQLite): `
		INSERT INTO user_ingredients (user_id, name, kcal_per_100g, fats, carbs, proteins, fiber)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`,
		buildKey(QueryInsertUserIngredient, DialectPostgres): `
		INSERT INTO user_ingredients (user_id, name, kcal_per_100g, fats, carbs, proteins, fiber)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`,

		buildKey(QueryDeleteUserIngredient, DialectSQLite): `
		DELETE FROM user_ingredients
		WHERE user_id = ? AND id = ?
	`,
		buildKey(QueryDeleteUserIngredient, DialectPostgres): `
		DELETE FROM user_ingredients
		WHERE user_id = $1 AND id = $2
	`,

		buildKey(QueryCopyGlobalIngredientsToUser, DialectSQLite): `
		INSERT INTO user_ingredients (user_id, name, kcal_per_100g, fats, carbs, proteins, fiber, global_ingredient_id)
		SELECT ?, gin.name, gi.kcal_per_100g, gi.fats, gi.carbs, gi.proteins, gi.fiber, gi.id
		FROM global_ingredients gi
		INNER JOIN global_ingredient_names gin ON gi.id = gin.ingredient_id
		WHERE gin.language_code = ?
		AND NOT EXISTS (
			SELECT 1 FROM user_ingredients ui
			WHERE ui.user_id = ? AND ui.name = gin.name
		)
	`,
		buildKey(QueryCopyGlobalIngredientsToUser, DialectPostgres): `
		INSERT INTO user_ingredients (user_id, name, kcal_per_100g, fats, carbs, proteins, fiber, global_ingredient_id)
		SELECT $1, gin.name, gi.kcal_per_100g, gi.fats, gi.carbs, gi.proteins, gi.fiber, gi.id
		FROM global_ingredients gi
		INNER JOIN global_ingredient_names gin ON gi.id = gin.ingredient_id
		WHERE gin.language_code = $2
		AND NOT EXISTS (
			SELECT 1 FROM user_ingredients ui
			WHERE ui.user_id = $1 AND ui.name = gin.name
		)
	`,

		buildKey(QueryCountUserIngredients, DialectSQLite): `
		SELECT COUNT(*) FROM user_ingredients WHERE user_id = ?
	`,
		buildKey(QueryCountUserIngredients, DialectPostgres): `
		SELECT COUNT(*) FROM user_ingredients WHERE user_id = $1
	`,

		buildKey(QueryInsertGlobalIngredient, DialectSQLite): `
		INSERT INTO global_ingredients (kcal_per_100g, fats, carbs, proteins, fiber, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`,
		buildKey(QueryInsertGlobalIngredient, DialectPostgres): `
		INSERT INTO global_ingredients (kcal_per_100g, fats, carbs, proteins, fiber, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`,

		buildKey(QueryInsertGlobalIngredientName, DialectSQLite): `
		INSERT INTO global_ingredient_names (ingredient_id, language_code, name)
		VALUES (?, ?, ?)
	`,
		buildKey(QueryInsertGlobalIngredientName, DialectPostgres): `
		INSERT INTO global_ingredient_names (ingredient_id, language_code, name)
		VALUES ($1, $2, $3)
	`,

		buildKey(QueryGetGlobalIngredientByID, DialectSQLite): `
		SELECT id, kcal_per_100g, fats, carbs, proteins, fiber, created_at, updated_at
		FROM global_ingredients
		WHERE id = ?
	`,
		buildKey(QueryGetGlobalIngredientByID, DialectPostgres): `
		SELECT id, kcal_per_100g, fats, carbs, proteins, fiber, created_at, updated_at
		FROM global_ingredients
		WHERE id = $1
	`,

		buildKey(QueryGetGlobalIngredientNames, DialectSQLite): `
		SELECT language_code, name
		FROM global_ingredient_names
		WHERE ingredient_id = ?
	`,
		buildKey(QueryGetGlobalIngredientNames, DialectPostgres): `
		SELECT language_code, name
		FROM global_ingredient_names
		WHERE ingredient_id = $1
	`,

		// Activation Token queries
		buildKey(QueryCreateActivationToken, DialectSQLite): `
		INSERT INTO activation_tokens (user_id, token, expires_at)
		VALUES (?, ?, ?)
	`,
		buildKey(QueryCreateActivationToken, DialectPostgres): `
		INSERT INTO activation_tokens (user_id, token, expires_at)
		VALUES ($1, $2, $3)
		RETURNING id
	`,

		buildKey(QueryGetActivationTokenByToken, DialectSQLite): `
		SELECT id, user_id, token, created_at, expires_at
		FROM activation_tokens
		WHERE token = ?
	`,
		buildKey(QueryGetActivationTokenByToken, DialectPostgres): `
		SELECT id, user_id, token, created_at, expires_at
		FROM activation_tokens
		WHERE token = $1
	`,

		buildKey(QueryDeleteActivationToken, DialectSQLite): `
		DELETE FROM activation_tokens WHERE token = ?
	`,
		buildKey(QueryDeleteActivationToken, DialectPostgres): `
		DELETE FROM activation_tokens WHERE token = $1
	`,

		buildKey(QueryDeleteExpiredActivationTokens, DialectSQLite): `
		DELETE FROM activation_tokens WHERE expires_at < ?
	`,
		buildKey(QueryDeleteExpiredActivationTokens, DialectPostgres): `
		DELETE FROM activation_tokens WHERE expires_at < $1
	`,

		// API Key queries
		buildKey(QueryCreateAPIKey, DialectSQLite): `
		INSERT INTO api_keys (user_id, name, key_hash, key_prefix, expires_at)
		VALUES (?, ?, ?, ?, ?)
	`,
		buildKey(QueryCreateAPIKey, DialectPostgres): `
		INSERT INTO api_keys (user_id, name, key_hash, key_prefix, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`,

		buildKey(QueryGetAPIKeyByHash, DialectSQLite): `
		SELECT id, user_id, name, key_hash, key_prefix, expires_at, is_revoked, created_at
		FROM api_keys
		WHERE key_hash = ?
	`,
		buildKey(QueryGetAPIKeyByHash, DialectPostgres): `
		SELECT id, user_id, name, key_hash, key_prefix, expires_at, is_revoked, created_at
		FROM api_keys
		WHERE key_hash = $1
	`,

		buildKey(QueryGetAPIKeysByUserID, DialectSQLite): `
		SELECT id, user_id, name, key_hash, key_prefix, expires_at, is_revoked, created_at
		FROM api_keys
		WHERE user_id = ?
		ORDER BY created_at DESC
	`,
		buildKey(QueryGetAPIKeysByUserID, DialectPostgres): `
		SELECT id, user_id, name, key_hash, key_prefix, expires_at, is_revoked, created_at
		FROM api_keys
		WHERE user_id = $1
		ORDER BY created_at DESC
	`,

		buildKey(QueryRevokeAPIKey, DialectSQLite): `
		UPDATE api_keys SET is_revoked = 1 WHERE id = ? AND user_id = ?
	`,
		buildKey(QueryRevokeAPIKey, DialectPostgres): `
		UPDATE api_keys SET is_revoked = true WHERE id = $1 AND user_id = $2
	`,

		buildKey(QueryDeleteAPIKey, DialectSQLite): `
		DELETE FROM api_keys WHERE id = ? AND user_id = ?
	`,
		buildKey(QueryDeleteAPIKey, DialectPostgres): `
		DELETE FROM api_keys WHERE id = $1 AND user_id = $2
	`,

		// User preference queries
		buildKey(QueryGetUserPreference, DialectSQLite): `
		SELECT user_id, pref_key, value, updated_at
		FROM user_preferences
		WHERE user_id = ? AND pref_key = ?
	`,
		buildKey(QueryGetUserPreference, DialectPostgres): `
		SELECT user_id, pref_key, value, updated_at
		FROM user_preferences
		WHERE user_id = $1 AND pref_key = $2
	`,

		// One row per user and key: a write replaces the whole value
		buildKey(QueryUpsertUserPreference, DialectSQLite): `
		INSERT INTO user_preferences (user_id, pref_key, value, updated_at)
		VALUES (?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT (user_id, pref_key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`,
		buildKey(QueryUpsertUserPreference, DialectPostgres): `
		INSERT INTO user_preferences (user_id, pref_key, value, updated_at)
		VALUES ($1, $2, $3, CURRENT_TIMESTAMP)
		ON CONFLICT (user_id, pref_key) DO UPDATE SET value = EXCLUDED.value, updated_at = EXCLUDED.updated_at
	`,

		// User session queries. Times are Unix milliseconds
		buildKey(QueryCreateUserSession, DialectSQLite): `
		INSERT INTO user_sessions (user_id, token_hash, created_at, last_used_at)
		VALUES (?, ?, ?, ?)
	`,
		buildKey(QueryCreateUserSession, DialectPostgres): `
		INSERT INTO user_sessions (user_id, token_hash, created_at, last_used_at)
		VALUES ($1, $2, $3, $4)
		RETURNING id
	`,

		// The session a refresh token belongs to, whether it is the current token or the one before it.
		// The hash is bound twice
		buildKey(QueryGetUserSessionByTokenHash, DialectSQLite): `
		SELECT id, user_id, token_hash, previous_token_hash, rotated_at, created_at, last_used_at
		FROM user_sessions
		WHERE token_hash = ? OR previous_token_hash = ?
	`,
		buildKey(QueryGetUserSessionByTokenHash, DialectPostgres): `
		SELECT id, user_id, token_hash, previous_token_hash, rotated_at, created_at, last_used_at
		FROM user_sessions
		WHERE token_hash = $1 OR previous_token_hash = $2
	`,

		// Compare-and-swap on the current hash: of two concurrent rotations of one token only one changes a row.
		// previous_token_hash takes the value token_hash had before the statement
		buildKey(QueryRotateUserSession, DialectSQLite): `
		UPDATE user_sessions
		SET previous_token_hash = token_hash, token_hash = ?, rotated_at = ?, last_used_at = ?
		WHERE id = ? AND token_hash = ?
	`,
		buildKey(QueryRotateUserSession, DialectPostgres): `
		UPDATE user_sessions
		SET previous_token_hash = token_hash, token_hash = $1, rotated_at = $2, last_used_at = $3
		WHERE id = $4 AND token_hash = $5
	`,

		// Retires the previous token of a rotation (run in its transaction, before QueryRotateUserSession, with the
		// same compare-and-swap condition). Nothing to retire before the first rotation
		buildKey(QueryRetireUserSessionPrevious, DialectSQLite): `
		INSERT INTO user_session_retired_tokens (token_hash, session_id, retired_at)
		SELECT previous_token_hash, id, ? FROM user_sessions
		WHERE id = ? AND token_hash = ? AND previous_token_hash IS NOT NULL
	`,
		buildKey(QueryRetireUserSessionPrevious, DialectPostgres): `
		INSERT INTO user_session_retired_tokens (token_hash, session_id, retired_at)
		SELECT previous_token_hash, id, $1 FROM user_sessions
		WHERE id = $2 AND token_hash = $3 AND previous_token_hash IS NOT NULL
	`,

		// A rotation from the previous token (its answer may have been lost): a new current token, the previous one
		// stays. Compare-and-swap on both hashes
		buildKey(QueryRotateUserSessionFromPrev, DialectSQLite): `
		UPDATE user_sessions
		SET token_hash = ?, rotated_at = ?, last_used_at = ?
		WHERE id = ? AND token_hash = ? AND previous_token_hash = ?
	`,
		buildKey(QueryRotateUserSessionFromPrev, DialectPostgres): `
		UPDATE user_sessions
		SET token_hash = $1, rotated_at = $2, last_used_at = $3
		WHERE id = $4 AND token_hash = $5 AND previous_token_hash = $6
	`,

		// Retires the replaced current token of QueryRotateUserSessionFromPrev (same transaction, same condition)
		buildKey(QueryRetireUserSessionCurrent, DialectSQLite): `
		INSERT INTO user_session_retired_tokens (token_hash, session_id, retired_at)
		SELECT token_hash, id, ? FROM user_sessions
		WHERE id = ? AND token_hash = ? AND previous_token_hash = ?
	`,
		buildKey(QueryRetireUserSessionCurrent, DialectPostgres): `
		INSERT INTO user_session_retired_tokens (token_hash, session_id, retired_at)
		SELECT token_hash, id, $1 FROM user_sessions
		WHERE id = $2 AND token_hash = $3 AND previous_token_hash = $4
	`,

		// Keeps the newest retired tokens of the session (the last bound) and deletes the older ones. rowid is the
		// retirement order: a new row always gets a rowid above every row of its session. Both parts are searches
		// of the covering index on session_id (which is ordered by rowid within a session)
		buildKey(QueryPruneRetiredTokens, DialectSQLite): `
		DELETE FROM user_session_retired_tokens
		WHERE session_id = ? AND rowid <= (
			SELECT rowid FROM user_session_retired_tokens WHERE session_id = ?
			ORDER BY rowid DESC LIMIT 1 OFFSET ?
		)
	`,
		buildKey(QueryPruneRetiredTokens, DialectPostgres): `
		DELETE FROM user_session_retired_tokens
		WHERE session_id = $1 AND retired_at <= (
			SELECT retired_at FROM user_session_retired_tokens WHERE session_id = $2
			ORDER BY retired_at DESC LIMIT 1 OFFSET $3
		)
	`,

		buildKey(QueryGetUserSessionByRetiredHash, DialectSQLite): `
		SELECT s.id, s.user_id, s.token_hash, s.previous_token_hash, s.rotated_at, s.created_at, s.last_used_at
		FROM user_session_retired_tokens r
		JOIN user_sessions s ON s.id = r.session_id
		WHERE r.token_hash = ?
	`,
		buildKey(QueryGetUserSessionByRetiredHash, DialectPostgres): `
		SELECT s.id, s.user_id, s.token_hash, s.previous_token_hash, s.rotated_at, s.created_at, s.last_used_at
		FROM user_session_retired_tokens r
		JOIN user_sessions s ON s.id = r.session_id
		WHERE r.token_hash = $1
	`,

		// Keeps the most recently used sessions of the user (the user id is bound twice, then the number to keep)
		buildKey(QueryDeleteLeastRecentlyUsed, DialectSQLite): `
		DELETE FROM user_sessions
		WHERE user_id = ? AND id NOT IN (
			SELECT id FROM user_sessions WHERE user_id = ? ORDER BY last_used_at DESC, id DESC LIMIT ?
		)
	`,
		buildKey(QueryDeleteLeastRecentlyUsed, DialectPostgres): `
		DELETE FROM user_sessions
		WHERE user_id = $1 AND id NOT IN (
			SELECT id FROM user_sessions WHERE user_id = $2 ORDER BY last_used_at DESC, id DESC LIMIT $3
		)
	`,

		buildKey(QueryDeleteUserSession, DialectSQLite): `
		DELETE FROM user_sessions WHERE id = ?
	`,
		buildKey(QueryDeleteUserSession, DialectPostgres): `
		DELETE FROM user_sessions WHERE id = $1
	`,

		// The session of a current, previous or retired token. The hash is bound three times
		buildKey(QueryDeleteUserSessionByTokenHash, DialectSQLite): `
		DELETE FROM user_sessions
		WHERE token_hash = ? OR previous_token_hash = ?
			OR id IN (SELECT session_id FROM user_session_retired_tokens WHERE token_hash = ?)
	`,
		buildKey(QueryDeleteUserSessionByTokenHash, DialectPostgres): `
		DELETE FROM user_sessions
		WHERE token_hash = $1 OR previous_token_hash = $2
			OR id IN (SELECT session_id FROM user_session_retired_tokens WHERE token_hash = $3)
	`,

		buildKey(QueryDeleteUserSessionsByUserID, DialectSQLite): `
		DELETE FROM user_sessions WHERE user_id = ?
	`,
		buildKey(QueryDeleteUserSessionsByUserID, DialectPostgres): `
		DELETE FROM user_sessions WHERE user_id = $1
	`,

		// Sessions past the idle timeout (last use at or before the first bound) or the absolute one (login at or
		// before the second bound)
		buildKey(QueryDeleteExpiredUserSessions, DialectSQLite): `
		DELETE FROM user_sessions WHERE last_used_at <= ? OR created_at <= ?
	`,
		buildKey(QueryDeleteExpiredUserSessions, DialectPostgres): `
		DELETE FROM user_sessions WHERE last_used_at <= $1 OR created_at <= $2
	`,
	}
}
