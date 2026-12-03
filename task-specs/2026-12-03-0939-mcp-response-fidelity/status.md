# Task Status: MCP response fidelity

## Current Phase
**Phase**: `done`
**Assigned to**: —
**Updated**: 2026-12-03

Chain (backend only): Backend Dev → Backend Review → Security Review → QA Review → BA Acceptance → DevOps.

BA acceptance (2026-12-03): accepted. 46 of the 47 criteria are met and checked in `acceptance-criteria.md`, none
is unmet, 1 is open: the user's approval of the two changed zip sentences. The criteria were checked against the
code and the named tests; the BA session cannot run commands, so the test runs (`go vet`, `go test`, race) and the
`git diff` statements (no change in `kkal_client.py`, `web/`, `migrations/`) are taken from the developer, review
and QA records below.

**User decisions of 2026-12-03 (all three answered; the list below is kept for the record)**: the two changed zip sentences are approved; "tell them the date it prints" became "tell them the version it prints" (zip golden hash `cd553426...`); `list_ingredients` keeps its 6 significant digits.
1. Approval of the wording of the two changed zip sentences (the diff is in the developer report below). Until
   then the new `zipGoldenSHA256` pins a text the user has not approved.
2. Whether the zip sentence "tell them the date it prints" becomes "version". The version a downloaded client
   prints is now `<date>+<commit>`, so "date" is no longer exact; changing it is a third changed zip sentence
   (golden file and hash again). The MCP rendering already says "version".
3. `list_ingredients` shows 6 significant digits while `add_ingredient` / `edit_ingredient` show the stored value
   in full (developer report, audit of computed floats). Proposed: a separate follow-up task, because the table is
   shared with the zip client.

**For the DevOps step**: build the Docker image (the `SKILL_COMMIT` build argument in `Dockerfile` and
`build-and-push.sh` was not run by anyone yet) and check that the built binary shows `<date>+<commit>`. No release
unless the user asks.

## Backend developer report (2026-12-03)

### Root cause of item 1
`WeightHistoryRepositoryImpl.Create` and `Update` (`internal/repositories/weight_history.go`) did not answer with
the row they wrote but with a struct built in Go: `Create` put `time.Now()` into `RecordedAt` and `CreatedAt` (the
`recordedAt` it had just inserted was ignored), `Update` left `CreatedAt` empty (`0001-01-01T00:00:00Z`). The
repository is shared, so the website, `/api/v1/weight`, the zip client and the MCP tools all got these answers.
Fix: both statements are now `INSERT` / `UPDATE ... RETURNING id, user_id, weight, recorded_at, created_at`
(`queries.go`, both dialects) and the answer is the scanned row. Reproduced first: the new repository and
end-to-end tests fail on the old repository (`recorded_at` = now with nanoseconds, `created_at` zero) and pass now.

### Audit per write tool (verified by running, `internal/server/mcp_fidelity_test.go`)
| Tool | Finding |
|------|---------|
| `add_weight` | **Wrong, fixed** in the repository (`RETURNING`). The answer equals the object of `list_weights` (exact JSON text): a past day gives `2020-01-01T00:00:00Z`, `created_at` is the column value in whole seconds |
| `edit_weight` | **Wrong, fixed** in the repository (`RETURNING`). `created_at` is the one of the entry (checked with an entry backdated to 2019-12-31 08:30:00), unchanged by the edit; a missing or foreign id is still `Weight entry not found` (no row returned → `ErrNotFound`) |
| `add_meal` | **Correct as is, no code change.** Every entry equals the entry of `list_entries` as exact JSON, `meal_datetime` as the identical string, measured with `+02:00`, `-05:00`, `Z`, fractions of a second (`.123456+03:00`) and without `meal_datetime`. The service converts the time to UTC before the insert (`service.go:232`), so the passed value and the stored one have the same text; a meal "now" has nanoseconds in both (`2026-12-03T09:50:06.625409317Z`). Also run with `TZ=Europe/Kyiv` and `TZ=America/New_York`: equal. The atomic behaviour and its tests are untouched |
| `edit_entry` | **Correct as is.** `entry` equals the entry of `list_entries` after a weight change and after a change of `meal_datetime` with an offset |
| `add_ingredient` | **Correct as is** for id, name, the five values and `times_used` against the row of `list_ingredients` (also for a food that was logged before: `times_used` 1). See the open point about more than 6 significant digits below |
| `edit_ingredient` | **Correct as is** for id, name and the five values, also after a rename |
| `set_goal` | **Correct as is.** With a deadline the text equals the next `get_goal` byte for byte; without one every field except `estimated_completion` is equal and the estimate is the same day |

