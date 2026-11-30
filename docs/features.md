# Features

- **User Authentication**: JWT-based login/register/activate with bcrypt password hashing and email activation
- **Persistent Sessions**: JWT tokens stored in sessionStorage, survive page reloads. Logout (also the automatic one
  when the current user cannot be loaded) and login clear the client caches (TanStack Query cache, the ingredient
  cache in sessionStorage), so nothing of the previous account is shown or used in the same tab
- **Calorie Tracking**: food entries with name, weight, kcal/100g, auto-calculated totals
  - An entry keeps its own nutrients per 100 g: fats, carbs, proteins and dietary fibre (`fiber`). Each of them may be
    unknown (NULL), which is not the same as 0: a known zero (meat has no fibre) counts as data, an unknown value
    means the totals are understated. Entries and ingredients from before the fibre field have unknown fibre
    (no backfill). Calories never depend on fibre
  - Website forms: the ingredient modals and the diary add / edit entry forms have a fibre field after proteins
    (optional, 0–100 g per 100 g, checked in the form). An empty field is unknown, `0` is stored and shown as 0
    (the fats / carbs / proteins fields of the diary forms still drop a 0). The add entry form prefills fibre from
    the selected ingredient; the edit entry form loads the entry's value and sends it back, because the update
    replaces all values. The Food List table has a fibre column (`-` for unknown)
  - Day view: an entry line shows its fibre grams (`fiber × weight / 100`) when the value is known. The day total
    (collapsed header and expanded footer) and the total of the filtered range show fibre after proteins when at
    least one entry of the group has a known value, also when the sum is 0.0; when some entries of the group have
    no fibre data the total carries the hint "understated, entries without data: N"; when no entry has a value,
    fibre is not shown at all. The macro totals are unchanged (hidden when 0, an unknown value counts as 0)
- **Dashboard**: today's entries with the total calorie count, weight goal card
- **Weight Management**: weight history over time with charts
- **Weight Goals**: target weight with optional target date and a start date, progress with visual indicators.
  Editing a goal keeps its start date and initial weight unless the start date is changed; the initial weight is the
  latest weight on or before the start date. The report chart shows a trend line: a least-squares fit through the
  initial weight and every weigh-in after the start day (`trend` in the goal progress), extended to the target date
- **Health Metrics**: BMI, BMR, TDEE based on the user profile (age, gender, activity level)
- **Ingredient Database**: global ingredients with multilingual names and nutritional data (kcal, fats, carbs,
  proteins, fibre per 100 g; the seed has no fibre values), copied into the user's own list on registration and
  managed on the Food List page
  - Ingredient names are unique per user ignoring case, spacing, invisible characters and `ё`/`е`: creating or renaming
    an ingredient to such a name on the Food List page (`POST` / `PUT /api/ingredients`) or through the API
    (`/api/v1`: `new_ingredient` of a meal, `POST` / `PUT /api/v1/ingredients`) is rejected with 409 and the existing
    ingredient; the Food List modal stays open with the input kept
    and names the existing ingredient (other save failures show a generic error there). A case-only rename of the ingredient itself is
    allowed; near-duplicates that existed before the rule are kept. Adding a diary entry on the website
    (`POST /api/calories`) still creates or updates its ingredient by the exact name, so it can add a near-duplicate
- **User Profiles**: personal settings, preferences, gender, activity level
- **Reports & Analytics**: calorie and weight trends
  - The Reports page remembers its settings per user on the server (`/api/preferences/reports`), so they are the same
    on every device and browser: the date range (shared by the Charts and Weight History tabs), the Weight, Calories
    and "Show goal projection" checkboxes, the period and the step. The active tab is not remembered: the page opens
    on Charts
  - Range: From is kept as a fixed date; To is kept as "today" when it was today at the time of the change, so it rolls
    forward, otherwise as a fixed date. A To the user did not change stays "today" when it was "today" or not saved
    (also in a tab left open past midnight). Without a saved range the page shows the last 30 days, rolling. A cleared
    date input is not saved
  - The settings are applied once on page entry, before the first report request (prefetched after login); until they
    arrive the page shows "Loading…". If they cannot be loaded the defaults apply. Changes are saved about a second
    after the last one (one request at a time, sent at once when leaving the page, best effort on reload); a failed
    save is silent and the next change sends the whole state again. Several devices: last write wins, another device
    picks the change up on its next visit of the page
  - Adding, editing or deleting a weigh-in refreshes the chart, the trend line, the latest weight and the health
    metrics without a reload. While a new range loads, the previous chart stays on screen
