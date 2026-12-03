# Acceptance Criteria: MCP server with tools and the agent skill ("Skills over MCP")

Approved by the user on 2026-12-03 (decisions D1–D8 of `requirements.md`). Tool names are the decided ones (B3,
D8). Primary client: a claude.ai custom connector (API key in the `x-api-key` request header, "No sign-in");
secondary: Claude Code. OAuth is out of scope. Keys for the new block are created only by the existing
`POST /api/api-keys` (D6).

**BA acceptance, 2026-12-03**: 99 of 111 criteria are met and checked, none is unmet. A checked box was verified
against the code or a named test; where a criterion asks for a `git diff`, a test run or a browser check, the
result recorded in `status.md` by the reviewers and QA was used (the acceptance session has no shell). The 12
unchecked boxes cannot be decided before the release and belong to the DevOps phase; the list and its order are in
`status.md`, "Checks of the DevOps phase":
- Rate limiting, request counts: the SDK client is measured and asserted (8 requests, `TestMCPSmokeJourney`); the
  counts of a claude.ai connector and of Claude Code loading the skill are still to be measured
- Frontend, the copied command in Claude Code: the command adds the server (tested, B0.3); that the skill is
  available in the session needs an interactive, logged-in Claude Code
- Integration: the Docker image build and the run on the development server through the ingress
- The eight manual checks after the deploy

Notes to checked criteria: the four overwriting tools (`edit_entry`, `edit_ingredient`, `edit_weight`, `set_goal`)
are marked destructive as well (security finding S1), which is stricter than the criterion; a non-`GET`/`HEAD`
request to a frontend path answers 404 instead of the index page (the deviation the user approved on 2026-12-03).

## No regression: zip skill and `/api/v1` (top requirement)

- [x] `go vet ./...` and `go test ./...` are green, including every test of `/api/v1`, of the skill download and of
      the Python client (`internal/server/*_test.go`, `internal/handlers/*`, `internal/services/skill`,
      `internal/skill`, `skills`); the client tests really ran (`python3` present, none skipped)
- [x] No existing test was modified except those that pin "the zip is the repository file byte for byte" and the
      template anchors; `status.md` lists every modified test with the reason and the guard that replaces it
- [x] The zip rendering of `SKILL.md` for production (`https://kcal.peskov.info`) equals `SKILL.md` of commit
      `84ffef1` byte for byte (golden file test). Any deviation is listed line by line in `status.md` and was
      approved by the user
- [x] `git diff 84ffef1 -- skills/kkal-tracker-food-log/scripts/kkal_client.py` shows only the `SKILL_VERSION`
      line, and `SKILL_VERSION` is the date of the template change
- [x] `POST /api/skills/food-log/download` still returns a zip with exactly `<skill>/SKILL.md` (0644) and
      `<skill>/scripts/kkal_client.py` (0600), a new 64-hex key in the `API_KEY` line, the base URL of `APP_URL`,
      and on a development server the `-dev` name, description and `[DEV]` banner; every call still creates a key
      named `Claude skill YYYY-MM-DD HH:MM UTC`
- [x] The zip `SKILL.md` contains no MCP tool name that is not also a script command, no template delimiter and no
      unresolved placeholder
- [x] The downloaded client works against the server as before: `ingredients`, `add`, `totals`, `edit`, `delete`,
      the ingredient, weight, goal, profile, metrics and report commands and `version` (existing client tests)
- [x] The router has the same 18 `/api/v1` method + path pairs as before; `git diff 84ffef1` shows no behaviour
      change in `internal/handlers/apidata`, `weight`, `profile`, `metrics`, `reports`, `skill`
- [x] `/api/v1` accepts the key only in `X-API-Key`: `Authorization: Bearer <valid key>` → 401; a session JWT → 401
- [x] A burst on `/api/mcp` (valid or invalid keys) does not use up the `api-v1` bucket of the same client IP, and
      the reverse; the `api-v1` limiter, its constants and its position in front of the key check are unchanged
