# Task Status: Weight, weight goal, profile, health metrics and reports in `/api/v1` and in the agent skill

## Current Phase
**Phase**: `done`
**Assigned to**: -
**Updated**: 2026-11-30

All questions for the user are decided (`requirements.md`, "Decisions" D1–D5); nothing is open for the user.

## Developer questions (answered during backend development, 2026-11-30)

- **Q-D1. Registration of weight, metrics and reports: the existing `RegisterRoutes` on `v1Group`** (the preferred
  option; no fallback needed). Echo v5.4.5 (`go.mod`; checked in the module source `group.go` / `router.go` and by
  the tests): a route is a method + path with a plain `HandlerFunc`, so the same handler methods are registered
  under a second prefix without any conflict. `internal/server/server.go`:
  `profileHandler.RegisterV1Routes(v1Group)`, `weightHandler.RegisterRoutes(v1Group.Group("/weight"))`,
  `metricsHandler.RegisterRoutes(v1Group)`, `reportsHandler.RegisterRoutes(v1Group.Group("/reports"))`. Only the
  profile handler got a `RegisterV1Routes` (D2). The sub-groups carry no middleware of their own; the `api-v1`
  limiter and `RequireAPIKey` of `v1Group` apply (`TestV1RateLimitCoversTheNewRoutes`, `TestV1RoutesRequireAPIKey`).
- **Q-D2. Answers on the new paths.**
  - The code before this task (v5.18.0, probed on the wired server with a valid key before the routes were added):
    every one of the ten method + path pairs, and `PUT /api/v1/profile`, answered **404
    `{"message":"Not Found"}`** with `Content-Type: application/json`. Without a key the same paths answered 401
    `{"message":"API key required"}`: the group middleware also runs for unknown paths of the group. This 404 is
    what the older-server tests of the client simulate (plus 405, which the client treats the same).
  - The new server answers `PUT /api/v1/profile` (also `POST`, `PATCH`, `DELETE`) with **404
    `{"message":"Not Found"}`**, not 405: Echo's group answers a path of the group without a matching method
    through the group's not-found route. The tests accept 404 or 405, never 2xx, and check that the profile is
    unchanged (`TestV1ProfileIsReadOnly`, `profile.TestV1RoutesDoNotUpdateTheProfile`).
- **Q-D3. Empty weight list and validator message.**
  - An empty weight list (`GET /weight` with no entries, an empty or malformed range) is the JSON **`null`**, not
    `[]` (a nil slice of the repository). The report lists, in contrast, are `[]` when empty. The skill client
    prints `[]` for `weights` in this case.
  - A validation error is 400 with the validator's text wrapped twice, e.g.
    `{"message":"code=400, message=Key: 'CreateWeightRequest.Weight' Error:Field validation for 'Weight' failed on the 'min' tag"}`
    (`UpdateWeightRequest.Weight` on `PUT /weight/:id`, `WeightGoalRequest.TargetWeight` on the goal; tags
    `required`, `min`, `max`). A missing `weight` / `target_weight` and a value of 0 both fail on `required`.
    Documented in `docs/api.md`.

Other things found during development (documented, not changed, outside the exception):
- `PUT /weight/:id` answers with `created_at` as the zero time (`0001-01-01T00:00:00Z`): the repository does not read
  the row back. `docs/api.md` says so.
- `estimated_completion` of a goal without a deadline is counted from the time of the request, so two reads of the
  same goal differ in this one field (the mirror tests ignore it).
- The integration tests give every request its own client address (`withoutRateLimit` in
  `internal/server/v1_mirror_test.go`), because a scenario has more than the 20 requests of the `api-v1` burst; the
  limit itself is tested separately on every new route.

Chain (full-stack): Backend Dev → Backend Review → Frontend Dev → Frontend Review → Security Review → QA Review →
BA Acceptance → DevOps.

The directory name is kept from the first version of the spec (weight goal only).

