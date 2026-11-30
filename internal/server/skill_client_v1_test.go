package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// newV1SkillClientEnv is the downloaded skill of a new user on a server without the request limit
func newV1SkillClientEnv(t *testing.T, email string) (*skillClientEnv, *smokeClient, apiUser) {
	t.Helper()
	client, _, user := newV1Environment(t, email)
	env := newSkillClientEnv(t, client)
	env.takeRequests()
	return env, client, user
}

// ok runs the client, expects success and returns its output
func (e *skillClientEnv) ok(args ...string) string {
	e.t.Helper()
	stdout, stderr, code := e.run(args...)
	if code != 0 {
		e.t.Fatalf("%v: exit code %d; stdout: %s; stderr: %s", args, code, stdout, stderr)
	}
	return stdout
}

// sent expects that the client sent exactly this one request since the last check and returns its body
func (e *skillClientEnv) sent(method, uri string) string {
	e.t.Helper()
	requests := e.takeRequests()
	if len(requests) != 1 || requests[0].method != method || requests[0].uri != uri {
		e.t.Fatalf("requests = %+v, want exactly one %s %s", requests, method, uri)
	}
	return requests[0].body
}

// sentJSON is sent for a request with a JSON body, which must be exactly want
func (e *skillClientEnv) sentJSON(method, uri string, want map[string]any) {
	e.t.Helper()
	body := e.sent(method, uri)
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil || !maps.Equal(got, want) {
		e.t.Errorf("%s %s sent %s, want exactly %v", method, uri, body, want)
	}
}

// rejectedLocally expects that the client fails with every part in its message and without a request
func (e *skillClientEnv) rejectedLocally(args []string, wantParts ...string) {
	e.t.Helper()
	stdout, stderr, code := e.run(args...)
	if code == 0 {
		e.t.Errorf("%v: exit code 0, want a failure; stdout: %s", args, stdout)
	}
	for _, part := range wantParts {
		if !strings.Contains(stderr, part) {
			e.t.Errorf("%v: stderr %q does not contain %q", args, stderr, part)
		}
	}
	e.expectNoRequests(strings.Join(args, " "))
}

// rejectedByServer expects exit code 1, the status on stderr and the server's message on stdout, after one request
func (e *skillClientEnv) rejectedByServer(args []string, status int, message string) {
	e.t.Helper()
	stdout, stderr, code := e.run(args...)
	if code != 1 || !strings.Contains(stderr, fmt.Sprintf("HTTP %d", status)) || !strings.Contains(stdout, message) {
		e.t.Errorf("%v: exit code %d, stdout %q, stderr %q; want 1, HTTP %d and %q", args, code, stdout, stderr, status, message)
	}
	if strings.Contains(stderr, "does not support") {
		e.t.Errorf("%v: a rejection of a current server is reported as an older server: %q", args, stderr)
	}
	if requests := e.takeRequests(); len(requests) != 1 {
		e.t.Errorf("%v: requests = %+v, want one", args, requests)
	}
}

