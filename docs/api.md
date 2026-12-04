# API Endpoints

All routes are under `/api`.

- `GET /api/languages` - supported languages (public, no auth)
- `/api/auth/*` - authentication (rate limited: 5 req/sec per IP, except refresh and logout, see there). Sessions:
  `docs/architecture.md` → "Sessions"
  - `POST /api/auth/login` - login. Body `{email, password}`. 200 `{"token": "<access JWT, 15 min>", "user": {"id",
    "email"}}` and the refresh cookie `kkal_refresh` (`HttpOnly; Secure; SameSite=Strict; Path=/api/auth`, `Max-Age`
    30 days; no `Secure` with `ENVIRONMENT=development`). The sessions of the refresh cookies sent with the login
    end; the user keeps the 50 most recently used sessions. 400 invalid body, 401 `Invalid credentials`, 403 not
    activated, 500: no cookie, no session
  - `POST /api/auth/refresh` - new access token for the refresh cookie (no body, no Bearer token; of several
    `kkal_refresh` cookies a current or previous token wins over a retired one, then the first cookie). 200 in the shape of the login answer,
    with a rotated cookie; the previous token gets 200 without `Set-Cookie` within 10 s of the last rotation, and
    after that 200 with a rotated cookie (the answer of the last refresh may have been lost). 401
    `{"message": "Invalid session"}` for every refusal (no or unknown cookie, expired session, inactive or deleted
    user, a retired token, i.e. two or more rotations old, which also ends the session) and the cookie is cleared;
    500 keeps the cookie; 403 when `Sec-Fetch-Site` is present and not `same-origin`. 429 `{"message": "Too many
    requests, please try again later"}` changes no cookie and no session: a valid session refreshes at most 10 times
    at once, then once per 6 s; refusals (401) with a refresh cookie are counted per IP, 20 at once, then 1 per
    second, and over that the IP gets 429 instead of 401 (a request without any refresh cookie is never counted:
    always 401). Not in the shared 5 req/s bucket
  - `POST /api/auth/logout` - ends the sessions of the refresh cookies (current, previous or retired token; no Bearer
    token needed) and clears the cookie: 204, also without a cookie or with an unknown one; 403 as for refresh. A
    logout with a refresh cookie that ends no session counts against the per-IP refusals of refresh (over the limit: 429, the cookie is
    cleared all the same). Not in the shared 5 req/s bucket. A database failure is a 500
    `{"message": "Internal server error"}`, and the cookie is cleared all the same (the session row may remain on the
    server until it expires). Login, refresh and logout answer with
    `Cache-Control: no-store`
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
  without `recorded_at` stores the entry at the current time. `POST` and `PUT /:id` answer with the entry as it is
  stored, the object `GET` returns for it. Shapes and messages: the same routes under `/api/v1/weight` below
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
    their entries are at the start of that day. Several entries on one day are allowed. Returns 201 with the entry
    as it is stored, `{id, user_id, weight, recorded_at, created_at}`, the same object `GET` returns for it:
    `recorded_at` is the day that was sent (`2026-01-25T00:00:00Z`) or, without one, the stored current time;
    `created_at` is the time of the insert in whole seconds. 400: `Invalid request body` (malformed JSON), the validator's
    text, `Invalid date format. Expected YYYY-MM-DD`
  - `PUT /api/v1/weight/:id` - `{weight, recorded_at?}`, the same validation. **Replaces both values**: without
    `recorded_at` the entry moves to the current time. Returns 200 `{id, user_id, weight, recorded_at, created_at}`,
    the entry as it is stored now and as `GET` returns it: the `recorded_at` that was written and the `created_at`
    the entry got when it was created (an edit does not change it).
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
    also need the age and the gender. `tdee` is `bmr` times the multiplier of the profile's activity level and is
    not rounded; **a profile without an activity level is calculated as `sedentary`, and `activity_level` then
    shows `sedentary`** with nothing in this answer that tells the assumption from a choice (`activity_level` of
    `GET /api/v1/profile` is `null` in that case; the MCP tool `get_metrics` marks it). A value that cannot be calculated is omitted; without a BMI the answer is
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
- `/api/mcp` - MCP server (Model Context Protocol) for AI clients: a claude.ai custom connector (web, desktop, mobile)
  and Claude Code. It gives the tools below and the agent skill itself ("Skills over MCP"). Library: the official
  `github.com/modelcontextprotocol/go-sdk`
  - **Transport**: Streamable HTTP in stateless mode. Only `POST` is served (`GET`, `DELETE`, `PUT` with a valid key
    → 405); every request stands alone, no session ID is issued or needed, every answer is one `application/json`
    body and no response stream stays open (`subscriptions/listen` is refused). Protocol revision `2026-07-28`
    (required by Claude Code for skills); clients of earlier revisions (the `initialize` handshake) are served by
    the same endpoint. No resource subscriptions, no list-change notifications, no sampling, no prompts. Body limit
    1 MB like every route. **One JSON-RPC message per request**: a batch (a body that is a JSON array) → 400
    `{"message": "JSON-RPC batches are not supported"}` before any call of it runs, for every protocol revision
    (the rate limit counts requests and the result cap holds per call, a batch would get around both). Paths
    below the endpoint (`/api/mcp/...`) → 404. DNS rebinding protection: a request
    that arrives over a loopback connection (a reverse proxy on the same machine, a local client) must carry the
    Host `localhost` (or a loopback IP) or the host of `APP_URL`, otherwise 403 `{"message": "Forbidden"}`
  - **Auth**: an ordinary API key of the user (the keys of `/api/api-keys`, also the ones a skill download creates)
    in `X-API-Key: <key>` or in `Authorization: Bearer <key>`. When both are sent `X-API-Key` decides. Whitespace
    around the key is ignored (a connector sends the header value as the user entered it); `Authorization` is
    accepted only in the `Bearer` form. No key → 401 `{"message": "API key required"}`; an invalid, revoked, expired
    or deleted key, or a session JWT → 401 `{"message": "Invalid or expired API key"}`, for every method, before any
    MCP processing. A key that could not be checked (a storage failure) → 500 `{"message": "Internal server
    error"}`: it is not a 401 and is not counted as a failed check. `/api/v1` is unchanged: it accepts `X-API-Key` only
  - **No OAuth.** The 401 carries no `WWW-Authenticate` header and no answer names an authorization server. So
    that a client does not conclude otherwise, every path under `/.well-known/` (e.g.
    `/.well-known/oauth-protected-resource`, `/.well-known/oauth-authorization-server`,
    `/.well-known/openid-configuration`, also with the `/api/mcp` suffix) answers 404
    `{"message": "Not Found"}` to every method unless a real file exists at the path (none does), instead of the
    frontend page that every other unknown path outside `/api` gets. That page is served for `GET` and `HEAD`
    only: any other method on a path outside `/api` (e.g. `POST /register`, `POST /authorize`, `POST /token`, the
    endpoints a client falls back to without OAuth metadata) answers 404 `{"message": "Not Found"}`; `GET /register`
    stays the registration page of the frontend. In the claude.ai connector dialog the server
    is added with Authentication = "No sign-in" and one request header `x-api-key`
  - **Rate limits** (in memory, per instance), both separate from `api-v1`. The key is checked first, then the
    request is counted:
    - `api-mcp`: requests with a valid key, **per user** (all keys of a user share the bucket, the client IP does
      not matter: every user of a connector comes from Anthropic's shared addresses): burst of 40, then 1 req/sec
    - `api-mcp-auth`: requests that fail the key check, **per client IP**: burst of 20, then 1 req/sec. A request
      with a valid key never counts against it, so failed attempts of others behind the same address cannot lock a
      user out
    - over a limit: 429 `{"message": "Too many requests, please try again later"}`
    - measured cost: connecting takes 1 request (`server/discover`; Claude Code 2.1.331 adds `tools/list` and
      `resources/list`), listing and reading the skill 3, each tool call 1: a client start plus one meal logging
      (`list_ingredients`, `add_meal`, `get_totals`) is 7–10 requests
  - **Server info and instructions**: name `kkal-tracker`, title `Kkal Tracker`; with `ENVIRONMENT=development`
    `kkal-tracker-dev` and `[DEV] Kkal Tracker`. The `instructions` of the handshake (about 1,500 characters) carry
    the rules a client needs without the skill: call `list_ingredients` before logging and never invent an
    `ingredient_id`; `new_ingredient` and `one_off` for unknown foods, unknown values left out; one atomic `add_meal`
    per meal and `existing_ingredient` on a name conflict; `get_totals` for the reported numbers; local calendar
    days; confirmation before a delete; the skill URI. On a development server the first line of the instructions
    and every tool title and description start with `[DEV] `
  - **Tools** (19): one per command of the skill client, calling the same services as `/api/v1`, on the data of
    the key's user only. Names, titles and kinds come from one table (`internal/skill/operations.go`), which also
    feeds the skill text. Annotations (clients use them to decide which calls need the user's
    confirmation): the 8 read tools (`list_*`, `get_*`) have `readOnlyHint: true`; `destructiveHint: true` on every
    tool that can lose stored data, i.e. the deletes and `clear_goal` and also the tools that overwrite values
    (`edit_entry`, `edit_ingredient`, `edit_weight`, `set_goal`); `destructiveHint: false` only on the purely
    additive `add_meal`, `add_ingredient`, `add_weight`. `idempotentHint: true` on the edits, `set_goal`, the
    deletes, `clear_goal` and `add_ingredient` (a second add of the same name is refused), `false` on `add_meal`
    and `add_weight` (a repeated call stores a second meal or weigh-in). `openWorldHint: false` everywhere. Every argument is
    described in the input schema; the limits are the ones of `/api/v1` (weight of an item up to 10000 g,
    `kcal_per_100g` 0–900, macros and `fiber` 0–100, 1–50 items, names up to 200 characters, weigh-in 1–500 kg,
    target weight 30–300 kg). Every date argument must be a calendar date written `YYYY-MM-DD`, `meal_datetime`
    RFC 3339; anything else is an error and nothing is done. An optional argument may be left out or sent as
    `null`
    - `list_ingredients {offset?}` - the ingredient list as a tab-separated table (the table of the skill client):
      header `id name kcal_per_100g fats carbs proteins fiber times_used last_used`, most used first, then by name
      ignoring case, `-` for unknown, numbers without a trailing `.0`
    - `add_meal {meal_datetime?, items}` - the body and the answer of `POST /api/v1/food`
    - `list_entries {from?, to?}` - the `food` list of `GET /api/v1/data` (a JSON list, `[]` when empty); `from`
      defaults to today (UTC), `to` to `from`
    - `get_totals {day, meal_entry_ids?, expect_meal_kcal?, expect_day_kcal?}` - calories and grams of fats, carbs,
      proteins and fibre of a diary day and of one meal, calculated on the server exactly like the `totals` command
      of the skill client: `{day, meal: null | {entry_ids, kcal, fats, carbs, proteins, fiber}, day_total: {entries,
      kcal, fats, carbs, proteins, fiber}, missing_meal_ids, without_macros, without_fiber, check: {meal, day}}`.
      `kcal` is the sum of the stored calories; grams are `value per 100 g × weight / 100` summed exactly in decimal
      and rounded once, half up; an unknown value counts as 0. `without_macros`: entries with no fats, carbs and
      proteins; `without_fiber`: entries with unknown fibre (0 is known); each `{id, food, in_meal}`. `check.meal` /
      `check.day` are `"ok"`, `"mismatch"` or `null` (nothing expected); the meal check is a mismatch also when a
      meal ID is not on the day. `expect_meal_kcal` without `meal_entry_ids` is an error, and so are more than 200
      `meal_entry_ids` (four times the 50 items of one meal). There is no `/api/v1`
      route for it
    - `edit_entry {id, weight?, ingredient_id?, kcal_per_100g?, fats?, carbs?, proteins?, fiber?, meal_datetime?}` -
      `PUT /api/v1/food/:id`; `delete_entry {id}` - answers `Entry <id> deleted`
    - `add_ingredient {name, kcal_per_100g, fats?, carbs?, proteins?, fiber?}`, `edit_ingredient {id, ...}`,
      `delete_ingredient {id}` (`Ingredient <id> deleted`) - the `/api/v1/ingredients` routes
    - `list_weights {from?, to?, all?}` - weigh-ins as the JSON list of `GET /api/v1/weight` **without
      `user_id`**: `[{id, weight, recorded_at, created_at}]`, `[]` when empty.
      Default: the 30 days before `to` (default today, UTC), oldest first; `all: true`: the whole history, newest
      first, not together with `from` / `to`
    - `add_weight {weight, date}` - both required, `date` is the user's local day; `edit_weight {id, weight, date}` -
      all three required (the route replaces both values). Both answer the weigh-in as it is stored,
      `{id, weight, recorded_at, created_at}`: the object `list_weights` shows for that id (the day that was
      passed, the `created_at` of the entry). `delete_weight {id}` (`Weight entry <id> deleted`)
    - `get_goal {}` - the progress of `GET /api/v1/profile/goal`; without a goal the text `No weight goal is set`
      (not an error). `set_goal {target_weight, target_date?, no_target_date?, start_date?}` - exactly one of
      `target_date` and `no_target_date: true` is required, because the route replaces the deadline; answers the
      progress, the same as the next `get_goal`. In both answers the calculated numbers are rounded:
      `weight_to_go`, `weight_lost` and `trend.start_weight` to 2 decimals, `trend.kg_per_day` to 4,
      `daily_deficit_needed` to a whole number; the stored weights (`target_weight`, `current_weight`,
      `initial_weight_at_goal`) are not. `clear_goal {}` - `Weight goal cleared`, also without a goal
    - `get_profile {}` - the answer of `GET /api/v1/profile`. No tool changes the profile
    - `get_metrics {}` - the fields of `GET /api/v1/metrics` with `bmr` and `tdee` as whole numbers, and
      `activity_level_source` next to `activity_level`: `"profile"` when the `tdee` uses the activity level of
      the profile, `"default"` when the profile has none (or one without a multiplier) and `sedentary` was
      assumed. Without a `tdee` both keys are absent. The tool description tells the model to name the assumption
    - `get_report {from?, to?}` - `GET /api/v1/reports/data` with both lists sorted by date; both dates or neither
      (the last 30 days). The weight of a day with several weigh-ins is their average rounded to 2 decimals; a day
      with one weigh-in shows that stored weight
    - **Not available**, as on `/api/v1`: changing the profile, AI analysis, export, auth, API key management, the
      skill download, the UI preferences
  - **Results** are one text block: the JSON of the matching `/api/v1` answer (compact), the ingredient table or a
    confirmation line. No tool declares an output schema, so nothing is sent a second time as structured content.
    A model repeats a tool answer as a fact, so the JSON differs from `/api/v1` in three ways, in the tools only
    (`/api/v1` and the website keep their answers): **no `user_id`** in any answer (the weigh-ins of the route
    have it); **`activity_level_source`** in `get_metrics`; **calculated numbers are rounded** (kcal to whole
    numbers, calculated kg to 2 decimals, `kg_per_day` to 4), while stored values are never rounded, so they equal
    what the read tools show. **The answer of a write tool is the stored record**: it equals what the next read
    of that record returns (`add_meal` / `edit_entry` ↔ `list_entries`, `meal_datetime` as the same text;
    `add_ingredient` / `edit_ingredient` ↔ the row of `list_ingredients`; `add_weight` / `edit_weight` ↔
    `list_weights`; `set_goal` ↔ `get_goal`, apart from `estimated_completion`, which is counted from the clock
    of each call)
  - **Errors**: a rule violation, a missing object or a name conflict is a tool error (`isError: true`) with a
    message the model can act on: the messages of the `/api/v1` routes (`items[2]: ...`, `Food entry not found`,
    `Ingredient not found`, `Weight entry not found`, `No weight data available`, `Target date must be in the
    future`, `Start date must not be in the future`, `Invalid goal parameters`, `nothing to change: ...`), a range
    as `weight must be between 1 and 500 kg`, a date as `invalid date "07.03.2026": expected a calendar date as
    YYYY-MM-DD`. A name conflict is the JSON of the 409 answer (`{message, item_index?, existing_ingredient}`).
    Arguments that do not fit the input schema (a missing required argument, an unknown one, a wrong type) are
    refused by the SDK with `validating "arguments": ...`. An internal failure is logged with `user_id` and answers
    only the generic message of the route (`Failed to save food`, ...); a panic in a handler is logged and answers
    `internal error`, the process keeps running. Another user's ID answers exactly like a missing one
  - **Result cap**: no tool result is longer than 100,000 bytes of UTF-8 text (a claude.ai connector cuts a result
    at about 150,000 characters; bytes never undercount Cyrillic text). At the cap:
    - `list_ingredients` returns the whole rows that fit, most used first, then a last line `# INCOMPLETE LIST: N of
      M ingredients are shown (rows A-B). Call this tool again with offset=B ...`; `offset` (rows to skip, default 0)
      continues the list, beyond the end it gives the header only
    - `list_entries`, `list_weights` and `get_report` return nothing but a tool error that names the number of items
      found and asks for a shorter date range: a part of a period would be taken for the whole
    - these four tools declare `_meta["anthropic/maxResultSizeChars"]` with the cap, so Claude Code keeps their
      result in the conversation instead of moving it to a file above 50,000 characters
    - `/api/v1`, the zip and the skill client have no such limit
  - **Skill** (extension `io.modelcontextprotocol/skills`): one skill, `skill://kkal-tracker-food-log/SKILL.md`,
    listed by `skills/list` and `skills/get` with the frontmatter (`name`, `description`) and the `sha256:<hex>`
    digest and size of the file, and readable as an ordinary resource (`resources/list`, `resources/read`,
    `text/markdown`) by a client without the extension. Its text is the MCP rendering of the skill template: the
    tool names instead of the client commands, no key, no base URL, no client script; it states the skill version
    (`SKILL_VERSION` of the client, a date, plus `+<commit>` of the skill template when the build knows it, e.g.
    `2026-12-03+8ef32b6`; the same string is the `version` of the server in `initialize` and what the `version`
    command of a downloaded client prints). The name and the URI are the same on every server; a development server serves it with the
    DEV banner and a description restricted to messages that name the dev or test tracker
  - 503 `{"message": "MCP server is unavailable"}` (after the key check) when the server could not be built at
    startup; the rest of the application is not affected
- `GET /api/mcp-setup` - what the Settings → AI block shows about connecting an MCP client (JWT auth; an API key →
  401; not rate limited). Read-only: `{"url": "<APP_URL>/api/mcp", "connector_name": "Kkal Tracker", "server_name":
  "kkal-tracker"}`; with `ENVIRONMENT=development` the names are `Kkal Tracker DEV` and `kkal-tracker-dev`.
  `connector_name` is the proposed name of the claude.ai connector, `server_name` of the Claude Code server
  (`claude mcp add --transport http <server_name> <url> --header "X-API-Key: <key>"`). It neither creates nor
  returns a key: the key of a connection is created with `POST /api/api-keys`
