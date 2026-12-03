# Task Status: MCP server with tools and the agent skill ("Skills over MCP")

## Current Phase
**Phase**: `devops`
**Assigned to**: `devops-engineer`
**Updated**: 2026-12-03

BA acceptance (2026-12-03): accepted. 99 of the 111 criteria are met and checked in `acceptance-criteria.md`, none
is unmet; the 12 open ones cannot be decided before the release and are the "Checks of the DevOps phase" below.
The documentation (`docs/api.md`, `docs/features.md`, `docs/architecture.md`, `docs/infrastructure.md`,
`AGENTS.md`, the `frontend-style` skill) was compared with the code: no inaccuracy, nothing stale, English only.
D1–D8 and the approved deviation (frontend and SPA fallback for `GET` and `HEAD` only) are all in the result.
Before the release: the orchestrator commits on `develop` after the user's agreement (workflow step 7.5).

QA review: clean, no report (`agent-reviews/qa-review.md` does not exist). `go vet`, `go test -count=1 ./...` and
`go test -race -count=1 ./...` (whole project, `internal/server` 314 s) are green, no test skipped (the Python client
tests ran, `python3` 3.14); `tsc`, lint (0 errors), `npm run build` pass. Every automated criterion has a test;
63 mutations of guards on a scratch copy (batch refusal, limiter order and keys, the user binding of every tool,
the annotations, the SPA fallback, the zip rendering, ...) each failed at least one test. Not verified by QA: the
Docker image build, everything that needs a Claude client or the ingress (manual checks below). The non-blocking
suggestions are recorded under "Follow-ups after the task".

Security review iteration 2 (pass 2): clean. S1 of iteration 1 is fixed (the overwriting tools are destructive,
verified in the code and live); no other security-relevant change. The report is deleted. The non-blocking items of
the security review are recorded under "Follow-ups after the task".

The backend code review passed in iteration 2 and the frontend code review in its iteration 2 (no reports:
`agent-reviews/backend-review.md` and `agent-reviews/frontend-review.md` are deleted). The security review followed (above).

The spec was approved by the user on 2026-12-03 together with the answers to Q1–Q3 (now D6–D8). The backend part
(B0–B9 and the backend documentation) is implemented and left uncommitted in the working tree on `develop`.
The open issue of B0.6 is resolved, see "Open questions for the user".

Chain (full-stack): Backend Dev → Backend Review → Frontend Dev → Frontend Review → Security Review → QA Review →
BA Acceptance → DevOps (release, then the manual connector checks with the user).

Phases inside backend development: B0 confirmations and measurements (results below) → server, auth, limiters, no
OAuth signal → tools, descriptions and `instructions`, result cap → skill rendering and skills extension → setup
route, tests, docs.

The task directory was renamed from `2026-12-02-1200-mcp-server` to `2026-12-02-2010-mcp-server` (the first
analysis session had no clock).

## User decisions (not to be reopened)
- D1: official `github.com/modelcontextprotocol/go-sdk`, pseudo-version of a `main` commit with
  `extensions/skills`; replace with a tag later (follow-up)
- D2: one skill source, two renderings (zip: script commands; MCP: tool names)
- D3: API key auth only. OAuth stays out of scope: the connector dialog of the user's account offers "No sign-in"
  with request headers, so a claude.ai connector works with the existing API keys
- D4: `/api/mcp`, stateless Streamable HTTP, own rate limiting
- D5 (2026-12-03): primary target is the claude.ai custom connector (web, desktop, mobile); Claude Code is the
  secondary path
- D6 (2026-12-03, former Q1): a "Create a key" button in the "Connect via MCP" block. Constraint of the user: it
  uses **the existing `POST /api/api-keys`** of the API Keys feature as it is. No new route that creates keys, no
  separate service path for MCP keys, no change in `internal/handlers/apikey` and `internal/services/apikey`.
  Request: `{"name": "Claude MCP YYYY-MM-DD HH:MM UTC"}` without `expiry_days` (= no expiry); the name is built by
  the frontend in UTC, in the form of the zip download's `KeyName`. The key appears on the API Keys tab like any
  other. The setup route of B7 creates and returns no key
- D7 (2026-12-03, former Q2): the same skill name and URI on both instances; a development server marks itself in
  the server title, the `instructions`, a `[DEV]` prefix in every tool title and description, and the DEV banner
  in the skill
- D8 (2026-12-03, former Q3): descriptive snake_case tool names (the table of B3)
- Top requirement: the zip download, `kkal_client.py`, `/api/v1` and `SKILL_VERSION` keep working unchanged

## Open questions for the user
None.

**Resolved, 2026-12-03: non-`GET` requests to `/register`, `/authorize` and `/token` (B0.6).** Before this task and
after its first round `POST /register`, `POST /authorize` and `POST /token` answered 200 with the frontend index
page, because the SPA fallback of the static handler did not look at the method; the developer reported it with a
proposal instead of fixing it, because B9 limits the static handler change to the `/.well-known/` prefix.
**The user approved the proposal on 2026-12-03 (relayed by the coordinator), which is an approved deviation from
that limit of B9**: the frontend (its files and the SPA fallback) answers only `GET` and `HEAD`; any other method on
a path outside `/api` gets the router's 404 `{"message": "Not Found"}` (`skipFrontend` in
`internal/handlers/static/handler.go`). `GET` and `HEAD` of the frontend routes and files answer as before,
`GET /register` is still the registration page, `/api` is unaffected, and the existing tests of the static handler
pass unmodified. **The acceptance criterion "none of the non-`GET` requests answers 2xx" is now met**: tests
`TestSkipFrontend` (`internal/handlers/static`) and `TestMCPServerDoesNotLookLikeAnOAuthServer` (wired server:
`POST`/`PUT`/`PATCH`/`DELETE` on `/register`, `/authorize`, `/token` and other frontend paths → 404; `GET`/`HEAD` →
the page; a real asset by `GET`/`HEAD` only). B0.6 below records the answers measured before the fix.

## Existing `POST /api/api-keys` against the needs of the button (checked at `84ffef1`)
- No expiry: expressible. `expiry_days` is optional (`validate:"omitempty,min=1,max=3650"`); absent → nil →
  `expires_at: null`. The frontend must leave the field out, not send `0`
- Automatic name: the endpoint does not generate names; `name` is required (`validate:"required,min=1,max=100"`)
  and always comes from the client. The frontend builds `Claude MCP YYYY-MM-DD HH:MM UTC` (31 characters) from its
  own clock in UTC; the zip download takes the time from the server clock. Accepted difference, no backend change
