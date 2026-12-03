package mcpserver

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	weighthandler "ypeskov/kkal-tracker/internal/handlers/weight"
	"ypeskov/kkal-tracker/internal/models"
	"ypeskov/kkal-tracker/internal/repositories"
	profileservice "ypeskov/kkal-tracker/internal/services/profile"
	reportsservice "ypeskov/kkal-tracker/internal/services/reports"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The messages of the /api/v1 routes for the same failures
const (
	weightEntryNotFound  = "Weight entry not found"
	failedToGetWeights   = "Failed to get weight history"
	failedToCreateWeight = "Failed to create weight entry"
	failedToUpdateWeight = "Failed to update weight entry"
	failedToDeleteWeight = "Failed to delete weight entry"
	failedToGetGoal      = "Failed to get weight goal progress"
	failedToSetGoal      = "Failed to set weight goal"
	failedToClearGoal    = "Failed to clear weight goal"
	failedToGetProfile   = "Failed to get user profile"
	failedToGetMetrics   = "Failed to get health metrics"
	failedToGetReport    = "an unexpected error occurred, please try again later"

	noWeightData        = "No weight data available"
	noWeightDataForGoal = "No weight data available. Please add a weight entry first."
	noGoalSet           = "No weight goal is set"

	// defaultWeightsDays is the default period of list_weights, as in the skill client
	defaultWeightsDays = 30
)

// --- list_weights

type listWeightsArgs struct {
	From *string `json:"from,omitempty" jsonschema:"First day, YYYY-MM-DD. Default: {defaultDays} days before to."`
	To   *string `json:"to,omitempty" jsonschema:"Last day, YYYY-MM-DD. Default: today (UTC), which can miss the user's local today: pass the day when it matters."`
	All  *bool   `json:"all,omitempty" jsonschema:"true returns the whole history, newest first. Not together with from or to."`
}

var listWeightsTool = define(`
The user's weigh-ins with their ids: to show the weight and its history, or to find the id of a weigh-in to correct or delete. Weights are in kilograms.
Without arguments: the last {defaultDays} days, oldest first. The current weight is the weigh-in with the latest recorded_at.
Result: a JSON list of weigh-ins: id, weight (kg), recorded_at (its first 10 characters are the day), created_at. An empty history is [].
A history too long for one result is an error that names the number of weigh-ins: ask for a shorter range with from and to.`,
	func(c *call, in listWeightsArgs) *mcp.CallToolResult {
		from, fromSet, err := optionalDay("from", in.From)
		if err != nil {
			return c.reject(err)
		}
		to, toSet, err := optionalDay("to", in.To)
		if err != nil {
			return c.reject(err)
		}
		all := in.All != nil && *in.All
		if all && (fromSet || toSet) {
			return errorResult("all returns the whole history: do not combine it with from or to")
		}

		var history []*models.WeightHistory
		advice := "Ask for a shorter date range."
		if all {
			history, err = c.h.services.Weights.GetWeightHistory(c.userID)
			advice = "Ask for a part of the history with from and to instead of all."
		} else {
			if !toSet {
				to = c.h.now().UTC().Format(dayLayout)
			}
			if !fromSet {
				// to is a valid day here: it was checked or just formatted
				last, _ := parseDay("to", to)
				from = last.AddDate(0, 0, -defaultWeightsDays).Format(dayLayout)
			}
			history, err = c.h.services.Weights.GetWeightHistoryByDateRange(c.userID, from, to)
		}
		if err != nil {
			return c.fail(failedToGetWeights, err)
		}

		result := c.json(toWeighIns(history))
		if resultSize(result) > c.h.maxResultBytes {
			return c.tooLarge(len(history), "weigh-ins were", advice)
		}
		return result
	})

// --- add_weight

type addWeightArgs struct {
	Weight float64 `json:"weight" jsonschema:"Body weight in kilograms, {minWeighIn}-{maxWeighIn}."`
	Date   string  `json:"date" jsonschema:"Day of the weigh-in, YYYY-MM-DD: the user's local calendar day (today in the user's time zone unless the user names another day), not the UTC date. Ask when you do not know it."`
}

