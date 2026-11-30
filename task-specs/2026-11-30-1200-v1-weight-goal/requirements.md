# Weight, weight goal, profile, health metrics and reports in the external API (`/api/v1`) and in the agent skill

Scope widened by the user on 2026-11-30 (first version of this spec: the weight goal only). The directory name
`2026-11-30-1200-v1-weight-goal` is kept from the first version.

## Overview
The downloadable agent skill (`skills/kkal-tracker-food-log/`) talks only to `/api/v1/*` with an API key, and
`/api/v1` knows food, ingredients and a read-only data dump. Weight history, the weight goal, the profile, the health
metrics and the reports live on session-only routes, so the agent cannot record a weigh-in, answer "how far am I
from my goal?" or "what is my BMI?", or show the calories of the last weeks.

The user's requirement: **the skill must be able to work with the data the same way the plain REST API does.** This
task exposes five more areas of the web API under `/api/v1` for API key auth, adds the client commands and the
instructions to the skill template, and updates the docs and the Settings → AI text.

Business value: the user manages weight and goal and asks for the profile, metrics and reports in the same chat or
voice conversation in which they log food.

All questions of the analysis are decided by the user (2026-11-30), see "Decisions".

### In scope
1. Weight history: list by date range, create, update, delete.
2. Weight goal: progress, set, clear.
3. Profile: **read only** (decision D2).
4. Health metrics: read.
5. Reports: aggregated data for a date range.

### Out of scope (explicit decisions of the user)
- AI analysis (`/api/ai/*`): explicitly not wanted.
- Excel export (`/api/export`): not wanted, the skill gets the same data as JSON.
- Auth (`/api/auth/*`), API key management (`/api/api-keys/*`), the skill download (`/api/skills/*`).
- `/api/preferences/*`: deliberately 401 for API keys, stays so.
- Changing the profile with an API key (`PUT /api/v1/profile` is not registered, no `set-profile` command).
- API key scopes; renaming the skill; a translation layer between the web API shapes and other shapes.

## Hard constraint (from the user, applies to all five areas)
**No new service layer and no duplicated business logic. Reuse the existing handlers and services; only add routes.**

- No new service package, service type or service method; `internal/services/` is not changed.
- No new repository method, no new SQL, no migration; `internal/repositories/` and `migrations/` are not changed,
  except for the exception below.
- No business rule of any of the five areas is implemented a second time on the server.
- The `/api/v1` routes are the **existing handler methods** registered a second time on `v1Group`. The server change
  is route registration: lines in `internal/server/server.go` and one registration method on the profile handler
  (decision D2). No handler method body changes, except for the exception below.

### The one exception (decision D1 of the user): two weight defect fixes
Exactly these two fixes, the minimum code for them, plus tests. They apply to the web routes too, because the code
is shared.

- **F1** — `internal/repositories/weight_history.go`, `Update`: must not dereference a nil `recordedAt`. With
  `recordedAt == nil` it writes the current time (as today) and returns that same time in the entry; no panic.
- **F2** — `internal/handlers/weight/handler.go`, `UpdateWeightEntry` and `DeleteWeightEntry`: a weight entry that
  does not exist or belongs to another user gives **404** `{"message": "Weight entry not found"}`, not 500. The
  repository already reports it (`Update` and `Delete` return `repositories.ErrNotFound` when no row was affected)
  and the weight service passes repository errors through unchanged (`service.go:63-79`), so the handler maps
  `errors.Is(err, repositories.ErrNotFound)`; neither the service nor the repository changes for F2.

Nothing else is covered by the exception: no other repository, service or handler change, no migration.

The constraint and the limits of the exception are acceptance criteria (`acceptance-criteria.md`, "Code").

## Current State (from the code)

### Why plain route reuse works for every area
- `middleware.RequireAuth` (JWT, `internal/middleware/auth.go`) sets `user_id` and `user_email` on the context.
  `middleware.RequireAPIKey` (`internal/middleware/apikey.go`) sets `user_id` only.
- Every handler method of the five areas reads only `c.Get("user_id").(int)`. `user_email` is read **nowhere** in
  `internal/` (it is only set). No handler uses claims, session data or anything else the JWT middleware provides.
- The web groups of the five areas carry **no middleware besides `authMiddleware.RequireAuth`** (`server.go:174-188`;
  unlike `/api/preferences` with its body limit and `/api/ai` with its limiter). A v1 registration therefore loses
  nothing and keeps nothing wrongly. It gains the `api-v1` rate limiter (burst 20, then 1 req/s per IP) and the
  global middleware (recover, body limit, CORS, security headers) applies as before.
- API keys have no scopes (`models.APIKey`, `apikeyservice.ValidateKey`: only revoked and expired;
  `docs/features.md`: "A key gives full access to the user's data, both read and write (there are no scopes)").
  The existing v1 write routes check nothing beyond `RequireAPIKey`; the new routes follow the same pattern.