- Nothing is missing in the endpoint for the button. Observation for the security review: the endpoint has no
  rate limiter of its own (the zip download has `skill-download` per user); not changed in this task

## Facts verified before development (2026-12-03, details in `requirements.md`, "Verified external facts")
- Connector: "No sign-in" + request header (`x-api-key` is a standard name), value sent as entered, never shown
  again, authentication not editable after adding (rotation = remove and re-add), beta; Streamable HTTP from
  Anthropic's egress range `160.79.104.0/21`; 240 s per tool call, about 150,000 characters per tool result
- Claude Code: `claude mcp add --transport http <name> <url> --header "X-API-Key: <key>"`; skills from 2.1.331 with
  protocol revision `2026-07-28`
- SDK: `main` commit `723d70e80d811b5fc528ab7f9b2cf125f5bf62f9` (2026-12-01) has `extensions/skills`, revision
  `2026-07-28`, `StreamableHTTPOptions.Stateless`, `JSONResponse`, `MaxRequestBodyBytes`, `CrossOriginProtection`,
  `DisableLocalhostProtection`
- Observed on production: the connector dialog marks "Sign in now" as "Detected" for
  `https://kcal.peskov.info/api/mcp`, because `/.well-known/oauth-*` answers the SPA page with 200 (fixed by B2a)
- **Not confirmed officially**: skills of a custom connector loading in Claude web chat or the mobile apps. The
  tools must work without the skill (B3a); the check after the deploy is recorded and is not a gate

