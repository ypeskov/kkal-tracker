# MCP server with tools and the agent skill ("Skills over MCP")

## Overview

Kkal Tracker gets an MCP server at `/api/mcp`. An MCP client connects with an API key and receives:

- **tools** that mirror the `/api/v1` surface (food diary, ingredient list, weight, weight goal, profile, health
  metrics, reports) plus a server-side `totals` calculation;
- **the agent skill** itself through the "Skills over MCP" extension (SEP-2640, extension id
  `io.modelcontextprotocol/skills`), so a client that supports it needs no zip, no Python script and no manual
  update: the skill text always comes from the running release.

**Target clients, in this order:**

1. **Primary: a claude.ai custom connector.** The connection is added once in the Claude account ("Add custom
   connector") and then serves Claude on the web, in the desktop app and in the mobile apps. The user pastes the
   server URL, chooses Authentication = "No sign-in" and puts the API key into a request header.
2. **Secondary: Claude Code**, per machine, with `claude mcp add --transport http ... --header "X-API-Key: <key>"`.

Business value: the tracker becomes usable from every Claude surface of the user, including the phone, without
installing anything; where the client loads skills from the server the skill can no longer go stale in an installed
copy; no secret is stored inside a skill folder.

**The tools must be fully usable without the skill.** That a skill served by a *custom* connector is loaded in
claude.ai web chat or in the mobile apps is not confirmed by any official documentation (see "Verified external
facts"). Skill delivery to web and mobile is therefore **best-effort**: it is checked by hand after the deploy and
its result is recorded, it is not a pass/fail gate. The tool descriptions and the server `instructions` carry the
essential rules on their own (B3a). The zip skill stays the supported channel for the complete rule set wherever
the skill does not arrive over MCP.

**Top requirement of the user: the existing delivery keeps working unchanged.** Not every client supports the new
protocol, so the zip download in Settings → AI with the embedded API key, `scripts/kkal_client.py`, `/api/v1` and
`SKILL_VERSION` stay exactly as they are for their users. Every part of this task is additive; "no regression" is
an explicit group of acceptance criteria.

### Decisions already made by the user (not to be reopened)

- **D1. Library**: the official `github.com/modelcontextprotocol/go-sdk`. Its skills package `extensions/skills`
  (PR #1238, merged 2026-11-27) is on `main` but not in the latest tag v1.9.0: pin a pseudo-version of a `main`
  commit that contains `extensions/skills`. Follow-up after this task: replace the pseudo-version with a tag when a
  release ships. The SDK needs Go 1.26.0, the version of the project.
- **D2. One skill source, two renderings ("variant B")**: the transport-independent rules of the skill live in one
  place; the call-specific parts are substituted: script commands for the zip, MCP tool names for MCP.
- **D3. Auth**: API key only. **OAuth stays out of scope.** Reason: the user checked the "Add custom connector"
  dialog of their own account; it offers Authentication = "No sign-in" together with a **Request headers** section,
  and the official connector documentation describes exactly this for API keys. A claude.ai connector therefore
  works with the existing API keys and needs no authorization server.
- **D4. Route**: `/api/mcp`, Streamable HTTP in stateless mode, behind the API key check, with its own rate
  limiting.
- **D5. Primary target** (2026-12-03): the claude.ai custom connector; Claude Code stays supported as the secondary
  path.
- **D6. The key in the "Connect via MCP" block** (2026-12-03, former Q1): a "Create a key" button. Constraint set
  by the user: the button uses **the existing endpoint that creates an ordinary API key**, `POST /api/api-keys` of
  the API Keys feature, as it is. **No new route that creates keys and no separate service path for MCP keys** is
  added; the handler and the service of the API Keys feature are not changed. The request is `{"name": "<automatic
  name>"}` with `expiry_days` left out (= no expiry); the automatic name is `Claude MCP YYYY-MM-DD HH:MM UTC`,
  built by the frontend in the form of `KeyName` of `internal/services/skill/service.go`
  (`Claude skill YYYY-MM-DD HH:MM UTC`). The key is an ordinary key: it appears on the API Keys tab like any
  other and is revoked and deleted there. The setup route of B7 neither creates nor returns a key. Details:
  "Frontend", "The key".
- **D7. Development instance** (2026-12-03, former Q2): the same skill name and URI on both instances; a
  development server marks itself in the server title, in the `instructions`, with a `[DEV]` prefix in every tool
  title and description, and with the DEV banner in the skill. Details: B6.
- **D8. Tool names** (2026-12-03, former Q3): descriptive snake_case names, the table of B3.

### Out of scope

OAuth of any kind (authorization server, dynamic client registration, the "Sign in" modes of the connector dialog);
submitting the connector to Anthropic's directory; a custom header name that needs Anthropic's approval; MCP
prompts, resource subscriptions, sampling and any other server-to-client request (connectors do not support
subscriptions and sampling, and the stateless transport rejects server-to-client requests); a new `/api/v1` route
for totals; any change of the behaviour of `kkal_client.py`; changing the profile through MCP (read-only, as with
`/api/v1`); removing or deprecating the zip; an IP allowlist for `/api/mcp` (Claude Code users come from any
address); a new route or service method that creates API keys, and any change of `POST /api/api-keys` (D6).

## Current State

From the code at commit `84ffef1` (v5.19.0):

- **Routes and auth** (`internal/server/server.go`): `/api/v1` is `apiGroup.Group("/v1", v1RateLimiter,
  apiKeyMiddleware.RequireAPIKey)`. `RequireAPIKey` (`internal/middleware/apikey.go`) reads only the `X-API-Key`
  header, validates it with `apikeyservice.ValidateKey` and sets `user_id` on the Echo context
  (`c.Set("user_id", ...)`), not on the request `context.Context`. The limiter `api-v1`
  (`internal/server/security.go`: burst 20, then 1 request per second, per client IP, in memory) runs before the key
  check, so requests with invalid keys are limited too. The client IP is `c.RealIP()`: `X-Forwarded-For` is trusted
  only from `TRUSTED_PROXIES` (production: the cluster network `10.42.0.0/16`), so behind the ingress it is the real
  remote address. `security.go` also has `newUserRateLimiter` (keyed by the `user_id` of the Echo context, used by
  `skill-download`), written because "a per-IP limit would be shared by all users".
- **Key validation** (`apikeyservice.ValidateKey`): one hash and one read by the key hash, no write.
- **Services take the user ID as an argument**, none takes a `context.Context`: `calorieservice` (`CreateMeal`,
  `UpdateMealEntry`, `DeleteEntry`, `GetEntriesByDateRange`), `ingredientservice` (`GetIngredientsWithUsage`,
  `AddIngredient`, `PatchIngredient`, `DeleteIngredient`), `weightservice`, `profileservice` (`GetProfile`,
  `SetWeightGoal`, `ClearWeightGoal`, `GetWeightGoalProgress`), `metricsservice.GetHealthMetrics`,
  `reportsservice.GetAggregatedMetrics`.
- **Part of the validation lives in the handlers, not in the services**:
  - `handlers/apidata`: `items` 1–50 (validator tag), `new_ingredient.kcal_per_100g is required`, RFC 3339 parsing
    of `meal_datetime`, mapping of the domain errors to 400 / 404 / 409 (`existing_ingredient`, `item_index`);
  - `handlers/weight`: `weight` required, 1–500 (validator tag on the handler DTO), `recorded_at` parsed as
    `YYYY-MM-DD`, `repositories.ErrNotFound` → 404 `Weight entry not found`;
  - `handlers/profile`: `c.Validate` on `profileservice.WeightGoalRequest` (30–300), domain errors → 400 messages,
    `ErrGoalNotSet` → 200 `null`;
  - `handlers/reports`, `handlers/metrics`: thin.
  The date parameters of the weight list and of the report are not validated by the server at all.
- **Protections that exist only in the script** (`skills/kkal-tracker-food-log/scripts/kkal_client.py`): every date
  option is checked as a strict `YYYY-MM-DD` before a request; `add-weight` requires `--date`; `edit-weight`
  requires both `--weight` and `--date` (the route replaces both values); `set-goal` requires exactly one of
  `--target-date` / `--no-target-date` (the route replaces the deadline); `report` needs both dates or neither and
  sorts the days; `weights` defaults to the last 30 days (UTC), `--all` excludes `--from` / `--to`, an empty list is
  printed as `[]` (the server answers `null`); `entries` defaults to today (UTC); `ingredients` prints a compact
  tab-separated table sorted by `times_used` descending, then name; `totals` is computed entirely in the script.
- **`totals` in the script** (`cmd_totals`, `totals_row`, `grams`, `rounded`): described exactly in "Totals tool"
  below.
- **Skill template**: `skills/embed.go` embeds exactly two files, listed one by one
  (`kkal-tracker-food-log/SKILL.md`, `kkal-tracker-food-log/scripts/kkal_client.py`); `skills/embed_test.go` pins
  that list. `internal/skill/skill.go` renders the download: `Render(src, development, baseURL)` replaces anchors
  that must occur exactly once (the `- Base URL:` line, `DEFAULT_BASE_URL`, for dev the frontmatter name and
  description and the title with the DEV banner), `WithAPIKey` puts the key into the client.
  `internal/services/skill/service.go` creates the key and builds the zip (`SKILL.md` 0644, client 0600).
- **Tests that pin "the zip is the repository file"**: `internal/skill.TestRenderProductionKeepsTheSources` (the
  production rendering equals the source byte for byte) and `internal/server.TestSkillDownloadMatchesTheRepository`
  (the zip minus the generated values equals `skills/kkal-tracker-food-log/*` byte for byte), plus the anchor tests
  of `internal/skill/skill_test.go`. With two renderings from one source the repository file can no longer be the
  zip content verbatim, so these tests must be replaced by an equally strong guard (see "Skill rendering").
- **`SKILL.md`** (372 lines): script-specific parts are the frontmatter sentences about the "-dev copy", the
  sections "Production and dev: where a request belongs" and "API basics", all `bash` blocks (43 lines with
  `kkal_client.py`), every option written as `--name`, the HTTP status codes and the "The client says ..." lines of
  "Error handling", and the `version` command. Command names in backticks are spread over the prose of every
  section. The text contains none of `{{`, `}}`, `[[`, `]]`, `<<`, `>>`.
- **Static files** (`internal/handlers/static/handler.go`): every path outside `/api` that is not a file gets the
  SPA index page with status 200 (`HTML5: true` fallback), including `/.well-known/oauth-protected-resource` and
  `/.well-known/oauth-authorization-server`, which MCP clients probe. `web/public` holds no `.well-known` directory,
  so no real file lives under that prefix. **Observed by the user on production**: after typing
  `https://kcal.peskov.info/api/mcp` into the "Add custom connector" dialog (the route does not exist yet), the
  dialog pre-selected "Sign in now" with a **"Detected"** badge, i.e. Claude concluded that the server speaks
  OAuth. `/register` is a frontend route (`web/src/router.tsx`), so `GET /register` answers the SPA page too.
- **Server limits** (`internal/server/security.go`): `writeTimeout` 60 s, `readTimeout` 30 s, body limit 1 MB, CORS
  only for `APP_URL` (headers `Origin`, `Content-Type`, `Authorization`, `X-API-Key`), CSP for the frontend.
- **Frontend** (`web/src/components/settings/AiTab.tsx`): the download button, the key note, the install steps and
  the secret warning; strings under `settings.ai.*`. `ApiKeysTab.tsx` creates keys with `POST /api/api-keys`
  (`{name, expiry_days?}`), shows the raw key once and copies it with `navigator.clipboard`. The frontend has no
  way to learn whether the server runs with `ENVIRONMENT=development`.
- **Key creation** (`internal/handlers/apikey/handler.go`, `internal/services/apikey/service.go`):
  `POST /api/api-keys` is JWT-authenticated (`apiGroup.Group("/api-keys", authMiddleware.RequireAuth)`) and has no
  rate limiter of its own. The request is `CreateRequest`: `name` with `validate:"required,min=1,max=100"`,
  `expiry_days` an optional integer pointer with `validate:"omitempty,min=1,max=3650"`. The handler passes both to
  `apikeyservice.CreateKey(userID, name, expiryDays)`; with `expiry_days` absent the pointer is nil and the key
  gets no expiry (`expires_at: null`). The answer is 201 with `id`, `name`, `key` (the raw key, only here),
  `key_prefix`, `expires_at`, `created_at`. The server never generates a name: it is always sent by the client.
  `CreateKey` has exactly two callers: this handler and the zip download (`services/skill`, name from `KeyName`,
  nil expiry). The frontend method `apiKeysService.createKey` (`web/src/api/apikeys.ts`) leaves `expiry_days` out
  of the JSON when it is undefined, and puts the server's `message` into the thrown error.
- **Infrastructure**: one Traefik ingress rule `/` → the service, no path-specific settings; `.air.toml` watches the
  two embedded skill files by name. No database table is involved in anything below: **no migration is expected**.
- **Result sizes today** (from the models, per item as JSON): a food entry has 13 fields including three
  timestamps, about 300–350 characters; a weigh-in about 130; a report day about 40 per list; a row of the compact
  ingredient table about 60–80. None of the list services has a limit or paging.

## Verified external facts (2026-12-03)

Sources: the official connector documentation (claude.com/docs/connectors/custom/remote-mcp and
/building/authentication), the Claude Code MCP documentation (code.claude.com/docs/en/mcp), the SDK source, and the
user's own account. The developers re-read them before coding (`AGENTS.md`); this list is the state the spec is
built on.

**claude.ai custom connector**
- API key auth: Authentication = **No sign-in**, the key under **Request headers** (a header-name dropdown, a
  value, a "Required" checkbox, up to four headers). Header names offered to every connector include
  `authorization`, `x-api-key` and `x-auth-token`; other names need Anthropic's approval.
- Claude sends the header value **exactly as entered**, no scheme is added. The value is stored and never shown
  again.
- **Authentication settings cannot be changed after the connector is added**: to rotate the key the user removes
  the connector and adds it again.
- Request-header authentication is a **beta** feature.
- Transport: Streamable HTTP. Claude calls the server from the public internet on port 443 from Anthropic's egress
  range `160.79.104.0/21`, not from the user's device.
- Limits in claude.ai / Desktop: 240 s per tool call, about **150,000 characters** per tool result. Resource
  subscriptions and sampling are not supported.
- Skills of a connector are named with a prefix that looks like `claude_ai_<Name>:<skill>`, where `<Name>` is the
  connector name the user typed in the dialog.

**Claude Code**
- `claude mcp add --transport http <name> <url> --header "X-API-Key: <key>"` is documented.
- Skills over MCP need Claude Code >= 2.1.331 and a server that speaks protocol revision `2026-07-28` over HTTP or
  stdio; the skill is named `<server>:<skill>`.

**SDK** (`github.com/modelcontextprotocol/go-sdk`)
- `main` commit `723d70e80d811b5fc528ab7f9b2cf125f5bf62f9` (2026-12-01) contains `extensions/skills`;
  `mcp/shared.go` lists `2026-07-28` as the latest supported revision.
- `StreamableHTTPOptions.Stateless` exists (GET and DELETE answer 405, server-to-client requests are rejected);
  also `JSONResponse`, `MaxRequestBodyBytes`, `CrossOriginProtection`, `DisableLocalhostProtection`.

**Not confirmed by any official source**
- That skills served by a *custom* connector load in claude.ai web chat or in the mobile apps. Only Claude Code is
  documented. News coverage reports a public beta "for connectors" on Pro / Max / Ultra since 2026-11-24, and
  Anthropic keeps skills switched off for some connectors during the beta. Consequence: the "tools usable without
  the skill" requirement (B3a) and the manual, recorded, non-gating check after the deploy.

## Requirements

### Backend

#### B0. Verify before relying on it (first step, results written into `status.md`)

Per `AGENTS.md` the developer fetches the current docs / source of the SDK for the pinned version and does not rely
on memory. Items 1–3 were verified from the documentation and the SDK source ("Verified external facts") and are
now **confirmed on the pinned version**, by a test where possible; items 4–7 are measurements:

1. **Pinned commit**: `723d70e80d811b5fc528ab7f9b2cf125f5bf62f9` (2026-12-01) or a later `main` commit that
   contains `extensions/skills`; record the pseudo-version and the commit date in `status.md`. Confirm on it the
   options `Stateless`, `JSONResponse`, `MaxRequestBodyBytes`, `CrossOriginProtection`,
   `DisableLocalhostProtection` and their defaults. Known API shape (to be confirmed for the pinned commit):
   `caps := &mcp.ServerCapabilities{}; caps.AddExtension(skills.ExtensionID, nil)`;
   `mcp.NewServer(impl, &mcp.ServerOptions{Capabilities: caps})`; `server.AddResource(...)` per skill file;
   `skills.Add(server, []*skills.Skill{entry}, nil)` with `URI`, `Frontmatter`,
   `Resources: skills.StaticResources(&skills.Resource{URI, Digest: "sha256:<hex>", Size})`; client side for tests
   `skills.AddMethods(client)`, `skills.List`, `skills.Get`, `skills.VerifySkillMD`, `mcp.NewInMemoryTransports()`.
2. **Protocol revision**: confirm with a test that the stateless Streamable HTTP mode of the pinned commit
   negotiates protocol revision `2026-07-28` (listed as the latest supported one in `mcp/shared.go`), which Claude
   Code requires for skills. **If it does not, stop and report** with the options found (another commit, stateful
   mode and its cost): do not silently switch the transport mode.
3. **Claude Code setup command**: `claude mcp add --transport http <name> <url> --header "X-API-Key: <key>"` is
   documented. Run it once against a local server and record the exact, tested command line in `status.md`: the
   frontend block shows it.
4. **What the clients send**: the number of HTTP requests of one client start (initialize, lists, `skills/list`,
   reading `SKILL.md`) and of one meal logging, for Claude Code locally; the same for the claude.ai connector is
   measured from the server log during the check on the development server (DevOps phase), because Claude reaches
   only public servers. The limiter constants of B1 are confirmed or adjusted with these numbers.
5. **Skill name collision**: how Claude Code names a skill served over MCP when two connected servers (production
   and development) serve a skill with the same name (documented form: `<server>:<skill>`; see B6).
6. **OAuth fallback paths**: what the server answers today to `POST /register`, `GET /authorize` and `POST /token`
   at the origin root (endpoints an MCP client may fall back to when it finds no OAuth metadata). `/register` is a
   frontend route and must stay one for `GET`; record the answers and report if any non-`GET` request to these
   paths answers 2xx (see B2a).
7. **Client output limits**: the tool-result limit Claude Code applies to an MCP server (from its documentation),
   compared with the size of `list_ingredients` for a realistic ingredient list (see B3b).

#### B1. Route, transport, limits

- `POST /api/mcp`: the SDK's Streamable HTTP handler in **stateless** mode, mounted in Echo v5 under the `/api`
  group. Other methods on the path answer what the SDK answers in stateless mode (expected 405); no session state
  is kept on the server between requests.
- **Rate limiting** (reworked for the connector). Connector traffic of **every** user arrives from Anthropic's
  shared egress range, not from the user's address, so the per-IP limiter of `/api/v1` placed in front of the key
  check would (a) put all connector users into a handful of shared buckets and (b) let anyone who adds the URL as
  a connector with a wrong key use up those buckets and lock the real users out. Required behaviour:
  1. **Requests with a valid key are limited per user** (the `user_id` of the key, so several keys of one user
     share one bucket), independent of the client IP. Limiter name `api-mcp`. Starting values: burst 40, then 1
     request per second. One client start plus one meal logging must use at most half of the burst (B0.4), the
     burst is adjusted otherwise.
  2. **Requests that fail the key check are limited per client IP** (`c.RealIP()`). Limiter name `api-mcp-auth`.
     Starting values: burst 20, then 1 request per second. This is the guard against key guessing and
     unauthenticated floods.
  3. **A request with a valid key is never rejected because of the failed requests of others from the same IP**,
     and one user's traffic never uses up another user's bucket.
  4. Both buckets are separate from `api-v1`, which is not changed in any way.
  5. 429 answers as today (`Too many requests, please try again later`), denied requests are logged at warn level
     with the limiter name and the identifier (user ID or IP, never the key).
  This means the key is validated before a request is counted; the validation is one hash and one indexed read
  without a write. The mechanism is the developer's decision (Q-D5); the constants live next to the `api-v1` ones
  in `security.go`. The alternative that was rejected for the reasons above: a single per-IP limiter in front of
  the key check, as on `/api/v1`.
- No response stream may stay open longer than the handling of its request (the SDK's `JSONResponse` option,
  confirmed on the pinned version), so `writeTimeout` (60 s, far below the connector's 240 s per tool call), the
  ingress and the 1 MB body limit (`MaxRequestBodyBytes` must not be looser than it) need no change. If the SDK
  cannot do that in stateless mode, report it as an open question.
- The SDK's `CrossOriginProtection` and localhost protection are configured so that requests arriving through the
  ingress from Claude (host `kcal.peskov.info`, no browser) and from Claude Code are served, and no protection is
  switched off without a reason written into `status.md` for the security review.
- No tool and no part of the server depends on a server-to-client request, a resource subscription or sampling.
- CORS and CSP stay as they are: the clients are not browsers. Browser-based MCP clients are out of scope.
- A failure to build the MCP server at startup (e.g. the skill rendering) must not prevent the web app and
  `/api/v1` from starting: log it with the injected logger; the developer decides whether the route is then absent
  or serves the tools without the skill, and documents it.

#### B2. Authentication and user isolation

- The key is accepted from `X-API-Key: <key>` **or** `Authorization: Bearer <key>`; when both are sent,
  `X-API-Key` wins. Validation is the existing `apikeyservice.ValidateKey` (one code path, no second key check).
  `x-api-key` is the header the connector instructions use: Claude sends the value exactly as entered, so the bare
  key is the whole value and surrounding whitespace is trimmed before validation. `Authorization` is accepted only
  in the `Bearer <key>` form (a bare key there answers 401); it exists for clients that can send nothing else and
  is documented, but the UI does not propose it.
- **`/api/v1` is not changed by this**: it keeps accepting `X-API-Key` only. `Authorization: Bearer <valid key>` on
  `/api/v1` still answers 401, and a session JWT on `/api/mcp` answers 401.
- Without a key or with an invalid, revoked or expired key: HTTP 401 with the JSON messages of `/api/v1`
  (`API key required`, `Invalid or expired API key`), before any MCP processing. No OAuth metadata is advertised
  (B2a).
- `user_id` reaches the tool handlers through the request `context.Context` (a private context key set by the
  adapter between the Echo middleware and the SDK handler). A tool handler that finds no user ID in its context
  fails closed: generic error to the client, error log.
- Every tool and every read works only on the data of the key's user. Nothing a client sends (arguments, headers
  such as a session ID) can select another user.
- The raw key never appears in logs, errors or MCP responses.

#### B2a. The server must not look like an OAuth server (requirement, not a spike item)

Claude probes a new connector URL for OAuth. Today the probes get the SPA page with status 200 and the dialog
pre-selects "Sign in now" with a "Detected" badge (Current State). With "No sign-in" and a request header the
connector must never start an OAuth flow:

- These paths answer **404** to every method, with a body that is not the SPA page:
  `/.well-known/oauth-protected-resource`, `/.well-known/oauth-protected-resource/api/mcp` (the path-suffixed
  form), `/.well-known/oauth-authorization-server`, `/.well-known/oauth-authorization-server/api/mcp`,
  `/.well-known/openid-configuration`, `/.well-known/openid-configuration/api/mcp`, and
  `/api/mcp/.well-known/openid-configuration`.
  Recommended form: the whole `/.well-known/` prefix answers 404 unless an embedded file exists at the path
  (no such file exists today), so a probe path added by a later client version is covered as well. The change is
  the smallest possible one in the static handler; every other path keeps the SPA fallback exactly as today
  (`/`, `/register`, deep links, real files).
- An unauthenticated or wrongly authenticated request to `/api/mcp` (any method) answers **401 without a
  `WWW-Authenticate` header**; in particular never `WWW-Authenticate: Bearer resource_metadata=...`. No SDK auth
  helper that emits this header or serves protected-resource metadata is used.
- No response of the server names an authorization server, a token endpoint or a registration endpoint.
- If B0.6 finds that a non-`GET` request to `/register`, `/authorize` or `/token` answers 2xx, report it with a
  proposal; `GET /register` stays the frontend page.
- Automated tests cover the paths and the 401 (B8). After the deploy the dialog is checked by hand: with the URL
  typed in, "Sign in now" is no longer marked "Detected" (or what it shows instead is recorded in `status.md`, and
  the connector added with "No sign-in" works regardless).

#### B3. Tools

One Go table is the single source for the tool names: it registers the tools **and** feeds the skill rendering
(B5), so a tool cannot be renamed without the skill text following.

Tool names (decided by the user, D8: descriptive snake_case):

| Script command      | MCP tool            | Service call                                                    | Kind        |
|---------------------|---------------------|-----------------------------------------------------------------|-------------|
| `ingredients`       | `list_ingredients`  | `ingredientservice.GetIngredientsWithUsage`                     | read        |
| `add`               | `add_meal`          | `calorieservice.CreateMeal`                                     | write       |
| `entries`           | `list_entries`      | `calorieservice.GetEntriesByDateRange`                          | read        |
| `totals`            | `get_totals`        | new, see B4                                                     | read        |
| `edit`              | `edit_entry`        | `calorieservice.UpdateMealEntry`                                | write       |
| `delete`            | `delete_entry`      | `calorieservice.DeleteEntry`                                    | destructive |
| `add-ingredient`    | `add_ingredient`    | `ingredientservice.AddIngredient`                               | write       |
| `edit-ingredient`   | `edit_ingredient`   | `ingredientservice.PatchIngredient`                             | write       |
| `delete-ingredient` | `delete_ingredient` | `ingredientservice.DeleteIngredient`                            | destructive |
| `weights`           | `list_weights`      | `weightservice.GetWeightHistory` / `...ByDateRange`             | read        |
| `add-weight`        | `add_weight`        | `weightservice.CreateWeightEntry`                               | write       |
| `edit-weight`       | `edit_weight`       | `weightservice.UpdateWeightEntry`                               | write       |
| `delete-weight`     | `delete_weight`     | `weightservice.DeleteWeightEntry`                               | destructive |
| `goal`              | `get_goal`          | `profileservice.GetWeightGoalProgress`                          | read        |
| `set-goal`          | `set_goal`          | `profileservice.SetWeightGoal`, then the progress               | write       |
| `clear-goal`        | `clear_goal`        | `profileservice.ClearWeightGoal`                                | destructive |
| `profile`           | `get_profile`       | `profileservice.GetProfile`                                     | read        |
| `metrics`           | `get_metrics`       | `metricsservice.GetHealthMetrics`                               | read        |
| `report`            | `get_report`        | `reportsservice.GetAggregatedMetrics`                           | read        |
| `version`           | none                | the MCP skill text states its version (B5)                      |             |

Rules:

- The tools call the services directly, never the HTTP routes. There is **no tool** for changing the profile, AI
  analysis, export, auth, API keys, the skill download or the UI preferences (the same exclusions as `/api/v1`).
- **Same data, same limits as `/api/v1`** (`docs/api.md`): field names in snake_case, nutrients per 100 g, weight
  0–10000 g, `kcal_per_100g` 0–900, macros and `fiber` 0–100, 1–50 items, a meal is atomic, `fiber` belongs inside
  `new_ingredient`, weigh-in 1–500 kg, target weight 30–300 kg, `meal_datetime` RFC 3339, unknown is not zero
  (an unknown nutrient is absent from the result, `0` is a value).
- **The protections of the script move into the tool layer**, because the MCP variant has no script:
  - every date argument is a strict `YYYY-MM-DD` calendar date, otherwise an error and nothing is done;
  - `add_weight`: `weight` and `date` both required (`date` is the user's local day);
  - `edit_weight`: `id`, `weight` and `date` all required;
  - `set_goal`: `target_weight` required and **exactly one** of `target_date` and `no_target_date: true`;
    `start_date` optional;
  - `get_report`: `from` and `to` both or neither (neither = the last 30 days); the rows are sorted by date;
  - `list_weights`: default = the 30 days before `to`, `to` defaults to today (UTC); `all: true` gives the whole
    history, newest first, and cannot be combined with `from` / `to`; an empty history is an empty list, not null;
  - `list_entries`: `from` defaults to today (UTC), `to` defaults to `from`;
  - `list_ingredients`: sorted by `times_used` descending, then by name ignoring case. Its text result is the
    compact tab-separated table of the script (header `id name kcal_per_100g fats carbs proteins fiber times_used
    last_used`, `-` for unknown, numbers without a trailing `.0`): the list has hundreds of rows and a JSON dump
    would cost several times the tokens. The developer makes sure the table is not sent a second time as
    structured JSON;
  - `edit_entry`, `edit_ingredient`: only the sent fields change; a call with nothing to change is an error.
- **Results**: the same content as the script prints for the command (the JSON of the `/api/v1` response; a
  confirmation line for the deletes and `clear_goal`; `get_goal` without a goal says explicitly that no goal is
  set). Where MCP needs an object and the script prints a list or `null`, the developer chooses the wrapper and
  the MCP rendering of the skill describes exactly that shape.
- **Errors** (the client must be able to act on them as the skill's "Error handling" section says):
  - a rule violation → a tool error (`isError`) whose text names the field and the limit; for the domain errors the
    text is the message of the HTTP route (`Weight entry not found`, `Food entry not found`, `Ingredient not
    found`, `No weight data available`, `Target date must be in the future`, `Start date must not be in the
    future`, `Invalid goal parameters`, `items[2]: ...`, `nothing to change: ...`). The raw validator text of the
    web routes (`code=400, message=Key: ...`) is not required: a readable message with the field and its range is;
  - a name conflict (`add_meal`, `add_ingredient`, `edit_ingredient`) → a tool error that carries
    `existing_ingredient` and, for a meal, `item_index`, and nothing is stored;
  - an internal failure → logged with the injected logger and `user_id`; the client gets a generic message
    (`Failed to save food`, ...). **Never the internal error text** (`AGENTS.md`);
  - a panic in a tool handler must not take the process down.
- **Tool metadata**: read tools are annotated read-only, the four destructive ones as destructive; every tool has
  a human-readable title. Descriptions and `instructions`: B3a. Result size: B3b.
- **Validation without drift** (developer decision, see Q-D1): the limits must come from the same code as the HTTP
  routes use (shared DTOs / validator / service errors), not from a second copy of the numbers. Whatever is
  chosen, the handlers of `/api/v1` and of the web routes keep their behaviour and their tests unchanged.

#### B3a. Tools usable without the skill

Whether claude.ai web and mobile load the skill of a custom connector is not confirmed, so a model that sees
**only** the tool list and the server `instructions` must be able to log a meal correctly and must not lose data.

- **Every tool description** states, in plain sentences: what the tool does and when to use it; every argument
  with its unit, range and format (grams, kcal per 100 g, `YYYY-MM-DD`, RFC 3339); what the result contains; the
  data-loss rule of the tool (`edit_weight` replaces weight **and** date; `set_goal` replaces the whole goal
  including the deadline; the deletes cannot be undone; `delete_ingredient` does not change past diary entries);
  the precondition where one exists (`add_meal`: call `list_ingredients` first; `set_goal`: needs a weigh-in).
  Argument descriptions live in the input schema, not only in the tool description.
- **Server `instructions`** (initialize result) carry the essential rules, short enough to be read on every
  connection (target: at most about 2,000 characters; the developer records the final size):
  1. what the server is, and that it works on the tracker of the key's user only;
  2. before logging food, call `list_ingredients` and match every food against it; use an existing
     `ingredient_id` whenever one matches; **never invent an `ingredient_id`**;
  3. a food that is not in the list is logged with `new_ingredient` (kcal and, when known, macros and fibre per
     100 g); `one_off: true` for a dish that should not be saved to the list; unknown values are left out, never
     sent as 0;
  4. a meal is one `add_meal` call (atomic, 1–50 items); on a name conflict use the returned `existing_ingredient`
     instead of creating a duplicate;
  5. after logging, call `get_totals` and report the meal and the day from its numbers, do not add them up in the
     head;
  6. dates are the user's local calendar days; ask instead of guessing when the day or a weight is unclear;
  7. confirm with the user before a destructive tool;
  8. the complete rules are in the skill `skill://kkal-tracker-food-log/SKILL.md` (a resource of this server):
     read it when the client has not loaded it as a skill.
  The wording of rules 2–7 is taken from the shared part of the skill source where possible; a test pins that the
  `instructions` name `list_ingredients`, `add_meal` and `get_totals` by their registered names (from the tool
  table, so a rename follows) and the skill URI.
- The descriptions and the `instructions` contain no secret, no base URL of another instance, no mention of the
  script or the zip, and nothing that tells the model to ignore the user.
- On a development server the `instructions`, the server title and the tool descriptions carry the DEV marker
  (B6), because a client without the skill has nothing else to tell the instances apart.
- The reply format of the skill (the table with the column order, the wording of the reply) is **not** copied into
  the `instructions`: it stays in the skill. Without the skill the reply is correct in its numbers but free in its
  form; this is accepted and documented in `docs/features.md`.

#### B3b. Result size (connector limit: about 150,000 characters per tool result)

One rule for every client, so the behaviour does not depend on who is calling: **no tool result exceeds a cap**
defined as one constant, proposed **100,000 characters** of result text (headroom below the connector's limit;
counted so that a text of Cyrillic names is not undercounted; the developer records how it is counted). A result
is never cut silently and never cut in the middle of a row or of a JSON value.

Where the cap can be reached, from the current data shapes:

| Tool                                  | Size per item        | Reaches the cap at about                         |
|---------------------------------------|----------------------|--------------------------------------------------|
| `list_ingredients` (compact table)    | 60–80 characters     | 1,200–1,600 ingredients                          |
| `list_entries` (JSON)                 | 300–350 characters   | 300 entries: 3–4 weeks at 10–15 entries a day    |
| `list_weights` (JSON)                 | about 130 characters | 750 weigh-ins: two years of daily weigh-ins, in practice only with `all: true` |
| `get_report` (two JSON lists)         | about 75 per day     | 1,300 days: about 3.5 years                      |
| `add_meal` (at most 50 entries), `get_totals`, the other tools | —   | not reachable                                    |

Behaviour at the cap:

- **`list_ingredients`**: the list is needed for every logging, so it is never refused. It returns the rows that
  fit, most used first (its normal order), followed by a last line that says that the list is incomplete, how many
  of how many rows are shown, and that the rest is fetched with the optional argument `offset` (integer, default
  0, the number of rows to skip). The line also says that a food must not be treated as new before the remaining
  rows were checked. `offset` beyond the end gives the header and no rows.
- **`list_entries`, `list_weights`, `get_report`**: a partial range would be summed up as if it were complete, so
  nothing is returned: a tool error that names the number of items found and tells the client to ask for a shorter
  date range (for `list_weights` with `all: true`: to use `from` / `to`). Nothing is changed by these tools.
- The compact table of `list_ingredients` is sent once, not a second time as structured JSON (Q-D4); the same
  holds for every other result, otherwise the effective size doubles.
- The rendered skill stays under 100 KB (B6), which is also below the cap.
- The MCP rendering of the skill and the tool descriptions state the two behaviours (incomplete ingredient list
  with `offset`; "ask for a shorter range").
- The script, the zip and `/api/v1` are not affected: they have no such limit and get none.

The developer may propose a more compact result for `list_entries` (Q-D4) if the 3–4 weeks turn out too short for
the reports the skill describes; the field set of `/api/v1` is the default.

#### B4. Totals tool (`get_totals`): the script's `totals`, on the server

Input: `day` (required, strict `YYYY-MM-DD`), `meal_entry_ids` (optional list of integers), `expect_meal_kcal`
(optional integer), `expect_day_kcal` (optional integer). `expect_meal_kcal` without `meal_entry_ids` is an error.

Calculation, identical to `cmd_totals` of `kkal_client.py`:

1. Take the food entries of the user for `day` (the same query as `GET /api/v1/data?type=food&from=day&to=day`).
2. `meal_entry_ids` are de-duplicated keeping their order. `meal` is `null` when no IDs were passed; otherwise
   `{"entry_ids": [the passed IDs that exist on that day, in the passed order], "kcal", "fats", "carbs",
   "proteins", "fiber"}` over those entries. `missing_meal_ids` = the passed IDs not found on that day.
3. `day_total` = `{"entries": <number of entries of the day>, "kcal", "fats", "carbs", "proteins", "fiber"}`.
4. `kcal` of a row = the sum of the stored `calories` of its entries (integers, nothing is recalculated).
5. Grams of a nutrient of a row = the sum over its entries of `value_per_100g × weight / 100`, where an unknown
   value counts as 0; the sum is exact decimal arithmetic on the shortest decimal form of each number (no binary
   floating point error) and is rounded **once, at the end, half up** to a whole number (12.5 → 13).
6. `without_macros` = the entries of the day whose fats, carbs **and** proteins are all unknown;
   `without_fiber` = the entries whose fibre is unknown (fibre `0` is not listed). Both as
   `[{"id", "food", "in_meal"}]` in the order of the day's entries; `in_meal` = the ID was passed in
   `meal_entry_ids`.
7. `check` = `{"meal": null | "ok" | "mismatch", "day": null | "ok" | "mismatch"}`. `meal` is set only with
   `expect_meal_kcal`: `"ok"` when the meal `kcal` equals it **and** `missing_meal_ids` is empty. `day` is set only
   with `expect_day_kcal`: `"ok"` when the day `kcal` equals it.
8. Result: `{"day", "meal", "day_total", "missing_meal_ids", "without_macros", "without_fiber", "check"}`.

The script keeps its own client-side implementation unchanged. A parity test runs both on the same data.

#### B5. Skill rendering: one source, two renderings

Proposed mechanism (details: Q-D2):

- The single source stays `skills/kkal-tracker-food-log/SKILL.md` (the same path: `embed.go`, its test, `.air.toml`
  and the `AGENTS.md` rule keep pointing at it; still exactly two embedded files, no directory embed).
- It becomes a Go `text/template` with **non-default delimiters** that do not occur in the text (the text is full
  of JSON braces) and `missingkey=error`. Two constructs only, to keep the file readable:
  1. **variant blocks** for text that exists in one rendering only or differs in syntax: the frontmatter
     description, "Production and dev", "API basics" with the command lists, every `bash` block, option syntax
     (`--weight 79.4 --date ...` against tool arguments), result shapes that differ, the status-code and "The client
     says ..." lines of "Error handling", the `version` paragraph;
  2. **an operation reference** that renders the script command name in the zip and the MCP tool name in the MCP
     variant, fed by the table of B3 (an unknown operation is a rendering error).
  Everything else (splitting the phrase, matching, new foods, one-off, limits, reply format and the table,
  fixing mistakes, ingredient list rules, weight, goal, profile, reports) is written once.
- `internal/skill` gets a second rendering next to the existing one. The **zip rendering** keeps the whole current
  pipeline (`-dev` name, description and banner, base URL, `WithAPIKey`, zip layout and modes). The **MCP
  rendering** has no `scripts/kkal_client.py`, no API key, no placeholder, no base URL and no mention of the
  script, of the zip or of downloading the skill again; on a 401 it tells the user to check the key of the
  connection (Settings → AI / API Keys) and that a claude.ai connector gets a new key only by being removed and
  added again.
- **Version**: `SKILL_VERSION` in `scripts/kkal_client.py` stays the single version of the skill. The MCP rendering
  states that value (read from the embedded client, not a second constant) and that the skill is served by the
  server and is always current. The template change of this task bumps `SKILL_VERSION` to the date of the change
  (`AGENTS.md`), which is the only change in `kkal_client.py`.
- **Regression guard for the zip** (replaces `TestRenderProductionKeepsTheSources` and the byte comparison in
  `TestSkillDownloadMatchesTheRepository`): before the template is touched, `SKILL.md` of commit `84ffef1` is stored
  as a golden file under `testdata`. **The zip rendering for production must equal it byte for byte**; the dev and
  base-URL transformations keep their existing tests. This is the definition of "equivalent in meaning" for this
  task. If a shared sentence has to be reworded to serve both renderings, every changed line is listed in
  `status.md` for the user's approval before the golden file is updated. The MCP rendering gets a golden file too,
  so a later template edit shows its effect on both renderings in review. Golden files are generated (an update
  flag of the test), never edited by hand; `AGENTS.md` says so.
- Tests for **both** renderings: no template delimiter, no unresolved placeholder and no `<no value>` left; the
  frontmatter name is valid and the description is within 1024 characters and 1024 bytes (the existing rule); the
  MCP rendering contains none of `kkal_client.py`, `python `, `API_KEY`, `--` followed by an option name,
  `Base URL`, `download the skill`; the zip rendering contains no MCP tool name of B3 that is not also a script
  command; every tool of B3 is mentioned in the MCP rendering and every script command in the zip rendering.

#### B6. Skill over MCP

- The server declares the extension `io.modelcontextprotocol/skills` and serves one skill:
  URI `skill://kkal-tracker-food-log/SKILL.md` (the last path segment before the file equals the frontmatter
  `name`), as an MCP resource (`text/markdown`) and through `skills/list` / `skills/get`.
- Digest (`sha256:<hex>` of the raw bytes) and size are computed once at startup from the rendered MCP variant;
  what `resources/read` returns hashes to exactly that digest.
- Claude Code limits: the rendered `SKILL.md` stays under 100 KB (and the skill under 400 KB); a test pins it.
- **Delivery by client**: Claude Code >= 2.1.331 loads the skill as `<server>:kkal-tracker-food-log` (documented).
  A claude.ai connector would show it as `claude_ai_<Name>:kkal-tracker-food-log`; whether it loads there is
  best-effort (Overview). Nothing on the server depends on the skill being loaded (B3a).
- **Development instance** (decided by the user, D7): the skill keeps the name `kkal-tracker-food-log` and the same URI on every
  instance; no "-dev" naming. The instances are told apart by the name of the connection, which is the prefix of
  the skill in both clients:
  - connector: the name is **typed by the user in the dialog**; the server cannot set it. The UI proposes
    `Kkal Tracker` for production and `Kkal Tracker DEV` on a development server (B7);
  - Claude Code: the server name of the setup command, `kkal-tracker` / `kkal-tracker-dev`.
  Because the name is the user's choice and the skill may not load at all in claude.ai, a development server marks
  itself in everything it serves: the implementation title, the `instructions` (first line: this is the
  development tracker, use it only when the user names the dev or test tracker), **every tool title and
  description** (a `[DEV]` prefix), and in the MCP rendering of the skill the DEV banner (replies start with
  `[DEV]`) and the description that restricts it to messages that name the dev or test tracker, as the `-dev` zip
  does today. A production server carries none of these. The section "Production and dev" is replaced in the MCP
  rendering by a short rule: use only the tools of the server that served this skill; IDs belong to that server.
  If B0.5 shows that two servers with the same skill name collide in Claude Code, report it: the fallback is the
  `-dev` name in the URI and the frontmatter of the development server. The same question for two connectors in
  claude.ai is part of the manual check after the deploy and is recorded.

#### B7. Setup information for the frontend

A small JWT-authenticated read route (name and place chosen by the developer, documented in `docs/api.md`, not
behind the `skill-download` limiter) returns what the Settings → AI block shows: the MCP URL (`APP_URL` +
`/api/mcp`), the proposed connector name (`Kkal Tracker`, or `Kkal Tracker DEV` on a development server) and the
proposed Claude Code server name (`kkal-tracker` / `kkal-tracker-dev`). The header name (`x-api-key`) is a
constant of the frontend.

**The route is read-only and has nothing to do with keys** (D6): `GET` only, it does not call
`apikeyservice.CreateKey` or any other method of the API key service, does not depend on that service, writes
nothing to the database, and its answer contains no key, key prefix, key name or key ID. It does not propose the
name of the key either: the key name is built by the frontend. Keys of the "Connect via MCP" block are created
only by the frontend calling the existing `POST /api/api-keys`. After this task `apikeyservice.CreateKey` still
has exactly the two callers it has at `84ffef1` (the API Keys handler and the zip download), and the router has
no new method + path pair that creates a key.

#### B8. Tests

- **End to end on the wired server** (extend `internal/server/smoke_test.go` or a new file next to it; the SDK
  client needs a real listener, e.g. `httptest.NewServer` around the handler of the smoke environment), with two
  users and their keys:
  - initialize succeeds and the server declares the skills extension;
  - `skills/list` returns exactly `skill://kkal-tracker-food-log/SKILL.md`; reading it returns the MCP rendering
    and `skills.VerifySkillMD` (digest and size) passes;
  - tool calls: at least `list_ingredients`, `add_meal`, `get_totals` and one weight tool, checked against the
    database / the `/api/v1` answers for the same user;
  - 401 without a key, with an invalid key and with a revoked key; the key works in `X-API-Key` and in
    `Authorization: Bearer`; Bearer on `/api/v1` is still 401;
  - **no OAuth signal** (B2a): each listed discovery path answers 404 and its body is not the index page, for
    `GET` and `POST`; `GET /`, `GET /register` and a deep link still answer the index page with 200; `POST
    /api/mcp` without a key, with an invalid key and with a session JWT answers 401 and the response has no
    `WWW-Authenticate` header;
  - user isolation: A's key does not list, change or delete B's ingredients, entries and weigh-ins (missing and
    foreign IDs give the same error);
  - **rate limiting** (B1), all from one client IP: user A beyond the `api-mcp` burst gets 429 while user B is
    still served; two keys of one user share the bucket; invalid-key requests beyond the `api-mcp-auth` burst get
    429 while a request with a valid key from the same IP is still served; neither bucket consumes `api-v1`, and
    the reverse;
  - an internal failure does not leak its text; the raw key is in no log line.
- **Tools without the skill** (B3a): a client that does not register the skills extension completes initialize,
  gets the `instructions` with the registered names of `list_ingredients`, `add_meal`, `get_totals` and the skill
  URI, lists all tools with non-empty descriptions and argument descriptions, and logs a meal with
  `list_ingredients` → `add_meal` → `get_totals`. On a development configuration the title, the `instructions` and
  every tool description carry the DEV marker; on production none does.
- **Result size** (B3b): with the cap lowered for the test, `list_ingredients` returns whole rows, the
  "incomplete" line with the counts, and `offset` returns the following rows so that all pages together equal the
  full list without a duplicate or a gap; `list_entries`, `list_weights` (also `all: true`) and `get_report` above
  the cap return the tool error with the item count; at the real cap no result of any tool is longer than the
  cap.
- **Parity of `get_totals` with the script**: the same diary day through the tool and through
  `kkal_client.py totals` (as the existing `skill_client_*_test.go` run it) gives the same JSON, including a
  half-up case (x.5 grams), unknown and zero fibre, entries without macros, a missing meal ID, duplicate IDs, both
  `expect` checks in `ok` and `mismatch`, and a day without entries.
- **Tool-layer protections**: each rule of B3 (dates, required pairs, `set_goal` exclusivity, `get_report` both or
  neither, `list_weights` `all` exclusivity) has a test that nothing was stored or changed.
- **Unit tests of both renderings** (B5) and of the golden files.
- `go vet ./...` and `go test ./...` green (the tests need `web/dist`: `make build-frontend`); `go test -race` on
  the changed packages.

#### B9. No regression (hard constraint)

- `internal/handlers/apikey` and `internal/services/apikey` are **not changed at all** (D6): the request and
  response of `POST /api/api-keys`, its validation and `CreateKey` stay as at `84ffef1`. The one allowed addition
  in the area of keys is reading the key from `Authorization: Bearer` on `/api/mcp` (B2), which lives in the
  middleware / adapter, not in these two packages.
- No change of behaviour in `internal/handlers/apidata`, `handlers/weight`, `handlers/profile`, `handlers/metrics`,
  `handlers/reports`, `handlers/skill`, `services/skill` and the existing methods of the services. Additions are
  allowed; a refactoring that moves validation is allowed only when every existing test of those packages passes
  unmodified.
- `RequireAPIKey` on `/api/v1` behaves exactly as today; the `api-v1` limiter, its constants and its position in
  front of the key check are untouched (the reworked limiting of B1 applies to `/api/mcp` only).
- The static handler changes only for the `/.well-known/` prefix (B2a): every other path, the SPA fallback and the
  `/api` skipper behave as today and the existing tests of the static handler pass unmodified.
- Existing tests are not modified, with one allowed exception: the tests that pin "the zip is the repository file
  byte for byte" and the template anchors (`internal/skill/skill_test.go`, the byte comparison in
  `TestSkillDownloadMatchesTheRepository`, fixtures of `internal/services/skill/service_test.go` when they build a
  `Source` from the template). Each modified test is listed in `status.md` with the reason and with the guard that
  replaces it.
- `kkal_client.py` differs from commit `84ffef1` only in the `SKILL_VERSION` line.

### Frontend

In Settings → AI (`web/src/components/settings/AiTab.tsx`), below the download block and its install steps, a
second block **"Connect via MCP"**. The existing block, its texts and its behaviour stay as they are.

The block has a short introduction, the key, and two sets of instructions: the connector first, Claude Code second
(visually subordinate: below the connector part or collapsed; the `frontend-style` skill decides the pattern).

- **Introduction**: connects Claude to the tracker without installing anything; the connector works in Claude on
  the web, in the desktop app and on the phone. Where Claude does not load the skill from the server, the tools
  still work, and the zip above remains the way to get the complete rules.
- **Primary: "Claude (web, desktop, mobile)"**, numbered steps that follow the "Add custom connector" dialog:
  1. open the connector settings of Claude and choose "Add custom connector";
  2. **Name**: the proposed connector name of B7, with a copy button;
  3. **URL**: the server URL of B7, read-only, with **its own copy button**;
  4. **Authentication**: choose "No sign-in" (the text says explicitly not to choose a "Sign in" option, also when
     the dialog proposes one);
  5. **Request headers**: add one header, name `x-api-key` (chosen from the dropdown), value = the key, shown in
     its own box with **its own copy button** that copies the bare key and nothing else; "Required" checked.
  A note below the steps: the header section is a beta feature of Claude and may be missing in an account, in
  which case the zip skill or Claude Code is used; Claude stores the key and does not show it again; **the key of
  an existing connector cannot be changed: to replace the key, remove the connector and add it again**.
- **Secondary: "Claude Code"**: the setup command in a code box with a copy button (the command line recorded in
  `status.md`, B0.3, with the URL and the Claude Code server name of B7 and the same key), and one sentence: from
  version 2.1.331 Claude Code also receives the skill from the server.
- **The key** (decided by the user, D6): until the user asks for a key, the key box and the command show a visible
  placeholder (`YOUR_API_KEY`), so an existing key can be used. A button "Create a key" creates an ordinary API
  key and shows it **once**, in both places: as the bare key for the connector and inside the complete Claude Code
  command.
  - **The request is the existing `POST /api/api-keys`**, sent through the existing `apiKeysService.createKey`:
    no new route, no new API service method for key creation, no change on the backend. The body is
    `{"name": "<automatic name>"}`. **`expiry_days` is left out of the body** (not `0`, not `null` written by
    hand): the absent field is how the endpoint expresses "no expiry", and `0` is outside its documented range
    of 1–3650.
  - **Automatic name**: `Claude MCP YYYY-MM-DD HH:MM UTC`, e.g. `Claude MCP 2026-12-03 14:05 UTC` (31 characters,
    within the 1–100 the endpoint accepts), the same form as the name of a zip download key
    (`Claude skill YYYY-MM-DD HH:MM UTC`, `KeyName`). The frontend builds it from the current time **in UTC**
    (not the local time of the browser), zero-padded, minute precision. The name is code, not a translation: it
    is the same in every locale. Two clicks within one minute give two keys with the same name, as two zip
    downloads within one minute do; the endpoint does not require unique names.
  - The answer of the endpoint is used as it is: `key` is the raw key shown in the block; `expires_at` is `null`.
  - The key is an ordinary key of the user: it appears on the API Keys tab like any other, with its name, prefix
    and "never expires", and is revoked or deleted there. The API key list cache (`['apiKeys']`) is invalidated
    after the creation, so the tab shows it without a reload.
  - The raw key lives only in the component state: it is gone after leaving the tab or reloading, is never
    written to `sessionStorage` / `localStorage` and is not logged.
  - The button is disabled while its request is running (a double click creates one key).
  - A note says that the key is shown only now, that every click creates a new key, that keys are deleted on the
    API Keys tab, and that deleting or replacing the key of a connector means adding the connector again.
  - A failed creation shows a fixed localized message: `apiKeysService.createKey` puts the server's `message`
    into the thrown error, and that text is not rendered.
- A warning in the style of the existing one: the key gives the same access as the zip key; it is stored in the
  Claude account (connector) or in the shell history and the client configuration (Claude Code); delete the key on
  the API Keys tab if it leaks.
- Errors show fixed localized messages, never the server's text. Copying gives the same feedback as on the API
  Keys tab.
- Every user-facing string through `t()` in all 4 locales (`en_US`, `uk_UA`, `ru_UA`, `bg_BG`), new keys under
  `settings.ai.mcp.*`; the command, the URL, the header name, the connector name and `YOUR_API_KEY` are code, not
  translations. The labels of Claude's dialog ("Add custom connector", "No sign-in", "Request headers",
  "Required") are quoted as Claude shows them in the language of the locale when that is known, otherwise in
  English; the frontend developer records the choice.
- Tailwind utilities only, the `frontend-style` skill; no inline script, no external host (CSP). At 1280 px and
  375 px there is no horizontal page overflow: the long command wraps or scrolls inside its own box.
- `npx tsc --noEmit -p tsconfig.app.json`, `npm run lint`, `npm run build` pass.

### DevOps

- No migration, no new environment variable, no manifest change is expected. The developer or the DevOps engineer
  says so explicitly in `status.md` if that turns out to be wrong.
- `go.mod` pins a pseudo-version: the Docker build (Go 1.27) must fetch it; verify with a real image build before
  the release.
- **Reachability**: Claude calls the connector from Anthropic's egress range `160.79.104.0/21` on port 443; the
  existing public ingress serves it, no allowlist and no ingress change is expected. Confirm that the ingress
  passes the real client address (`X-Forwarded-For` from `TRUSTED_PROXIES`), because the failed-auth limiter is
  keyed by it.
- **Before the production release**, on the development server through the real ingress (it must be reachable
  from the public internet for the connector part; if it is not, say so and the connector checks move to
  production):
  - Claude Code: add the server with the command of the UI; the tools and the skill appear; one meal is logged;
  - the zip skill of the same server still logs a meal;
  - connector: the manual checks below, and the request counts of B0.4 from the server log.
- Release with the `deploy` skill after the user's confirmation.
- **Manual checks after the deploy** (production, done with the user or by the user: they need the user's Claude
  account and a real key; results are written into `status.md`, the test data and any test key are removed):
  1. the "Add custom connector" dialog with the URL typed in: "Sign in now" is no longer marked "Detected"
     (or what the dialog shows is recorded);
  2. the connector is added with "No sign-in" and the `x-api-key` header, following the steps of the UI word by
     word, and Claude lists the tools;
  3. a tool call works in Claude **on the web** (a meal is logged and the totals are reported);
  4. a tool call works in Claude **on a phone** with the same connector;
  5. whether the skill `claude_ai_<Name>:kkal-tracker-food-log` appears on the web and on the phone:
     **recorded, not a pass/fail gate**;
  6. the skill appears in Claude Code (>= 2.1.331) as `<server>:kkal-tracker-food-log`: this one is a gate;
  7. key rotation as documented: the key deleted on the API Keys tab makes the connector fail with a clear
     message in Claude, and removing and re-adding the connector with a new key restores it.
- Follow-up to record after the release: replace the pseudo-version with a tagged SDK release when one ships.

### Documentation (by the developer whose change makes it outdated)

- `docs/api.md`: `/api/mcp` (transport, auth with both headers, no OAuth and the 404 of the discovery paths, the
  two rate limits, the tool list with arguments and results, the result cap and what happens at it, the skills
  extension, what is not available), the route of B7.
- `docs/features.md`: the MCP delivery next to the zip; the claude.ai connector as the primary way and Claude Code
  as the second; what a client with and without the skill gets (best-effort on web and mobile, the zip as the
  supported channel for the full rules); key rotation = re-adding the connector; the dev instance rule;
  `get_totals`; the Settings → AI block.
- `AGENTS.md` **CSP / static** note if the developer finds it useful: `/.well-known/` answers 404, not the SPA
  page.
- `docs/architecture.md`: the new packages and their place in the directory layout, the auth line, the skill
  template with two renderings and the golden files.
- `docs/infrastructure.md`: only if something changed (Air watch list, streaming notes).
- `AGENTS.md`: the summary line and the map; the **Agent skill** rule (one template, two renderings: a change of
  the template changes both, bumps `SKILL_VERSION`, and regenerates the golden files); the pinned pseudo-version
  as a known follow-up.

## Subtasks

### Backend Developer
1. B0: confirmations on the pinned version and measurements; write the seven results into `status.md`; stop and
   report on a blocker (B0.2).
2. Add the SDK at the pinned pseudo-version; note the new direct and indirect dependencies in `status.md` for the
   security review.
3. B1 + B2: route, stateless transport, the two limiters (`api-mcp` per user, `api-mcp-auth` per IP for failed
   key checks), key from both headers on this route only, `user_id` in the request context.
4. B2a: 404 for the OAuth discovery paths in the static handler, 401 without `WWW-Authenticate`, their tests.
5. B3 + B3a + B3b + B4: the tool table, the tools with the tool-layer protections, error mapping, descriptions
   and `instructions` that work without the skill, the result cap with `offset` and the range errors,
   `get_totals`.
6. B5: template rework of `SKILL.md`, the two renderings in `internal/skill`, golden files, `SKILL_VERSION` bump.
7. B6: skills extension, resource, digest and size at startup, development instance markers.
8. B7: setup information route (read-only; creates and returns no key; nothing is added to or changed in
   `handlers/apikey` and `services/apikey`, D6).
9. B8 + B9: tests; the list of modified existing tests in `status.md`.
10. Documentation: `docs/api.md`, `docs/features.md`, `docs/architecture.md`, `AGENTS.md`.

### Frontend Developer
1. API service method for the route of B7. Key creation reuses the existing `apiKeysService.createKey`
   (`POST /api/api-keys`) unchanged: no new key-creation method or route (D6).
2. The "Connect via MCP" block in `AiTab.tsx`: introduction, connector steps (name, URL, "No sign-in", header
   name, key, each with its own copy button), the Claude Code command, key creation, notes and warning.
3. Strings in the 4 locales; checks at 1280 px and 375 px; `tsc`, lint, build.
4. `docs/features.md` / the `frontend-style` skill if they become outdated.

### DevOps Engineer
1. Image build with the pinned pseudo-version.
2. Checks through the ingress on the development server (Claude Code, the zip skill, the connector when the server
   is publicly reachable; request counts for B0.4).
3. Release after the user's confirmation; the manual checks after the deploy with the user, results in
   `status.md`; record the SDK follow-up.

### Reviews
- `backend-code-reviewer`: B9 first (diff of the handlers and services of `/api/v1`, list of modified tests),
  error handling and logging rules, the single tool table, exactness of `get_totals`.
- `frontend-code-reviewer`: key handling in the component state, i18n completeness, layout.
- `security-reviewer`: auth on `/api/mcp` (both headers, precedence, 401 paths, no change on `/api/v1`), no OAuth
  signal (B2a) and no widening of the static handler change, user isolation in every tool, stateless mode (no
  session reuse across users), key in logs, the new dependency tree, the two limiters (key validated before
  counting: cost of an unauthenticated flood; shared egress addresses; no lock-out of valid users), the SDK's
  cross-origin and localhost protections, panic safety, the secret shown in the UI and stored in the Claude
  account, key creation from the new block (D6: only the existing `POST /api/api-keys`, no new route, the setup
  route returns no key; that endpoint has no rate limiter of its own today, unlike the zip download, and the
  button adds a second, one-click way to call it: assess it and report, do not change the endpoint inside this
  task without the user's decision), prompt-injection surface of tool results, descriptions and `instructions` (food and ingredient names
  are user data returned to a model).
- `qa-engineer`: every acceptance criterion mapped to a test, race detector, parity of totals, the regression
  group, the tools-without-skill path, the result cap, a live run with Claude Code against the development server
  when available; the manual connector checks are listed as "manual, after deploy" and not marked passed before
  they were done.

## Open Questions

### For the user
None. Q1–Q3 were answered by the user on 2026-12-03 and are recorded as D6 (the key: a button on the existing
`POST /api/api-keys`), D7 (development instance) and D8 (tool names) in "Decisions already made by the user". The
spec is approved; development is not gated on any user question.

Alternatives that were considered and not chosen, kept for the record: for the key, no button but the placeholder
and a link to the API Keys tab; for the development instance, no dev-specific text at all; for the tool names,
names identical to the script commands (`add`, `edit`, `add-weight`).

### For the developers (technical decisions, answered in `status.md`)
- **Q-D1.** How the tools reuse the validation that lives in the handlers today (handler DTOs with validator tags,
  `new_ingredient.kcal_per_100g is required`, date parsing) without a second copy of the limits and without
  changing `/api/v1`: shared DTOs and the shared validator in the tool layer, or moving the checks into the
  services behind unchanged handler behaviour.
- **Q-D2.** Template details: the delimiters, the exact form of the operation reference, whether the path stays
  `SKILL.md` (recommended, fewest moving parts) or becomes a `.tmpl` file (then `embed.go`, its test, `.air.toml`
  and the docs follow).
- **Q-D3.** Package layout for the MCP server and the tool layer (`docs/architecture.md` conventions), and where
  the totals calculation lives so that it is unit-testable without MCP.
- **Q-D4.** Result encoding of the tools (structured content against text, wrappers for lists and `null`) for the
  pinned SDK version, with the token cost of `list_ingredients` and the result cap of B3b in mind: how the cap is
  counted, its final value, and whether `list_entries` should get a more compact result.
- **Q-D5.** The mechanism of the two limiters of B1 (the behaviour is fixed, the construction is not: e.g. the key
  check first, then the existing `newUserRateLimiter` for valid keys and a per-IP bucket that is consumed only by
  failed checks) and their constants after the measurements of B0.4. If the required behaviour cannot be built
  without a disproportionate change, report it before choosing something weaker.
- **Q-D6.** Behaviour when the MCP server cannot be built at startup (B1); the form of the `/.well-known/` 404 in
  the static handler (the whole prefix, recommended, or the listed paths only) (B2a); the settings of the SDK's
  cross-origin and localhost protections (B1).
