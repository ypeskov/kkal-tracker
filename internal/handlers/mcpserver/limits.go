package mcpserver

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"ypeskov/kkal-tracker/internal/food"
	weighthandler "ypeskov/kkal-tracker/internal/handlers/weight"
	calorieservice "ypeskov/kkal-tracker/internal/services/calorie"
	profileservice "ypeskov/kkal-tracker/internal/services/profile"
	reportsservice "ypeskov/kkal-tracker/internal/services/reports"
	totalsservice "ypeskov/kkal-tracker/internal/services/totals"

	"github.com/go-playground/validator/v10"
)

// limits are the numbers the tool descriptions quote. No limit is defined here: they are read from the code that
// enforces them for the HTTP routes (constants of the services and the validator tags of the request DTOs), so a
// description cannot drift from the rule.
type limits struct {
	replacer *strings.Replacer
}

// validate is the validator of the HTTP routes (internal/middleware): the same library with the same tags
var validate = validator.New()

func readLimits() (limits, error) {
	weighIn, err := tagRange(reflect.TypeFor[weighthandler.CreateWeightRequest](), "Weight")
	if err != nil {
		return limits{}, err
	}
	// edit_weight is described with the same range as add_weight
	if edited, err := tagRange(reflect.TypeFor[weighthandler.UpdateWeightRequest](), "Weight"); err != nil || edited != weighIn {
		return limits{}, fmt.Errorf("the weigh-in ranges of creating and updating differ: %v and %v (%v)", weighIn, edited, err)
	}
	target, err := tagRange(reflect.TypeFor[profileservice.WeightGoalRequest](), "TargetWeight")
	if err != nil {
		return limits{}, err
	}

	number := func(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }
	return limits{replacer: strings.NewReplacer(
		"{maxItems}", strconv.Itoa(calorieservice.MaxMealItems),
		"{maxItemWeight}", number(calorieservice.MaxItemWeight),
		"{maxKcal}", number(food.MaxKcalPer100g),
		"{maxNutrient}", number(food.MaxNutrientPer100g),
		"{maxName}", strconv.Itoa(food.MaxNameLength),
		"{minWeighIn}", weighIn.min, "{maxWeighIn}", weighIn.max,
		"{minTarget}", target.min, "{maxTarget}", target.max,
		"{defaultDays}", strconv.Itoa(defaultWeightsDays),
		"{reportDays}", strconv.Itoa(reportsservice.DefaultPeriodDays),
		"{maxMealIDs}", strconv.Itoa(totalsservice.MaxMealEntryIDs),
	)}, nil
}

// expand fills the limit placeholders of a description
func (l limits) expand(text string) string {
	return l.replacer.Replace(text)
}

type valueRange struct {
	min, max string
}

// tagRange reads min and max of the validate tag of a struct field
func tagRange(structType reflect.Type, fieldName string) (valueRange, error) {
	field, ok := structType.FieldByName(fieldName)
	if !ok {
		return valueRange{}, fmt.Errorf("%s has no field %s", structType, fieldName)
	}
	var result valueRange
	for rule := range strings.SplitSeq(field.Tag.Get("validate"), ",") {
		if value, ok := strings.CutPrefix(rule, "min="); ok {
			result.min = value
		}
		if value, ok := strings.CutPrefix(rule, "max="); ok {
			result.max = value
		}
	}
	if result.min == "" || result.max == "" {
		return valueRange{}, fmt.Errorf("%s.%s has no min and max in its validate tag", structType, fieldName)
	}
	return result, nil
}

// checkRange validates request (a DTO of an HTTP route) and, when its field fails, describes the rule with the
// name and the unit the tool uses for it. The raw validator text of the web routes names Go fields instead.
func checkRange(request any, fieldName, argument, unit string) error {
	if err := validate.Struct(request); err == nil {
		return nil
	}
	allowed, err := tagRange(reflect.TypeOf(request), fieldName)
	if err != nil {
		return fmt.Errorf("%s is out of range", argument)
	}
	return fmt.Errorf("%s must be between %s and %s %s", argument, allowed.min, allowed.max, unit)
}