## B0 results (backend developer, 2026-12-03)
1. **Pinned SDK**: `github.com/modelcontextprotocol/go-sdk v1.9.1-0.20261201105409-723d70e80d81`, i.e. `main`
   commit `723d70e80d811b5fc528ab7f9b2cf125f5bf62f9` of 2026-12-01 10:54:09 UTC (the commit named in the spec; it
   was fetched, no later commit was needed). The SDK needs Go 1.26.0, the version of `go.mod`. Read from the
   module cache (`mcp/streamable.go`, `mcp/server.go`, `mcp/shared.go`, `extensions/skills/*`, `docs/protocol.md`):
   - `StreamableHTTPOptions.Stateless` (default false): no `Mcp-Session-Id` is read or set, a temporary session per
     request, `GET`/`DELETE` → 405 with `Allow: POST`, server-to-client requests are rejected. Protocol revision
     `2026-07-28` is accepted **only** in stateless mode
   - `JSONResponse` (default false): answers are `application/json` instead of an event stream. **Exception found
     in the source**: `subscriptions/listen` is always answered as an event stream that stays open until the
     client cancels, also with `JSONResponse`. The server refuses that method in a receiving middleware (it
     answers at once and the stream closes; test `TestNoResponseStreamStaysOpen`), so no response outlives its
     request and the timeouts of `security.go` are unchanged
   - `MaxRequestBodyBytes`: 0 means 4 MiB (`DefaultMaxRequestBodyBytes`), 413 above the limit. Set to
     `maxRequestBodySize` (1 MB), the limit of the HTTP server
   - `CrossOriginProtection` (default nil = no check; the field is deprecated in favour of wrapping the handler)
   - `DisableLocalhostProtection` (default false = on): a request over a loopback connection whose Host is not
     localhost → 403. See Q-D6: this default breaks the development server
   - The API shape of the spec is confirmed: `ServerCapabilities.AddExtension(skills.ExtensionID, nil)`,
     `mcp.NewServer`, `server.AddResource`, `skills.Add(server, []*skills.Skill{...}, nil)` with
     `StaticResources(&skills.Resource{URI, Digest: "sha256:<hex>", Size})`; client side `skills.AddMethods`,
     `skills.List`, `skills.Get`, `skills.VerifySkillMD`. `mcp.AddTool[In, Out]` with `Out = any` declares no
     output schema and sends no structured content
   - **Found**: `skills.VerifySkillMD` parses the frontmatter with a strict YAML parser. The description of
     `SKILL.md` is a plain scalar that contains `: ` and quotes, which strict YAML rejects, so the MCP rendering
     writes the description as a YAML double-quoted scalar (the zip rendering is untouched)
   - **Found**: the SDK does not recover panics and runs handlers on its own goroutines, outside Echo's recover
     middleware: a panic in a tool would end the process. A receiving middleware recovers
     (`TestPanicInAToolDoesNotEndTheProcess`)
   - **Found**: the SDK hands the HTTP request headers to every handler (`RequestExtra.Header`) and logs at info
     level on every connect. The adapter removes `X-API-Key`, `Authorization` and `Cookie` before the SDK sees the
     request, and the SDK gets the injected logger restricted to warnings and errors
   - New dependencies for the security review. Direct: `github.com/modelcontextprotocol/go-sdk`,
     `github.com/google/jsonschema-go v0.4.3` (the schema type of the tool arguments). Indirect:
     `github.com/segmentio/encoding v0.5.4`, `github.com/segmentio/asm v1.2.1`,
     `github.com/yosida95/uritemplate/v3 v3.0.2`, `go.yaml.in/yaml/v3 v3.0.6`, `golang.org/x/oauth2 v0.35.0`
     (pulled in by the SDK's `auth` package, which this server does not use). Already present:
     `golang-jwt/jwt/v5`, `golang.org/x/sync`, `golang.org/x/time`
2. **Protocol revision: confirmed, `2026-07-28`** is negotiated by the SDK client against the stateless endpoint
   (tests `TestStatelessModeNegotiatesTheSkillsProtocolRevision` in `internal/handlers/mcpserver` and
   `TestMCPSmokeJourney` on the wired server), and by Claude Code 2.1.331 (its requests carry
   `Mcp-Protocol-Version: 2026-07-28`). A client of an earlier revision (`initialize` with `2025-06-18`) is served
   by the same stateless endpoint (`TestStatelessModeServesTheInitializeHandshake`). No blocker
3. **Setup command, tested** with Claude Code 2.1.331 against a local server and through the nginx of the
   development domain (a throwaway instance on a temporary test database, an isolated `CLAUDE_CONFIG_DIR`):
   ```
   claude mcp add --transport http kkal-tracker https://kcal.peskov.info/api/mcp --header "X-API-Key: YOUR_API_KEY"
   ```
   (development: `kkal-tracker-dev` and the URL of the development server). Output: `Added HTTP MCP server ... to
   local config`; `claude mcp list` → `✔ Connected`. The header name is case-insensitive
4. **Requests** (each MCP method is one `POST`):
   - Claude Code 2.1.331: the health check of `claude mcp list` sends 2 (`server/discover`, `tools/list`); a session
     start sends 3 per server (`server/discover`, `resources/list`, `tools/list`). **Not measured**: the requests
     of loading the skill in an interactive session (the local `claude` is not logged in in the isolated
     configuration, and MCP skills are not supported in `claude -p`); by the protocol they are `skills/list` and
     `resources/read`, i.e. about 5 for a start with the skill
   - SDK client on the wired server (`TestMCPSmokeJourney`, the count is asserted to be at most half of the
     burst): 8 requests for connect (1), `skills/list`, `skills/get`, `resources/read` (3), `list_ingredients`,
     `add_meal`, `get_totals` (3) and one `add_weight`
   - One client start plus one meal logging is therefore 7–10 requests, at most a quarter of the `api-mcp` burst
     of 40: the starting constants are kept
   - claude.ai connector: to be measured from the server log in the DevOps phase
5. **Skill name collision in Claude Code: not verifiable here.** It needs an interactive, logged-in Claude Code
   session (`/skills`); MCP skills do not load in `claude -p`. From the documentation
   (code.claude.com/docs/en/mcp, "Use skills from MCP servers") a skill is named `<server>:<skill>`, so the two
   servers of the UI (`kkal-tracker`, `kkal-tracker-dev`) give `kkal-tracker:kkal-tracker-food-log` and
   `kkal-tracker-dev:kkal-tracker-food-log`, which do not collide. Both servers were added side by side and both
   connected. **To be confirmed in the QA / DevOps live run**; D7 (same name on both instances) is implemented as
   decided
6. **OAuth fallback paths today** (handler of `84ffef1`, and unchanged): `POST /register` → 200 `text/html` (the
   index page); `GET /register` → 200 (the registration page, as required); `GET /authorize`, `POST /authorize`,
   `GET /token`, `POST /token` → 200 `text/html`. **Non-`GET` requests answer 2xx: reported under "Open questions
   for the user" with a proposal.** For comparison, before this task `/.well-known/*` → 200 index page, and any
   unknown `/api/...` path → 401 `Authorization header required` without `WWW-Authenticate`
7. **Client output limits** (code.claude.com/docs/en/mcp, "MCP output limits and warnings"): Claude Code warns
   above 10,000 tokens of a tool result; above 25,000 tokens (`MAX_MCP_OUTPUT_TOKENS`) or above 50,000 characters
   of text it moves a successful result into a file and gives the model the path; a tool can raise the character
   threshold with `_meta["anthropic/maxResultSizeChars"]` (ceiling 500,000); an error text above about 11,000
   characters is cut in the middle; a response body above 16 MiB fails. Against that: a row of the ingredient
   table is about 86 bytes with long Cyrillic names (measured: 1,151 such rows fill the cap of 100,000 bytes), so
   a realistic list of 300–500 ingredients is 15–40 KB and stays inside every limit; a list above about 600 rows
   would have been moved to a file by Claude Code. The four list tools therefore declare
   `anthropic/maxResultSizeChars` = the server's cap, so the cap and the `offset` paging decide for every client.
   Skill limits of Claude Code: 100 KB per file, 400 KB per skill; the rendered skill has 39.8 KB

## Developer questions (answered by the backend developer, 2026-12-03)
- **Q-D1 validation reuse**: the tools call the services directly and nothing is moved. Most rules already live in
  the services (`CreateMeal`, `UpdateMealEntry`, `AddIngredient`, `PatchIngredient` return the readable messages
  of the routes: `items[2]: ...`, `nothing to change: ...`, the ranges). What lived only in the handlers:
  - weigh-in 1–500 and target weight 30–300 are validator tags of `weighthandler.CreateWeightRequest` /
    `UpdateWeightRequest` and `profileservice.WeightGoalRequest`: the tool fills the same DTO, runs the same
    validator library on it and builds the message from the `min`/`max` of the tag (`weight must be between 1 and
    500 kg`). No number is copied;
  - `items[i]: new_ingredient.kcal_per_100g is required` and the RFC 3339 parsing are repeated in the tool layer
    (a presence check and a format, no limit);
  - 1–50 items come from the service (`ErrEmptyMeal`, `ErrTooManyItems`).
  The numbers quoted in the tool and argument descriptions are placeholders filled at startup from that code
  (`limits.go`: `calorieservice.MaxMealItems`, `MaxItemWeight`, `food.MaxKcalPer100g`, `MaxNutrientPer100g`,
  `MaxNameLength`, the two validator tags); a test pins the result. The handlers and services of `/api/v1` are
  unchanged; two additions without behaviour change: `handlers/apidata/mapping.go` (exported wrappers of the DTO
  mapping, so the tools answer with the DTOs of `/api/v1`) and `services/calorie/limits.go` (`MaxItemWeight`)
- **Q-D2 template**: the path stays `skills/kkal-tracker-food-log/SKILL.md` (`embed.go`, its test and `.air.toml`
  are untouched). Go `text/template`, delimiters `<<` and `>>`, `missingkey=error` on a map. Two constructs:
  `<<if .MCP>>...<<else>>...<<end>>` and `<<op "add-weight">>` (the argument is the script command, the stable ID
  of the operation; it renders the command in the zip and the tool name over MCP; unknown → rendering error). The
  MCP rendering also uses `<<.Version>>`. A delimiter or `<no value>` left in the result fails the rendering. The
  template was produced from the file of `84ffef1` by exact replacements only (34 variant blocks, 213 operation
  references), and the production zip rendering equals that file byte for byte: **no shared sentence was
  reworded, no line of the zip changed**. The existing anchor pipeline of `Render` runs on the zip rendering
  unchanged. The DEV banner and the DEV description of the MCP rendering are applied in Go like in the zip
- **Q-D3 packages**: `internal/handlers/mcpserver` (the endpoint: server, tools, descriptions, instructions, result
  cap, skill resource, `GET /api/mcp-setup`); `internal/services/totals` (the totals calculation, unit-tested
  without MCP, `Calculate` is a pure function); `internal/skill` gets the operation table (`operations.go`) and the
  two renderings (`template.go`); the key check for both headers is a new method of `internal/middleware`
  (`RequireAPIKeyOrBearer`, `RequireAPIKey` is untouched); the limiters are in `internal/server/security.go`. The
  operation table lives in `internal/skill` because both the zip rendering and the MCP server need it and the
  handler package imports `internal/skill`; the tool implementations are keyed by the script command, so a tool is
  renamed in the table only
- **Q-D4 result encoding and cap**: results are **text only**, one block: compact JSON (no HTML escaping) of the
  `/api/v1` answer, the ingredient table, or a confirmation line. No output schema, so the SDK adds no structured
  copy and nothing is sent twice (asserted on every call in the tests). Lists are JSON lists as text, like the
  script prints them, so no wrapper object was needed; an empty list is `[]`; `get_goal` without a goal is the text
  `No weight goal is set`. Name conflicts are tool errors whose text is the JSON of the 409 answer. **Cap: 100,000
  (`DefaultMaxResultBytes`), counted in bytes of the UTF-8 text of the result**: bytes are never fewer than
  characters (a Cyrillic letter is two), so Cyrillic names cannot be undercounted against the connector's limit of
  about 150,000 characters; the JSON-RPC envelope around the text is not counted. Measured at the cap: 1,151
  ingredient rows with long Cyrillic names; about 500 diary entries (about 190 bytes each with a Cyrillic name);
  about 890 weigh-ins; about 1,350 report days. **`list_entries` is not compacted**: it keeps the field set of
  `/api/v1` (10 fields, without the three internal timestamps), which already gives 5–7 weeks at 10–15 entries a
  day instead of the 3–4 weeks estimated in the spec; reports over longer periods use `get_report`
- **Q-D5 limiters**: the key is checked first (`RequireAPIKeyOrBearer`), then the request is counted. A valid key:
  the existing `newUserRateLimiter` as a route middleware after the key check, name `api-mcp`, burst 40, then
  1/s, keyed by `user_id`. A failed check: the middleware calls a hook before answering 401; the hook is the
  existing per-IP limiter applied to that request only (`newRejectionCounter`), name `api-mcp-auth`, burst 20,
  then 1/s; when the bucket is empty the answer is 429 instead of 401. Requests with a valid key never reach the
  hook, so they cannot be locked out by failures behind the same address, and one user cannot use up another's
  bucket. Both use the existing `rateLimiter` (the same 429 body and the same warn log line with the limiter name
  and `user_id` or `remote_ip`); `api-v1` is untouched. The constants are kept after B0.4. Cost for the security
  review: every request with some key costs one SHA-256 and one indexed read before it is counted, also after
  the per-IP bucket is empty (the 429 is answered after the failed check); a request without any key costs
  nothing. Note for DevOps: `api-mcp-auth` is keyed by `c.RealIP()`, so the ingress must pass the client address
  (`TRUSTED_PROXIES`); if it does not, all failed checks share one bucket, and valid keys are still not affected
- **Q-D6**:
  - **Startup failure**: `mcpserver.New` returns an error (a broken template, a missing `SKILL_VERSION`, a skill
    above 100 KB, a tool the SDK refuses, an operation without an implementation or the reverse; SDK panics during
    registration are caught). The server logs it with the injected logger and registers `/api/mcp` with a handler
    that answers **503 `MCP server is unavailable`** after the key check; the website and `/api/v1` start as
    usual. Serving the tools without the skill was not chosen: every cause is static data that the tests of the
    build catch, and one failure path is easier to reason about than two
  - **`/.well-known/`**: the whole prefix. A path under it that is not a real embedded file skips the SPA fallback
    and gets the router's 404 `{"message": "Not Found"}`, for every method; a real file would still be served
    (none exists). `/api/mcp/*` is registered as a plain 404 (before this task every unknown `/api/...` path
    answered 401 `Authorization header required` because of the catch-all of a JWT group)
  - **Localhost protection of the SDK: switched off and replaced, reason for the security review.** The SDK
    rejects a request over a loopback connection whose Host is not localhost. The development server runs behind
    nginx on the same machine (`proxy_pass http://127.0.0.1:8081` with `Host: dev-kcal.peskov.info`), so the SDK's
    check would answer 403 to every MCP request there. `DisableLocalhostProtection: true`, and the adapter does
    the same check with one more accepted host, the host of `APP_URL` (`hostAllowed`: over loopback the Host must
    be localhost, a loopback IP or the public host, otherwise 403; other connections are not restricted, as in
    the SDK). Verified through the real nginx with curl and Claude Code. Production (ingress → pod address) never
    arrives over loopback
  - **Cross-origin protection of the SDK: not enabled** (its default; nothing was switched off). It guards
    endpoints with ambient credentials against requests a browser sends on behalf of a page. This endpoint has
    none: the key is a request header, and a page of another origin cannot send `X-API-Key` or `Authorization`
    (the CORS policy allows `APP_URL` only). Whether Claude's connector sends an `Origin` header is not
    documented, so the check could only break the primary client
- **Size of the server `instructions`**: 1,532 characters (1,532 bytes) in production; a development server adds a
  first line of 142 characters (`[DEV] This is the DEVELOPMENT Kkal Tracker ...`). A test fails above 2,000
- No migration was added and no environment variable is needed. `.air.toml` and `skills/embed.go` are unchanged

## Frontend notes (frontend developer, 2026-12-03)
- **Files**: `web/src/components/settings/McpConnectBlock.tsx` (the block), `web/src/api/mcp.ts` (`mcpService.getSetup`
  for `GET /api/mcp-setup`), `web/src/types/mcp.ts`, `web/src/components/settings/AiTab.tsx` (the existing card is
  wrapped unchanged, the new card is rendered below it), the 4 locale files (27 keys under `settings.ai.mcp.*`, the
  same set in each). `web/src/api/apikeys.ts` and `ApiKeysTab.tsx` are untouched: the button calls the existing
  `apiKeysService.createKey({ name })`
- **Labels of Claude's dialog** ("Add custom connector", "Name", "URL", "Authentication", "No sign-in", "Sign in",
  "Request headers", "Required"): quoted **in English in all 4 locales**. How Claude words them in Ukrainian,
  Russian or Bulgarian is not known, and an invented translation would not match what the user sees