## Phase History
| Date       | Phase       | Agent             | Notes                                                                 |
|------------|-------------|-------------------|-----------------------------------------------------------------------|
| 2026-11-30 | analysis    | business-analyst  | First version: weight goal only (`/api/v1/goal`)                      |
| 2026-11-30 | analysis    | business-analyst  | Scope widened by the user: weight, goal, profile, metrics, reports; spec rewritten in place; goal route moved to `/api/v1/profile/goal` |
| 2026-11-30 | analysis    | business-analyst  | User decisions D1–D5 recorded: both weight defects fixed here as the one exception to the hard constraint; profile read-only for API keys (no `PUT /api/v1/profile`, no `set-profile`); `set-goal` and `edit-weight` argument rules confirmed; Settings → AI texts in scope |
| 2026-11-30 | backend-dev | backend-developer | Ready for development after the user's confirmation of the spec (step 2.5) |
| 2026-11-30 | backend-review | backend-developer | Ten `/api/v1` routes registered (existing handlers), F1 and F2 fixed, skill template (client commands, `SKILL.md`, `SKILL_VERSION` 2026-11-30), docs and tests done; Q-D1..Q-D3 answered above; no change in `internal/services/`, no migration; submitted for backend review |
| 2026-11-30 | frontend-dev | backend-code-reviewer | Backend review clean (no report left): the diff of the repository and the weight handler is exactly F1 and F2, no diff in `internal/services/`, `migrations/`, `internal/handlers/apidata`; ten routes on `v1Group`, `PUT /api/v1/profile` not registered; `go vet`, `go test ./...` and `go test -race` on the changed packages green, client tests ran with `python3`; three non-blocking suggestions passed to the orchestrator |
| 2026-11-30 | frontend-review | frontend-developer | `settings.ai.title`, `description`, `install.step3` and `warning` rewritten in the 4 locales (the skill is no longer food-only; the warning names what the key can read and write); texts only, `AiTab.tsx` unchanged; the 1280 / 375 px check was left to the review |
| 2026-11-30 | security-review | frontend-code-reviewer | Frontend review clean (no report left): the `web/` diff is exactly those four values in each of the 4 locale files, 353 keys in every locale, nothing else changed; the warning matches the routes registered on `v1Group`; `tsc`, `npm run lint` (0 errors, 27 warnings in files this task does not touch) and `npm run build` pass; AI tab rendered from the build at 1280 and 375 px in the 4 languages (API mocked, headless Chromium): no horizontal overflow, the title wraps to two lines at 375 px; notes for BA acceptance and two optional wording suggestions passed to the orchestrator |
| 2026-11-30 | security-review | backend-code-reviewer | Backend re-review of the delta after iteration 1, clean (no report, phase unchanged): `TestV1RateLimitCoversTheNewRoutes` rewritten with a valid key (fails without the route registrations, own server and limiter per test, refill allowance), network-error hint of the skill client extended for `add-weight` with `TestSkillClientNetworkErrorHint`; `go vet`, `go test ./...` and `go test -race ./internal/server/` green |
| 2026-11-30 | security-review | frontend-code-reviewer | Frontend re-review of the `settings.ai.description` rewording clean (no report left): present tense throughout, the goal is "sets and tracks" in the 4 locales, profile / metrics / reports are "shows"; health metrics moved to the end of the list in uk and ru; no other key changed, 353 keys per locale; `tsc`, `npm run lint` (0 errors) and `npm run build` pass; phase unchanged |
| 2026-11-30 | qa-review | security-reviewer | Security review clean (no report): every new route takes `user_id` from `RequireAPIKey`, weight SQL scoped by `id AND user_id`; probed on the wired server: the router has exactly the 18 intended `/api/v1` method+path pairs, `PUT/POST/PATCH/DELETE /api/v1/profile` (also `/profile/`, `//profile`, key + session) → 404 and the profile unchanged, missing and foreign weight IDs give byte-identical 404s and leave the other user's entries intact, session routes reject a key (401), v1 rejects a JWT (401), one shared `api-v1` bucket per IP covers the new routes, SQL-like query values are inert; no dependency change; placeholder and ignore rules intact. Non-blocking notes (pre-existing: client forwards `X-API-Key` across redirects, wider blast radius of a non-expiring key, validator text as API contract) passed to the orchestrator |
| 2026-11-30 | ba-acceptance | qa-engineer | QA review clean (no report): `go vet`, `go test ./...`, `go test -race ./...` over the whole module, `tsc` and `npm run lint` (0 errors) green; no skipped test, the client tests ran with `python3`; changed handler methods 100 % covered. Every acceptance criterion maps to a test; 24 of 26 mutations of the two fixes, the route registrations and the client are caught (not caught: the value of `SKILL_VERSION` is not pinned by a test, the UTC default of `weights` cannot fail on a UTC host). Live on the dev server with two throwaway users (removed afterwards, every table equal to the state before): the zip of the real download button, all ten commands and their refusals, the previous client 2026-11-24, the food and ingredient commands, the weight page (add, edit, delete) and the AI tab at 1280 / 375 px in the 4 languages. Non-blocking notes passed to the orchestrator: the production description is 1020 characters but 1106 bytes; `add-weight` without `--date` creates the first weigh-ins with a time of day (UTC day); the old-client check is manual only |
| 2026-11-30 | backend-review | backend-developer | Two follow-ups of the QA notes, decided by the user (skill template, tests, docs only; no server code, no `web/`): (1) the production description is trimmed to 960 characters / 1019 bytes (dev: 628 / 683) and `TestDescriptionLengthOfBothVariants` now also limits the UTF-8 bytes to 1024 for both renderings; (2) `add-weight` requires `--date` (the user's local day; argparse refusal without a request), `SKILL.md`, `docs/api.md` and `docs/features.md` follow, the route itself still accepts a missing date; the UTC default of `weights` is pinned by running the client under two far-off `TZ` values. `SKILL_VERSION` stays 2026-11-30; `go vet` and `go test ./...` green; the chain repeats from backend review |
| 2026-11-30 | security-review | backend-code-reviewer | Backend review, iteration 3 (delta after the QA follow-ups), clean (no report): frontmatter description 960 characters / 1019 bytes (dev 628 / 683) and the test now also limits bytes; `add-weight` requires `--date` in the client only (handler and route unchanged), `SKILL.md` and docs consistent; `request()` otherwise untouched, `SKILL_VERSION` 2026-11-30; `go vet`, `go test ./...`, `go test -race` on `internal/server`, `internal/skill`, `skills` green; no frontend change, frontend steps skipped |
| 2026-11-30 | qa-review | security-reviewer | Security re-review of the delta clean (no report): `add-weight` `--date` is required by argparse and checked by `check_date` before any request (missing, `2026-13-01`, `2026-01-01?x=1`, `../../x` → exit 1/2, no request; the date goes in the JSON body only); `request()` unchanged, so the redirect finding (moved to a separate task) is not worse; new `SKILL.md` wording adds no destructive or unrequested action (asks when the local date is unknown; delete and clear still only on explicit request); placeholder intact, no dependency or ignore-rule change; the reworded `settings.ai.description` in the 4 locales is truthful; `internal/skill`, `skills`, `internal/server` tests green |
| 2026-11-30 | devops | orchestrator | The user stopped the remaining steps and asked for the release: QA iteration 2 (delta) was interrupted and BA acceptance was not run; the delta had passed backend review iteration 3 and security review iteration 2, and `go vet`, `go test ./...`, `tsc` and `npm run lint` are green on the final tree. Follow-up left for a separate task: the skill client forwards `X-API-Key` across redirects |
| 2026-11-30 | done | orchestrator | Released as v5.19.0 with `deploy.sh`: image `ypeskov/kcal-tracker:5.19.0` rolled out, pod running, the site answers 200; the new routes were not exercised on production with a real key |

## Review Iterations
- **Backend review, iteration 1**: 2026-11-30 — clean, no issues required; handed to `frontend-developer`
- **Frontend review, iteration 1**: 2026-11-30 — clean, no issues required; handed to `security-reviewer`
- **Backend review, iteration 2 (delta)**: 2026-11-30 — clean; rate limit test and client network-error hint only; phase left at `security-review`
- **Frontend review, iteration 2**: 2026-11-30 — re-review of the `settings.ai.description` rewording clean; stays with `security-reviewer`
- **Security review, iteration 1**: 2026-11-30 — clean, no report; handed to `qa-engineer`
- **QA review, iteration 1**: 2026-11-30 — clean, no report; handed to `business-analyst`
- **Backend review, iteration 3 (delta)**: 2026-11-30 — clean; description byte limit and `add-weight --date` required; handed to `security-reviewer`
- **Security review, iteration 2 (delta)**: 2026-11-30 — clean, no report; handed to `qa-engineer`
