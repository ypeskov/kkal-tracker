# Acceptance Criteria: Weight, weight goal, profile, health metrics and reports in `/api/v1` and in the agent skill

User U1 has a complete profile (name, age 40, height 180, gender male, activity `moderate`, language `en_US`),
weigh-ins 82 kg (2026-01-10), 80.5 kg (2026-01-15), 79 kg (2026-01-20), some meals, and no goal. User U2 has data of
its own. Requests use U1's valid `X-API-Key` and no session unless stated otherwise. "The web route" is the session
route with the same sub-path (`/api/weight`, `/api/profile`, ...). D1–D5 are the user's decisions of
`requirements.md`, "Decisions".

## Backend

### Code (hard constraint of the user and its one exception)
- [ ] `internal/services/` and `migrations/` have no diff: no new service package, type or method, no migration
- [ ] `internal/repositories/` has exactly one change: `Update` in `weight_history.go` no longer dereferences a nil
      `recordedAt` and returns the time it wrote (F1, D1). No new repository method, no new SQL
- [ ] `internal/handlers/weight/handler.go` has exactly one change: `UpdateWeightEntry` and `DeleteWeightEntry` map
      the repository's not-found to 404 `Weight entry not found` (F2, D1)
- [ ] No other handler method body of `internal/handlers/{weight,profile,metrics,reports}` is changed; the v1
      routes are the existing handler methods of the existing handler instances of `server.go`
- [ ] `profile.Handler` has a `RegisterV1Routes` that registers exactly `GET /profile`, `GET /profile/goal`,
      `PUT /profile/goal`, `DELETE /profile/goal`; its `RegisterRoutes` (web) is unchanged (D2)
- [ ] No business rule of the five areas is implemented a second time on the server
- [ ] The routes are registered on the existing `v1Group` (API key middleware, `api-v1` rate limiter); no new
      group middleware, no scope check
- [ ] `internal/handlers/apidata` is unchanged: `GET /api/v1/data` answers as before, weight entries as
      `{weight, recorded_at}` without IDs
- [ ] Q-D1, Q-D2 and Q-D3 are answered in `status.md`

### Mirror (all ten routes)
- [ ] For the same user and request, each v1 route returns the same status and JSON body as its web route:
      `GET|POST /weight`, `PUT|DELETE /weight/:id`, `GET|PUT|DELETE /profile/goal`, `GET /profile`, `GET /metrics`,
      `GET /reports/data`
- [ ] Data written through v1 is visible on the web routes and the other way round

### Weight
- [ ] `POST /api/v1/weight {"weight": 78.4, "recorded_at": "2026-01-25"}` → 201 with `id` and `weight` 78.4;
      `GET /api/v1/weight?from=2026-01-25&to=2026-01-25` returns the entry with `recorded_at` on 2026-01-25
- [ ] `POST {"weight": 78}` → 201; the entry is stored at the current time
- [ ] `GET /api/v1/weight?from=2026-01-01&to=2026-01-31` → 200, the entries of the range, oldest first, each with
      `id`, `weight`, `recorded_at`; without parameters → the whole history, newest first
- [ ] `PUT /api/v1/weight/:id {"weight": 80.1, "recorded_at": "2026-01-15"}` → 200; the list shows the new weight
- [ ] `DELETE /api/v1/weight/:id` → 204; the entry is gone from the list and from `GET /api/v1/data?type=weight`
- [ ] 400: `weight` 0.5, 500.1 or missing (validator message); malformed JSON (`Invalid request body`);
      `"recorded_at": "25.01.2026"` (`Invalid date format. Expected YYYY-MM-DD`); `PUT|DELETE /weight/abc`
      (`Invalid weight entry ID`); nothing stored or changed

### Weight defect fixes (D1; each on `/api/v1/weight/:id` and on the web route `/api/weight/:id`)
- [ ] F1: `PUT {"weight": 80}` without `recorded_at` → 200 (not 500) with the entry; its `recorded_at` is the time
      that was written (now), and a following `GET` shows the same weight and time
