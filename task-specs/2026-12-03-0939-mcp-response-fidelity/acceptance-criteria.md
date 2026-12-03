# Acceptance Criteria: MCP response fidelity

BA acceptance 2026-12-03: 46 of 47 met, 0 unmet, 1 open (the user's approval of the zip wording, which blocks the
commit, not the acceptance). Checked against the code and the tests named in `status.md`; test runs and `git diff`
results are taken from the review and QA records there.

## Backend

### Write answers are the stored row (R1)
- [x] `add_weight {"weight":100,"date":"2020-01-01"}` answers `recorded_at` `2020-01-01T00:00:00Z` and a
      `created_at` equal to the one `list_weights` shows for that id (not a time with nanoseconds of "now")
- [x] `edit_weight` of an existing weigh-in answers its real `created_at` (never `0001-01-01T00:00:00Z`), unchanged
      by the edit, and the `recorded_at` of the new day
- [x] For `add_weight` and `edit_weight` the answer object equals the object of the same id in `list_weights`
- [x] `WeightHistoryRepositoryImpl.Create` (with and without a date) and `Update` return exactly what a read of the
      row returns; repository tests cover both
- [x] `edit_weight` of a missing or foreign id is still the tool error `Weight entry not found`; nothing is changed
- [x] `POST /api/v1/weight` and `PUT /api/v1/weight/:id` answer the same values as `GET /api/v1/weight` for that
      entry; a request without `recorded_at` still stores the current time
- [x] `add_meal`: every entry of the answer equals the entry of the same id in `list_entries`, `meal_datetime` as
      the identical string: with a `meal_datetime` that has a UTC offset, and without one
- [x] `edit_entry`: `entry` of the answer equals the entry in `list_entries`
- [x] `add_meal` is still atomic (a rejected item stores nothing) and its existing tests pass unmodified
- [x] `add_ingredient` and `edit_ingredient`: id, name, kcal and the nutrients (and `times_used` for
      `add_ingredient`) equal the row of `list_ingredients` (for values of up to 6 significant digits; the table
      shortens longer ones, see the open point in `status.md`)
- [x] `set_goal` equals the next `get_goal`: the whole answer with a deadline; every field except
      `estimated_completion` without one
- [x] `status.md` states the audit finding for each of the seven write tools and a short root cause of item 1

### No `user_id` (R2)
- [x] The answers of `list_weights`, `add_weight` and `edit_weight` are `{id, weight, recorded_at, created_at}`:
      the raw text does not contain `user_id`
- [x] No answer of any of the 19 tools contains `user_id`
- [x] `GET` / `POST` / `PUT /api/v1/weight` and `/api/weight` still return `user_id`

### Activity level marker (R3)
- [x] Profile without an activity level (`get_profile` → `"activity_level":null`), otherwise complete:
      `get_metrics` has `"activity_level":"sedentary"` and `"activity_level_source":"default"`
- [x] Profile with an activity level: `"activity_level_source":"profile"` and that level
- [x] Profile without age or gender (no `tdee`): neither `activity_level` nor `activity_level_source`
- [x] `GET /api/v1/metrics` and `GET /api/metrics` return the same JSON as before the task (no new key)
- [x] The `get_metrics` tool description explains `activity_level_source` and the assumption

### Rounding (R4)
- [x] `get_metrics`: `tdee` and `bmr` are integers (a TDEE of `2872.7999999999997` is `2873`)
- [x] `get_goal` and `set_goal`: `trend.start_weight` has at most 2 decimals (`144.17000000000002` → `144.17`),
      `trend.kg_per_day` at most 4 (`-0.05500000000000114` → `-0.055`), `weight_to_go` and `weight_lost` at most 2,
      `daily_deficit_needed` is an integer or `null`
- [x] Stored values are not rounded: `current_weight` of `get_goal` equals the `weight` of the latest weigh-in in
      `list_weights`
- [x] No tool answer in the tests contains a number with more decimals than the rule allows; the audit of the
      other tools (`get_report`, `get_totals`, `add_meal`) is recorded in `status.md`
- [x] `GET /api/v1/profile/goal` and `GET /api/v1/metrics` return the same values as before the task

### Skill text (R5)
- [x] The `add_weight` tool description no longer says that `recorded_at` is the current time
- [x] `SKILL.md`, Weight → Record, has the new sentence; the old one is gone from all three renderings
- [x] `SKILL.md` documents the assumed `sedentary` level in both renderings and `activity_level_source` in the MCP
      rendering only
- [x] (D6 as replaced) `SKILL_VERSION` in `skills/kkal-tracker-food-log/scripts/kkal_client.py` is the plain date
      `2026-12-03`: `git diff` shows no change in the client
- [x] (D6 as replaced) A build with a valid commit id in `internal/skill.TemplateCommit` (7-40 hex characters)
      shows `<date>+<commit>` in both deliveries: `kkal_client.py version` of a downloaded zip prints it, and the
      MCP skill text and the MCP server version state it. Without the variable (tests, plain `go build`) there is
      no suffix and the golden files and the pinned zip hash are unchanged by it. An invalid value gives no suffix
      and one warning in the log, and both skills are still served
- [x] (D6 as replaced) `build-and-push.sh` passes `--build-arg SKILL_COMMIT` (the last commit that changed
      `skills/kkal-tracker-food-log/`), the `Dockerfile` puts it into `-ldflags`, `make build` passes the same
      flag; `AGENTS.md`, `docs/architecture.md` and `docs/infrastructure.md` describe the format and the build
      (the image build itself was not run: a check of the DevOps step)
- [x] The two MCP golden files were regenerated with `-update-golden`, not edited by hand
- [x] The diff of `zip_production.golden.md` contains only the sentences of R5.2 and R5.3 and is shown in
      `status.md`; `zipGoldenSHA256` is the hash of the new file and its comment is correct
- [x] The user approved the wording of the changed zip sentences (recorded in `status.md`)
      — **open, waits for the user; blocks the commit, not the acceptance**

### Existing behaviour and quality
- [x] No web or `/api/v1` answer changed its JSON shape (fields, types, presence): `git diff` shows no change in the
      DTOs and models those routes serialize, apart from fields that are not serialized
- [x] The skill client tests (`internal/server/skill_client_test.go`, `mcp_parity_test.go`) and the smoke test pass
- [x] Every modified existing test is listed in `status.md` with its reason; none was changed to hide a regression
- [x] No migration, no change in `migrations/`; no stored value is rewritten
- [x] Internal errors are still not exposed: a failing write or read-back answers the generic message of the tool
- [x] `go vet ./...`, `go test ./...` and `go test -race` on the changed packages are green

### Docs (R7)
- [x] `docs/api.md` no longer says that the weight `POST` answer carries the current time or that the `PUT` answer
      has a zero `created_at`; the MCP section describes the weigh-in fields, the marker and the rounding
- [x] `docs/architecture.md` ("MCP endpoint", "Agent skill template") and `docs/features.md` match the code
- [x] English only; no comment in the code or the tests still describes the old answers

## Frontend
- [x] Not applicable: no file under `web/` changed

## Integration
- [x] One MCP session on the wired server: `add_weight` for a past day → `edit_weight` → `list_weights`; each write
      answer is the object the list shows, without `user_id`
- [x] The zip client against the same server: `add-weight` and `edit-weight` print the stored `recorded_at` and
      `created_at`, with `user_id` as before; every other command prints what it printed before
- [x] No release was made in this task without the user's request