- **Step 1**: first written without a menu path; since review iteration 1 the steps follow the dialog confirmed by
  the user's screenshots (see the fixes below)
- **Copy feedback** reuses the strings of the API Keys tab (`settings.apiKeys.created.copy` / `.copied`); a failed
  clipboard write shows `settings.ai.mcp.copyFailed` (the API Keys tab does not handle that case)
- **Numbered steps**: `global.css` has `li { list-style: none }` outside the Tailwind layers, so `list-decimal` on an
  `ol` shows no numbers anywhere in the app. The new block sets the numbers on its items with the important
  modifier. **The existing install steps of the download block have the same problem and show no numbers; left as
  they are, because that block must not change in this task** (open issue for the coordinator)
- **Checked in a browser** (headless Chromium through Playwright, time zone `Pacific/Auckland`) against a throwaway
  instance of the real binary with the built frontend, on a temporary migrated database with
  `ENVIRONMENT=development` (port 8097, a test user inserted into that database; the development database
  `data/app.db` and the Air dev server were not used): 54 checks, all passed. States: loading, setup route failure
  and retry, before a key, creating (button disabled, a double click sends one `POST /api/api-keys`), key shown,
  creation failure. Request body `{"name":"Claude MCP YYYY-MM-DD HH:MM UTC"}` only, name in UTC; the four copy
  buttons copy exactly their text; the key is in neither storage nor the console and is gone after leaving the tab
  and after a reload; the key is listed on the API Keys tab ("Never") and authenticates on `/api/mcp`; no CSP
  message in the console; no horizontal page overflow at 375 px and 1280 px in the 4 languages, with and without a
  key. **Not checked**: the Air dev server behind nginx (`https://dev-kcal.peskov.info`), a real phone, the copied
  command in a real Claude Code, the connector dialog of claude.ai (DevOps / manual checks). That the API Keys tab
  is updated by the cache invalidation rather than by its refetch on mount cannot be told apart in the browser
  (the query has the default stale time); the invalidation is in the code (`onSettled`)