Result: all five areas work with plain reuse, **without a change of any handler method**. The quirks that reuse
carries over 1:1 are listed in "Findings"; two of them are fixed in this task (the exception above).

### Handlers, services, shapes

All shapes below are already snake_case. The camelCase fields of the web API (`kcalPer100g`) exist only on
`/api/calories` and `/api/ingredients`, which are not mirrored (v1 has its own food and ingredient routes).

#### 1. Weight history — `internal/handlers/weight/handler.go`, service `weightservice.Servicer` (`server.go:126`)
`RegisterRoutes` (lines 174-179) on `/api/weight`:

| Route | Handler method | Service method |
|-------|----------------|----------------|
| `GET ?from&to` | `GetWeightHistoryByDateRange` | `GetWeightHistoryByDateRange(userID, from, to)` |
| `POST` | `CreateWeightEntry` | `CreateWeightEntry(userID, weight, recordedAt)` |
| `PUT /:id` | `UpdateWeightEntry` | `UpdateWeightEntry(id, userID, weight, recordedAt)` |
| `DELETE /:id` | `DeleteWeightEntry` | `DeleteWeightEntry(id, userID)` |

- Entry (`models.WeightHistory`): `{id, user_id, weight, recorded_at, created_at}`; weight in kg, the two times are
  RFC 3339 timestamps.
- `GET`: `from` / `to` are `YYYY-MM-DD`, both optional, **not validated** (a malformed value gives an empty list,
  not 400). Both empty → the whole history, newest first; otherwise the range (a missing `from` = `1970-01-01`, a
  missing `to` = today), **oldest first**. 200 with a JSON array (`null` or `[]` when empty: the developer confirms
  and documents which).
- `POST` body `{weight, recorded_at?}`: `weight` required, 1–500; `recorded_at` `YYYY-MM-DD`, without it the entry is
  stored at the current time. 201 with the entry. Several entries on one day are allowed (no unique index).
  400: `Invalid request body`, the validator message, `Invalid date format. Expected YYYY-MM-DD`.
- `PUT /:id` body `{weight, recorded_at?}`: same validation, **replaces both values**. 200 with
  `{id, user_id, weight, recorded_at}`.
- `DELETE /:id` → 204. A non-numeric ID → 400 `Invalid weight entry ID`.
- Internal errors → 500 `Failed to get weight history` / `Failed to create weight entry` /
  `Failed to update weight entry` / `Failed to delete weight entry`.

#### 2. Weight goal — `internal/handlers/profile/handler.go`, service `profileservice.Servicer` (`server.go:125`)
On `/api/profile/goal`: `GET` → `GetWeightGoalProgress`, `PUT` → `SetWeightGoal` (then answers with the progress),
`DELETE` → `ClearWeightGoal`; the service methods have the same names.

- `GET` → 200 `WeightGoalResponse`:
  `{target_weight, target_date?, goal_set_at, start_date, initial_weight_at_goal, current_weight, progress_percent,
  weight_to_go, weight_lost, days_remaining, daily_deficit_needed, estimated_completion, is_gaining, trend?}`.
  - kg; `target_date`, `goal_set_at`, `estimated_completion` are RFC 3339; `start_date` is `YYYY-MM-DD`;
  - `target_date` and `trend` (`{start_weight, kg_per_day}`) are omitted when absent; `days_remaining`,
    `daily_deficit_needed`, `estimated_completion` are `null` when absent;
  - `weight_lost` is negative when the goal is to gain weight; `days_remaining` / `daily_deficit_needed` only with a
    target date, `estimated_completion` only without one (0.5 kg per week).
  - **No goal → 200 with the body `null`.** A goal without any weigh-in left → 400 `No weight data available`.
- `PUT` body `{target_weight, target_date?, start_date?}`: `target_weight` required, 30–300; dates `YYYY-MM-DD`.
  200 with the progress. 400: `Invalid request`, the validator message,
  `No weight data available. Please add a weight entry first.`, `Target date must be in the future`,
  `Start date must not be in the future`, `Invalid goal parameters` (malformed date, start on or after target).
  - **`target_date` is replaced on every `PUT`**: an edit without it removes the deadline.
  - `start_date` not sent → an existing goal keeps its start day and initial weight.
- `DELETE` → 204, also without a goal.
- 500: `Failed to get weight goal progress` / `Failed to set weight goal` / `Failed to clear weight goal`.

#### 3. Profile — the same handler and service
On `/api/profile`: `GET` → `GetProfile` → service `GetProfile(userID)`; `PUT` → `UpdateProfile` → service
`GetProfile` (for the email) and `UpdateProfile(userID, *ProfileUpdateRequest)`, then answers with the profile.