func TestSkillClientWeights(t *testing.T) {
	env, client, user := newV1SkillClientEnv(t, "skill-weights@example.com")
	user.key(client)

	t.Run("empty history", func(t *testing.T) {
		if stdout := env.ok("weights", "--all"); strings.TrimSpace(stdout) != "[]" {
			t.Errorf("weights of an empty history = %q, want []", stdout)
		}
		env.sent(http.MethodGet, "/api/v1/weight")
	})

	var addedID int
	t.Run("add with a date", func(t *testing.T) {
		stdout := env.ok("add-weight", "--weight", "78.4", "--date", "2026-01-25")
		env.sentJSON(http.MethodPost, "/api/v1/weight", map[string]any{"weight": 78.4, "recorded_at": "2026-01-25"})

		var created v1Weight
		if err := json.Unmarshal([]byte(stdout), &created); err != nil || created.ID == 0 || created.Weight != 78.4 {
			t.Fatalf("output = %s, want the created entry with its ID", stdout)
		}
		addedID = created.ID
		if stored := weights(t, client, "/api/v1/weight?from=2026-01-25&to=2026-01-25"); len(stored) != 1 || stored[0].ID != addedID {
			t.Errorf("entries of 2026-01-25 = %+v, want the added one", stored)
		}
	})

	// The day is always sent: the client refuses a weigh-in without it, so nothing is stored under the UTC day
	t.Run("add needs the day", func(t *testing.T) {
		before := len(weights(t, client, "/api/v1/weight"))
		env.rejectedLocally([]string{"add-weight", "--weight", "78"}, "usage", "--date")
		env.rejectedLocally([]string{"add-weight", "--date", "2026-01-25"}, "usage", "--weight")
		env.rejectedLocally([]string{"add-weight"}, "usage")
		if after := len(weights(t, client, "/api/v1/weight")); after != before {
			t.Errorf("entries = %d, want %d: a refused weigh-in was stored", after, before)
		}
	})

	// A weigh-in of today: stored on the day that was passed, without a time of day
	today := time.Now().UTC()
	var todayID int
	t.Run("add for today", func(t *testing.T) {
		day := today.Format("2006-01-02")
		stdout := env.ok("add-weight", "--weight", "78", "--date", day)
		env.sentJSON(http.MethodPost, "/api/v1/weight", map[string]any{"weight": 78.0, "recorded_at": day})
		var created v1Weight
		if err := json.Unmarshal([]byte(stdout), &created); err != nil || created.ID == 0 {
			t.Fatalf("output = %s", stdout)
		}
		todayID = created.ID
		stored := weights(t, client, "/api/v1/weight?from="+day+"&to="+day)
		if len(stored) != 1 || stored[0].ID != todayID || stored[0].RecordedAt.Format(time.RFC3339) != day+"T00:00:00Z" {
			t.Errorf("entries of %s = %+v, want the added one at the start of that day", day, stored)
		}
	})

	for _, entry := range janWeighIns {
		client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight",
			map[string]any{"weight": entry.weight, "recorded_at": entry.date}, nil)
	}

	t.Run("list", func(t *testing.T) {
		// The default is the last 30 days in UTC dates
		defaultRange := func() string {
			now := time.Now().UTC()
			return fmt.Sprintf("/api/v1/weight?from=%s&to=%s", now.AddDate(0, 0, -30).Format("2006-01-02"), now.Format("2006-01-02"))
		}
		stdout := env.ok("weights")
		env.sent(http.MethodGet, defaultRange())
		// Also on a machine far from UTC: at any time of the day one of these two zones has another local date
		for _, zone := range []string{"FAR-14", "FAR+12"} {
			want := defaultRange()
			if _, stderr, code := env.runIn(env.dir, map[string]string{"TZ": zone}, "weights"); code != 0 {
				t.Fatalf("weights with TZ=%s: exit code %d; stderr: %s", zone, code, stderr)
			}
			if requests := env.takeRequests(); len(requests) != 1 || (requests[0].uri != want && requests[0].uri != defaultRange()) {
				t.Errorf("weights with TZ=%s: requests = %+v, want one GET %s (UTC dates)", zone, requests, want)
			}
		}
		var recent []v1Weight
		if err := json.Unmarshal([]byte(stdout), &recent); err != nil || len(recent) != 1 || recent[0].ID != todayID || recent[0].Weight != 78 {
			t.Errorf("weights = %s, want today's entry %d with its id", stdout, todayID)
		}

		stdout = env.ok("weights", "--from", "2026-01-01", "--to", "2026-01-31")
		env.sent(http.MethodGet, "/api/v1/weight?from=2026-01-01&to=2026-01-31")
		var january []v1Weight
		if err := json.Unmarshal([]byte(stdout), &january); err != nil ||
			!slices.Equal(weightValues(january), []float64{82, 80.5, 79, 78.4}) || january[3].ID != addedID {
			t.Errorf("weights of january = %s, want the four entries, oldest first, with their ids", stdout)
		}
		if !strings.Contains(stdout, `"id": `) || !strings.Contains(stdout, `"recorded_at": "2026-01-25`) {
			t.Errorf("weights output = %s, want id and recorded_at", stdout)
		}

		// One date alone: the other one is filled in, 30 days before --to or today
		env.ok("weights", "--to", "2026-01-31")
		env.sent(http.MethodGet, "/api/v1/weight?from=2026-01-01&to=2026-01-31")
		env.ok("weights", "--from", "2026-01-12")
		env.sent(http.MethodGet, "/api/v1/weight?from=2026-01-12&to="+today.Format("2006-01-02"))

		stdout = env.ok("weights", "--all")
		env.sent(http.MethodGet, "/api/v1/weight")
		var all []v1Weight
		if err := json.Unmarshal([]byte(stdout), &all); err != nil || len(all) != 5 {
			t.Errorf("weights --all = %s, want all 5 entries", stdout)
		}

		env.rejectedLocally([]string{"weights", "--all", "--from", "2026-01-01"}, "--all")
	})

	t.Run("edit needs both values", func(t *testing.T) {
		id := fmt.Sprint(addedID)
		stdout := env.ok("edit-weight", id, "--weight", "80.1", "--date", "2026-01-26")
		env.sentJSON(http.MethodPut, "/api/v1/weight/"+id, map[string]any{"weight": 80.1, "recorded_at": "2026-01-26"})
		var updated v1Weight
		if err := json.Unmarshal([]byte(stdout), &updated); err != nil || updated.ID != addedID || updated.Weight != 80.1 {
			t.Errorf("output = %s, want the updated entry", stdout)
		}
		if stored := weights(t, client, "/api/v1/weight?from=2026-01-26&to=2026-01-26"); len(stored) != 1 || stored[0].Weight != 80.1 {
			t.Errorf("entries of 2026-01-26 = %+v, want the updated one", stored)
		}

		env.rejectedLocally([]string{"edit-weight", id, "--weight", "80.1"}, "usage", "--date")
		env.rejectedLocally([]string{"edit-weight", id, "--date", "2026-01-26"}, "usage", "--weight")
		env.rejectedLocally([]string{"edit-weight", "--weight", "80.1", "--date", "2026-01-26"}, "usage")
		env.rejectedLocally([]string{"edit-weight", "abc", "--weight", "80.1", "--date", "2026-01-26"}, "usage")
		if stored := weights(t, client, "/api/v1/weight?from=2026-01-26&to=2026-01-26"); len(stored) != 1 || stored[0].Weight != 80.1 {
			t.Errorf("entries of 2026-01-26 = %+v, want them unchanged", stored)
		}
	})

	t.Run("server rejections", func(t *testing.T) {
		before := len(weights(t, client, "/api/v1/weight"))
		env.rejectedByServer([]string{"add-weight", "--weight", "0.5", "--date", "2026-01-27"}, http.StatusBadRequest, "'min' tag")
		env.rejectedByServer([]string{"add-weight", "--weight", "500.1", "--date", "2026-01-27"}, http.StatusBadRequest, "'max' tag")
		env.rejectedByServer([]string{"edit-weight", fmt.Sprint(addedID), "--weight", "0.5", "--date", "2026-01-26"},
			http.StatusBadRequest, "'min' tag")
		env.rejectedLocally([]string{"add-weight", "--weight", "много", "--date", "2026-01-27"}, "usage")
		if after := len(weights(t, client, "/api/v1/weight")); after != before {
			t.Errorf("entries = %d, want %d: a rejected weigh-in was stored", after, before)
		}
	})

	t.Run("a missing weigh-in is not an older server", func(t *testing.T) {
		env.rejectedByServer([]string{"edit-weight", "999999", "--weight", "80", "--date", "2026-01-26"},
			http.StatusNotFound, "Weight entry not found")
		env.rejectedByServer([]string{"delete-weight", "999999"}, http.StatusNotFound, "Weight entry not found")
	})

	t.Run("delete", func(t *testing.T) {
		id := fmt.Sprint(addedID)
		if stdout := env.ok("delete-weight", id); stdout != "Weight entry "+id+" deleted\n" {
			t.Errorf("output = %q", stdout)
		}
		if body := env.sent(http.MethodDelete, "/api/v1/weight/"+id); body != "" {
			t.Errorf("delete sent a body: %s", body)
		}
		if stored := weights(t, client, "/api/v1/weight?from=2026-01-26&to=2026-01-26"); len(stored) != 0 {
			t.Errorf("entries of 2026-01-26 = %+v, want none", stored)
		}
		env.rejectedLocally([]string{"delete-weight"}, "usage")
	})
}