### Fixes of review iteration 1 (frontend developer, 2026-12-03)
- **W1 (key in the mutation cache)**: `mutationFn` of the "Create a key" mutation puts the key into the component
  state itself and returns nothing, and the mutation has `gcTime: 0`. Checked in the browser by reading the
  `QueryClient` of the running app (found through the React tree): the key is in neither the mutation cache nor the
  query cache while the tab is open and after it is left (the dump does contain the key *name* from the
  `['apiKeys']` list, so the check is not empty)
- **W2 (steps against the real dialog)**: `connector.step1`–`step5` rewritten in the 4 locales from the reviewer's
  wording: Connectors → Add → Add custom connector; "Name"; "MCP server URL" then "Continue"; "Authentication" =
  "No sign-in", not "Sign in now" / "Sign in when needed"; "Request headers" → "Add header", `x-api-key` from the
  name list, "Required", the key into "Value". Every dialog label is English and in the quotes of the locale
  (“ ”, « », „ “), the leading ones too. `docs/features.md` follows
- **W3**: the accessible name is on the wrapper of a copy box (`role="group"`, `aria-label`), not on `code`; the
  snippet of the `frontend-style` skill follows
- **S1**: no success popup; the text `key.created` is shown inline under the button in a `role="status"` element
  (the modal is used for errors only). **S2**: the key's copy button is disabled until a key was created; the
  command's stays enabled. **S3**: the status elements of the copy feedback and of the key are always rendered and
  filled when needed (`sr-only` while empty). **S4**: `bg_BG` `retry` = "Опитай отново"
- The `frontend-style` skill describes `[&>li]:list-decimal!` as a temporary workaround
- Re-run: `tsc`, lint (0 errors), build, `go vet`, `go test ./...` green; the browser checks updated for the new
  behaviour, 64 of 64 passed (375 px and 1280 px, 4 locales), on the same kind of throwaway instance as before

## Modified existing tests (each with the reason and the replacing guard)
Two tests, both of the kind the spec allows; no other existing test file was touched (`git diff 84ffef1 --stat --
'*_test.go'` shows these two files only).
1. `internal/skill/skill_test.go`, `TestRenderProductionKeepsTheSources`: it compared the production rendering of
   `SKILL.md` with the embedded source byte for byte. The source is now a template, so `SKILL.md` is compared with
   the golden file `internal/skill/testdata/zip_production.golden.md` instead; the client is still compared with
   the embedded source. **Guard**: the golden file is `SKILL.md` of commit `84ffef1` byte for byte (stored before
   the template was touched; `git show 84ffef1:skills/kkal-tracker-food-log/SKILL.md | cmp - <golden>` is silent),
   and the new `TestZipRenderingMatchesTheGoldenFile` pins the same equality. Every other test of the file (the
   anchors, the base URL, the dev variant, the key) is unchanged and passes
2. `internal/server/skill_api_test.go`, `TestSkillDownloadMatchesTheRepository`: it read `SKILL.md` of the
   repository and compared the zip minus the generated values with it byte for byte. It now reads the same golden
   file for `SKILL.md` (the client is still read from the repository); the comparison itself, for the production
   and the development configuration, is unchanged. **Guard**: the same golden file, so the zip of the wired
   server is still compared byte for byte with the file of `84ffef1`
`internal/services/skill/service_test.go` needed no change.

## Checks of the DevOps phase (the 12 criteria left open by the BA acceptance, in order)
Before the release:
1. Docker image builds with the pinned SDK pseudo-version (a real image build; Go 1.27 fetches the module): —
2. `govulncheck ./...` (security S3, while the SDK is a pseudo-version): —
3. The ingress passes the real client address (`TRUSTED_PROXIES`; `api-mcp-auth` is keyed by it, see security S2): —
4. Development server through the ingress: Claude Code (>= 2.1.331, interactive and logged in) added with the
   command copied from the UI; the tools and the skill `kkal-tracker-dev:kkal-tracker-food-log` are available; a
   meal is logged and the meal and day table is shown; the zip skill of the same server still logs a meal: —
5. Request counts from the server log, against the `api-mcp` burst of 40 (at most half): a Claude Code start with
   the skill plus one meal logging; the same for a claude.ai connector (on the development server if it is
   reachable from the public internet, otherwise on production in step 8): —

Release with the `deploy` skill after the user's confirmation, then on production with the user's Claude account
(the "Gates" and "Recorded only" lists below hold the results):
6. Connector dialog with `https://kcal.peskov.info/api/mcp` typed in: "Sign in now" is not marked "Detected"
7. Connector added by following the UI steps word by word; the tools are listed; no sign-in window
8. Tool call on the web (a meal is logged, the totals come from `get_totals`); connector request counts if not
   measured in step 5
9. Tool call on a phone with the same connector
10. Claude Code on production: the skill appears as `kkal-tracker:kkal-tracker-food-log` and a meal is logged
11. Key rotation: the key deleted on the API Keys tab makes the connector fail; removing and re-adding restores it
12. The zip skill downloaded from production logs a meal
13. Recorded only: the skill on the web and in the mobile app, a production and a development connector side by
    side (also B0.5 for two Claude Code servers)
