# API Endpoints

All routes are under `/api`.

- `GET /api/languages` - supported languages (public, no auth)
- `/api/auth/*` - authentication (rate limited: 5 req/sec per IP)
  - `POST /api/auth/login` - login
  - `POST /api/auth/register` - registration (additionally: 3 attempts, then 1 per 20 min per IP)
  - `GET /api/auth/activate/:token` - activate the account from the email link
  - `GET /api/auth/me` - current user (requires auth)
- `/api/calories/*` - calorie entry CRUD (GET, POST, PUT /:id, DELETE /:id). An entry takes its nutrients per 100 g
  from the request: `fats?`, `carbs?`, `proteins?`, `fiber?` (dietary fibre). `PUT` replaces all values (a nutrient
  that is not sent is cleared). `fiber` is checked 0–100 on `POST` and `PUT` (out of range → 400, nothing stored);
  not sent = unknown, `0` is a value; responses omit `fiber` when it is unknown. The macros are not range-checked.
  `POST` for a food name that is not in the ingredient list creates the ingredient with the sent nutrients and fibre
- `/api/ingredients/*` - ingredient management (GET, GET /:id, POST, PUT /:id, DELETE /:id); `PUT` replaces all
  values (nutrients that are not sent are cleared, `fiber` too). Body: `{name, kcalPer100g, fats?, carbs?, proteins?,
  fiber?}`; `fiber` is dietary fibre in grams per 100 g, checked 0–100 on `POST` and `PUT` (out of range → 400,
  nothing stored; the macros only must not be negative), not sent = unknown, `0` is a value; responses omit `fiber`
  when it is unknown. `POST` and `PUT /:id` return 409
  `{message, existing_ingredient}` (`existing_ingredient` in the shape of `GET /:id`) when the user already has another
  ingredient with the same name, ignoring case, spacing, invisible characters and `ё`/`е`
- `/api/weight/*` - weight history (GET, POST, PUT /:id, DELETE /:id). `PUT /:id` and `DELETE /:id` answer 404
  `{"message": "Weight entry not found"}` for an entry that does not exist or belongs to another user. `PUT /:id`
  without `recorded_at` stores the entry at the current time and answers 200 with that time. Shapes and messages: the
  same routes under `/api/v1/weight` below
- `/api/profile` - user profile (GET, PUT)
- `/api/profile/goal` - weight goal (GET progress, PUT set, DELETE clear)
- `/api/metrics` - health metrics (GET)
- `/api/reports/data` - aggregated report data (GET, `from`/`to` query params)
- `/api/preferences/:key` - per-user UI preferences (JWT auth only: an `X-API-Key` gives 401). The only key is
  `reports`, any other → 404 `{"message": "Unknown preference"}`
  - `GET` - always 200 with the full object. Nothing saved → the defaults `{"date_from": null, "date_to": null,
    "show_weight": true, "show_calories": true, "show_goal_projection": true, "period": "daily", "step_interval": 1}`.
    A stored value that cannot be read gives the defaults; an invalid stored field gives that field's default (an
    invalid range resets both dates to `null`)
  - `PUT` - replaces the whole value (body: the same object as `GET`) and returns the stored object (200). Fields of
    `reports`:
    - `date_from`: `YYYY-MM-DD` from `1900-01-01` to `2100-12-31`, or `null`; `date_to`: the same, the literal
      `"today"` (the client's current day, resolved by the client), or `null`. Both `null` (no saved range: the client
      default) or both set; `date_from` after `date_to` is accepted. A missing date counts as `null`
    - `show_weight`, `show_calories`, `show_goal_projection`: booleans, required
    - `period`: `daily` | `weekly` | `monthly` | `yearly`, required; `step_interval`: `1` | `5` | `10` | `15` (a JSON
      integer), required
    - unknown fields are ignored and not stored
  - Errors of `PUT`: 400 `{"message": "Invalid request body"}` for malformed JSON or a body that is not an object; 400
    with a message that starts with the field name for a missing or invalid field (`period must be one of daily,
    weekly, monthly, yearly`, `date_from and date_to must both be set or both be null`, ...), nothing is stored; 413
    for a body over 4 KB; 500 `Failed to load preferences` / `Failed to save preferences` on a database failure
- `/api/ai/*` - AI analysis (rate limited: 2 req/min)
  - `GET /api/ai/status` - AI service status
  - `POST /api/ai/analyze` - run an analysis
- `/api/export` - data export (POST, weight/food as Excel or email). The food sheet has one row per entry: date,
  time, food, weight, calories, kcal per 100 g and fats / carbs / proteins / fibre per 100 g (columns G–J, an empty
  cell for an unknown value)