func TestSkillClientGoal(t *testing.T) {
	env, client, user := newV1SkillClientEnv(t, "skill-goal@example.com")
	seedThroughWebsite(t, client, user, "skill-goal@example.com")
	user.key(client)
	const uri = "/api/v1/profile/goal"

	t.Run("no goal", func(t *testing.T) {
		if stdout := env.ok("goal"); stdout != "null\n" {
			t.Errorf("goal without a goal = %q, want null", stdout)
		}
		if body := env.sent(http.MethodGet, uri); body != "" {
			t.Errorf("goal sent a body: %s", body)
		}
	})

	t.Run("the deadline is always decided", func(t *testing.T) {
		for _, args := range [][]string{
			{"set-goal", "--target-weight", "70"},
			{"set-goal", "--target-weight", "70", "--target-date", "2099-12-31", "--no-target-date"},
			{"set-goal", "--target-date", "2099-12-31"},
			{"set-goal", "--no-target-date"},
			{"set-goal", "--target-weight", "семьдесят", "--no-target-date"},
		} {
			env.rejectedLocally(args, "usage")
		}
		if stdout := env.ok("goal"); stdout != "null\n" {
			t.Errorf("goal after the rejected commands = %q, want null", stdout)
		}
		env.takeRequests()
	})

	t.Run("set and change", func(t *testing.T) {
		stdout := env.ok("set-goal", "--target-weight", "70", "--target-date", "2099-12-31")
		env.sentJSON(http.MethodPut, uri, map[string]any{"target_weight": 70.0, "target_date": "2099-12-31"})
		var goal map[string]any
		if err := json.Unmarshal([]byte(stdout), &goal); err != nil || goal["target_weight"] != 70.0 ||
			!strings.HasPrefix(fmt.Sprint(goal["target_date"]), "2099-12-31") || goal["current_weight"] != 79.0 {
			t.Errorf("output = %s, want the progress of the new goal", stdout)
		}

		// The progress is printed as the server sent it
		stdout = env.ok("goal")
		env.sent(http.MethodGet, uri)
		var progress map[string]any
		if err := json.Unmarshal([]byte(stdout), &progress); err != nil || !maps.EqualFunc(progress, goal,
			func(a, b any) bool { return fmt.Sprint(a) == fmt.Sprint(b) }) {
			t.Errorf("goal = %s, want the progress answered by set-goal %v", stdout, goal)
		}

		stdout = env.ok("set-goal", "--target-weight", "70", "--no-target-date")
		env.sentJSON(http.MethodPut, uri, map[string]any{"target_weight": 70.0})
		goal = nil
		if err := json.Unmarshal([]byte(stdout), &goal); err != nil || goal["target_weight"] != 70.0 {
			t.Fatalf("output = %s", stdout)
		}
		if _, has := goal["target_date"]; has {
			t.Errorf("output = %s, want no deadline after --no-target-date", stdout)
		}

		stdout = env.ok("set-goal", "--target-weight", "71", "--target-date", "2099-12-31", "--start-date", "2026-01-17")
		env.sentJSON(http.MethodPut, uri,
			map[string]any{"target_weight": 71.0, "target_date": "2099-12-31", "start_date": "2026-01-17"})
		if !strings.Contains(stdout, `"start_date": "2026-01-17"`) || !strings.Contains(stdout, `"initial_weight_at_goal": 80.5`) {
			t.Errorf("output = %s, want the moved start", stdout)
		}
	})

	t.Run("server rejections", func(t *testing.T) {
		before := env.ok("goal")
		env.takeRequests()
		env.rejectedByServer([]string{"set-goal", "--target-weight", "10", "--no-target-date"}, http.StatusBadRequest, "'min' tag")
		env.rejectedByServer([]string{"set-goal", "--target-weight", "70", "--target-date", "2020-01-01"},
			http.StatusBadRequest, "Target date must be in the future")
		env.rejectedByServer([]string{"set-goal", "--target-weight", "70", "--no-target-date", "--start-date", "2099-01-01"},
			http.StatusBadRequest, "Start date must not be in the future")
		if after := env.ok("goal"); after != before {
			t.Errorf("goal after the rejections = %s, want it unchanged: %s", after, before)
		}
		env.takeRequests()
	})

	t.Run("clear", func(t *testing.T) {
		if stdout := env.ok("clear-goal"); stdout != "Weight goal cleared\n" {
			t.Errorf("output = %q", stdout)
		}
		if body := env.sent(http.MethodDelete, uri); body != "" {
			t.Errorf("clear-goal sent a body: %s", body)
		}
		if stdout := env.ok("goal"); stdout != "null\n" {
			t.Errorf("goal after clear-goal = %q, want null", stdout)
		}
		env.takeRequests()
	})

	t.Run("no weigh-in", func(t *testing.T) {
		for _, entry := range weights(t, client, "/api/v1/weight") {
			client.expect(http.StatusNoContent, http.MethodDelete, fmt.Sprintf("/api/v1/weight/%d", entry.ID), nil, nil)
		}
		env.takeRequests()
		env.rejectedByServer([]string{"set-goal", "--target-weight", "70", "--no-target-date"},
			http.StatusBadRequest, "No weight data available")
	})
}