`POST` / `PUT /api/v1/weight` and `/api/weight` answer the object `GET` returns (exact JSON), `user_id` still there
(`TestWeightWriteAnswersAreTheStoredRows`); the zip client prints the same (`TestWeightWritesOfBothDeliveriesAnswerTheStoredRow`).

### Audit of computed floats in the other tool answers
- `get_report`: `weight_history[].weight` is a raw average (`sum / n`): **rounded to 2 decimals in the tool when the
  day has more than one weigh-in**; a day with one weigh-in shows that stored value unrounded (D4: stored values are
  never rounded). The tool knows the number of weigh-ins from a new unserialized field
  `reports.WeightDataPoint.Entries` (`json:"-"`); `/api/v1/reports/data` is unchanged. `calories` is an `int`.
- `get_totals`: every number is an `int` (exact decimal arithmetic in the service). Nothing to round.
- `add_meal` / `edit_entry`: `calories`, `total_calories`, `day_total_calories` are `int`; `weight`,
  `kcal_per_100g` and the nutrients are stored values. Nothing to round.
- `get_goal` / `set_goal`: `weight_to_go`, `weight_lost` (2), `trend.start_weight` (2), `trend.kg_per_day` (4),
  `daily_deficit_needed` (0) are rounded in `mcpserver/output.go`; `progress_percent` has one decimal from the
  service; `target_weight`, `current_weight`, `initial_weight_at_goal` are stored and untouched.
- `get_metrics`: `bmr` and `tdee` whole numbers; `bmi` has one decimal from the service.
- `get_profile`, `list_weights`, `list_entries`: stored values only.
- `list_ingredients`: stored values, printed with 6 significant digits (`%g`, the table of the skill client, pinned
  by `TestMCPAndTheSkillClientShareTheData`: 44.123456789 → `44.1235`). **Not changed, open point**: a stored
  value with more than 6 significant digits (e.g. 514.2857142857143 from a per-portion conversion) is shown in full
  by `add_ingredient` / `edit_ingredient` and shortened in the table. Changing it would change the table of both
  deliveries or break their parity, and the zip client must not change in this task. Needs a decision.

### Answers to the developer questions
1. **`RETURNING`**, one statement per write (bundled SQLite 3.54.1 in `modernc.org/sqlite` v1.62.0; needs 3.35).
   R1.2: there is no second query, so no read-back that can fail after the write. The scan of the returned row is
   the only step after the write; it fails only for a row no read could scan either.
2. The marker comes from the metrics service: `HealthMetrics.ActivityLevelSource` (`json:"-"`), `profile` or
   `default`, set where the multiplier is chosen. One source of truth, no second profile read; the JSON of
   `/api/metrics` and `/api/v1/metrics` is byte-identical (pinned literals in the tests). A stored level without a
   multiplier cannot be created in SQLite (a CHECK constraint on `users.activity_level`), so that branch is covered
   by a unit test of the service (`internal/services/metrics/service_test.go`).
3. `estimated_completion` is `time.Now().AddDate(...)` serialized as RFC 3339 with nanoseconds in the server's
   zone (`2027-03-04T09:49:52.3296671Z`). Not changed; it does not break R6.2 (compared apart, same day).
4. Yes: a read of `meal_datetime` returns exactly the string of the write (see `add_meal` above).

### Modified existing tests, each with its reason
- `TestMCPWeights` (`mcp_tools_test.go`): the byte comparison of `list_weights` with `GET /api/v1/weight` now
  removes `user_id` from the route's entries (`weighInsAsTool`, which also fails if the route loses `user_id`).