- `/api/api-keys/*` - API key management (JWT auth)
  - `POST /api/api-keys` - create a key (returns the full key once)
  - `GET /api/api-keys` - list the user's keys (prefixes only)
  - `POST /api/api-keys/:id/revoke` - revoke a key
  - `DELETE /api/api-keys/:id` - delete a key
- `POST /api/skills/food-log/download` - the food logging agent skill as a ready-to-install zip (JWT auth, no request
  body). **Every call creates a new API key** of the user: name `Claude skill YYYY-MM-DD HH:MM UTC`, no expiry; earlier
  keys stay active. Rate limited per user: 5 downloads at once, then 1 per minute
  - 200: body is the zip; headers `Content-Type: application/zip`,
    `Content-Disposition: attachment; filename="<skill>.zip"`, `Cache-Control: no-store`. `<skill>` is
    `kkal-tracker-food-log`, or `kkal-tracker-food-log-dev` on a server with `ENVIRONMENT=development`
  - Zip: one folder `<skill>/` with exactly two files, both pointed at `APP_URL`: `SKILL.md` (mode 0644) and
    `scripts/kkal_client.py` (mode 0600), which holds the new key in place of the `API_KEY_HERE` placeholder
  - 401 `{"message": ...}` without or with an invalid JWT (no key is created); 429
    `{"message": "Too many requests, please try again later"}` over the limit; 500
    `{"message": "Failed to prepare the skill"}` on any internal failure (a key created for a failed download is deleted)