- [ ] F1: a repository test calls `Update` with a nil `recordedAt` and gets the entry with the written time, no
      panic
- [ ] F2: `PUT` and `DELETE` with an ID that does not exist → 404 `{"message": "Weight entry not found"}`
- [ ] F2: `PUT` and `DELETE` with an ID of U2 → the same 404; U2's entry is unchanged
- [ ] F2: a real internal error on `PUT` / `DELETE` still gives 500 `Failed to update weight entry` /
      `Failed to delete weight entry` without the error text
- [ ] The website's weight history (add, edit, delete) works as before

### Weight goal
- [ ] No goal → `GET /api/v1/profile/goal` 200 with the body `null`
- [ ] `PUT {"target_weight": 70, "start_date": "2026-01-17"}` → 200 with `target_weight` 70, `start_date`
      `"2026-01-17"`, `initial_weight_at_goal` 80.5, `current_weight` 79, `is_gaining` false
- [ ] `PUT {"target_weight": 71.5, "target_date": "2099-12-31"}` on that goal → `target_date` and `days_remaining`
      set, `goal_set_at` and `initial_weight_at_goal` unchanged
- [ ] `PUT {"target_weight": 71.5}` on a goal with a deadline → no `target_date`, start unchanged
- [ ] `PUT {"target_weight": 71, "start_date": "2026-01-20"}` → `initial_weight_at_goal` 79
- [ ] 400 with the message of the web route and the goal unchanged: `target_weight` 29.9, 300.1 or missing;
      malformed JSON (`Invalid request`); `"target_date": "2020-01-01"` (`Target date must be in the future`);
      `"start_date": "2099-01-01"` (`Start date must not be in the future`); a malformed date or a start on or
      after the target (`Invalid goal parameters`); a user without weigh-ins (`No weight data available. Please add
      a weight entry first.`)
- [ ] `DELETE` → 204 with and without a goal; `GET` then returns `null`
- [ ] A weigh-in added through `POST /api/v1/weight` makes `PUT /api/v1/profile/goal` work for a user who had none

### Profile (read-only, D2)
- [ ] `GET /api/v1/profile` → 200 `{first_name, last_name, email, age, height, weight, gender, language,
      activity_level}` (+ the goal fields while a goal is set), equal to the web `GET /api/profile`; `weight` is the
      latest weigh-in
- [ ] `PUT /api/v1/profile` with a valid key and a complete valid body (all eight fields, `height` 181) is not
      reachable: the status is 404 or 405, never 2xx, and `GET /api/v1/profile` shows the profile unchanged
- [ ] The same for `PUT /api/v1/profile` with a valid key **and** a valid session token
- [ ] No v1 route changes the first name, last name, age, height, gender, activity level, language or email
- [ ] The web `PUT /api/profile` with a session works as before

### Health metrics
- [ ] `GET /api/v1/metrics` for U1 → 200 with `bmi` 24.4, `bmi_category` `"normal"`, `bmr`, `tdee`,
      `activity_level` `"moderate"`, `health_status` `"healthy_weight"`
- [ ] A user without height or without weigh-ins → 200 with `health_status` `"incomplete_data"` and no `bmi`
- [ ] The values change after `POST /api/v1/weight`

### Reports
- [ ] `GET /api/v1/reports/data?from=2026-01-01&to=2026-01-31` → 200 `{weight_history: [{date, weight}],
      calorie_history: [{date, calories}]}`: one row per day with data, the average weight of the day, the calorie
      total of the day
- [ ] Without parameters → the last 30 days
- [ ] `GET /api/v1/data` and `GET /api/v1/reports/data` both work (no route collision)

### Auth, isolation, exposure
- [ ] Each of the ten routes without `X-API-Key`, with an invalid key, with a revoked key, and with only a JWT
      `Authorization` header → 401; nothing is changed