14. The test data and every test key are removed
15. If check 6 or the "Recorded only" outcomes differ from what `docs/features.md` and the Settings → AI block say
    (the dialog "does not propose a sign-in"; the skill on web and mobile is best effort), correct those texts

## Manual checks after the deploy (with the user's Claude account)
Gates:
- "Add custom connector" dialog no longer marks "Sign in now" as "Detected" (or what it shows): —
- Connector added with "No sign-in" + `x-api-key`, tools listed: —
- Tool call on the web: —
- Tool call on a phone: —
- Skill in Claude Code (`<server>:kkal-tracker-food-log`): —
- Key rotation by removing and re-adding the connector: —
- Zip skill from production still logs a meal: —

Recorded only (not a gate):
- Skill visible in Claude on the web (`claude_ai_<Name>:kkal-tracker-food-log`): —
- Skill visible in the mobile app: —
- Production and development connectors side by side: —

## Follow-ups after the task
- QA suggestions (2026-12-03): taken in a test-only round on 2026-12-03 (see the phase history), except:
  - The 18 `/api/v1` method + path pairs are verified by `git diff` only; no test compares the route list (skipped
    by decision)
  - The first 429 of a burst is still asserted with a tolerance of the seconds that passed (`untilLimited`); the
    follow-up "still limited" checks now retry over a refilled token. The limiter constants are production
    constants, so a test cannot configure its own limiter without a production change
- Security S2 (informational): behind the TCP load balancer every client has one IP, so the `api-mcp-auth`
  bucket of failed key checks is global: anyone can keep it empty, and a client with a wrong or revoked key then
  gets 429 instead of 401 (valid keys are unaffected). Resolved by `UPDATE_PLAN.md` 3.7 (real client address)
- Security S3: the SDK is a `main` pseudo-version; until a tag replaces it, run `govulncheck ./...` before each
  release and watch the SDK repository's security advisories
- Security R1 (user decision): a per-user rate limiter on `POST /api/api-keys` (e.g. burst 10, then 1 per minute),
  which today has none; it bounds key-table growth from a logged-in client. Not changed in this task (D6)
- Security R2 (user decision, pre-existing): `ApiKeysTab.tsx` keeps a created raw key in the TanStack mutation
  cache for 5 minutes; fix like `McpConnectBlock.tsx` (`mutationFn` returns nothing, `gcTime: 0`)
- Security R3 (optional): a tip in the Claude Code step to keep the key out of the shell history (a leading space
  with `HISTCONTROL=ignorespace`, or the key from an environment variable)
- Replace the SDK pseudo-version with a tagged release when one ships
- Re-check skill delivery to Claude web and mobile when Anthropic documents it for custom connectors; update
  `docs/features.md` and the text of the Settings → AI block then
- Remove `li { list-style: none }` from `web/src/styles/global.css` (redundant with Tailwind's preflight; being
  outside the layers it hides the markers of every `list-decimal` / `list-disc` in the app, including the install
  steps of the zip block). Then replace `[&>li]:list-decimal!` in `McpConnectBlock.tsx` with `list-decimal` on the
  `ol` and delete the "List markers (temporary workaround)" section of the `frontend-style` skill
- The other unlayered element rules of `global.css`, in the same follow-up task (noted by the frontend review):
  `p { margin: 0 0 var(--spacing-lg) 0 }` overrides the margin utilities on every paragraph (`mb-2`, `mt-3`, ...),
  and `ul, ol { margin: 0; padding: 0 }` overrides margin and padding utilities on lists (`ml-5` on the step lists
  of Settings → AI). Remove them or move them into a layer, then check the pages for spacing changes
- OAuth for the connector (a separate task, only if request-header authentication is withdrawn or proves
  insufficient)