- `TestMCPGoalProfileMetricsReport` (`mcp_tools_test.go`): `get_goal` is compared with the route's answer after the
  allowed rounding (`goalAsTool`); `get_metrics` with the route's answer plus whole calories and
  `activity_level_source: "profile"` (`metricsAsTool`); `get_profile` is still compared as it is.
- `TestMCPAndTheSkillClientShareTheData` (`mcp_parity_test.go`): `list_weights` vs the client's `weights` output
  without `user_id` (two comparisons). Everything else in the test is unchanged.
- `TestV1WeightHistory` (`v1_mirror_test.go`): the comment "the answer carries the current time" is corrected and
  the `POST` answer is now also checked for the day that was sent.
- `mcpSession.call` (`mcp_test.go`, shared helper): every tool answer of every test, result or error, must not
  contain `user_id`.
- Comments only: `internal/skill/skill_test.go`, `internal/skill/template_test.go`,
  `internal/server/skill_api_test.go` (the zip golden file is no longer "SKILL.md of commit 84ffef1");
  `template_test.go` also has the new `zipGoldenSHA256`.
No other existing test needed a change.

### Diff of `internal/skill/testdata/zip_production.golden.md`
New sha256: `f533c34419e3b745be4f797457d9f6558f17525dc032102d1fb8a89f136c4631` (was `5eec71d9...`). **The wording
is not approved by the user yet.**
```diff
diff --git a/internal/skill/testdata/zip_production.golden.md b/internal/skill/testdata/zip_production.golden.md
index 50cf42e..d364926 100644
--- a/internal/skill/testdata/zip_production.golden.md
+++ b/internal/skill/testdata/zip_production.golden.md
@@ -294,7 +294,7 @@ python scripts/kkal_client.py delete-ingredient 94
 Use it when the user reports or asks about their weight: "вешу 79.4", "сегодня 80 ровно", "запиши вес 80 за вчера", "исправь вчерашний вес", "удали взвешивание", "какой у меня вес", "сколько я весил в марте". Weights are in kilograms.
 
 - **Show** ("какой у меня вес", "как менялся вес") → `weights`. It prints the weigh-ins of the last 30 days, oldest first, each with its `id`, `weight` and `recorded_at`; `--from` / `--to` name another period, `--all` gives the whole history, newest first. The current weight is the weigh-in with the latest `recorded_at`.
-- **Record** ("вешу 79.4") → `add-weight --weight 79.4 --date YYYY-MM-DD`. `--date` is required and is the user's **local calendar day**: today in the user's time zone, unless the user names another day ("за вчера", "в понедельник было 80"). Do not use the UTC date: early in the morning east of UTC it is still yesterday there, and the weigh-in would land on the wrong day. If you do not know the user's current date, ask. The weigh-in is stored on that day without a time of day, the same way the website stores it. The `recorded_at` of the answer is the current time, not the stored one: the day of the entry is the one you passed, so do not read it from the answer; `weights` shows the stored day.
+- **Record** ("вешу 79.4") → `add-weight --weight 79.4 --date YYYY-MM-DD`. `--date` is required and is the user's **local calendar day**: today in the user's time zone, unless the user names another day ("за вчера", "в понедельник было 80"). Do not use the UTC date: early in the morning east of UTC it is still yesterday there, and the weigh-in would land on the wrong day. If you do not know the user's current date, ask. The weigh-in is stored on that day without a time of day, the same way the website stores it. The answer is the stored weigh-in, the same as in `weights`: the first 10 characters of its `recorded_at` are the day you passed.
 - **One weigh-in per day is the norm, but the server accepts several.** Before adding one for a day that may already have a weigh-in (the user names a past day, corrects themselves, or you already recorded a weight in this conversation), run `weights --from DAY --to DAY` with that day. Pass the day explicitly: the default period of `weights` ends at the UTC date and can miss the user's local today. If the day already has a weigh-in, ask whether to correct it (`edit-weight`) instead of adding a second one; add the second one only when the user wants both.
 - **Correct** ("исправь вчерашний вес на 79.8", "это было не сегодня, а вчера") → `edit-weight ID --weight KG --date YYYY-MM-DD`. The server replaces both values, so both options are always required: take the one the user did not change from `weights` (the date is the first 10 characters of `recorded_at`, the day that was passed when the weigh-in was recorded). Find the `id` in `weights`; when several weigh-ins could be the one the user means, ask rather than guess.
 - **Delete** only on the user's explicit request ("удали взвешивание", "убери вчерашний вес") → `delete-weight ID`. Never delete a weigh-in to "replace" it: correct it with `edit-weight`.
@@ -326,6 +326,7 @@ Use `profile` and `metrics` for questions about the user's data and body numbers
   - `bmr`: basal metabolic rate, kcal per day at rest; `tdee`: total daily energy expenditure, kcal per day with the `activity_level` of the profile (`sedentary`, `lightly_active`, `moderate`, `very_active`, `extra_active`);
   - `health_status`: `below_healthy_weight`, `healthy_weight`, `above_healthy_weight`, `significantly_above_healthy_weight`, or `incomplete_data`.
 - A key that is absent was not calculated. `incomplete_data` means the BMI could not be calculated: it needs the height and at least one weigh-in. `bmr` and `tdee` also need the age and the gender. Run `profile` to see which of them is `null` and tell the user what to fill in: the weight with `add-weight`, everything else on the website.
+- When the profile has no activity level (`activity_level` is `null` in `profile`), `tdee` is calculated for `sedentary` and `activity_level` shows `sedentary`: say that this is an assumption, not the user's choice, and that the activity level is set on the website.
 - Translate the codes into the user's language; give the numbers as they are, without medical advice the user did not ask for.
 - The name and the email are personal data: show them only when the user asks for them.
 - **The skill cannot change the profile.** When the user asks to change the name, age, height, gender, activity level or language, say that this is done on the website, on the Profile page, and do not try another way. The weight in the profile is the latest weigh-in: change it with `add-weight` or `edit-weight`.
```