- [ ] The web routes of the five areas with only an `X-API-Key` → 401, as before
- [ ] With U1's key no route returns or changes anything of U2 (weigh-ins, goal, profile, metrics, report)
- [ ] With a valid key → 404 JSON for `/api/v1/ai/status`, `/api/v1/ai/analyze`, `/api/v1/export`,
      `/api/v1/preferences/reports`, `/api/v1/api-keys`, `/api/v1/auth/me`, `/api/v1/skills/food-log/download`,
      `/api/v1/calories`
- [ ] `/api/preferences/reports` with an API key → 401, as before
- [ ] An internal service error on each new route → 500 with the generic message of the web route, no internal
      error text in the body, the error logged with the injected logger
- [ ] The `api-v1` rate limit applies to the new routes

### Regression
- [ ] `internal/server/weight_goal_test.go`, `internal/server/smoke_test.go`, the food, ingredient and skill
      download tests pass with unchanged expectations
- [ ] `go vet ./...` and `go test ./...` are green (after `make build-frontend`); `go test -race` is green on the
      changed packages

## Skill template

### Client (`skills/kkal-tracker-food-log/scripts/kkal_client.py`)
- [ ] `SKILL_VERSION = "2026-11-30"`, defined exactly once; `version` prints it
- [ ] `weights` → one `GET /api/v1/weight?from=<today-30>&to=<today>` (UTC), output with `id`;
      `weights --from 2026-01-01 --to 2026-01-31` sends these dates; `weights --all` sends no query
- [ ] `add-weight --weight 78.4 --date 2026-01-25` → one `POST /api/v1/weight` with exactly
      `{"weight": 78.4, "recorded_at": "2026-01-25"}`; without `--date` the body is `{"weight": 78.4}`
- [ ] `edit-weight ID --weight 80.1 --date 2026-01-15` → one `PUT /api/v1/weight/ID` with both values; without
      `--weight` or without `--date` → non-zero exit, no request (D4)
- [ ] `delete-weight ID` → one `DELETE`, exit 0, `Weight entry ID deleted`
- [ ] `edit-weight` / `delete-weight` with an unknown ID → exit 1, `HTTP 404` on stderr, `Weight entry not found`
      on stdout, no older-server message
- [ ] `goal` → one `GET /api/v1/profile/goal`; stdout `null` without a goal, the progress with one; exit 0
- [ ] `set-goal --target-weight 70 --target-date 2099-12-31` → one `PUT /api/v1/profile/goal` with exactly
      `{"target_weight": 70, "target_date": "2099-12-31"}`; `--no-target-date` → exactly `{"target_weight": 70}`;
      `--start-date` adds `start_date`
- [ ] `set-goal` with neither or both deadline options, or without `--target-weight` → non-zero exit, no request (D3)
- [ ] `clear-goal` → one `DELETE /api/v1/profile/goal`, `Weight goal cleared`
- [ ] `profile` → one `GET /api/v1/profile`, prints the profile
- [ ] There is no `set-profile` command (argparse rejects it, no request) and no code path of the client sends
      `PUT /profile` (D2)
- [ ] `metrics` → one `GET /api/v1/metrics`, prints the metrics
- [ ] `report --from 2026-01-01 --to 2026-01-31` → one `GET /api/v1/reports/data?...`; both lists are printed in
      ascending date order; `report` alone sends no dates; `report --from 2026-01-01` alone → no request
- [ ] Every date option with `25.01.2026`, `2026-13-01` or `2026-1-5` → exit 1, the message names the option and
      `YYYY-MM-DD`, no request
- [ ] A server rejection (e.g. `add-weight --weight 0.5`, `set-goal --target-weight 10 --no-target-date`) → exit 1,
      `HTTP 400` on stderr, the server's message on stdout, nothing changed
- [ ] A server without the routes (404 `{"message": "Not Found"}` and 405) for every new command, including
      `edit-weight` and `delete-weight` → exit 1, stderr has `HTTP <code>`, "does not support", "older server
      version" and "Nothing was changed"
- [ ] The existing commands and their messages are unchanged (`ingredients`, `add`, `entries`, `totals`, `edit`,
      `delete`, the three ingredient commands)
- [ ] The client has no business rule beyond argument checks and the report sorting; standard library only; the
      docstring lists the new commands