- [x] Outside the `/.well-known/` prefix the static handler behaves as before: `GET /`, `GET /register`, a deep
      link and a real file answer as at `84ffef1`; its existing tests pass unmodified
- [x] `git diff 84ffef1 -- internal/handlers/apikey internal/services/apikey` is empty apart from added tests:
      the request (`name` 1–100 characters, optional `expiry_days` 1–3650), the response and the behaviour of
      `POST /api/api-keys` are unchanged, and its existing tests pass unmodified
- [x] No migration was added; no new environment variable is required to start the server
- [x] `skills/embed.go` still embeds single files listed one by one (no directory or pattern embed), and no real
      key is in the repository

## Backend

### Route and auth
- [x] `POST /api/mcp` with a valid key in `X-API-Key` completes the MCP initialize with the SDK client in
      stateless Streamable HTTP mode; the same with `Authorization: Bearer <key>`
- [x] With both headers, `X-API-Key` decides: valid `X-API-Key` + garbage Bearer → accepted; invalid `X-API-Key` +
      valid Bearer → 401
- [x] No key → 401 `{"message": "API key required"}`; invalid, revoked or expired key → 401
      `{"message": "Invalid or expired API key"}`; a session JWT as Bearer → 401. No MCP processing happens
- [x] `X-API-Key` with the bare key and surrounding whitespace is accepted (the connector sends the value as
      entered); `Authorization: <key>` without `Bearer` → 401
- [x] No response of `/api/mcp` stays open after its request is handled (no standalone stream); the server
      timeouts in `security.go` are unchanged; `GET` and `DELETE` on `/api/mcp` with a valid key → 405
- [x] The raw key appears in no log line (debug level included) and in no MCP response
- [x] `status.md` records the pinned SDK pseudo-version (commit `723d70e` or later) and the results of the seven
      checks of B0, including the negotiated protocol revision (`2026-07-28`, confirmed by a test) and the tested
      setup command

### No OAuth signal (the connector must not start a sign-in)
- [x] `GET` and `POST` on each of `/.well-known/oauth-protected-resource`,
      `/.well-known/oauth-protected-resource/api/mcp`, `/.well-known/oauth-authorization-server`,
      `/.well-known/oauth-authorization-server/api/mcp`, `/.well-known/openid-configuration`,
      `/.well-known/openid-configuration/api/mcp` and `/api/mcp/.well-known/openid-configuration` → 404, and the
      body is not the SPA index page (test on the wired server)
- [x] `POST /api/mcp` without a key, with an invalid key and with a session JWT → 401 and the response has **no
      `WWW-Authenticate` header** (test); no response of the server contains `resource_metadata`, an authorization
      server, a token endpoint or a registration endpoint
- [x] `status.md` records what `POST /register`, `GET /authorize` and `POST /token` answer; none of the non-`GET`
      requests answers 2xx, and `GET /register` still shows the registration page

### Rate limiting (connector traffic shares Anthropic's egress addresses)
- [x] From one client IP: user A's first request beyond the `api-mcp` burst → 429
      `{"message": "Too many requests, please try again later"}`, while a request of user B from the same IP at
      that moment is served
- [x] Two keys of the same user share one `api-mcp` bucket
- [x] From one client IP: the first invalid-key (or keyless) request beyond the `api-mcp-auth` burst → 429, while
      a request with a valid key from the same IP at that moment is served
- [x] The same user from two different client IPs shares one `api-mcp` bucket (the limit is per user, not per IP)
- [x] Denied requests are logged at warn level with the limiter name and the user ID or IP, never the key
- [ ] `status.md` records the measured request counts of one client start plus one meal logging (Claude Code;
      the connector from the development or production log) and they use at most half of the `api-mcp` burst

### Tools
- [x] `tools/list` returns exactly the 19 tools of the table in B3, each with a description and an input schema;
      the read tools are marked read-only, `delete_entry`, `delete_ingredient`, `delete_weight` and `clear_goal`
      destructive. There is no tool that changes the profile, runs AI analysis, exports, or manages keys
