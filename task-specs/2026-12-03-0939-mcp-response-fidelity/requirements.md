# MCP response fidelity: tool answers show what is stored

## Overview
The MCP server shipped in v5.20.0. An end-to-end run of all 19 tools stored the data correctly, but several tool
answers do not show what is stored: write answers carry times that were never written, the weight tools expose
`user_id`, `get_metrics` assumes an activity level without saying so, and computed numbers are printed with float
noise. An AI client reads these answers as facts, so a wrong answer becomes a wrong statement to the user.

This is a bug fix (backend only). The user's brief is the approved requirement; this file turns it into rules.

**Standing requirement of the user: existing functionality must not break** — the website, `/api/v1`, the zip
skill and its client `kkal_client.py`. The JSON *shape* (field names, types, presence rules) of every web and
`/api/v1` answer stays as it is. Values change only where they are wrong today (R1).

## Current State (from the code at `c699ba7`)

### Item 1: write answers
| Tool | Path | Answer is built from | Finding |
|------|------|----------------------|---------|
| `add_weight` | `weight.Service.CreateWeightEntry` → `WeightHistoryRepositoryImpl.Create` (`internal/repositories/weight_history.go`) | a struct with `RecordedAt: time.Now()`, `CreatedAt: time.Now()` | **Wrong**: the `recordedAt` that was inserted is ignored; `created_at` is not the column value |
| `edit_weight` | `UpdateWeightEntry` → `Update` (same file) | a struct without `CreatedAt` | **Wrong**: `created_at` is `0001-01-01T00:00:00Z` |
| `add_meal` | `calorie.Service.CreateMeal` → `CalorieEntryRepositoryImpl.CreateMeal` | the inserted values, on purpose ("a committed meal can never be reported as failed"); `meal_datetime` is the Go value that was passed (nanoseconds when the meal is "now") | **Not audited**: whether a later read returns the identical `meal_datetime` (precision, zone form) |
| `edit_entry` | `UpdateMealEntry` → `CalorieEntryRepositoryImpl.Update` → `GetByID` | the stored row | Expected correct; **to confirm** |
| `add_ingredient` | `AddIngredient` → `CreateUserIngredient` → `GetUserIngredientByID`, then `withUsage` (the row of the list) | the stored row | Expected correct; **to confirm** |
| `edit_ingredient` | `PatchIngredient` → `UpdateUserIngredient` → `GetUserIngredientByID` | the stored row | Expected correct; **to confirm** |
| `set_goal` | `SetWeightGoal`, then `goalProgress()` = the code of `get_goal` | a fresh read | Expected correct; **to confirm**. `estimated_completion` is computed from the clock of each request |

The weight repository is shared: the website (`/api/weight`), `/api/v1/weight` and the zip client get the same
wrong answers. `docs/api.md` documents them as behaviour ("`recorded_at` (and `created_at`) of this answer is always
the current time", "`created_at` of this answer is a zero time"), and so do the skill text (`SKILL.md`, Weight →
Record) and the `add_weight` tool description.

### Item 2: `user_id`
`list_weights`, `add_weight` and `edit_weight` serialize `models.WeightHistory` as is
(`internal/handlers/mcpserver/tools_weight.go`), which has `json:"user_id"`. The food tools go through the DTOs of
`handlers/apidata` and have no such field. `/api/v1/weight` and the website return `user_id` too (documented; the
frontend type `web/src/api/weight.ts` declares it).

### Item 3: activity level
`metrics.Service.GetHealthMetrics` (`internal/services/metrics/service.go`) uses `sedentary` when the profile has
no activity level and returns `activity_level: "sedentary"` with the TDEE, with nothing that tells a default from a
choice. A stored level without a multiplier also gets the `sedentary` multiplier, while `activity_level` still shows
the stored text.

### Item 4: floats
- `tdee` = `bmr * multiplier`, not rounded (`bmr` and `bmi` are)
- `trend.start_weight` and `trend.kg_per_day` of the goal progress are raw least-squares results
  (`profile.Service.weightTrend`); `weight_to_go`, `weight_lost`, `progress_percent`, `daily_deficit_needed` are
  rounded already
- Not audited: other computed numbers in MCP answers (e.g. the daily average weight of `get_report`)

### Tests that pin today's behaviour
`TestMCPWeights`, `TestMCPGoalProfileMetricsReport` (`internal/server/mcp_tools_test.go`) assert that
`list_weights`, `get_goal` and `get_metrics` equal the `/api/v1` answers byte for byte.
`internal/repositories/weight_history_test.go` covers `Update` only. `internal/server/v1_mirror_test.go` reads the
stored day back with `GET` because the `POST` answer "carries the current time".