func TestSkillClientProfileMetricsAndReport(t *testing.T) {
	const email = "skill-profile@example.com"
	env, client, user := newV1SkillClientEnv(t, email)
	seedThroughWebsite(t, client, user, email)
	user.key(client)

	t.Run("profile is read-only", func(t *testing.T) {
		stdout := env.ok("profile")
		if body := env.sent(http.MethodGet, "/api/v1/profile"); body != "" {
			t.Errorf("profile sent a body: %s", body)
		}
		var printed, web map[string]any
		user.session(client)
		client.expect(http.StatusOK, http.MethodGet, "/api/profile", nil, &web)
		user.key(client)
		env.takeRequests()
		if err := json.Unmarshal([]byte(stdout), &printed); err != nil || !maps.Equal(printed, web) || printed["email"] != email ||
			printed["height"] != 180.0 {
			t.Errorf("profile = %s, want the profile of the website %v", stdout, web)
		}

		// There is no command that changes it
		for _, args := range [][]string{
			{"set-profile", "--height", "181"},
			{"edit-profile", "--height", "181"},
			{"profile", "--height", "181"},
		} {
			env.rejectedLocally(args, "usage")
		}
		if after := env.ok("profile"); after != stdout {
			t.Errorf("profile after the rejected commands = %s, want it unchanged", after)
		}
		env.takeRequests()
	})

	t.Run("metrics", func(t *testing.T) {
		stdout := env.ok("metrics")
		env.sent(http.MethodGet, "/api/v1/metrics")
		var metrics map[string]any
		if err := json.Unmarshal([]byte(stdout), &metrics); err != nil || metrics["bmi"] != 24.4 || metrics["bmi_category"] != "normal" ||
			metrics["health_status"] != "healthy_weight" || metrics["bmr"] == nil || metrics["tdee"] == nil {
			t.Errorf("metrics = %s", stdout)
		}
	})

	t.Run("report", func(t *testing.T) {
		// Enough days to make an accidentally sorted answer of the server practically impossible
		var wantDays []string
		for day := 1; day <= 9; day++ {
			date := fmt.Sprintf("2026-03-%02d", day)
			wantDays = append(wantDays, date)
			client.expect(http.StatusCreated, http.MethodPost, "/api/v1/weight",
				map[string]any{"weight": 80 - float64(day)/10, "recorded_at": date}, nil)
			client.expect(http.StatusCreated, http.MethodPost, "/api/v1/food", map[string]any{"meal_datetime": date + "T12:00:00Z",
				"items": []any{map[string]any{"new_ingredient": map[string]any{"name": "Dish", "kcal_per_100g": 100},
					"weight": 100 * day, "one_off": true}}}, nil)
		}
		env.takeRequests()

		for range 3 {
			stdout := env.ok("report", "--from", "2026-03-01", "--to", "2026-03-31")
			env.sent(http.MethodGet, "/api/v1/reports/data?from=2026-03-01&to=2026-03-31")
			if keys := objectKeys(t, []byte(stdout)); !slices.Equal(keys, []string{"weight_history", "calorie_history"}) {
				t.Errorf("report keys = %q", keys)
			}
			var data reportData
			if err := json.Unmarshal([]byte(stdout), &data); err != nil {
				t.Fatalf("report output is not JSON: %s", stdout)
			}
			var weightDays, calorieDays []string
			for _, row := range data.WeightHistory {
				weightDays = append(weightDays, row.Date)
			}
			for _, row := range data.CalorieHistory {
				calorieDays = append(calorieDays, row.Date)
			}
			if !slices.Equal(weightDays, wantDays) || !slices.Equal(calorieDays, wantDays) {
				t.Fatalf("report days = %v and %v, want both in ascending order %v", weightDays, calorieDays, wantDays)
			}
			if data.WeightHistory[8].Weight != 79.1 || data.CalorieHistory[8].Calories != 900 {
				t.Errorf("report of 2026-03-09 = %v kg, %d kcal; want 79.1 and 900", data.WeightHistory[8].Weight, data.CalorieHistory[8].Calories)
			}
		}

		// Without dates the server takes the last 30 days: nothing is sent
		stdout := env.ok("report")
		env.sent(http.MethodGet, "/api/v1/reports/data")
		if strings.Join(strings.Fields(stdout), "") != `{"weight_history":[],"calorie_history":[]}` {
			t.Errorf("report of the last 30 days = %s, want two empty lists", stdout)
		}

		// One date alone would be ignored by the server
		env.rejectedLocally([]string{"report", "--from", "2026-03-01"}, "--from", "--to")
		env.rejectedLocally([]string{"report", "--to", "2026-03-31"}, "--from", "--to")
	})
}