- [x] `list_ingredients` returns the user's ingredients as the tab-separated table (header line, `-` for unknown,
      most used first, then by name), the same rows as `kkal_client.py ingredients` for that user
- [x] `add_meal` with `{items: [{ingredient_id, weight}, {new_ingredient: {...}, weight}, {new_ingredient: {...},
      weight, one_off: true}]}` stores three entries, creates one ingredient, and returns `entries`,
      `total_calories`, `day`, `day_total_calories` equal to what `POST /api/v1/food` returns for the same input
- [x] `add_meal` with one invalid item (e.g. `kcal_per_100g: 901`, `fiber: 101`, weight 10001, 51 items, empty
      `items`, `fiber` next to `new_ingredient`, missing `new_ingredient.kcal_per_100g`) → tool error naming the
      item and the limit; nothing is stored
- [x] `add_meal` with a `new_ingredient` whose name matches an existing one → tool error with
      `existing_ingredient` and `item_index`; nothing is stored. `add_ingredient` / `edit_ingredient` conflicts →
      tool error with `existing_ingredient`
- [x] `edit_entry` changes only the sent fields (weight, `ingredient_id`, `kcal_per_100g`, macros, `fiber`,
      `meal_datetime`) and returns `entry`, `day`, `day_total_calories`; with nothing to change → error, nothing
      changed; unknown ID → `Food entry not found`
- [x] `delete_entry`, `delete_ingredient`, `delete_weight` delete and confirm; a missing ID → the not-found message
      of the HTTP route
- [x] `list_entries` without dates returns today's (UTC) entries; with `from` only, that day; with both, the range
- [x] `add_weight` requires `weight` and `date`: without `date`, with `date: "2026-13-01"` or `"07.03.2026"`, or
      with weight 0 / 501 → error, no weigh-in stored; a valid call stores the weigh-in on that day
- [x] `edit_weight` requires `id`, `weight` and `date`; a call without `date` → error and the stored entry keeps
      its day
- [x] `list_weights`: default = the last 30 days, oldest first; `all: true` = whole history, newest first;
      `all` with `from` or `to` → error; a user without weigh-ins gets an empty list, not null
- [x] `get_goal` without a goal says that no goal is set (no error); with a goal it returns the fields of
      `GET /api/v1/profile/goal`
- [x] `set_goal` with neither `target_date` nor `no_target_date`, or with both → error, the goal is unchanged;
      with `target_date` sets the deadline; with `no_target_date: true` on a goal with a deadline removes it;
      target weight 29 / 301, a past target date, a future start date, no weigh-in yet → the messages of the HTTP
      route, nothing changed
- [x] `clear_goal` removes the goal, also when none is set (no error)
- [x] `get_profile` and `get_metrics` return the fields of their `/api/v1` routes; the profile cannot be changed
      through any tool
- [x] `get_report` with only one of `from` / `to` → error; without dates → the last 30 days; the rows of both
      lists are sorted by date
- [x] A forced internal failure (e.g. closed database) in a tool → the client gets a generic message without the
      internal error text; the error is logged with `user_id` through the injected logger; the process survives
      (also a panic inside a tool handler)
- [x] User isolation: with A's key no tool returns, changes or deletes B's ingredients, entries, weigh-ins or
      goal; B's IDs answer like missing IDs; B's data is unchanged afterwards

### Tools usable without the skill
- [x] A client that does not register the skills extension completes initialize, lists the 19 tools and logs a meal
      with `list_ingredients` → `add_meal` → `get_totals` (test)
- [x] The `instructions` of the initialize result contain: the rule to call `list_ingredients` before logging and
      never to invent an `ingredient_id`; `new_ingredient` and `one_off` for unknown foods; unknown values are left
      out, not sent as 0; one atomic `add_meal` per meal and `existing_ingredient` on a conflict; `get_totals` for
      the reported numbers; local calendar days; confirmation before a destructive tool; the skill URI
      `skill://kkal-tracker-food-log/SKILL.md`. The tool names in them are the registered ones (a rename in the
      tool table changes them; test). Their size is recorded in `status.md` (target: at most about 2,000 characters)