## Phase History
| Date       | Phase       | Agent             | Notes                                                                 |
|------------|-------------|-------------------|-----------------------------------------------------------------------|
| 2026-12-02 | analysis    | business-analyst  | Spec written from the code at `84ffef1`; three open questions for the user, six for the developers |
| 2026-12-02 | backend-dev | business-analyst  | Ready for development after the user's confirmation of the spec (step 2.5) and Q1–Q3 |
| 2026-12-03 | analysis    | business-analyst  | Spec revised: claude.ai connector as the primary target, no-OAuth-signal requirement (B2a), tools usable without the skill (B3a), result cap (B3b), per-user and failed-auth limiters, manual checks after the deploy; Q1 and Q2 reworked. Still gated on the user's confirmation and Q1–Q3 |
| 2026-12-03 | backend-dev | business-analyst  | Spec approved by the user 2026-12-03. Q1–Q3 answered and recorded as D6 (key button on the existing `POST /api/api-keys`, no new key-creation route), D7 (dev instance markers), D8 (snake_case tool names); gate removed |
| 2026-12-03 | backend-review | backend-developer | Backend implemented (B0–B9, docs), uncommitted on `develop`. B0: SDK pinned at `723d70e`, revision `2026-07-28` confirmed in stateless mode, setup command tested with Claude Code 2.1.331. Open for the user: non-`GET` `/register`, `/authorize`, `/token` answer 200 (B0.6). Not verifiable locally: skill loading and naming in an interactive Claude Code session, everything with a claude.ai connector. `go vet`, `go test ./...` and `go test -race` on the changed packages are green |
| 2026-12-03 | backend-dev | backend-code-reviewer | Review iteration 1: returned with 1 critical issue (a JSON-RPC batch runs thousands of tool calls in one counted request: the `api-mcp` limit and the result cap are bypassed) and 2 required improvements (quadratic de-duplication of `meal_entry_ids` in `get_totals`; a storage failure in the key check answered as 401). B9 verified independently (golden file = `84ffef1`, old and new zip renderings differ in `SKILL_VERSION` only). Report: `agent-reviews/backend-review.md` |
| 2026-12-03 | backend-review | backend-developer | Fixes of review iteration 1: JSON-RPC batches refused with 400 before the SDK; `get_totals` de-duplicates in linear time and refuses more than 200 meal entry IDs; a key that cannot be checked is a 500, not a 401. Suggestions taken: stack in the panic log, report period read from the service, `null` accepted for every optional argument, 503 fallback tested on the wired server, script wording of the MCP rendering in variant blocks (zip golden file unchanged). `go vet`, `go test ./...`, `go test -race` green |
| 2026-12-03 | backend-review | backend-developer | Added to the same round after the user's approval (relayed by the coordinator): the frontend and its SPA fallback answer only `GET` and `HEAD`, any other method outside `/api` is a 404, so `POST /register`, `/authorize`, `/token` are no longer 2xx. Approved deviation from the static-handler limit of B9; the criterion "none of the non-GET requests answers 2xx" is met |
| 2026-12-03 | frontend-dev | backend-code-reviewer | Review iteration 2: clean. The three findings of iteration 1 are fixed and probed (batch refused with 400 before the SDK in every variant tried; `get_totals` linear with the 200-ID bound; a storage failure in the key check is a 500 without the rejection hook). The approved static-handler change was compared with `84ffef1` on the wired server: `GET`/`HEAD` and every method on `/api` answer identically. Zip golden file = `84ffef1`; old and new zip renderings differ in `SKILL_VERSION` only |
| 2026-12-03 | frontend-review | frontend-developer | "Connect via MCP" block in Settings → AI: connector steps with copy buttons, Claude Code command, "Create a key" on the existing `POST /api/api-keys`, 27 strings in 4 locales. `tsc`, lint (0 errors), build, `go vet`, `go test ./...` green; 54 browser checks on a throwaway instance passed. Open: the install steps of the existing download block show no numbers (global `li` reset, older than this task) |
| 2026-12-03 | frontend-dev | frontend-code-reviewer | Frontend review iteration 1: returned with 3 warnings, no critical issue (the raw key stays in the TanStack mutation cache for 5 minutes after the tab is left; the connector steps do not match the real dialog: menu path, "MCP server URL", "Continue", "Add header", "Value"; `aria-label` on the `code` box is not exposed) and 4 suggestions. D6 verified (existing `createKey`, `{name}` only, UTC name, one request per click, `apikeys.ts` and the API Keys tab unchanged); zip block unchanged apart from the wrapper; 27 keys in 4 locales; `tsc`, lint (0 errors), build pass. Report: `agent-reviews/frontend-review.md` |
| 2026-12-03 | frontend-review | frontend-developer | Fixes of frontend review iteration 1: W1 the key never enters the mutation cache (`mutationFn` returns nothing, `gcTime: 0`; checked in the browser), W2 the five connector steps follow the real dialog in 4 locales, W3 named groups for the copy boxes; S1–S4 taken (inline success status, key copy button disabled before a key, always-rendered status elements, `bg_BG` wording). Follow-up recorded: the global `li` reset. `tsc`, lint, build, `go test ./...` green; 64 browser checks passed |
| 2026-12-03 | security-review | frontend-code-reviewer | Frontend review iteration 2: clean. W1–W3 and S1–S4 verified in the working tree: the key is never in the mutation cache (`mutationFn` returns nothing, `gcTime: 0`; simulated against the installed query-core for success, failure and a tab left mid-request: no key in the cache, no entry after unmount); the five steps match the confirmed dialog in the 4 locales; `role="group"` naming, always-rendered status elements, inline success status, key copy button disabled before a key exists, `bg_BG` retry, workaround wording in the `frontend-style` skill. Zip block, `apikeys.ts`, `ApiKeysTab.tsx` unchanged; 380 keys in each locale; `tsc`, lint (0 errors), build pass. Notes for later: the older mutation-cache behaviour of `ApiKeysTab.tsx` (raw key in the cache for 5 minutes) for the security review; follow-up task for the unlayered element rules of `global.css` (`li`, and `p { margin }`, which also overrides margin utilities on paragraphs) |
| 2026-12-03 | backend-dev | security-reviewer | Security review iteration 1: returned with 1 LOW finding (S1: the four overwriting tools `edit_entry`, `edit_ingredient`, `edit_weight`, `set_goal` are annotated `destructiveHint: false`). Nothing critical, high or normal. Probed on a throwaway instance: auth paths, cross-user IDOR on every ID-taking tool, concurrent A/B isolation, batch bypass variants, `subscriptions/listen`, body limit, Host check, CORS, both limiters, static 404s; `govulncheck` clean. Informational S2 (global `api-mcp-auth` bucket behind the LB), S3 (pinned SDK). For the user: R1 limiter on `POST /api/api-keys`, R2 `ApiKeysTab.tsx` cache, R3 history tip. Report: `agent-reviews/security-review.md` |
| 2026-12-03 | backend-review | backend-developer | Fix of security finding S1: new operation kind `KindUpdate` for `edit_entry`, `edit_ingredient`, `edit_weight`, `set_goal` → `destructiveHint: true`; `idempotentHint` set per tool from the operation table (true on the edits, `set_goal`, the deletes, `clear_goal`, `add_ingredient`; false on `add_meal`, `add_weight`). No skill rendering depends on the kind: all three golden files unchanged, zip still byte-identical to `84ffef1`. `go vet`, `go test ./...`, `go test -race` green |
| 2026-12-03 | security-review | backend-code-reviewer | Backend review iteration 3 (the S1 fix only): clean. `KindUpdate` and `Idempotent` in the operation table, the `annotations` mapping, its test and `docs/api.md`; the kind is not read by either skill rendering, the golden files are unchanged, the zip golden file equals `84ffef1` |
| 2026-12-03 | qa-review | security-reviewer | Security review pass 2: clean. S1 fixed: `KindUpdate` makes `edit_entry`, `edit_ingredient`, `edit_weight`, `set_goal` `destructiveHint: true` (live `tools/list` on a throwaway instance: `add_*` false, deletes and `clear_goal` true, read tools `readOnlyHint: true`). `idempotentHint` judged safe for automatic retries: edits and `set_goal` set absolute values (a repeated `set_goal` edits the goal in place), deletes cannot hit a reused ID (`AUTOINCREMENT` on all three tables), a repeated `add_ingredient` is refused by the name check and the unique index; `add_meal` and `add_weight` stay non-idempotent. Only `operations.go`, `tools.go`, `server_test.go`, `docs/api.md` changed; tests green. Report deleted; S2, S3, R1-R3 recorded as follow-ups |
| 2026-12-03 | ba-acceptance | qa-engineer | QA review: clean, no report. `go vet`, `go test`, `go test -race` on the whole project, `tsc`, lint, build green; 0 skipped tests; coverage of the changed packages (merged over the six test binaries): `mcpserver` 90.6%, `totals` 98.6%, `skill` 94.5%, `middleware/apikey.go` 100%, `static/handler.go` 88.9%, `server` 100%. Every automated criterion mapped to tests; 63 guard mutations on a scratch copy all caught; zip golden file = `84ffef1`, `kkal_client.py` differs in `SKILL_VERSION` only; only the two allowed existing tests are modified. Probed on a throwaway instance and with scratch tests: concurrency of two users under `-race`, body limit, boundaries. Seven non-blocking suggestions under "Follow-ups after the task" |
| 2026-12-03 | ba-acceptance | backend-developer | Test-only round from QA's suggestions, no production file changed: `-update-golden` no longer rewrites the zip golden file and its sha256 is pinned (`TestZipGoldenFileIsTheApprovedText`; mutation on a scratch copy: a changed shared sentence fails after regeneration, and so does a hand-rewritten golden file); `TestMCPUserIsolation` extended (`add_ingredient`, `list_weights` with dates, `get_metrics`); `TestMCPOversizedBodyIsRefused` (413, declared length and chunked); `TestMCPConcurrentUsers`; `TestMCPInclusiveLimitsAreAccepted`; the "still limited" 429 checks retry over a refilled token. `go vet`, `go test -count=1 ./...`, `go test -race` on `internal/skill` and `internal/server` green. Phase unchanged |
| 2026-12-03 | devops | business-analyst | BA acceptance: accepted. 99 of 111 criteria met (each checked against the code or a named test; `git diff`, test-run and browser results taken from the reviews and QA recorded here), 0 unmet, 12 left for the DevOps phase: image build, development server through the ingress, the copied command with the skill in an interactive Claude Code, connector and Claude Code request counts, the eight manual checks after the deploy. Documentation compared with the code: accurate, nothing changed. D1–D8 and the approved `GET`/`HEAD` deviation verified. Follow-ups completed (`p` and `ul, ol` rules of `global.css`). Next: commit on `develop` after the user's agreement (step 7.5), then the release |