- [ ] `API_KEY = "API_KEY_HERE"` is the only placeholder, the `DEFAULT_BASE_URL` line is unchanged, no real key in
      the repository
- [ ] The client tests in `internal/server/skill_client_test.go` cover the items above and ran with `python3` (not
      skipped)

### `SKILL.md`
- [ ] `name` is still `kkal-tracker-food-log`; the frontmatter has exactly `name` and `description`
- [ ] The description still triggers food logging first and names weigh-ins, the weight goal, the profile (shown,
      not changed), health metrics and reports; at most 1024 characters for both variants
      (`TestDescriptionLengthOfBothVariants`)
- [ ] The food workflow (steps 1–7, fixing mistakes, ingredient list) is unchanged in substance
- [ ] "API basics" lists every new command with an example
- [ ] Sections "Weight", "Weight goal", "Profile and health metrics", "Reports" exist and say when to use the
      commands and how, including: `edit-weight` always with both values; a look at `weights` before a second
      weigh-in on the same day; `null` = no goal; a goal change passes the current deadline again;
      `--no-target-date` only when no deadline is wanted; delete and clear only on an explicit request; the
      meaning of the metric codes; the report is per day and `totals` is for one day's food
- [ ] The profile section says that the skill cannot change the profile and sends the user to the website for it
- [ ] "Production and dev": reading and adding are routed per message; editing and deleting a weigh-in follow the
      copy that holds the entry
- [ ] "Error handling" covers 400 on the new commands, 404 on `edit-weight` / `delete-weight`, and the older-server
      message
- [ ] The title line and the `- Base URL:` line occur exactly once and are unchanged; `API_KEY_HERE` does not occur
- [ ] No file was added to `skills/kkal-tracker-food-log/`; `skills/embed_test.go`, the tests of `internal/skill`
      and `TestSkillDownloadMatchesTheRepository` pass; no installed copy of the skill was edited

## Docs
- [ ] `docs/api.md` documents the ten routes with their shapes, statuses and messages, the replace semantics of
      `PUT /weight/:id` and `PUT /profile/goal`, `GET /weight` next to `GET /data`, the client-visible findings
      (F3–F6, F8), the read-only profile, the 404 of the weight routes (web and v1), and what is not available with
      an API key (profile changes, AI, export, auth, API keys, skill download, preferences)
- [ ] `docs/features.md` no longer says that a key gives full read and write access: it states what a key reads and
      writes; `docs/architecture.md`, the "External API" table of `README.md` and the wording of `AGENTS.md`
      describe the wider API and skill; the skill name is stated as unchanged
- [ ] Comments, docs and the spec are in English

## Frontend (D5)
- [ ] `settings.ai.title`, `description` and `install.step3` say in `en_US`, `uk_UA`, `ru_UA`, `bg_BG` that the
      skill also handles weight, the weight goal, health metrics and reports and can show the profile
- [ ] `settings.ai.warning` says in the 4 locales what the key gives access to: read and write for the food diary,
      the ingredient list, the weight history and the weight goal; read-only for the profile, the health metrics
      and the reports; the advice about sharing and leaking stays
- [ ] Texts only, through `t()`, no hard-coded strings; the AI tab is intact at 1280 and 375 px in the 4 languages
- [ ] `npx tsc --noEmit -p tsconfig.app.json`, `npm run lint` and `npm run build` pass

## Integration
- [ ] With the skill downloaded from the test server: `add-weight` → `weights` shows it with an ID → `set-goal`
      → `goal` → `edit-weight` changes `current_weight` of `goal` → `metrics` reflects the weight → `report` shows
      the day → `delete-weight` → `clear-goal`; the web routes show the same state at every step
- [ ] `profile` printed by the downloaded skill equals the profile of the website; after all commands of the
      scenario the profile is unchanged
- [ ] The previous client (`SKILL_VERSION` 2026-11-24) works unchanged against the new server (`ingredients`, `add`,
      `totals`, `edit`, `delete`)
- [ ] The key of a downloaded skill reaches only the data of its own user in all five areas