- [x] Every tool has a title and a description that names its purpose, its result and its data-loss rule or
      precondition where one exists (`edit_weight` replaces weight and date; `set_goal` replaces the goal including
      the deadline; deletes cannot be undone; `add_meal` needs `list_ingredients` first); every argument has a
      description with unit, range or format in the input schema (test: no empty description)
- [x] Descriptions and `instructions` contain no key, no mention of the script, the zip or another instance's URL
- [x] With `ENVIRONMENT=development` the server title, the first line of the `instructions` and every tool title
      and description carry the DEV marker (`[DEV]` prefix); with production none does (test for both
      configurations)

### Result size
- [x] No tool result is longer than the cap constant (proposed 100,000 characters, below the connector's limit of
      about 150,000); `status.md` records the final value and how it is counted (Cyrillic names not undercounted)
- [x] `list_ingredients` above the cap (test with a lowered cap or enough rows): whole rows only, most used first,
      then a last line with "N of M shown" and the instruction to continue with `offset` and not to treat a food as
      new before the rest was checked; calling again with `offset` until the end yields every ingredient exactly
      once; `offset` beyond the end → the header and no rows; below the cap the result has no such line and equals
      the script's table
- [x] `list_entries`, `list_weights` (also with `all: true`) and `get_report` above the cap → a tool error that
      names the number of items found and asks for a shorter range; no partial list is returned
- [x] No result is sent twice (text and structured copy of the same list)

### Totals
- [x] `get_totals {day}` returns `{day, meal: null, day_total: {entries, kcal, fats, carbs, proteins, fiber},
      missing_meal_ids: [], without_macros, without_fiber, check: {meal: null, day: null}}`
- [x] For the same diary day, `get_totals` and `kkal_client.py totals` with the same arguments return the same
      JSON, in these cases: a meal of three entries with both `expect` values correct (`check` `ok` / `ok`); a wrong
      `expect_meal_kcal` (`mismatch`); a wrong `expect_day_kcal` (`mismatch`); a meal ID that is not on that day
      (`missing_meal_ids`, `check.meal` `mismatch`); duplicate meal IDs; a sum of exactly x.5 g (rounded up); an
      entry with fibre 0 (not in `without_fiber`) and one with unknown fibre (listed); an entry without any macro
      (`without_macros`, `in_meal` correct); a day without entries
- [x] `expect_meal_kcal` without `meal_entry_ids` → error; `day: "today"` or `"2026-02-30"` → error

### Skill renderings
- [x] Both renderings come from the one file `skills/kkal-tracker-food-log/SKILL.md`; no second copy of the shared
      rules exists in the repository outside generated golden files
- [x] The MCP rendering contains no template delimiter, no unresolved placeholder, no `<no value>`, and none of
      `kkal_client.py`, `python `, `API_KEY`, `Base URL`, a `--option`, or an instruction to download the skill
      again; it mentions every tool of B3 by its registered name
- [x] Renaming a tool in the tool table without touching the template changes the name in the MCP rendering (one
      source for the names); an operation reference to an unknown operation fails the rendering
- [x] The shared rules (splitting the phrase, matching, new foods and one-off, limits, the reply table with the
      column order Ккал, Ж, У, Б, Клетчатка, fixing mistakes, ingredient list rules, weight, goal, profile,
      reports) are present in both renderings with the same wording apart from the call syntax (golden files of
      both renderings in the review)
- [x] The MCP rendering states the skill version, equal to `SKILL_VERSION` of the embedded client
- [x] Frontmatter of both renderings: valid name; description at most 1024 characters and 1024 bytes
- [x] The MCP rendering is under 100 KB (test)
- [x] On a server with `ENVIRONMENT=development` the MCP rendering has the DEV banner and the dev description; the
      production one has neither; the skill name and URI are the same in both (`kkal-tracker-food-log`, no `-dev`)