- `/api/v1/*` - external API (`X-API-Key` header, rate limited per IP: burst of 20, then 1 req/sec)
  - `fiber` (dietary fibre, grams per 100 g, 0–100) is carried next to `fats` / `carbs` / `proteins` on ingredients
    and food entries and follows the rules of the macros everywhere below. Unknown is not zero: a response omits the
    key when the value is unknown and has `"fiber": 0` for a known zero. Calories never depend on it, and the server
    totals only calories: fibre grams (`fiber × weight / 100`) are summed by the client
  - `GET /api/v1/data?type=weight|food|both&from=YYYY-MM-DD&to=YYYY-MM-DD` - food entries are `{id, food, calories,
    weight, kcal_per_100g, fats?, carbs?, proteins?, fiber?, meal_datetime}`, nutrients per 100 g
  - `GET /api/v1/ingredients` - all user ingredients with `times_used` and `last_used`: `{id, name, kcal_per_100g,
    fats?, carbs?, proteins?, fiber?, times_used, last_used?}`
  - `POST /api/v1/ingredients` - add an ingredient to the list without a diary entry: `{name, kcal_per_100g, fats?, carbs?,
    proteins?, fiber?}`. The same limits and name cleaning as `new_ingredient` of `POST /food` (`kcal_per_100g` required, 0–900;
    macros and `fiber` 0–100, `null` or not sent = unknown; name up to 200 characters after cleaning). 400 names the field
    (`name is required`, `kcal_per_100g is required`, `<field> must be between ...`). Returns 201 with the ingredient
    as a row of `GET /ingredients` (`{id, name, kcal_per_100g, fats?, carbs?, proteins?, fiber?, times_used, last_used?}`; the
    statistics are matched by name, so diary entries that already have exactly this name count); 409
    `{message, existing_ingredient}` (with `fiber` when the existing ingredient has it) when the user already has an
    ingredient with the same name (ignoring case, spacing, invisible characters and `ё`/`е`). No diary entry is created
  - `POST /api/v1/food` - store a meal: `{meal_datetime?, items: [{ingredient_id, weight, kcal_per_100g?, fats?, carbs?, proteins?, fiber?} | {new_ingredient: {name, kcal_per_100g, fats?, carbs?, proteins?, fiber?}, weight, one_off?}]}`.
    On an `ingredient_id` item, `kcal_per_100g` (0–900) and `fats`/`carbs`/`proteins`/`fiber` (grams per 100 g, 0–100)
    override the ingredient's values for this entry only; values that are not sent are copied from the ingredient
    (macros and fibre may be null, and stay null in the entry). The ingredient does not change. Out of range → 400
    `items[<i>]: <field> must be between 0 and 100 (grams per 100 g)`; any of these fields at the top level of a
    `new_ingredient` item → 400 `items[<i>]: <field> of a new food belongs inside new_ingredient`. The nutrients of
    `new_ingredient` (0–100, 400 `items[<i>]: new_ingredient.<field> must be between ...`) are stored on the entry and,
    unless `one_off`, on the new ingredient. The fields are checked in the order fats, carbs, proteins, fiber. A
    rejected item rejects the whole meal. Returns 201 `{entries, total_calories, day, day_total_calories?}`; each
    entry has its nutrients per 100 g (`fats?`, `carbs?`, `proteins?`, `fiber?`)
  - `PUT /api/v1/food/:id` - change a food entry: `{weight?, ingredient_id?, kcal_per_100g?, fats?, carbs?, proteins?, fiber?, meal_datetime?}`;
    fields that are not sent (or `null`) keep their values, calories are recalculated (macros and fibre do not affect
    them). `ingredient_id` first copies the name, calories, all three macros and the fibre from that ingredient
    (a value the ingredient does not have becomes unknown in the entry), then the overrides sent in the same request
    (`kcal_per_100g`, `fats`, `carbs`, `proteins`, `fiber`) are applied on top. A macro or the fibre cannot be reset
    to null, `0` means none. Same limits as `POST /food`; 400 with nothing changed on a violation or when nothing is
    sent (`nothing to change: send weight, ingredient_id, kcal_per_100g, fats, carbs, proteins, fiber or
    meal_datetime`).
    Returns `{entry, day, day_total_calories?}`; the ingredient does not change
  - `DELETE /api/v1/food/:id` - delete a food entry
  - `PUT /api/v1/ingredients/:id` - change an ingredient of the list: `{name?, kcal_per_100g?, fats?, carbs?, proteins?, fiber?}`;
    fields that are not sent (or `null`) keep their values, the sent ones are checked against the limits of `POST /food`
    (`kcal_per_100g` 0–900, macros and `fiber` 0–100, name up to 200 characters after cleaning). A macro or the fibre
    cannot be reset to null, `0` means none; a body with nothing to change → 400 `nothing to change: send name,
    kcal_per_100g, fats, carbs, proteins or fiber`. Returns `{ingredient}`;
    409 `{message, existing_ingredient}` when another ingredient of the user has the same name (ignoring case, spacing,
    invisible characters and `ё`/`е`), 404 for a missing or foreign ingredient. Diary entries do not change
  - `DELETE /api/v1/ingredients/:id` - delete an ingredient of the list (204); diary entries stay
  - **Mirrored web routes.** The ten routes below are the handlers of the web routes with the same sub-path
    (`/api/weight`, `/api/profile/goal`, `/api/profile`, `/api/metrics`, `/api/reports/data`), registered a second
    time for API keys: for the same user and request they answer with the same status and JSON as the web route.
    Field names are snake_case, weights are in kg. Their error wording is the one of the web routes and differs
    between the areas (`Invalid request body` on weight, `Invalid request` on the goal). A validation error is the
    validator's text, e.g. `{"message": "code=400, message=Key: 'CreateWeightRequest.Weight' Error:Field validation
    for 'Weight' failed on the 'min' tag"}`
  - `GET /api/v1/weight?from=YYYY-MM-DD&to=YYYY-MM-DD` - weigh-ins as `[{id, user_id, weight, recorded_at,
    created_at}]` (`user_id` is the caller's own; the two times are RFC 3339). Without both parameters: the whole
    history, newest first. With at least one: the range (a missing `from` is `1970-01-01`, a missing `to` is today),
    **oldest first**. The dates are not validated: a malformed value gives an empty result, not 400. An empty result
    is the JSON `null`, not `[]`. This is the route for working with weigh-ins: `GET /api/v1/data?type=weight`
    returns the same entries as `{weight, recorded_at}` without IDs and is kept unchanged for existing clients
  - `POST /api/v1/weight` - `{weight, recorded_at?}`: `weight` required, 1–500; `recorded_at` is `YYYY-MM-DD`, without
    it the entry is stored at the current time, with a time of day, and belongs to the UTC day of that moment. The
    website and the skill client (`add-weight`, where `--date` is required) always send the user's local day, so
    their entries are at the start of that day. Several entries on one day are allowed. Returns 201 with the entry;
    **`recorded_at` (and `created_at`) of this answer is always the current time**, also when a day was sent: the
    stored day is the one sent, read it with `GET`. 400: `Invalid request body` (malformed JSON), the validator's
    text, `Invalid date format. Expected YYYY-MM-DD`
  - `PUT /api/v1/weight/:id` - `{weight, recorded_at?}`, the same validation. **Replaces both values**: without
    `recorded_at` the entry moves to the current time. Returns 200 `{id, user_id, weight, recorded_at, created_at}`
    with the `recorded_at` that was written (`created_at` of this answer is a zero time, `0001-01-01T00:00:00Z`).
    400 as `POST`, and `Invalid weight entry ID` for a non-numeric ID; 404 `{"message": "Weight entry not found"}`
    for an entry that does not exist or belongs to another user
  - `DELETE /api/v1/weight/:id` - 204; 400 `Invalid weight entry ID`; 404 `Weight entry not found` as above
  - `GET /api/v1/profile/goal` - progress of the weight goal: `{target_weight, target_date?, goal_set_at, start_date,
    initial_weight_at_goal, current_weight, progress_percent, weight_to_go, weight_lost, days_remaining,
    daily_deficit_needed, estimated_completion, is_gaining, trend?}`. `target_date`, `goal_set_at` and
    `estimated_completion` are RFC 3339, `start_date` is `YYYY-MM-DD`. `target_date` and `trend`
    (`{start_weight, kg_per_day}`, from the weigh-ins since the start) are omitted when absent; `days_remaining` and
    `daily_deficit_needed` are set only with a target date and are `null` otherwise; `estimated_completion` (at 0.5 kg
    per week, counted from the time of the request) is set only without one. `weight_lost` is negative when the goal
    is to gain weight (`is_gaining`). **No goal → 200 with the body `null`.** A goal whose user has no weigh-in left
    → 400 `No weight data available`
  - `PUT /api/v1/profile/goal` - `{target_weight, target_date?, start_date?}`: `target_weight` required, 30–300; the
    dates are `YYYY-MM-DD`. Returns 200 with the progress. **`target_date` is replaced on every call**: a request
    without it removes the deadline. Without `start_date` an existing goal keeps its start day and initial weight
    and a new goal starts today; with it the start moves to that day and the initial weight is the weigh-in on or
    before it. 400: `Invalid request` (malformed JSON), the validator's text, `No weight data available. Please add
    a weight entry first.`, `Target date must be in the future`, `Start date must not be in the future`, `Invalid
    goal parameters` (a malformed date, a start on or after the target)
  - `DELETE /api/v1/profile/goal` - clear the goal: 204, also when no goal is set
  - `GET /api/v1/profile` - `{first_name, last_name, email, age, height, weight, gender, language, activity_level,
    target_weight?, target_date?, goal_set_at?, initial_weight_at_goal?}`: `height` in cm, `weight` is the latest
    weigh-in, values that are not filled in are `null`, the four goal fields exist only while a goal is set.
    **The profile is read-only with an API key**: `PUT /api/v1/profile` is not registered (404
    `{"message": "Not Found"}`); the profile is changed only with a session, `PUT /api/profile`
  - `GET /api/v1/metrics` - `{bmi?, bmi_category?, bmr?, tdee?, activity_level?, health_status?}`. `bmi_category`:
    `severely_underweight`, `underweight`, `normal`, `overweight`, `obese_class_1`, `obese_class_2`, `obese_class_3`.
    `health_status`: `incomplete_data`, `below_healthy_weight`, `healthy_weight`, `above_healthy_weight`,
    `significantly_above_healthy_weight`. The BMI needs the height and a weigh-in; `bmr` and `tdee` (kcal per day)
    also need the age and the gender. A value that cannot be calculated is omitted; without a BMI the answer is
    `{"health_status": "incomplete_data"}`
  - `GET /api/v1/reports/data?from=YYYY-MM-DD&to=YYYY-MM-DD` - `{weight_history: [{date, weight}], calorie_history:
    [{date, calories}]}`: the average weight and the calorie total per day, `date` as `YYYY-MM-DD`, one row per day
    with data, empty lists as `[]`. **The rows are in no particular order**: sort by `date`. The dates are not
    validated, and when either of them is missing both are replaced by the last 30 days. It does not collide with
    `GET /api/v1/data`, the older dump of single entries
  - 500 on these ten routes is a generic message (`Failed to get weight history`, `Failed to create weight entry`,
    `Failed to update weight entry`, `Failed to delete weight entry`, `Failed to get weight goal progress`,
    `Failed to set weight goal`, `Failed to clear weight goal`, `Failed to get user profile`, `Failed to get health
    metrics`, `an unexpected error occurred, please try again later`)
  - **Not available with an API key**, by decision: changing the profile, AI analysis (`/api/ai/*`), the Excel
    export (`/api/export`), auth (`/api/auth/*`), API key management (`/api/api-keys/*`), the skill download
    (`/api/skills/*`) and the UI preferences (`/api/preferences/*`). These paths do not exist under `/api/v1`
    (`/api/v1/ai/...`, `/api/v1/export`, `/api/v1/calories`, ... → 404 `{"message": "Not Found"}`), and the session
    routes answer 401 to a request with only an `X-API-Key`. API keys have no scopes: every key of a user can use
    every `/api/v1` route