## Decisions
- **D1. Item 1 is fixed where the wrong value is made**: in the repository, for every client. That is a value
  correction of `/api/v1` and the website, not a shape change, and it is wanted.
- **D2. Items 2, 3 and 4 change the MCP output only.** `/api/v1` and the website keep `user_id`, the unmarked
  default and the raw floats: their JSON must not change in this task. The architecture rule "tools answer with the
  fields of `/api/v1`" gets three documented exceptions.
- **D3. Item 3: keep the default and mark it.** `get_metrics` adds `activity_level_source`: `"profile"` or
  `"default"`. Reason: the TDEE is still useful, omitting it is no simpler (both are MCP-layer changes) and the
  marker lets the model say "assuming a sedentary lifestyle".
- **D4. Rounding rule** (MCP output): kcal → integers; computed kg → 2 decimals; `kg_per_day` → 4 decimals (3 would
  turn 100 g per week, 0.0143, into 0.014 and lose 2% of the pace). **Stored values are never rounded** (the weight
  of a weigh-in, `target_weight`, `current_weight`, `initial_weight_at_goal`, the profile weight): they must equal
  what the read tools show.
- **D5. `meal_datetime`**: the requirement is that writes equal reads. What is stored does not change (out of
  scope), so sub-second digits stay if they are stored.
- **D6 (replaced by a user decision of 2026-12-03, relayed by the orchestrator during development). Skill version
  = date + commit id.** The first version of D6 (use `2026-12-04`, no suffix, no format change) is withdrawn.
  - `SKILL_VERSION` in `skills/kkal-tracker-food-log/scripts/kkal_client.py` stays a plain date in the repository
    and is the real date of the change: `"2026-12-03"`. The regex for the source file stays a plain date.
  - A file cannot contain the id of its own commit, so the suffix is added at build time: a variable set with
    ldflags `-X` (`internal/skill.TemplateCommit`) holds the short id of the last commit that changed the skill
    template (`git log -1 --format=%h -- skills/kkal-tracker-food-log/`). `.git` is not in the Docker context, so
    `build-and-push.sh` computes it and passes `--build-arg SKILL_COMMIT`, and the `Dockerfile` puts it into
    `-ldflags`; `make build` (and Air) pass it too. Without a value (tests, a plain `go build`) there is no suffix
    and everything behaves as before.
  - With the variable the effective version is `<date>+<commit>` (e.g. `2026-12-03+8ef32b6`) in both deliveries:
    the MCP rendering (its text, the server version) and the downloaded zip, where the `SKILL_VERSION = "..."` line
    of the client is rewritten at download like the base URL, so `kkal_client.py version` prints the full version.
  - The injected value is validated strictly (hex, 7-40 characters); an invalid value means no suffix and a logged
    warning, never a broken skill.
  - Golden files and the pinned zip hash are produced without a suffix; tests cover the suffixed renderings (the
    client line of the zip, the MCP version) and an invalid value. Nothing may parse the version as a strict date.
  - Docs: `AGENTS.md` ("Agent skill" rule), `docs/architecture.md`, `docs/infrastructure.md` (build argument), the
    `deploy` skill text if it describes the build.
- **D7. The zip text changes on purpose**, limited to the sentences of R5. The zip client calls `/api/v1`, which
  gets the same repository fix, so the new text is true for it.

## Requirements

### Backend

**R1. Write answers are the stored row.**
1. `WeightHistoryRepositoryImpl.Create` and `Update` return the row as stored (`INSERT/UPDATE ... RETURNING` or a
   re-`SELECT` by id and user; all SQL in `queries.go`): `recorded_at` and `created_at` equal what
   `GetByUserID` returns for that id. `Update` keeps answering `ErrNotFound` for a missing or foreign entry, and
   `Create` / `Update` without a date keep storing the current time.
2. An entry that was written must not be reported as failed because the read-back failed in a way that makes a
   client repeat the write (a second weigh-in). Prefer a single statement (`RETURNING`) or one transaction.
3. Audit `add_meal`, `edit_entry`, `add_ingredient`, `edit_ingredient`, `set_goal` and state the finding per tool
   in `status.md` (correct as is, or what was wrong and how it was fixed). Fix every difference between a write
   answer and the next read at the place that produces the wrong value.
4. `add_meal`: if its answer differs from `list_entries` in any field, return the stored values **without changing
   the atomic behaviour** and without breaking "a committed meal is never reported as failed" (e.g. read inside
   the transaction before the commit).
5. No migration, no change of stored data, no change of validation limits or ingredient semantics.