- `GET` → 200 `ProfileResponse`: `{first_name, last_name, email, age, height, weight, gender, language,
  activity_level, target_weight?, target_date?, goal_set_at?, initial_weight_at_goal?}`; `weight` is the latest
  weigh-in (read-only here), `height` in cm; nullable fields are `null`, the four goal fields are omitted without a
  goal.
- `PUT` body `ProfileUpdateRequest`. **Every field it can change:**

  | Field | Rule | Not sent |
  |-------|------|----------|
  | `first_name`, `last_name` | string | set to `NULL` |
  | `age` | 1–150 | set to `NULL` |
  | `height` | 50–300 (cm) | set to `NULL` |
  | `gender` | `male` \| `female` | set to `NULL` |
  | `activity_level` | `sedentary` \| `lightly_active` \| `moderate` \| `very_active` \| `extra_active` | set to `NULL` |
  | `language` | required, `en_US` \| `uk_UA` \| `ru_UA` \| `bg_BG` | 400 |
  | `email` | required and must be a valid address, **but ignored**: the handler overwrites it with the current email (`handler.go:59-68`) | 400 |

  - **It replaces all values**: every nullable field that is not sent is wiped.
  - It **cannot** change the email (the login), the password, the weight, the goal or anything auth-related.
  - 400: `Invalid request`, the validator message. 500: `Failed to get user profile`, `Failed to get current
    profile`, `Failed to update profile`.

#### 4. Health metrics — `internal/handlers/metrics/handler.go`, service `metricsservice.Servicer` (`server.go:127`)
`GET /api/metrics` → `GetHealthMetrics` → service `GetHealthMetrics(userID)` → 200
`{bmi?, bmi_category?, bmr?, tdee?, activity_level?, health_status?}` (all `omitempty`).
- `bmi_category`: `severely_underweight`, `underweight`, `normal`, `overweight`, `obese_class_1..3`.
- `health_status`: `incomplete_data`, `below_healthy_weight`, `healthy_weight`, `above_healthy_weight`,
  `significantly_above_healthy_weight`.
- BMI needs height and a weigh-in; BMR and TDEE (kcal per day) also need age and gender. Missing data → the keys are
  absent and `health_status` is `incomplete_data`. 500: `Failed to get health metrics`.

#### 5. Reports — `internal/handlers/reports/handler.go`, service `reportsservice.Servicer` (`server.go:128`)
`GET /api/reports/data?from&to` → `GetReportData` → service `GetAggregatedMetrics(userID, from, to)` → 200
`{weight_history: [{date, weight}], calorie_history: [{date, calories}]}`: the average weight and the calorie total
per day, `date` as `YYYY-MM-DD`.
- `from` / `to` are not validated; when **either** is empty, both are replaced by the last 30 days.
- 500: `an unexpected error occurred, please try again later`.

### `/api/v1` today
- `server.go:216-218`: `v1Group := apiGroup.Group("/v1", v1RateLimiter, apiKeyMiddleware.RequireAPIKey)`,
  `apiDataHandler.RegisterRoutes(v1Group)`: `GET /data`, `GET|POST /ingredients`, `PUT|DELETE /ingredients/:id`,
  `POST /food`, `PUT|DELETE /food/:id`.
- **`GET /api/v1/data?type=weight` returns weight entries as `{weight, recorded_at}`, without IDs**
  (`apidata.WeightEntry`). It cannot serve editing or deleting.
- Unknown `/api/...` paths skip the static middleware, so a server without a route answers with a router-level
  JSON 404 (expected `{"message": "Not Found"}`; the developer confirms, Q-D2).
- No test and no doc refers to `/api/v1/weight`, `/profile`, `/metrics`, `/reports` today.

### Skill template
- `skills/kkal-tracker-food-log/scripts/kkal_client.py`, `SKILL_VERSION = "2026-11-24"`; every request goes to
  `BASE_URL + "/api/v1" + path`; a response body `null` becomes `None`. `expect_ingredient_change()` tells a missing
  ingredient from an older server (404/405). `cmd_totals` checks `--day` locally as `YYYY-MM-DD`.
- `skills/kkal-tracker-food-log/SKILL.md`: the frontmatter description has about 830 of the 1024 characters allowed
  (`internal/skill/skill_test.go:TestDescriptionLengthOfBothVariants`) and names food only.
- `internal/skill/skill.go` renders the download. Render anchors that must stay exactly once: the title
  `# Kkal Tracker: food diary logging\n` and ``- Base URL: `https://kcal.peskov.info` `` in `SKILL.md`;
  `DEFAULT_BASE_URL = "https://kcal.peskov.info"` and `API_KEY = "API_KEY_HERE"` in the client. The frontmatter is
  exactly `name` and `description`. The dev variant has its own description (`devDescription`) and banner in Go.
- The skill name `kkal-tracker-food-log` is the folder name, the zip name, a constant of `internal/skill`, part of
  the download route (`/api/skills/food-log/download`) and of installed copies.