- **AI Insights**: AI-powered nutrition and weight analysis with personalized recommendations
  - OpenAI integration (GPT-4o-mini by default), provider selection in the UI (extensible to more providers)
  - Analysis periods of 7, 14, 30, 90 days, optional specific question
  - Answers in the user's language
  - Rate limited: 2 requests per minute
- **Data Export**: weight and food data as Excel files (download or email delivery). The food sheet lists the
  entries with fats, carbs, proteins and fibre per 100 g (columns G–J); an unknown value is an empty cell, a known
  zero is 0
- **API Key Data Access**: programmatic access to the user's data through `/api/v1`
  - Key management UI in Settings (create, revoke, delete)
  - SHA-256 hashed storage, the full key is shown only once at creation
  - Time-limited (N days) or permanent keys
  - `X-API-Key` header authentication for the `/api/v1` endpoints
  - What a key can do (there are no scopes, every key of a user can do all of it):
    - read and write: the food diary, the ingredient list, the weight history and the weight goal
    - read only: the profile (name, email, age, height, gender, language, activity level), the health metrics
      (BMI, BMR, TDEE) and the reports (weight and calories per day)
    - not at all: changing the profile, AI analysis, the Excel export, auth, API key management, the skill
      download and the UI preferences; these stay session-only
  - The weight, goal, profile, metrics and report routes of `/api/v1` are the web routes registered a second time
    for API keys (the same handlers and services), so both always behave the same
  - Every skill download (Settings → AI) creates a key named `Claude skill YYYY-MM-DD HH:MM UTC` without expiry;
    earlier keys are never revoked automatically and are deleted on the API Keys tab