// Every date option is checked before anything is sent
func TestSkillClientDateOptions(t *testing.T) {
	env, _, _ := newV1SkillClientEnv(t, "skill-dates@example.com")

	for option, command := range map[string][]string{
		"weights --from":         {"weights", "--to", "2026-01-31", "--from"},
		"weights --to":           {"weights", "--from", "2026-01-01", "--to"},
		"add-weight --date":      {"add-weight", "--weight", "80", "--date"},
		"edit-weight --date":     {"edit-weight", "1", "--weight", "80", "--date"},
		"set-goal --target-date": {"set-goal", "--target-weight", "70", "--target-date"},
		"set-goal --start-date":  {"set-goal", "--target-weight", "70", "--no-target-date", "--start-date"},
		"report --from":          {"report", "--to", "2026-01-31", "--from"},
		"report --to":            {"report", "--from", "2026-01-01", "--to"},
	} {
		name := strings.Fields(option)[1]
		for _, value := range []string{"25.01.2026", "2026-13-01", "2026-1-5", "2026-02-30", "tomorrow", ""} {
			args := append(slices.Clone(command), value)
			_, stderr, code := env.run(args...)
			if code != 1 || !strings.Contains(stderr, "Invalid "+name+" ") || !strings.Contains(stderr, "YYYY-MM-DD") {
				t.Errorf("%s %q: exit code %d, stderr %q; want 1 and a message naming %s and YYYY-MM-DD", option, value, code, stderr, name)
			}
		}
	}
	env.expectNoRequests("invalid dates")

	// The check of totals --day keeps its own hint
	if _, stderr, code := env.run("totals", "--day", "2026-13-01"); code != 1 ||
		!strings.Contains(stderr, "Invalid --day '2026-13-01': expected a date as YYYY-MM-DD, e.g. the 'day' of the add or edit response") {
		t.Errorf("totals --day: exit code %d, stderr %q", code, stderr)
	}
	env.expectNoRequests("totals with an invalid day")
}