- `skills/embed.go` embeds exactly the two template files (`skills/embed_test.go`).
- Client tests: `internal/server/skill_client_test.go` (`python3` against the wired server).

### Frontend
The website keeps using the session routes. `web/src/components/settings/AiTab.tsx` shows `settings.ai.*` (4
locales): title "Food logging with Claude", a food-only description, `install.step3` "tell Claude what you ate", and
a warning about "full read and write access to your diary".

## Findings (behavior of the current code that plain reuse carries over)

F1 and F2 are **fixed in this task** (the exception to the hard constraint). F3–F8 stay as documented behavior and
are handled by the client.

- **F1 (fixed here). `PUT /weight/:id` without `recorded_at` fails after it has written.**
  `internal/repositories/weight_history.go:157-194`: with `recordedAt == nil` the row is updated (weight changed,
  `recorded_at` set to the current time) and then line 192 dereferences the nil pointer. The recover middleware turns
  the panic into a 500, so the client sees a failure although the entry was changed and moved to "now". The web UI
  always sends the date. After the fix the request answers 200 with the time that was written; it still moves the
  entry to "now", which is why the skill client keeps requiring the date (decision D4).
- **F2 (fixed here). A weight entry that does not exist (or belongs to another user) gives 500, not 404**, on `PUT`
  and `DELETE` (`repositories.ErrNotFound` is not mapped by the weight handler). After the fix: 404
  `Weight entry not found`.
- **F3. `POST /weight` answers with the current time as `recorded_at`** even when a date was sent
  (`weight_history.go:148-154`). The stored value is correct; the response is not a source for the date.
- **F4. Report rows come in random order** (`reportsservice` builds them from maps). Sorting is presentation and is
  done by the client.
- **F5. Dates are not validated** on `GET /weight` and `GET /reports/data`, unlike `GET /api/v1/data`, which answers
  400. The client checks the format before the request.
- **F6. Error wording differs between the areas** (`Invalid request` on profile and goal, `Invalid request body` on
  weight and the existing v1 routes) and from the v1 style in general. Documented per route, not unified.
- **F7. `PUT /profile` needs a syntactically valid `email` that it then ignores**, and wipes every nullable field
  that is not sent. Not relevant for `/api/v1` any more: the route is not registered there (decision D2).