**R2. No `user_id` in MCP output.** `list_weights`, `add_weight` and `edit_weight` answer `{id, weight,
recorded_at, created_at}` through an MCP-side DTO. `models.WeightHistory`, the web and the `/api/v1` answers are
untouched. No other tool may expose `user_id`.

**R3. `get_metrics` marks the activity level.** Whenever `tdee` is present the answer has `activity_level_source`:
`"profile"` when the level of the profile was used, `"default"` when `sedentary` was assumed (no level in the
profile, or a stored level that has no multiplier). Without `tdee` both `activity_level` and
`activity_level_source` are absent. `/api/v1/metrics` and `/api/metrics` keep their JSON. The tool description of
`get_metrics` explains the marker and tells the model to name the assumption.

**R4. Rounded numbers in MCP output**, per D4, applied at serialization in the MCP layer:
- `get_metrics`: `tdee`, `bmr` as integers
- `get_goal` / `set_goal`: `daily_deficit_needed` integer; `weight_to_go`, `weight_lost`, `trend.start_weight` 2
  decimals; `trend.kg_per_day` 4 decimals
- Audit every other tool answer for computed floats (`get_report` daily averages, `get_totals`, `add_meal` totals)
  and apply the same rule; state the result in `status.md`
- The services keep their values: the website's trend line and `/api/v1` are unchanged

**R5. Skill text and tool descriptions.**
1. `add_weight` tool description: replace "Its recorded_at is the current time, not the stored day: the day is the
   date you passed." with a statement that the answer is the stored weigh-in, as `list_weights` shows it.
2. `skills/kkal-tracker-food-log/SKILL.md`, Weight → Record (outside the variant blocks, both renderings): replace
   the sentence "The `recorded_at` of the answer is the current time, not the stored one: the day of the entry is
   the one you passed, so do not read it from the answer; `<<op "weights">>` shows the stored day." with:
   "The answer is the stored weigh-in, the same as in `<<op "weights">>`: the first 10 characters of its
   `recorded_at` are the day you passed."
3. `SKILL.md`, Profile and health metrics: one shared sentence (true for both deliveries): when the profile has no
   activity level (`activity_level` is `null` in `<<op "profile">>`), `tdee` is calculated for `sedentary` and
   `activity_level` shows `sedentary`: say that this is an assumption and that the level is set on the website.
   The marker `activity_level_source` is described inside an MCP variant block only (the zip answer has no such
   field).
4. `SKILL_VERSION` per D6.
5. Golden files: regenerate the two MCP files with `go test ./internal/skill -update-golden`; replace
   `internal/skill/testdata/zip_production.golden.md` and `zipGoldenSHA256` in
   `internal/skill/template_test.go` on purpose (update the comment that calls the file "SKILL.md of commit
   84ffef1"). **The diff of the zip golden file must contain only the sentences of R5.2 and R5.3**; show the diff
   in `status.md`. The exact wording needs the user's approval before the commit (see Open Questions).
6. `kkal_client.py`: nothing changes in the repository (D6 as replaced: the date stays `2026-12-03`). Its
   commands, output and requests stay; a downloaded copy of a build with a commit id has the suffixed
   `SKILL_VERSION` line.

**R6. Tests.**
1. Repository: `Create` (with and without a date) and `Update` return exactly the row a read returns
   (`recorded_at`, `created_at`, `user_id`, `weight`), `created_at` is not zero and does not change on `Update`.
2. End to end on the wired server (pattern of `internal/server/mcp_tools_test.go`), one assertion per write tool
   that **the write answer equals the next read of the same record**:
   - `add_weight` and `edit_weight` vs the entry in `list_weights`: the JSON objects are equal. Include a past day
     (`{"weight":100,"date":"2020-01-01"}` → `recorded_at` `2020-01-01T00:00:00Z`) and an edit of an entry created
     earlier (`created_at` unchanged, not zero)
   - `add_meal` (every entry, with and without `meal_datetime`, with a UTC offset) and `edit_entry` (`entry`) vs
     the entry in `list_entries`: the JSON objects are equal, `meal_datetime` as the same string
   - `add_ingredient` and `edit_ingredient` vs the row of `list_ingredients`: id, name, the five values,
     `times_used`
   - `set_goal` vs `get_goal`: equal; with a deadline the whole text, without one every field except
     `estimated_completion` (computed from the clock of each request)
3. The same equality for `POST` / `PUT /api/v1/weight` vs `GET /api/v1/weight`, with `user_id` still present.
4. `user_id` appears in the text of none of the 19 tools' answers (at least the three weight tools, checked on the
   raw text).
