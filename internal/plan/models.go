// Package plan owns the request/response DTOs for POST /v1/plan/week and
// GET /v1/plan/{planId}. Field names and casing match the Kotlin data classes
// in app/src/main/java/com/example/nutrigrid/data/remote/Dto.kt exactly.
package plan

type Request struct {
	WeekStart string  `json:"week_start"`
	Profile   Profile `json:"profile"`
	// TrainingDays is the subset of this week's 7 dates (ISO YYYY-MM-DD)
	// the client has marked as training days. Always calendar-sourced on
	// the client side, since a plan request is entirely about future dates.
	TrainingDays []string  `json:"training_days"`
	Weight       []Point   `json:"weight"`
	Nutrition    Nutrition `json:"nutrition"`
	Force        bool      `json:"force"`
}

type Profile struct {
	Sex            string   `json:"sex"`
	Age            int      `json:"age"`
	HeightCm       int      `json:"height_cm"`
	WeightKg       float64  `json:"weight_kg"`
	GoalWeightKg   *float64 `json:"goal_weight_kg"`
	ActivityFactor float64  `json:"activity_factor"`
	PaceKgPerWeek  float64  `json:"pace_kg_per_week"`
	// KcalGoal is specifically the rest-day daily kcal target now that
	// TrainingKcalGoal exists as a separate number — same field, same
	// meaning it always had, just named more precisely.
	KcalGoal int `json:"kcal_goal"`
	// TrainingKcalGoal is the daily kcal target for training days.
	TrainingKcalGoal int `json:"training_kcal_goal"`
}

type Point struct {
	Date string  `json:"date"`
	Kg   float64 `json:"kg"`
}

type Nutrition struct {
	DaysLogged    int `json:"days_logged"`
	AvgKcal       int `json:"avg_kcal"`
	AvgProteinG   int `json:"avg_protein_g"`
	AvgFatG       int `json:"avg_fat_g"`
	AvgCarbsG     int `json:"avg_carbs_g"`
	DaysOverGoal  int `json:"days_over_goal"`
	DaysUnderGoal int `json:"days_under_goal"`
	AvgWaterMl    int `json:"avg_water_ml"`
}

type Accepted struct {
	PlanID string `json:"planId"`
	Status string `json:"status"`
}

type Status struct {
	Status string    `json:"status"`
	Plan   *WeekPlan `json:"plan,omitempty"`
	Error  string    `json:"error,omitempty"`
}

type WeekPlan struct {
	WeekStart string  `json:"week_start"`
	Targets   Targets `json:"targets"`
	Note      string  `json:"note,omitempty"`
	Review    *Review `json:"review,omitempty"`
	Days      []Day   `json:"days"`
	Rules     []Rule  `json:"rules,omitempty"`
}

type Targets struct {
	KcalMin    int `json:"kcal_min"`
	KcalMax    int `json:"kcal_max"`
	ProteinMin int `json:"protein_min"`
	ProteinMax int `json:"protein_max"`
	FatMin     int `json:"fat_min"`
	FatMax     int `json:"fat_max"`
	CarbsMin   int `json:"carbs_min"`
	CarbsMax   int `json:"carbs_max"`
}

type Review struct {
	Summary string   `json:"summary"`
	Issues  []string `json:"issues"`
}

type Day struct {
	Date          string `json:"date"`
	Meals         []Meal `json:"meals"`
	TotalKcal     int    `json:"total_kcal"`
	TotalProteinG int    `json:"total_protein_g"`
}

type Meal struct {
	Title     string   `json:"title"`
	Items     []string `json:"items"`
	Kcal      int      `json:"kcal"`
	Condition string   `json:"condition,omitempty"`
}

type Rule struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Status values.
const (
	StatusPending = "pending"
	StatusReady   = "ready"
	StatusFailed  = "failed"
)