var addWeightTool = define(`
Record a weigh-in of the user. Both weight and date are required: the weigh-in is stored on that calendar day.
The server accepts several weigh-ins on one day: before adding one for a day that may already have one, check with {tool:weights} (from and to set to that day) and correct the existing one with {tool:edit-weight} instead.
Result: JSON of the stored weigh-in, the same as {tool:weights} shows it: id, weight, recorded_at (its first 10 characters are the date you passed), created_at.
After a timeout check {tool:weights} for that day before recording it again.`,
	func(c *call, in addWeightArgs) *mcp.CallToolResult {
		day, err := parseDay("date", in.Date)
		if err != nil {
			return c.reject(err)
		}
		if err := checkRange(weighthandler.CreateWeightRequest{Weight: in.Weight}, "Weight", "weight", "kg"); err != nil {
			return c.reject(err)
		}

		entry, err := c.h.services.Weights.CreateWeightEntry(c.userID, in.Weight, &day)
		if err != nil {
			return c.fail(failedToCreateWeight, err)
		}
		return c.json(toWeighIn(entry))
	})

// --- edit_weight

type editWeightArgs struct {
	ID     int     `json:"id" jsonschema:"id of the weigh-in, from {tool:weights} or from the {tool:add-weight} answer."`
	Weight float64 `json:"weight" jsonschema:"Body weight in kilograms, {minWeighIn}-{maxWeighIn}. Required also when only the day changes: pass the current value."`
	Date   string  `json:"date" jsonschema:"Day of the weigh-in, YYYY-MM-DD. Required also when only the weight changes: pass the current day, the first 10 characters of recorded_at in {tool:weights}."`
}

var editWeightTool = define(`
Correct a weigh-in. The call replaces BOTH the weight and the day, so id, weight and date are all required: take the value that does not change from {tool:weights}.
Result: JSON of the weigh-in as it is stored now, the same as {tool:weights} shows it: id, weight, recorded_at, created_at.`,
	func(c *call, in editWeightArgs) *mcp.CallToolResult {
		day, err := parseDay("date", in.Date)
		if err != nil {
			return c.reject(err)
		}
		if err := checkRange(weighthandler.UpdateWeightRequest{Weight: in.Weight}, "Weight", "weight", "kg"); err != nil {
			return c.reject(err)
		}

		entry, err := c.h.services.Weights.UpdateWeightEntry(in.ID, c.userID, in.Weight, &day)
		if err != nil {
			if errors.Is(err, repositories.ErrNotFound) {
				return errorResult(weightEntryNotFound)
			}
			return c.fail(failedToUpdateWeight, err, "weight_id", in.ID)
		}
		return c.json(toWeighIn(entry))
	})

// --- delete_weight

type deleteWeightArgs struct {
	ID int `json:"id" jsonschema:"id of the weigh-in to delete, from {tool:weights}."`
}

var deleteWeightTool = define(`
Delete a weigh-in. Only on the user's explicit request, and it cannot be undone. To change a weigh-in use {tool:edit-weight}, never delete and add.
Result: a confirmation line.`,
	func(c *call, in deleteWeightArgs) *mcp.CallToolResult {
		if err := c.h.services.Weights.DeleteWeightEntry(in.ID, c.userID); err != nil {
			if errors.Is(err, repositories.ErrNotFound) {
				return errorResult(weightEntryNotFound)
			}
			return c.fail(failedToDeleteWeight, err, "weight_id", in.ID)
		}
		return textResult(fmt.Sprintf("Weight entry %d deleted", in.ID))
	})

// --- get_goal

type noArgs struct{}

var getGoalTool = define(`
Progress of the user's weight goal.
Result: the text "`+noGoalSet+`" when there is no goal; otherwise JSON: target_weight, current_weight (the latest weigh-in), weight_to_go, weight_lost, progress_percent, initial_weight_at_goal, start_date, is_gaining, target_date (absent without a deadline), days_remaining and daily_deficit_needed (kcal per day; null without a deadline), estimated_completion (without a deadline: the estimate at 0.5 kg per week), trend.kg_per_day when known. Weights are in kilograms. Calculated numbers are rounded (kg to 2 decimals, kg_per_day to 4, kcal to whole numbers); stored weights are shown as stored.`,
	func(c *call, _ noArgs) *mcp.CallToolResult {
		return c.goalProgress()
	})