// A lost answer may hide a stored weigh-in: the network error tells where to look before sending it again
func TestSkillClientNetworkErrorHint(t *testing.T) {
	env, client, user := newV1SkillClientEnv(t, "skill-network@example.com")
	user.key(client)

	// Nothing listens on port 1
	unreachable := map[string]string{"KKAL_BASE_URL": "http://127.0.0.1:1"}
	for _, args := range [][]string{
		{"add-weight", "--weight", "80", "--date", "2026-01-15"},
		{"add", "--json", `{"items": []}`},
		{"weights"},
	} {
		stdout, stderr, code := env.runIn(env.dir, unreachable, args...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, "NETWORK ERROR") {
			t.Errorf("%v: exit code %d, stdout %q, stderr %q; want 1 and NETWORK ERROR", args, code, stdout, stderr)
		}
		for _, hint := range []string{
			"For 'add', run 'entries' to see whether the meal was stored before retrying.",
			"For 'add-weight', run 'weights' to see whether the weigh-in was stored before retrying.",
		} {
			if !strings.Contains(stderr, hint) {
				t.Errorf("%v: stderr %q does not contain %q", args, stderr, hint)
			}
		}
	}
	env.expectNoRequests("unreachable server")
	if stored := weights(t, client, "/api/v1/weight"); len(stored) != 0 {
		t.Errorf("history = %+v, want it empty", stored)
	}
}

