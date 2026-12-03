package reports

// WeightDataPoint represents daily weight data
type WeightDataPoint struct {
	Date   string  `json:"date"`
	Weight float64 `json:"weight"`
	// Entries is the number of weigh-ins of the day: with one, Weight is that stored value and not a calculated
	// average. It is not part of the JSON of the routes: the MCP tool get_report rounds by it.
	Entries int `json:"-"`
}

// CalorieDataPoint represents daily calorie data
type CalorieDataPoint struct {
	Date     string `json:"date"`
	Calories int    `json:"calories"`
}

// ReportDataResponse contains aggregated metrics
type ReportDataResponse struct {
	WeightHistory  []WeightDataPoint  `json:"weight_history"`
	CalorieHistory []CalorieDataPoint `json:"calorie_history"`
}