// goalProgress answers the current goal like GET /api/v1/profile/goal, with the calculated numbers rounded; no goal
// is a normal answer, not an error
func (c *call) goalProgress() *mcp.CallToolResult {
	progress, err := c.h.services.Profile.GetWeightGoalProgress(c.userID)
	if err != nil {
		switch {
		case errors.Is(err, profileservice.ErrGoalNotSet):
			return textResult(noGoalSet)
		case errors.Is(err, profileservice.ErrNoWeightData):
			return errorResult(noWeightData)
		}
		return c.fail(failedToGetGoal, err)
	}
	return c.json(toGoalProgress(progress))
}

// --- set_goal

type setGoalArgs struct {
	TargetWeight float64 `json:"target_weight" jsonschema:"Target body weight in kilograms, {minTarget}-{maxTarget}. Required also when only the deadline changes: pass the current value."`
	TargetDate   *string `json:"target_date,omitempty" jsonschema:"Deadline of the goal, YYYY-MM-DD, in the future. Only a deadline the user named. Exactly one of target_date and no_target_date is required."`
	NoTargetDate *bool   `json:"no_target_date,omitempty" jsonschema:"true: a goal without a deadline; on a goal that has a deadline it removes the deadline. Exactly one of target_date and no_target_date is required."`
	StartDate    *string `json:"start_date,omitempty" jsonschema:"Day the goal counts from, YYYY-MM-DD, not in the future. Only when the user moves the start; without it an existing goal keeps its start and a new goal starts today."`
}

var setGoalTool = define(`
Set or change the user's weight goal. The call replaces the whole goal INCLUDING the deadline: pass target_date again to keep a deadline, or no_target_date: true for a goal without one. Exactly one of the two is required, so a deadline is never dropped or invented by accident. To change a goal call {tool:goal} first and pass the values that stay.
The user needs at least one weigh-in ({tool:add-weight}) before a goal can be set.
Result: JSON of the goal progress, as {tool:goal}.`,
	func(c *call, in setGoalArgs) *mcp.CallToolResult {
		targetDate, hasTargetDate, err := optionalDay("target_date", in.TargetDate)
		if err != nil {
			return c.reject(err)
		}
		startDate, hasStartDate, err := optionalDay("start_date", in.StartDate)
		if err != nil {
			return c.reject(err)
		}
		if noTargetDate := in.NoTargetDate != nil && *in.NoTargetDate; hasTargetDate == noTargetDate {
			return errorResult("pass exactly one of target_date (a deadline as YYYY-MM-DD) and no_target_date: true " +
				"(no deadline): the call replaces the deadline of the goal")
		}

		request := &profileservice.WeightGoalRequest{TargetWeight: in.TargetWeight}
		if hasTargetDate {
			request.TargetDate = &targetDate
		}
		if hasStartDate {
			request.StartDate = &startDate
		}
		if err := checkRange(*request, "TargetWeight", "target_weight", "kg"); err != nil {
			return c.reject(err)
		}

		if err := c.h.services.Profile.SetWeightGoal(c.userID, request); err != nil {
			switch {
			case errors.Is(err, profileservice.ErrNoWeightData):
				return errorResult(noWeightDataForGoal)
			case errors.Is(err, profileservice.ErrTargetDateInPast):
				return errorResult("Target date must be in the future")
			case errors.Is(err, profileservice.ErrStartDateInFuture):
				return errorResult("Start date must not be in the future")
			case errors.Is(err, profileservice.ErrInvalidGoal):
				return errorResult("Invalid goal parameters")
			}
			return c.fail(failedToSetGoal, err)
		}
		return c.goalProgress()
	})

// --- clear_goal

var clearGoalTool = define(`
Remove the user's weight goal. Only on the user's explicit request; it cannot be undone. To change a goal use {tool:set-goal}, never clear and set. Weigh-ins are not touched.
Result: a confirmation line, also when no goal was set.`,
	func(c *call, _ noArgs) *mcp.CallToolResult {
		if err := c.h.services.Profile.ClearWeightGoal(c.userID); err != nil {
			return c.fail(failedToClearGoal, err)
		}
		return textResult("Weight goal cleared")
	})

// --- get_profile