### `SKILL_VERSION` (D6 as replaced by the user's decision of 2026-12-03)
- In the repository: `"2026-12-03"`, a plain date; `kkal_client.py` has no diff.
- Build-time suffix: `internal/skill.TemplateCommit` (`internal/skill/version.go`), set by `make build` and by
  `build-and-push.sh` → `Dockerfile` (`--build-arg SKILL_COMMIT`). Effective version `<date>+<commit>` in the zip
  client (its `SKILL_VERSION` line is rewritten by `Render`) and over MCP (skill text, server version). Checked
  with `make build`: the binary has `-X ...TemplateCommit=8ef32b6`.
- Validation `^[0-9a-f]{7,40}$`; an invalid value → no suffix and one warning at startup (the value is not logged).
- Nothing parses the version as a date: the client only prints it, the frontend does not read it, the tests compare
  it as a string. The MCP sentence "tell them this date" became "tell them this version" (MCP block only). The zip
  sentence "tell them the date it prints" was **left**: changing it would change the zip text beyond the two
  approved sentences.
- **Not done**: `.agents/skills/deploy/SKILL.md` (step 4 describes the build) was not edited by the developer; a
  proposed addition: "passes the skill template commit as `--build-arg SKILL_COMMIT`". `Dockerfile` and
  `build-and-push.sh` were changed on the orchestrator's instruction although Docker is outside the backend
  developer's scope: the image build was **not run**; the DevOps step should check it.

### Not done / to check
- The dev server was not started: the behaviour is covered by the end-to-end tests on the wired server.
- No migration, nothing under `web/` or `migrations/` changed. Nothing was committed.

## User decisions and approvals
- Wording of the changed zip sentences (R5.2, R5.3): pending (the diff is in the developer report above)
- Skill version (D6): decided by the user on 2026-12-03, relayed by the orchestrator: date + commit id added at
  build time (`requirements.md`, D6 as replaced)