### Skill over MCP
- [x] The initialize result declares the extension `io.modelcontextprotocol/skills`
- [x] `skills/list` returns exactly one skill, `skill://kkal-tracker-food-log/SKILL.md`, whose frontmatter name is
      `kkal-tracker-food-log`
- [x] Reading that resource returns the MCP rendering; `skills.VerifySkillMD` passes: the sha256 digest of the
      returned bytes and their size equal the listed ones
- [x] The resource is also listed by `resources/list` and readable with `resources/read` by a client without the
      extension
- [x] The skill is readable only with a valid key (401 otherwise)

### Setup information
- [x] The setup route answers a logged-in user with the MCP URL (`APP_URL` + `/api/mcp`), the connector name
      (`Kkal Tracker`; `Kkal Tracker DEV` with `ENVIRONMENT=development`) and the Claude Code server name
      (`kkal-tracker`; `kkal-tracker-dev`); 401 without a session, also with only an API key; it is not limited by
      the `skill-download` limiter
- [x] The setup route is `GET` only and read-only: its answer contains no key, key prefix, key name or key ID, and
      the number of API keys of the user is the same before and after any number of calls (test)

### No new key-creation endpoint (user's constraint, D6)
- [x] **No new endpoint that creates keys exists.** Compared with `84ffef1`, the route list of the router has no
      new method + path pair whose handler creates an API key: the only routes that create one are still
      `POST /api/api-keys` and `POST /api/skills/food-log/download`
- [x] `apikeyservice.CreateKey` has exactly the two non-test callers it has at `84ffef1`
      (`internal/handlers/apikey/handler.go` and `internal/services/skill/service.go`); the MCP packages, the
      setup route and every MCP tool neither call it nor receive the API key service for writing; no other code
      inserts into the API keys table
- [x] No MCP tool creates, lists, revokes or deletes keys
- [x] A key created by `POST /api/api-keys` with `{"name": "Claude MCP 2026-12-03 14:05 UTC"}` and no
      `expiry_days` answers 201 with `expires_at: null`, is listed by `GET /api/api-keys` with that name, and
      authenticates on `/api/mcp` and on `/api/v1` (test on the wired server)

## Frontend

- [x] Settings → AI shows the existing download block unchanged (texts, button, install steps, warning) and below
      it the "Connect via MCP" block
- [x] The connector instructions come first and follow the dialog: connector name, URL, Authentication =
      "No sign-in" (with the hint not to choose a "Sign in" option), one request header named `x-api-key` whose
      value is the key, "Required" checked. The Claude Code command comes second and is visually subordinate
- [x] Separate copy buttons for the connector name, the URL, the bare key and the Claude Code command; each copies
      exactly its own text (the key button copies the key only, no header name, no quotes, no whitespace) and gives
      the feedback used on the API Keys tab
- [x] Before a key is created the key box and the command show the placeholder `YOUR_API_KEY`
- [x] **The button's request is the existing `POST /api/api-keys`**: one click on "Create a key" sends exactly one
      request, `POST /api/api-keys`, through the existing `apiKeysService.createKey`, with the body
      `{"name": "Claude MCP YYYY-MM-DD HH:MM UTC"}` and **no `expiry_days` field** (seen in the network tab or a
      test); no other request that creates a key is sent, and the frontend has no new key-creation API method
- [x] The name uses the current time in UTC (checked with a browser in a non-UTC time zone), zero-padded, and is
      the same in all 4 locales
- [x] The key box and the command then contain the `key` of that response; the key appears on the API Keys tab
      without a reload, with its name and without an expiry date, and can be revoked and deleted there like any
      other key
- [x] The button is disabled while its request runs: a double click creates one key
- [x] After leaving the tab or reloading the page the key is no longer shown; it is in neither `sessionStorage`
      nor `localStorage` nor the console
- [x] The notes are present: the key is shown only now and Claude does not show it again; every click creates a
      new key; **replacing or deleting the key means removing the connector and adding it again**; the request
      header section is a beta feature of Claude and may be missing; where the skill is not loaded the tools still
      work and the zip gives the full rules; the secret warning