## Review Iterations
- **Iteration 1**: 2026-12-03 — backend review: issues found (1 critical, 2 improvements required, 5 suggestions), returned to `backend-dev`; after the fix the chain repeats from the backend review
  - **Fixed by the backend developer, 2026-12-03**:
    1. *Batch bypasses the per-user limit and the result cap*: `mcpserver.Serve` reads the body and answers 400
       `JSON-RPC batches are not supported` when its first non-whitespace byte is `[`, before the SDK sees it
       (`readSingleMessage`). Tests: `TestBatchIsRefused` (handler, no service call) and `TestMCPBatchIsRefused`
       (wired server, three protocol revisions, nothing stored). Documented in `docs/api.md` (Transport)
    2. *Quadratic de-duplication in `get_totals`*: a seen-set next to the ordered slice; output and order are
       unchanged (the parity test with `cmd_totals` passes unmodified). New bound `totals.MaxMealEntryIDs` =
       4 × `calorieservice.MaxMealItems` = 200 IDs as sent (one stored meal has at most 50 entries; the factor
       leaves room for a meal logged in several parts); above it the tool error `meal_entry_ids must contain at
       most 200 IDs`, before anything is read. The argument description quotes the same constant. The script has
       no such bound: the two differ only for more than 200 IDs
    3. *Storage failure in the key check answered as 401*: `RequireAPIKeyOrBearer` answers 401 (and calls the
       rejection hook) only for `ErrKeyInvalid` / `ErrKeyRevoked` / `ErrKeyExpired`; any other error is logged at
       error level and answered 500 `Internal server error` without the hook. `RequireAPIKey` is untouched
    - Suggestions taken: the panic log carries the stack; `get_report` quotes `reportsservice.DefaultPeriodDays`
      (a new exported constant in `services/reports/limits.go`, no behaviour change); `offset`, `all`,
      `no_target_date`, `one_off` and `meal_datetime` are pointers, so every optional argument accepts `null`; the
      503 fallback is tested on the wired server through the package variable `newMCPHandler` in
      `internal/server/server.go`; "run" / "prints" / "repeat the command" / "extra commands" of the MCP rendering
      are variant blocks (9 more, 43 in total). The zip golden file is still byte-identical to `SKILL.md` of
      `84ffef1`; the two MCP golden files were regenerated
    - Added in this round: the SPA fallback limited to `GET` and `HEAD` (the former open question, approved by the
      user on 2026-12-03); see "Open questions for the user"
- **Iteration 2**: 2026-12-03 — backend review: clean, no open findings; the report is deleted, `status.md` → `frontend-dev`
- **Iteration 3**: 2026-12-03 — frontend review: issues found (3 warnings, 4 suggestions, no critical), returned to `frontend-dev`; after the fix the chain repeats from the frontend review
- **Iteration 4**: 2026-12-03 — frontend review: clean, no open findings; the report is deleted, `status.md` → `security-review`
- **Iteration 5**: 2026-12-03 — security review: issues found (1 LOW actionable, 2 LOW informational, 3 recommendations for the user), returned to `backend-dev`; after the fix the chain repeats from the backend review
- **Security review, iteration 1** (2026-12-03) — S1 fixed by the backend developer on 2026-12-03. Annotations
  now (`internal/skill/operations.go`: `Kind` and `Idempotent`; mapped in `mcpserver.annotations`; pinned tool by
  tool in `TestToolListIsTheOperationTable`; described in `docs/api.md`):
  | Tools | readOnlyHint | destructiveHint | idempotentHint |
  |-------|--------------|-----------------|----------------|
  | `list_ingredients`, `list_entries`, `get_totals`, `list_weights`, `get_goal`, `get_profile`, `get_metrics`, `get_report` | true | not sent (meaningless for a read-only tool) | false (not meaningful) |
  | `add_meal`, `add_weight` | false | false | false: a repeated call stores a second meal or weigh-in |
  | `add_ingredient` | false | false | true: a second add of the same name is refused as a conflict |
  | `edit_entry`, `edit_ingredient`, `edit_weight`, `set_goal` | false | **true** (they overwrite stored values) | true: the same values again give the same state |
  | `delete_entry`, `delete_ingredient`, `delete_weight`, `clear_goal` | false | true | true: a second call finds nothing and changes nothing |
  `openWorldHint` is false on every tool. The kind is used by the annotations only; neither rendering of the skill
  reads it, so the zip golden file (byte-identical to `84ffef1`) and both MCP golden files are unchanged
- **Iteration 3**: 2026-12-03 — backend review of the S1 fix: clean, no report; `status.md` → `security-review`
- **Iteration 6**: 2026-12-03 — security review pass 2: clean, S1 fixed; the report is deleted, `status.md` → `qa-review`
- **Iteration 7**: 2026-12-03 — QA review: clean, no blocking finding; no report, `status.md` → `ba-acceptance`
- **BA acceptance**: 2026-12-03 — accepted, no criterion unmet; 12 criteria wait for the DevOps phase; `status.md` → `devops`