5. `get_metrics`: a profile without an activity level → `"activity_level":"sedentary"`,
   `"activity_level_source":"default"`; with a level → `"profile"`; incomplete profile → neither key.
   `/api/v1/metrics` has no `activity_level_source`.
6. Rounding: a fixture that produces noise today (e.g. a TDEE of `2872.7999999999997`, a trend of
   `144.17000000000002` / `-0.05500000000000114`) gives `2873`, `144.17`, `-0.055`; no MCP answer of the test run
   contains a number with more decimals than D4 allows. The `/api/v1` answers of the same data are unchanged.
7. Existing tests: the three byte-for-byte comparisons with `/api/v1` (`list_weights`, `get_goal`, `get_metrics`)
   are replaced by comparisons that state the allowed differences (no `user_id`; rounding; the marker) and still
   compare every other field. Tests and comments that describe the current-time answer are corrected. Every
   modified existing test is listed in `status.md` with the reason. No other existing test may need a change:
   if one fails, that is a regression to report, not to adapt.
8. `go vet ./...`, `go test ./...` and `go test -race` on the changed packages are green (`make build-frontend`
   first).

**R7. Docs.**
- `docs/api.md`: the `/api/weight` and `/api/v1/weight` `POST` / `PUT` answers (the two "current time" / "zero
  time" statements go), the MCP tool list (`list_weights` / `add_weight` / `edit_weight` fields, `get_metrics`
  marker, rounding) and the "Results" paragraph (the answer is the `/api/v1` JSON except for the three differences)
- `docs/architecture.md`, "MCP endpoint": the same exceptions to "the fields are those of `/api/v1`"; "Agent skill
  template": the zip golden file is no longer `SKILL.md` of v5.19.0
- `docs/features.md` where it describes these answers or the skill version
- Comments in the code and tests that state the old behaviour

### Frontend
None. The website reads the corrected values through the same fields.

### DevOps
No migration, no new environment variable. No release in this task unless the user asks; the DevOps step asks.

## Subtasks

### Backend Developer
1. Reproduce items 1–4 in failing tests first (R6.1, R6.2, R6.4–R6.6).
2. Fix the weight repository (R1.1, R1.2).
3. Audit the five other write tools; fix what differs; record the finding per tool (R1.3, R1.4).
4. MCP DTO for weigh-ins without `user_id` (R2).
5. Activity marker in `get_metrics` (R3) and rounding in the MCP layer (R4).
6. Tool descriptions, `SKILL.md`, `SKILL_VERSION`, golden files and the pinned hash (R5); put the zip golden diff
   into `status.md`.
7. Remaining tests (R6), docs (R7).
8. Write into `status.md`: a short root-cause summary of item 1, the audit table, the list of modified existing
   tests, the zip golden diff. `status.md` → `backend-review`.

### Reviews
- `backend-code-reviewer`: the fixes, D1/D2 respected (no shape change outside MCP), the audit is complete
- `security-reviewer`: no `user_id` or other internal field in any MCP answer; error paths still hide internal
  errors; no new SQL built from input
- `qa-engineer`: R6 coverage, mutation of each fix fails a test, the zip client tests still pass, race run

## Open Questions

### For the developers (answer in `status.md`)
1. `RETURNING` (SQLite ≥ 3.35; check the version bundled with the `modernc.org/sqlite` of `go.mod`, and its
   current docs) or a re-`SELECT`: which one, and how R1.2 is kept.
2. Where the marker of R3 comes from. Suggested: the service sets a field that is not serialized (`json:"-"`) on
   `HealthMetrics`, so there is one source of truth and no second profile read in the tool; the JSON of the routes
   must be byte-identical to today.
3. `estimated_completion` (goal without a deadline) is `time.Now()` plus days: report how it is serialized. It is
   not changed in this task unless it breaks R6.2.
4. Does a read of `meal_datetime` return exactly the string a write returned (precision, `Z`)? State what was
   measured.

### For the user (through the orchestrator)
1. **Exact wording of the two changed zip sentences (R5.2, R5.3).** The pinned-hash rule asks for the user's
   approval of the changed zip text. The change itself was requested; the wording above is the proposal. Show the
   zip golden diff to the user at the latest before the commit.
2. **`SKILL_VERSION` (D6)**: answered by the user on 2026-12-03: the format becomes date + commit id, added at
   build time (see D6 as replaced).
3. Follow-up, not in this task: `/api/v1` and the zip client still print the raw floats and the unmarked default
   (D2). Extending items 3 and 4 to `/api/v1` would change its values or add a field.