- **Food Logging API for AI agents**: an agent (e.g. voice dictation through a skill from `skills/`) stores meals via `/api/v1`
  - The skill is no longer food-only. With the same key it also records, corrects and deletes weigh-ins
    (`weights`, `add-weight`, `edit-weight`, `delete-weight`), shows, sets, changes and clears the weight goal
    (`goal`, `set-goal`, `clear-goal`), shows the profile and the health metrics (`profile`, `metrics`) and the
    weight and calories per day of a period (`report`). It cannot change the profile: there is no such command and
    no such `/api/v1` route, the agent sends the user to the Profile page
  - Its name stays `kkal-tracker-food-log` (folder, zip, download route, installed copies); only its scope grew
  - `add-weight` requires `--date`, the user's local calendar day (today in the user's time zone unless the user
    names another day), although the route accepts a request without a date: such a request is stored at the
    current time and filed under the UTC day, which is the wrong day for a user east of UTC in the early morning.
    With the day the weigh-in is stored like the website stores it, at the start of that day
  - The client protects against silent data loss where a route replaces all values: `edit-weight` requires both
    `--weight` and `--date` (a request without the date would move the weigh-in to the current time), and
    `set-goal` requires exactly one of `--target-date` and `--no-target-date` (a request without the deadline
    removes it). Every date option is checked as `YYYY-MM-DD` before anything is sent, and `report` sorts the days,
    which the server returns in no particular order
  - A server without these routes (an older release) answers 404: the client then says that the server probably
    does not support the command yet, and tells it apart from the 404 `Weight entry not found` of a current server
  - Settings → AI downloads the `kkal-tracker-food-log` skill as a zip ready to upload to Claude: the server creates a
    new API key, puts it into the skill's client script `scripts/kkal_client.py` (mode 0600 in the zip) and points the
    skill at its `APP_URL` (`POST /api/skills/food-log/download`). The repository holds only the template; the
    development server (`ENVIRONMENT=development`) generates the `kkal-tracker-food-log-dev` variant at download, so the
    dev and prod skills can be installed side by side
  - The skill is versioned by the `SKILL_VERSION` constant (a date) in its client, shown by the client's `version`
    command and bumped in every change of the template (`SKILL.md` or the client). Every download renders the skill
    from the running release, so a release ships the new skill; an installed copy stays as it was until the user
    downloads it again
  - After logging a meal the skill replies with the items and a table of calories, fats, carbs, proteins and fibre
    (columns Ккал, Ж, У, Б, Клетчатка) for the meal and for the day. Calories come from the server, the grams from
    the client command `totals`, which adds up the entries of the diary day and checks them against the server's
    calorie totals
  - `totals` counts an unknown nutrient as 0 and lists what makes the sums understated: `without_macros` (entries
    with no fats, carbs or proteins at all) and `without_fiber` (entries whose fibre is unknown; an entry with fibre
    0 is not listed). When `without_fiber` is not empty the skill says that the fibre is understated and names
    those foods; a row in which no entry has fibre shows `—` instead of 0
  - For a new food the skill estimates the fibre per 100 g together with calories and macros, and takes it from
    the label when the label states it
  - The AI tab explains the skill and shows the install steps for claude.ai (code execution and network access to the
    site's own domain, Settings → Capabilities → Skills → Upload skill) and Claude Code (unzip into
    `~/.claude/skills/`), the note that every download adds a key, and a warning that the zip holds a secret key.
    The file name comes from `Content-Disposition`; a 429 shows a "try again in a minute" message
  - The agent reads the whole ingredient list (`GET /api/v1/ingredients`, with usage statistics) and matches foods itself
  - `POST /api/v1/food` takes a meal as a list of items: `ingredient_id` for an existing ingredient or `new_ingredient`
    for a new one. The server never matches or creates ingredients by name on its own
  - A new ingredient whose name equals an existing one (ignoring case, spacing and `ё`/`е`) is rejected with 409 and
    the existing ingredient
  - `one_off: true` writes a new food to the diary without adding it to the ingredient list (restaurant dishes etc.)
  - A meal is atomic (all items or none); calories are calculated on the server
  - Per-entry overrides: an `ingredient_id` item, or `PUT /api/v1/food/:id`, can set `kcal_per_100g`, `fats`, `carbs`,
    `proteins` and `fiber` for this entry only (e.g. values from a label); the ingredient stays as it is. Without an
    override the entry copies the ingredient's values, unknown ones stay unknown
  - `PUT /api/v1/food/:id` corrects an entry (weight, another ingredient, calorie value, macros, fibre, time),
    `DELETE /api/v1/food/:id` removes it
  - The agent can add an ingredient to the list without logging anything (`POST /api/v1/ingredients`, the skill
    command `add-ingredient`), e.g. a product from a label photo; the day total does not change
  - The agent can correct ingredients of the list (`PUT /api/v1/ingredients/:id`, only the sent fields change) and
    delete them (`DELETE /api/v1/ingredients/:id`)
  - Diary entries keep their own copy of the food name, calories, macros and fibre: editing or deleting an ingredient does not
    change logged entries. `PUT /api/v1/food/:id {"ingredient_id": <same id>}` copies the corrected values into an entry.
    Usage statistics are matched by name, so a renamed ingredient starts from `times_used: 0`
- **Email Service**: activation emails and export delivery
- **Internationalization**: en_US, uk_UA, ru_UA, bg_BG with a language switcher, frontend and backend
- **Integrated Calculator**: built into every numeric input (weight, calories, macros), see the `frontend-style` skill
- **Database Backup**: nightly backups to Google Drive, see [`infrastructure.md`](infrastructure.md)