var getProfileTool = define(`
The user's profile, read-only: no tool changes it (the user edits it on the website; the weight is the latest weigh-in).
Result: JSON: first_name, last_name, email, age, height (cm), weight (kg), gender, language, activity_level, and the goal fields while a goal is set. A value that is not filled in is null. The name and the email are personal data: show them only when the user asks.`,
	func(c *call, _ noArgs) *mcp.CallToolResult {
		profile, err := c.h.services.Profile.GetProfile(c.userID)
		if err != nil {
			return c.fail(failedToGetProfile, err)
		}
		return c.json(profile)
	})

// --- get_metrics

var getMetricsTool = define(`
The user's health metrics, calculated from the profile and the latest weigh-in.
Result: JSON: bmi and bmi_category; bmr (kcal per day at rest); tdee (kcal per day at the activity_level shown); activity_level and activity_level_source; health_status. A key that is absent could not be calculated: health_status "incomplete_data" means the height or a weigh-in is missing, bmr and tdee also need the age and the gender ({tool:profile} shows which).
activity_level_source tells where the level of the tdee came from: "profile" is the level the user chose; "default" means that the profile has no activity level and sedentary was ASSUMED. With "default" say that the tdee assumes a sedentary lifestyle and that the user can set the activity level on the website; never present the assumed level as the user's choice.`,
	func(c *call, _ noArgs) *mcp.CallToolResult {
		metrics, err := c.h.services.Metrics.GetHealthMetrics(c.userID)
		if err != nil {
			return c.fail(failedToGetMetrics, err)
		}
		return c.json(toHealthMetrics(metrics))
	})

// --- get_report

type getReportArgs struct {
	From *string `json:"from,omitempty" jsonschema:"First day, YYYY-MM-DD. Pass both from and to, or neither (the last {reportDays} days)."`
	To   *string `json:"to,omitempty" jsonschema:"Last day, YYYY-MM-DD. Pass both from and to, or neither (the last {reportDays} days)."`
}

var getReportTool = define(`
Weight and calories per day over a period, for questions like "how did my weight change this month".
Result: JSON with weight_history ([{date, weight}]: the average of the day's weigh-ins, kg, rounded to 2 decimals) and calorie_history ([{date, calories}]: the total of the day), both sorted by date; a day without data has no row. Averages and changes are yours to calculate, over the days that have a row.
The report has calories only: for the nutrients of one day use {tool:totals}, for single weigh-ins {tool:weights}. A period too long for one result is an error that names the number of days: ask for a shorter range.`,
	func(c *call, in getReportArgs) *mcp.CallToolResult {
		from, fromSet, err := optionalDay("from", in.From)
		if err != nil {
			return c.reject(err)
		}
		to, toSet, err := optionalDay("to", in.To)
		if err != nil {
			return c.reject(err)
		}
		if fromSet != toSet {
			return errorResult(fmt.Sprintf("pass both from and to, or neither (the last %d days): a single date is ignored by the report",
				reportsservice.DefaultPeriodDays))
		}

		report, err := c.h.services.Reports.GetAggregatedMetrics(c.userID, from, to)
		if err != nil {
			return c.fail(failedToGetReport, err)
		}
		// The service lists the days in no particular order; the lists are never null. An average of several
		// weigh-ins is rounded.
		sorted := reportsservice.ReportDataResponse{
			WeightHistory: slices.SortedFunc(slices.Values(toReportWeights(report.WeightHistory)), func(a, b reportsservice.WeightDataPoint) int {
				return cmp.Compare(a.Date, b.Date)
			}),
			CalorieHistory: slices.SortedFunc(slices.Values(report.CalorieHistory), func(a, b reportsservice.CalorieDataPoint) int {
				return cmp.Compare(a.Date, b.Date)
			}),
		}
		if sorted.WeightHistory == nil {
			sorted.WeightHistory = []reportsservice.WeightDataPoint{}
		}
		if sorted.CalorieHistory == nil {
			sorted.CalorieHistory = []reportsservice.CalorieDataPoint{}
		}

		result := c.json(sorted)
		if resultSize(result) > c.h.maxResultBytes {
			return c.tooLarge(len(sorted.WeightHistory)+len(sorted.CalorieHistory), "report rows (days with a weight or with calories) were",
				"Ask for a shorter date range.")
		}
		return result
	})