## Phase History
| Date       | Phase       | Agent            | Notes                                                                  |
|------------|-------------|------------------|------------------------------------------------------------------------|
| 2026-12-03 | analysis    | business-analyst | Spec written from the code at `c699ba7` and the user's brief; decisions D1–D7 in `requirements.md` |
| 2026-12-03 | backend-dev | business-analyst | Ready for development                                                  |
| 2026-12-03 | backend-review | backend-developer | Implemented R1-R7 and D6 as replaced; `go vet`, `go test ./...` green; zip wording awaits the user |
| 2026-12-03 | backend-dev | backend-code-reviewer | Returned: `rounded` can print `-0`; suggestions |
| 2026-12-03 | backend-review | backend-developer | Review issues fixed, resubmitted |
| 2026-12-03 | backend-dev | backend-code-reviewer | Review iteration 1: issues in `agent-reviews/backend-review.md` |
| 2026-12-03 | security-review | backend-code-reviewer | Backend re-review clean (negative zero fixed, scan helper, docs); report deleted |
| 2026-12-03 | qa-review | security-reviewer | Security review clean: UPDATE ... RETURNING scoped by user_id, no user_id in MCP answers, build-time commit validated; go.mod/go.sum untouched; no report |
| 2026-12-03 | backend-dev | qa-engineer | QA: all checks green (vet, test, race), 35 of 37 mutations killed; returned for two test gaps (the 4 decimals of `kg_per_day` are not pinned; a failing `edit_weight` is untested). Report: `agent-reviews/qa-review.md` |
| 2026-12-03 | security-review | backend-code-reviewer | Backend review of the test-only round after QA and the commit id check in `build-and-push.sh`: clean, no report |
| 2026-12-03 | qa-review | security-reviewer | Security re-review of the delta (tests, commit id check in `build-and-push.sh`): clean, no report |
| 2026-12-03 | ba-acceptance | qa-engineer | QA re-review clean: both former mutation survivors are caught (`kg_per_day` with 3 decimals; a database error of `Update` answered as not found); `go vet`, `go test ./...` green, short race pass green; report deleted |
| 2026-12-03 | devops | business-analyst | BA acceptance: accepted, 46 of 47 criteria met, 0 unmet; 1 open (user approval of the zip wording). Three items wait for the user and block only the commit; the image build is a DevOps check |
| 2026-12-03 | done | orchestrator | Released as v5.20.1 (image built from master, skill commit suffix 9fb83cf); pod Running, no errors in the log. Tool calls with a key on production are left to the user |

## Review Iterations
- **Iteration 1**: 2026-12-03 — backend review: returned to the developer. `rounded` can answer `-0` (`mcpserver/output.go`); the `deploy` skill does not mention `SKILL_COMMIT`. Report: `agent-reviews/backend-review.md`
- **Iteration 2**: 2026-12-03 — backend re-review: clean. `go vet`, `go test ./...` green; passed to the security review
- **Iteration 3**: 2026-12-03 — security review: clean, no report; passed to QA
- **Iteration 4**: 2026-12-03 — QA review: returned to the developer for two test additions, no production code change needed. Report: `agent-reviews/qa-review.md`
- **Iteration 5**: 2026-12-03 — QA returned test gaps only; no production code changed. Added by the backend
  developer: the 4 decimals of `kg_per_day` pinned through `toGoalProgress` (-0.1/7 → -0.0143; `kgPerDayDecimals`
  = 3 now fails `TestGoalProgressOutput`); `edit_weight` with a failing database answers `Failed to update weight
  entry` (`TestMCPKeysAndInternalErrorsDoNotLeak`) and the repository returns the database error, not
  `ErrNotFound` (`TestWeightHistoryWriteErrors`); the build-commit warning is logged exactly once; an invalid
  build commit on the wired server still serves both skills without a suffix
  (`TestSkillVersionWithAnInvalidBuildCommit`). `go vet ./...` and `go test ./...` green.
- **Iteration 6**: 2026-12-03 — backend review of the QA test round: clean. `go vet`, `go test ./...` green; passed to the security review
- **Iteration 7**: 2026-12-03 — security re-review of the delta: clean, no report; passed to QA
- **Iteration 8**: 2026-12-03 — QA re-review: clean, no report; passed to BA acceptance
- **BA acceptance**: 2026-12-03 — accepted, no criterion unmet; 1 criterion waits for the user; `status.md` → `devops`