- **F8. The weight entry carries `user_id`** (the caller's own). Harmless, documented.

## Requirements

### Backend

#### Routes
The same sub-paths as the web API with `/v1` inserted, in the existing `v1Group` (`X-API-Key`, the `api-v1` rate
limiter; no new group middleware, no scope check):

| `/api/v1` route | Existing handler method | Mirrors |
|-----------------|-------------------------|---------|
| `GET /weight?from&to` | `weight.Handler.GetWeightHistoryByDateRange` | `GET /api/weight` |
| `POST /weight` | `weight.Handler.CreateWeightEntry` | `POST /api/weight` |
| `PUT /weight/:id` | `weight.Handler.UpdateWeightEntry` | `PUT /api/weight/:id` |
| `DELETE /weight/:id` | `weight.Handler.DeleteWeightEntry` | `DELETE /api/weight/:id` |
| `GET /profile/goal` | `profile.Handler.GetWeightGoalProgress` | `GET /api/profile/goal` |
| `PUT /profile/goal` | `profile.Handler.SetWeightGoal` | `PUT /api/profile/goal` |
| `DELETE /profile/goal` | `profile.Handler.ClearWeightGoal` | `DELETE /api/profile/goal` |
| `GET /profile` | `profile.Handler.GetProfile` | `GET /api/profile` |
| `GET /metrics` | `metrics.Handler.GetHealthMetrics` | `GET /api/metrics` |
| `GET /reports/data?from&to` | `reports.Handler.GetReportData` | `GET /api/reports/data` |

- **Naming.** The v1 paths repeat the web paths, so the docs, the web client and the skill describe one API. The
  existing v1 resources are flat nouns (`/data`, `/food`, `/ingredients`); `/weight`, `/profile`, `/metrics` fit
  that, and `/profile/goal` and `/reports/data` keep the web nesting. There is **no collision**: the reports route
  is `/api/v1/reports/data`, the existing dump stays `/api/v1/data`. (The first version of this spec used
  `/api/v1/goal`; with the profile in scope the goal moves to `/api/v1/profile/goal`.)
- **The profile is read-only for API keys (decision D2).** `PUT /api/v1/profile` is **not registered**: with a valid
  key it answers like any path that has no such method (404 or 405, never 200), and the profile is unchanged.
  `profile.Handler.UpdateProfile` stays reachable only through the session route `PUT /api/profile`.
- **1:1 mirror.** For the same user and the same request, a v1 route answers with the same status and JSON body as
  its web route, including the quirks F3–F6 and F8 and the two fixes.
- **`GET /api/v1/data` is not touched** (backward compatibility for existing API clients and installed skills): same
  parameters, same shapes, weight entries still without IDs. `GET /api/v1/weight` is the route for working with
  weigh-ins (IDs for edit and delete); the skill client uses it for every weight listing. The overlap is documented
  in `docs/api.md`.
- The web routes keep their auth: an `X-API-Key` without a session still gives 401 on `/api/weight`, `/api/profile`,
  `/api/profile/goal`, `/api/metrics`, `/api/reports/data`.
- Nothing else appears under `/api/v1`: `ai`, `export`, `auth`, `api-keys`, `skills`, `preferences`, `calories`
  stay unknown paths there.

#### Registration
All registrations use the existing handler instances of `server.go` (`weightHandler`, `profileHandler`,
`metricsHandler`, `reportsHandler`) on `v1Group`, next to `apiDataHandler.RegisterRoutes(v1Group)`. Nothing new is
injected.

- **Profile and goal: a new registration method on the profile handler.** `RegisterRoutes` cannot be called on
  `v1Group`, because it would also register `PUT /profile`. `profile.Handler` gets

  ```go
  // RegisterV1Routes registers what an API key may use: the profile is read-only there
  func (h *Handler) RegisterV1Routes(g *echo.Group) {
      g.GET("/profile", h.GetProfile)
      g.GET("/profile/goal", h.GetWeightGoalProgress)
      g.PUT("/profile/goal", h.SetWeightGoal)
      g.DELETE("/profile/goal", h.ClearWeightGoal)
  }
  ```

  and `server.go` calls `profileHandler.RegisterV1Routes(v1Group)`. The four routes are the existing handler
  methods; `UpdateProfile` is not registered. `RegisterRoutes` (the web routes) is unchanged.
- **Weight, metrics, reports: the existing `RegisterRoutes` on `v1Group`** (Q-D1):
  `weightHandler.RegisterRoutes(v1Group.Group("/weight"))`, `metricsHandler.RegisterRoutes(v1Group)`,
  `reportsHandler.RegisterRoutes(v1Group.Group("/reports"))`. Their route lists are exactly what v1 exposes, so the
  web API and `/api/v1` cannot drift apart. Fallback, only if the current Echo version does not accept a second
  registration of the same handlers: a `RegisterV1Routes` on these handlers too. The developer records the choice
  in `status.md`.

#### Tests
- Integration tests on the fully wired server (`internal/server`, new file(s); helpers `newSmokeEnvironment`,
  `signUp`, `withKey`, `expectError`), with the API key and without a session unless stated. Per area:
  - **weight**: create with and without a date, list by range (IDs present, order), update, delete; the validation
    400s; the stored date after `POST` (F3: read it back with `GET`); `GET /api/v1/data?type=weight` shows the same
    weigh-ins in its old shape;
  - **weight, F1**: `PUT /weight/:id {"weight": 80}` without `recorded_at` → 200 (no 500), the response carries the
    time that was written and the list shows the same; on the web route and on v1;
  - **weight, F2**: `PUT` and `DELETE` with an ID that does not exist, and with an ID of another user → 404
    `Weight entry not found`, nothing changed (the other user's entry is intact); on the web route and on v1; a
    real internal error still gives the generic 500;
  - a repository-level test for F1 (`Update` with a nil `recordedAt` returns the entry with the written time);
  - **goal**: `null` without a goal, set, edit keeps the start, `start_date` moves it, `PUT` without `target_date`
    removes the deadline, clear; every 400 of "Current State"; website and v1 see the same goal;
  - **profile**: `GET` equals the web `GET`; **`PUT /api/v1/profile` with a valid key and a complete valid body is
    not reachable** (404 or 405, not 200) and the profile is unchanged afterwards; the web `PUT /api/profile` with a
    session works as before;
  - **metrics**: complete data → all keys; missing data → `incomplete_data`;
  - **reports**: a range with weigh-ins and meals → the daily averages and totals; no parameters → the last 30 days;
  - **all areas**: 401 without a key, with an invalid key, with a revoked key and with a JWT only, nothing changed;
    two users: the key of A never reads or changes data of B; the web routes with only an API key → 401;
    `/api/v1/ai/status`, `/api/v1/export`, `/api/v1/preferences/reports`, `/api/v1/api-keys`, `/api/v1/auth/me`
    with a valid key → 404 JSON.
- Internal errors stay hidden on the v1 routes: 500 with the generic message, no error text (handler-level test with
  a failing service, pattern `apidata/handler_test.go`, or the existing handler tests where they already cover it).
- Unchanged and green: `internal/server/weight_goal_test.go`, `internal/server/smoke_test.go` (no change needed),
  the food and ingredient API tests.
- `go vet ./...`, `go test ./...` (after `make build-frontend`), `go test -race` on the changed packages.

### Skill template (part of the backend subtask)

Edited only in `skills/kkal-tracker-food-log/`. No new file in the folder. **The skill keeps its name and folder**
(`kkal-tracker-food-log`): a rename would break installed copies, the zip name, the download route and the dev
variant. Its scope grows instead: description, structure and docs say so.

#### `scripts/kkal_client.py`
`SKILL_VERSION = "2026-11-30"`. New commands (names fixed here so SKILL.md, tests and docs agree). The client holds
no business rule: it checks its arguments, sends, prints the server's JSON. Where a route replaces all values, the
client prevents silent data loss as stated per command (decisions D3, D4).

| Command | Request | Notes |
|---------|---------|-------|
| `weights [--from D --to D \| --all]` | `GET /weight` | Default: the last 30 days (UTC dates computed by the client). `--all` sends no dates. Prints the entries with `id`. |
| `add-weight --weight KG [--date D]` | `POST /weight` | Expects 201. Prints the response; the date of the entry is the one passed (F3), SKILL.md says so. |
| `edit-weight ID --weight KG --date D` | `PUT /weight/:id` | Expects 200. **Both options are required (D4)**: the route replaces both values, and a request without the date moves the entry to the current time. The value the user did not change comes from `weights`. |
| `delete-weight ID` | `DELETE /weight/:id` | Expects 204, prints `Weight entry ID deleted`. |
| `goal` | `GET /profile/goal` | Prints the progress, or `null` when no goal is set; exit 0 in both cases. |
| `set-goal --target-weight KG (--target-date D \| --no-target-date) [--start-date D]` | `PUT /profile/goal` | **Exactly one of the two deadline options is required (D3)**: the route replaces the deadline, so leaving it out must never remove one. |
| `clear-goal` | `DELETE /profile/goal` | Expects 204, prints `Weight goal cleared`. |
| `profile` | `GET /profile` | Prints the profile. Read-only: there is **no** `set-profile` command and the client never sends `PUT /profile` (D2). |
| `metrics` | `GET /metrics` | Prints the metrics. |
| `report [--from D --to D]` | `GET /reports/data` | Both dates or none (none = the server's last 30 days; one alone fails without a request, because the server would ignore it). Prints both lists **sorted by date** (F4). |

- Every date option is checked locally as a `YYYY-MM-DD` calendar date with one shared helper (the check of
  `totals --day`), failing with a message that names the option, without a request (F5; the goal route answers a
  malformed date only with `Invalid goal parameters`).
- Errors, in the style of the existing commands:
  - a wrong status → `HTTP <code>` on stderr, the JSON body on stdout, exit 1;
  - 404 or 405 on any new command → exit 1 with one shared older-server message, e.g. `HTTP 404: the server
    probably does not support <command> yet (an older server version). Nothing was changed.` Generalize
    `expect_ingredient_change`; the ingredient messages stay as they are;
  - the one 404 of a current server: `edit-weight` and `delete-weight` with the server's
    `{"message": "Weight entry not found"}` → the normal error output (`HTTP 404`, the body), **not** the
    older-server message, exactly as `Ingredient not found` is told apart today;
  - a non-JSON answer, 401, 429, 5xx, network errors → as for every other command.
- Module docstring lists the new commands. Standard library only. `API_KEY = "API_KEY_HERE"` stays the only literal
  placeholder; the `DEFAULT_BASE_URL` line is unchanged.

#### `SKILL.md` (English instructions, Russian example phrases, the existing style)
- **Frontmatter description**: food logging stays first and stays the default trigger; add in one or two short
  clauses that the skill also records and corrects weigh-ins, shows and manages the weight goal, and shows the
  profile, health metrics (BMI, BMR, TDEE) and weight and calorie reports, with a few trigger phrases ("вешу 79.4",
  "сколько осталось до цели", "какой у меня ИМТ"). The profile is named as something the skill shows, not changes.
  At most 1024 characters: about 190 are free (an estimate; the test is the authority), so existing wording may have
  to be tightened without losing its food triggers and the dev routing sentence.
  `name` and the two-field frontmatter do not change.
- **Structure**: the title line stays (render anchor). The opening paragraph says what the skill covers. The food
  workflow (steps 1–7, fixing mistakes, ingredient list) stays as it is. New sections after it: "Weight",
  "Weight goal", "Profile and health metrics", "Reports". "API basics" lists all commands, grouped. "Error handling"
  gets the new cases.
- **"Production and dev"**: reading and adding (weigh-ins, goal, profile, metrics, reports) are routed like logging
  food: each message on its own, to dev only when that message names the dev or test tracker. Editing and deleting
  a weigh-in follow the entry, like food entries (IDs are separate per server).
- **"Weight"**: when ("вешу 79.4", "запиши вес 80 за вчера", "исправь вчерашний вес", "удали взвешивание", "какой у
  меня вес"); kg; `add-weight` with `--date` when the user names a day; several weigh-ins on a day are possible, so
  look at `weights` before adding a second one for the same day and ask whether to correct instead; `edit-weight`
  always with both values, the unchanged one from `weights`; delete only on an explicit request; the reply.
- **"Weight goal"**: when; `null` = no goal; the fields used in the reply; a new goal needs the target weight and
  takes `--no-target-date` when no deadline was named (never invent one); a change runs `goal` first and passes the
  current deadline again unless the user removes it; `--start-date` only when the user moves the start;
  `clear-goal` only on an explicit request; `No weight data available` → record a weigh-in first (`add-weight`).
- **"Profile and health metrics"**: `profile` and `metrics` for questions; the meaning of the metric codes and what
  is missing when `health_status` is `incomplete_data`; height in cm; the email and the name are personal data:
  show them only when asked. **The skill cannot change the profile**: when the user asks to change the name, age,
  height, gender, activity level or language, say that this is done on the website (Profile page) and do not try
  another way.
- **"Reports"**: `report` for questions about a period; the lists are per day; the agent does the arithmetic the
  user asks for (averages, trend) from these numbers and says which period it used; for one day's food use
  `totals`.
- **"Error handling"**: 400 on the new commands (the message says what is wrong, nothing was changed); 404 on
  `edit-weight` / `delete-weight` (no such weigh-in: already deleted, a wrong ID, or an ID from the other server;
  check `weights`); the older-server message (tell the user, do not retry).
- The `- Base URL:` line stays exactly once; the placeholder does not occur in `SKILL.md`. The dev description in
  `internal/skill/skill.go` needs no change (it already routes "editing or deleting an entry that this dev copy
  created"); the developer may adjust its wording minimally, within 1024 characters.

#### Client tests (`internal/server/skill_client_test.go`, run with `python3`, not skipped in QA)
For every new command: the exact request(s) sent (method, path, body), the output, the exit code; argument errors
make no request; server rejections show `HTTP 400` and the message; the older-server answer (404 and 405, simulated
with `answerAs`) gives the shared message. In particular:
- `edit-weight` without `--date` or without `--weight` → no request;
- `set-goal` without, or with both, deadline options → no request;
- `edit-weight` / `delete-weight` with an unknown ID on the current server → `HTTP 404`, `Weight entry not found`
  on stdout, no older-server message; the same commands against a simulated server without the route (404
  `Not Found`) → the older-server message;
- `set-profile` is not a command (argparse rejects it, no request); no command of the client sends
  `PUT /api/v1/profile`;
- `report` prints both lists in ascending date order; `report --from` alone → no request;
- `weights` output has `id`; `--all` sends no query;
- `TestSkillClientVersion` passes with `2026-11-30`; the tests of `internal/skill`,
  `TestSkillDownloadMatchesTheRepository` and `skills/embed_test.go` pass.

### Docs (backend developer)
- `docs/api.md`, `/api/v1`: the ten routes with their exact shapes, the statuses and messages, the replace
  semantics of the two `PUT` routes (weight, goal), the relation of `GET /weight` to `GET /data`, findings F3–F6 and
  F8 as far as they are visible to a client, that the profile is read-only with an API key, and the list of what
  is deliberately not available with an API key. The web section: `PUT` / `DELETE /api/weight/:id` answer 404
  `Weight entry not found` for a missing entry.
- `docs/features.md`: "API Key Data Access" (the sentence "A key gives full access to the user's data, both read
  and write" becomes wrong: state what a key reads and what it writes, profile read-only) and the agent section
  (which is no longer food-only): what the skill can read and change, the client's protection against silent data
  loss, the name that stays.
- `docs/architecture.md`: the domain list (which handlers also serve `/api/v1`) and the `skills/` lines.
- `README.md`: the "External API" table.
- `AGENTS.md`: the intro and the "Agent skill" rule name the skill as food logging only; adjust the wording where
  it became wrong.

### Frontend (decision D5)
- `settings.ai.*` in all 4 locales (`en_US`, `uk_UA`, `ru_UA`, `bg_BG`): `title`, `description` and `install.step3`
  say that the skill also handles weight, the weight goal, health metrics and reports and can show the profile.
- `settings.ai.warning` in the 4 locales states what the key gives access to: read and write for the food diary,
  the ingredient list, the weight history and the weight goal; read-only for the profile, the health metrics and
  the reports. It keeps the advice not to share the file and what to do when it leaks.
- Texts only, through `t()`; no new component, no layout change (`frontend-style` skill). `tsc`, `npm run lint`,
  `npm run build` pass.

### DevOps
A regular release after acceptance and the commit (`deploy` skill). No migration, no new environment variable. After
the release the user downloads the skill again (Settings → AI); installed copies keep working without the new
commands.

## Subtasks

Chain: BA → user approval → Backend Dev → Backend Review → Frontend Dev → Frontend Review → Security Review →
QA Review → BA Acceptance → commit → DevOps (full-stack chain).

### Backend Developer
1. Fetch the current Echo docs for the version in `go.mod` (groups, registering the same handler under two paths).
   Record in `status.md`: the registration option for weight, metrics and reports (Q-D1) and what the current code
   answers on the new paths (Q-D2).
2. Register the ten routes on `v1Group`: `profile.Handler.RegisterV1Routes` (GET `/profile` and the three goal
   routes, no `PUT /profile`) and the `RegisterRoutes` of weight, metrics and reports. Do not change
   `internal/services/`, `migrations/`, or any handler method body or repository code outside the exception.
3. The two fixes of the exception: F1 in `internal/repositories/weight_history.go` (`Update`), F2 in
   `internal/handlers/weight/handler.go` (`UpdateWeightEntry`, `DeleteWeightEntry` → 404). Minimum code, nothing
   else in these files.
4. Integration, handler and repository tests (see "Tests").
5. `kkal_client.py`: the new commands, the shared date check and older-server message, the docstring,
   `SKILL_VERSION = "2026-11-30"`.
6. `SKILL.md`: description, structure, the four new sections, routing, API basics, error handling.
7. Client tests in `skill_client_test.go`.
8. Docs: `docs/api.md`, `docs/features.md`, `docs/architecture.md`, `README.md`, `AGENTS.md`.
9. `go vet ./...`, `go test ./...`, `go test -race` on the changed packages, `python3 -m py_compile` on the client;
   `status.md` → `backend-review`.

### Frontend Developer
1. The `settings.ai.*` texts in the 4 locales (see "Frontend"); check `AiTab.tsx` at 1280 and 375 px.
2. `npx tsc --noEmit -p tsconfig.app.json`, `npm run lint`, `npm run build`; `status.md` → `frontend-review`.

### DevOps Engineer
Release after BA acceptance and the user's commit. Post-release check: the new `GET` routes without a key → 401; the
client in a downloaded zip has `SKILL_VERSION = "2026-11-30"`. Do not print keys.

### Reviews
- `backend-code-reviewer`: the hard constraint and the limits of its exception (the diff of the repository and of
  the weight handler is exactly F1 and F2; no diff in services and migrations; no other handler method body), the
  1:1 mirror, `GET /api/v1/data` untouched, the client (no business rules, shared helpers, the two data-loss
  protections), `SKILL.md`.
- `frontend-code-reviewer`: the four locales, `t()` only, the warning matches what the key can do.
- `security-reviewer`: a key now reads the email, the name and body data and changes weight and goal; **the profile
  cannot be changed with a key** (`PUT /api/v1/profile` not registered); every route is scoped to the key's user;
  the 404 of F2 is the same for a missing and a foreign entry (no information about other users); the session
  routes did not start accepting API keys; nothing beyond the ten routes is exposed; no internal errors in
  responses; the rate limit applies; no key in the repository or logs.
- `qa-engineer`: coverage of the criteria per area, error paths, the race detector, the client tests ran with
  `python3`.

## Decisions (answers of the user, 2026-11-30)
- **D1 (was Q-U4). Fix both weight defects in this task**, as the one named exception to the hard constraint: F1
  (`Update` must not dereference a nil `recordedAt` and returns the time written) and F2 (a missing or foreign
  weight ID on `PUT` and `DELETE` gives 404). Exactly these two fixes, the minimum code, plus tests; the web routes
  get the fix too. F3–F8 stay as documented behavior handled by the client.
- **D2 (was Q-U3). The profile is read-only for API keys.** Only `GET /api/v1/profile`; `PUT /api/v1/profile` is not
  registered; no `set-profile` command (the earlier proposal P3 is dropped).
- **D3 (was P1).** `set-goal` requires exactly one of `--target-date DATE` / `--no-target-date`.
- **D4 (was P2).** `edit-weight` requires both `--weight` and `--date`: after the F1 fix a `PUT` without the date no
  longer fails, but it moves the entry to the current time, so the client still refuses it.
- **D5 (was P4).** The Settings → AI texts are updated in all 4 locales, including the warning about what the key
  gives access to. The frontend subtask and the frontend steps of the workflow are in.

## Open Questions

### For the user
None.

### For the developers (decide during implementation, record in `status.md`)
- **Q-D1.** Weight, metrics, reports: the existing `RegisterRoutes` on `v1Group` (preferred) or a `RegisterV1Routes`
  per handler. (The profile handler gets `RegisterV1Routes` in any case, D2.)
- **Q-D2.** The actual answer of the current code on the new paths (expected: JSON 404 `Not Found`), used for the
  older-server tests of the client; and what the new server answers to `PUT /api/v1/profile` (404 or 405), for the
  "not reachable" test.
- **Q-D3.** The exact JSON of an empty weight list (`null` or `[]`) and the validator message format, for the docs.