- [x] A failed key creation or a failed load of the setup information shows a fixed localized message, not the
      server's text
- [ ] The command copied from the UI, run in a shell with Claude Code >= 2.1.331, adds the server; the tools and
      the skill `kkal-tracker-food-log` are available in the session
- [x] All new strings exist in `en_US`, `uk_UA`, `ru_UA`, `bg_BG` (the same key set in every locale), none is
      hardcoded
- [x] At 1280 px and 375 px in the 4 languages there is no horizontal page overflow; the command stays inside its
      box
- [x] No inline script, no external host; the CSP is unchanged
- [x] `npx tsc --noEmit -p tsconfig.app.json`, `npm run lint` (0 errors) and `npm run build` pass

## Documentation

- [x] `docs/api.md` describes `/api/mcp` (auth with both headers, no OAuth and the 404 of the discovery paths, the
      two rate limits, tools with arguments and results, the result cap and the behaviour at it, skills extension,
      exclusions) and the setup route
- [x] `docs/features.md` describes the connector as the primary way and Claude Code as the second, states that
      the skill on Claude web and mobile is best-effort with the zip as the supported channel for the full rules,
      and that a connector's key is replaced only by re-adding the connector
- [x] `docs/features.md`, `docs/architecture.md` and `AGENTS.md` describe the MCP delivery, the two renderings of
      the one template, the golden files, the `SKILL_VERSION` rule for both renderings and the pinned
      pseudo-version as a follow-up; nothing in them contradicts the code

## Integration

- [x] Smoke test on the wired server with the SDK client: register → activate → login → create a key → initialize
      on `/api/mcp` → `skills/list` → read and verify `SKILL.md` → `list_ingredients` → `add_meal` → `get_totals`
      → `add_weight` → the same data is visible through `/api/v1` and the web routes of that user
- [x] One user, both deliveries at once: a meal logged with the downloaded zip client is seen by `list_entries` and
      `get_totals`, and a meal logged with `add_meal` is seen by `kkal_client.py entries` and `totals`
- [x] `go test -race` on the changed packages is green
- [ ] The Docker image builds with the pinned SDK pseudo-version
- [ ] On the development server through the ingress: Claude Code connects with the UI command, lists the skill,
      logs a meal and shows the meal and day table; the zip skill of the same server still logs a meal

## Manual checks after the deploy (with the user's Claude account; results written into `status.md`)

- [ ] claude.ai "Add custom connector" with `https://kcal.peskov.info/api/mcp` typed in: "Sign in now" is no longer
      marked "Detected" (if the dialog shows something else, it is recorded and the next criterion decides)
- [ ] The connector is added by following the UI steps word by word ("No sign-in", header `x-api-key`, the key from
      the block) and Claude lists the tools of the tracker; no sign-in window appears
- [ ] Claude **on the web**: "log a meal" through the connector stores the entries (visible in the diary) and the
      reply reports the meal and the day totals of `get_totals`
- [ ] Claude **on a phone** (iOS or Android app), same connector: a tool call works (e.g. today's totals or a
      weigh-in)
- [ ] Claude Code >= 2.1.331 on production: the skill appears as `<server>:kkal-tracker-food-log` and a meal is
      logged with it
- [ ] Key rotation as the UI describes it: after the key is deleted on the API Keys tab the connector's calls
      fail with an authentication error; removing the connector and adding it with a new key restores it
- [ ] The zip skill downloaded from production after the release logs a meal
- [ ] The test data and any test key are removed

**Recorded, not a pass/fail gate** (the outcome is written into `status.md` and into `docs/features.md` if it
changes what the user is told):

- Whether the skill appears in Claude on the web as `claude_ai_<Name>:kkal-tracker-food-log`, and whether a reply
  follows its format (the table) there
- The same in the mobile app
- How Claude behaves with a production and a development connector added side by side (skill names, which tools it
  picks for a message that names the dev tracker)
- The request counts of one connector conversation start and one meal logging (for the limiter constants)