// A server without the new routes answers 404 or 405: every new command says so instead of showing a bare status
func TestSkillClientNewCommandsOnAnOlderServer(t *testing.T) {
	env, _, _ := newV1SkillClientEnv(t, "skill-older@example.com")
	defer env.answerAs("", "", 0, "")

	for _, command := range []struct {
		method, path string
		args         []string
	}{
		{http.MethodGet, "/api/v1/weight", []string{"weights"}},
		{http.MethodGet, "/api/v1/weight", []string{"weights", "--all"}},
		{http.MethodPost, "/api/v1/weight", []string{"add-weight", "--weight", "80", "--date", "2026-01-15"}},
		{http.MethodPut, "/api/v1/weight/5", []string{"edit-weight", "5", "--weight", "80", "--date", "2026-01-15"}},
		{http.MethodDelete, "/api/v1/weight/5", []string{"delete-weight", "5"}},
		{http.MethodGet, "/api/v1/profile/goal", []string{"goal"}},
		{http.MethodPut, "/api/v1/profile/goal", []string{"set-goal", "--target-weight", "70", "--no-target-date"}},
		{http.MethodDelete, "/api/v1/profile/goal", []string{"clear-goal"}},
		{http.MethodGet, "/api/v1/profile", []string{"profile"}},
		{http.MethodGet, "/api/v1/metrics", []string{"metrics"}},
		{http.MethodGet, "/api/v1/reports/data", []string{"report"}},
	} {
		for status, message := range map[int]string{
			// What the server answered on these paths before the routes existed (checked on v5.18.0)
			http.StatusNotFound:         "Not Found",
			http.StatusMethodNotAllowed: "Method Not Allowed",
		} {
			env.answerAs(command.method, command.path, status, message)
			stdout, stderr, code := env.run(command.args...)
			want := fmt.Sprintf("HTTP %d: the server probably does not support %s yet (an older server version). Nothing was changed.",
				status, command.args[0])
			if code != 1 || strings.TrimSpace(stderr) != want || stdout != "" {
				t.Errorf("%v on a server answering %d: exit code %d, stdout %q, stderr %q; want 1 and %q",
					command.args, status, code, stdout, stderr, want)
			}
			if requests := env.takeRequests(); len(requests) != 1 || requests[0].method != command.method {
				t.Errorf("%v: requests = %+v, want one %s", command.args, requests, command.method)
			}
		}
	}
}

// The client has no code path that changes the profile
func TestSkillClientNeverChangesTheProfile(t *testing.T) {
	template, err := os.ReadFile(filepath.Join("..", "..", "skills", "kkal-tracker-food-log", "scripts", "kkal_client.py"))
	if err != nil {
		t.Fatal(err)
	}

	// The profile path is written once in the client, as a literal, in the GET of the profile command
	var profileLines []string
	for line := range strings.SplitSeq(string(template), "\n") {
		if strings.Contains(line, `"/profile"`) {
			profileLines = append(profileLines, strings.TrimSpace(line))
		}
	}
	if want := []string{`status, payload = request("GET", "/profile")`}; !slices.Equal(profileLines, want) {
		t.Errorf("lines of the client with the profile path = %q, want exactly %q", profileLines, want)
	}
	if regexp.MustCompile(`set-profile|edit-profile|cmd_set_profile`).Match(template) {
		t.Error("the client has a command that changes the profile")
	}
}

// The scenario of the acceptance criteria, with the website looking at the same data at every step
func TestSkillClientWeightGoalScenario(t *testing.T) {
	const email = "skill-scenario@example.com"
	env, client, user := newV1SkillClientEnv(t, email)
	user.session(client)
	client.expect(http.StatusOK, http.MethodPut, "/api/profile", completeProfile(email), nil)
	profileBefore := client.expect(http.StatusOK, http.MethodGet, "/api/profile", nil, nil).Body.String()

	webGoal := func() map[string]any {
		t.Helper()
		var goal map[string]any
		client.expect(http.StatusOK, http.MethodGet, "/api/profile/goal", nil, &goal)
		return goal
	}

	var added v1Weight
	if err := json.Unmarshal([]byte(env.ok("add-weight", "--weight", "82", "--date", "2026-03-02")), &added); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(env.ok("weights", "--from", "2026-03-01", "--to", "2026-03-31"), fmt.Sprintf(`"id": %d`, added.ID)) {
		t.Errorf("weights does not show the added entry %d", added.ID)
	}
	if web := weights(t, client, "/api/weight"); len(web) != 1 || web[0].ID != added.ID || web[0].Weight != 82 {
		t.Errorf("website history = %+v, want the entry added by the skill", web)
	}

	env.ok("set-goal", "--target-weight", "75", "--no-target-date")
	if goal := webGoal(); goal["target_weight"] != 75.0 || goal["current_weight"] != 82.0 {
		t.Errorf("website goal = %v, want the goal set by the skill", goal)
	}

	env.ok("edit-weight", fmt.Sprint(added.ID), "--weight", "81", "--date", "2026-03-02")
	if !strings.Contains(env.ok("goal"), `"current_weight": 81`) || webGoal()["current_weight"] != 81.0 {
		t.Errorf("the goal does not follow the corrected weigh-in")
	}
	if metrics := env.ok("metrics"); !strings.Contains(metrics, `"bmi": 25`) {
		t.Errorf("metrics = %s, want the bmi of 81 kg at 180 cm", metrics)
	}
	if report := env.ok("report", "--from", "2026-03-01", "--to", "2026-03-31"); !strings.Contains(report, `"date": "2026-03-02"`) {
		t.Errorf("report = %s, want the day of the weigh-in", report)
	}

	env.ok("delete-weight", fmt.Sprint(added.ID))
	if web := weights(t, client, "/api/weight"); len(web) != 0 {
		t.Errorf("website history = %+v, want it empty after delete-weight", web)
	}
	env.ok("clear-goal")
	if goal := webGoal(); goal != nil {
		t.Errorf("website goal = %v, want none after clear-goal", goal)
	}

	// The profile printed by the skill is the one of the website, and nothing of the scenario changed it
	var printed, web map[string]any
	if err := json.Unmarshal([]byte(env.ok("profile")), &printed); err != nil {
		t.Fatal(err)
	}
	profileAfter := client.expect(http.StatusOK, http.MethodGet, "/api/profile", nil, &web).Body.String()
	if !maps.Equal(printed, web) || profileAfter != profileBefore {
		t.Errorf("profile = %v, website %s, before the scenario %s", printed, profileAfter, profileBefore)
	}
	for _, request := range env.takeRequests() {
		if request.method != http.MethodGet && strings.HasPrefix(request.uri, "/api/v1/profile") && request.uri != "/api/v1/profile/goal" {
			t.Errorf("the client sent %s %s", request.method, request.uri)
		}
	}
}
