# Architecture

## Stack
- **Backend**: Go 1.26+ (Docker builds with 1.27), Echo v5 (handlers take `*echo.Context`)
- **Frontend**: React 19, TanStack Query & Router, TypeScript, Vite, Tailwind CSS v4, Chart.js, date-fns, lucide-react
- **Database**: SQLite only (modernc.org/sqlite), Goose migrations. `queries.go` still has PostgreSQL-dialect variants;
  they are not wired up: there is no driver and no configuration option
  - App connections (`database.New`: server, seed, `scripts/create_user.go`, tests) enforce foreign keys and wait 5 s
    on locks held by another connection (`database.BusyTimeout`). Both are `_pragma` DSN parameters, so the driver
    sets them on every pooled connection; `DATABASE_PATH` stays a plain file path
  - The journal mode stays rollback (`delete`); nothing sets WAL
  - `cmd/migrate` (`database.Migrator`, also used by `scripts/create_user.go` and the tests) runs migrations with
    foreign keys off, so rebuilding a parent table does not cascade-delete its children, then runs
    `PRAGMA foreign_key_check` after `up` and `down` and fails, naming the tables, if any row lost its parent
- **Auth**: bcrypt passwords, email activation; web sessions are a 15-minute access JWT (`Authorization: Bearer`, held
  in the frontend's memory only) plus a rotating refresh token in an `HttpOnly` cookie (see "Sessions");
  `X-API-Key` auth for `/api/v1`; the same API keys for the MCP endpoint `/api/mcp`, in `X-API-Key` or
  `Authorization: Bearer` (no OAuth)
- **MCP**: the official `github.com/modelcontextprotocol/go-sdk` (Streamable HTTP, stateless, protocol revision
  `2026-07-28`) with its `extensions/skills` package. The package is not in a tagged release yet, so `go.mod` pins a
  pseudo-version of `main` (commit `723d70e`); **follow-up: replace it with a tag when one ships**
- **I18n**: react-i18next (frontend) + own translator (backend) with embedded locale files; `en_US`, `uk_UA`, `ru_UA`, `bg_BG`
- **Logging**: slog, created in `main.go` and passed through dependency injection; JSON format in production
- **AI**: multi-provider service (OpenAI now, providers are activated by their API keys)
- Versions: `go.mod`, `web/package.json`. TypeScript stays on 6.0: typescript-eslint supports TypeScript < 6.1 only

## Directory layout
```
cmd/
  web/                  # main web server
  migrate/              # migration runner CLI
  seed/                 # database seeding (seed files in sql/)
internal/
  auth/                 # JWT token management
  config/               # configuration from the environment
  database/             # SQLite connection, migration helpers
  food/                 # food value limits and food name cleaning/normalization shared by the calorie and ingredient services
  handlers/<domain>/    # HTTP handlers; mcpserver/ is the MCP endpoint: tools, instructions, result cap, skill resource
  i18n/                 # backend translator with embedded locale files
  logger/               # slog setup
  middleware/           # auth (stateless access JWT), API key, logger, validator
  models/               # user, calorie_entry, ingredient, weight_history, activation_token, api_key, user_preference,
                        # user_session
  repositories/         # data access, one file per entity
  server/               # wiring, routes, security (CSP, rate limits), end-to-end tests
  services/<domain>/    # business logic
  skill/                # the agent skill: the operation table (script command ↔ MCP tool), the two renderings of
                        # SKILL.md (zip: -dev variant, base URL, API key; MCP: tool names), golden files in testdata/
migrations/             # Goose SQL migrations
scripts/                # utility scripts (create_user.go, install-local-db.sh)
skills/                 # product feature: skills for external agents (food, weight, goal, metrics, reports via /api/v1)
  kkal-tracker-food-log/      # the skill template: SKILL.md (a text/template with two renderings) and
                              # scripts/kkal_client.py with the API_KEY_HERE placeholder
  embed.go                    # embeds the two template files, listed one by one
web/
  src/api/              # API service classes, one per backend domain; client.ts: the web session and apiFetch
  src/components/       # components (flat + ai/, reports/, settings/)
  src/hooks/ src/types/ src/utils/ src/styles/
  src/i18n/             # i18next config + locales/
  src/pages/            # Dashboard, FoodList, Profile, Report, Settings, AIInsights, ...
  public/               # favicon, icons
  dist/                 # build output (generated, git-ignored), embedded by web/embed.go
kubernetes/             # base/, overlays/{dev,prod}/, backup/ (backup image)
docs/                   # reference docs
data/                   # local SQLite database (git-ignored)
tmp/                    # Air output, logs (git-ignored)
```
Domains (handlers and services): ai, apidata (external `/api/v1`: data export, ingredient list and its editing
(create, update, delete), food logging), apikey, auth, calorie(s), email, export, ingredient(s), languages, metrics,
mcpserver (handler only: the MCP endpoint `/api/mcp` and `GET /api/mcp-setup`), preferences (per-user UI
preferences: key → JSON validated per key, table `user_preferences`), profile (incl. weight goals), reports, skill
(agent skill download with a new API key), static (embedded frontend: files and the SPA fallback, i.e. the index
page for a path that is neither a file nor a route, are served for `GET` and `HEAD` outside `/api` only; any other
method there, and `/.well-known/` without a real file, get the router's 404 `{"message": "Not Found"}`), totals (service only: calories, macros and fibre of a day and a meal, for the MCP tool
`get_totals`), weight.

Four handlers serve `/api/v1` (API key) next to their session routes, as the same handler methods registered a second
time in `internal/server/server.go`: weight, metrics and reports with their `RegisterRoutes`, profile with
`RegisterV1Routes` (the profile itself is read-only for API keys: no `PUT /api/v1/profile`). There is no separate
service layer for the external API in these areas: a change of a web route changes its `/api/v1` twin.

## MCP endpoint
- `handlers/mcpserver` builds one SDK server at startup and serves it at `/api/mcp` behind the API key middleware
  (`RequireAPIKeyOrBearer`). The Echo handler puts the user of the key into the request context under a private key
  and removes the key headers before the SDK sees the request; a tool that finds no user fails closed
- **Tools call the services directly**, never the HTTP routes, and answer with the DTOs of `handlers/apidata`
  (`mapping.go`), so the fields are those of `/api/v1`, with three exceptions that exist in the tool layer only
  (`mcpserver/output.go`; the services, `/api/v1` and the website keep their JSON): a weigh-in has **no
  `user_id`** (the DTO `weighIn` instead of `models.WeightHistory`); `get_metrics` adds
  **`activity_level_source`** (`profile` / `default`), taken from `HealthMetrics.ActivityLevelSource`, which the
  metrics service sets and does not serialize (`json:"-"`); **calculated numbers are rounded** at serialization
  (kcal to whole numbers, calculated kg to 2 decimals, `kg_per_day` to 4; an average of the report only when the
  day has several weigh-ins, by the unserialized `WeightDataPoint.Entries`). Stored values are never rounded.
  **A write answers the stored record**: the weight repository returns the row of its `INSERT` / `UPDATE ...
  RETURNING`, so the answer of a write equals the next read for every client. Validation is not copied: the services validate what they
  validate for the routes; the two ranges that live in validator tags of route DTOs (weigh-in, target weight) are
  checked with the same DTOs and the same validator, and the limits quoted in the tool descriptions are read from
  that code at startup (`limits.go`). What the skill client checks on the client (strict dates, required pairs,
  the deadline of a goal, the default periods, sorting) is done in the tool layer
- **One table of names**: `internal/skill.Operations` lists every operation with its script command and its MCP
  tool name, title and kind. The server registers its tools from it (`toolSpecs` is keyed by the command), and the
  tool descriptions, the instructions and the skill text take the names from it: a renamed tool is renamed everywhere
- **Results** are text only (no output schema, no structured copy), capped at `DefaultMaxResultBytes`
- **Rate limits** (`internal/server/security.go`): the key is checked first; a valid key counts against the bucket
  of its user (`api-mcp`), a failed check against the bucket of the client IP (`api-mcp-auth`)
- The SDK runs handlers on its own goroutines: a receiving middleware recovers panics (logged with the stack). It
  also refuses `subscriptions/listen`, the one request whose answer is a stream that stays open. The adapter refuses
  a JSON-RPC batch before the SDK sees it: the SDK would run every call of it inside one rate-limited request
- The SDK's DNS rebinding check (a loopback connection must carry a localhost Host) is replaced by the same check
  with the host of `APP_URL` admitted (`hostAllowed`): the development server runs behind nginx on the same machine,
  which passes the public Host on, and the SDK's check would answer 403 to every request there. The SDK's
  cross-origin (CSRF) protection is not enabled: the endpoint accepts no cookie or other ambient credential (the
  only cookie of the application, the session's refresh cookie, has `Path=/api/auth`, so a browser never sends it to
  `/api/mcp`, and it authenticates nothing there), the key is a request header that a page of another origin cannot
  send (CORS allows only `APP_URL` and has no `AllowCredentials`), and whether Claude's connector sends an `Origin`
  header is not documented, so the check could only break it
- If the server cannot be built at startup (a broken skill template, a tool the SDK refuses) the error is logged,
  the web application and `/api/v1` start as usual and `/api/mcp` answers 503 after the key check

## Sessions
Web login (`internal/services/auth/session.go`, `internal/handlers/auth/session.go`, tables `user_sessions` and
`user_session_retired_tokens`):
- **Access token**: the JWT of `internal/auth`, lifetime `auth.AccessTokenTTL` (15 minutes), sent as
  `Authorization: Bearer`. `RequireAuth` stays stateless, so an issued access token stays valid until it expires,
  also after a logout or a revocation (accepted: at most 15 minutes)
- **Refresh token**: 32 random bytes (base64url), one session row per login (devices, browsers; tabs of one browser
  share it). Only its sha256 hash is stored; the token and the hash are never logged. The cookie `kkal_refresh` is
  `HttpOnly; SameSite=Strict; Path=/api/auth`, no `Domain`, `Secure` everywhere except `ENVIRONMENT=development`
  (the dev server is also opened over plain HTTP by IP; an unset `ENVIRONMENT` is production, so `Secure`).
  `Max-Age` is the remaining lifetime of the session; clearing uses the same attributes with an expiry in the past.
  Only `/api/auth/login`, `/api/auth/refresh` and `/api/auth/logout` set or read it
- **Timeouts** (constants in the service): idle `SessionIdleTimeout` (30 days without a successful refresh),
  absolute `SessionAbsoluteTimeout` (90 days after the login). Times are stored in Unix milliseconds
- **Rotation**: a session has a current token, a previous one and retired ones: every token that leaves the
  {current, previous} pair is stored (hash only) in `user_session_retired_tokens`, in the same transaction as the
  rotation. Presented tokens:
  - current: rotation; it becomes the previous token, the old previous one is retired (a compare-and-swap on the
    current hash, so of concurrent refreshes exactly one rotates, the others fall under the next rule)
  - previous, within `RefreshGracePeriod` (10 s) of the last rotation: an access token without a new cookie (two
    tabs, a retried request); nothing changes
  - previous, later: the answer of the last rotation may never have arrived (a dropped connection, a closed tab),
    so the session rotates again from it: a new current token, the previous one stays, the replaced current one is
    retired (compare-and-swap on both hashes). No warning: this is how a lost answer recovers
  - retired: proven reuse (its successor was delivered and used, so two parties hold the session). The session is
    deleted, the answer is the 401 below, and a `Warn` line names the user, the session, the client IP and
    `session_revoked`. A thief is caught whichever side moves next: a victim who rotates again retires the thief's
    token, and a thief who rotated twice has retired the victim's
  - Trade-off: a copy that is exactly one rotation behind gets a session until the other side refreshes (at most
    15 minutes while the other side is active), the same exposure as a copy of the current token
  - Concurrent current and previous tokens after the grace window are two parties: whichever rotates first retires
    the other one's token, whose refresh then revokes the session
  - A session keeps its `MaxRetiredTokensPerSession` (3000) newest retired tokens: every rotation deletes the older
    ones in its transaction (by insertion order, `rowid`, over the covering index on `session_id`). 3000 rotations
    are about a month of refreshes every 15 minutes; a token retired before that is an ordinary unknown token (401,
    nothing revoked). With the per-session rate limit and the 50 sessions per user this bounds the table at
    150 000 rows per user
- **Refusals**: every refresh that does not lead to a token is the same 401 `{"message": "Invalid session"}` and
  clears the cookie; a storage failure is a 500 that keeps the cookie (a 500 must not log the user out). When the
  revocation of a reused token fails, the reuse is still logged at `Warn` (with `session_revoked=false`) and the
  answer is that 500
- **Rate limits** (`authhandler.RefreshLimits`, constants in `internal/server/security.go`): refresh and logout are
  not in the shared 5 req/s per-IP bucket of `/api/auth` (behind the load balancer it is shared by all users, and
  every open tab refreshes). A valid session may refresh 10 times at once, then once per 6 s; the check runs after
  the lookup and before anything changes. Refusals (a refresh answered 401, a logout that ended no session) are
  counted per IP (20 at once, then 1 per second; the `newRejectionCounter` of `api-mcp-auth`); over that the IP gets
  429 instead. Valid sessions never touch the per-IP counter, so a flood without a valid cookie cannot block them.
  Requests without any `kkal_refresh` cookie are not counted either (401 / 204 as usual): every visit of a
  logged-out user starts with such a refresh, and they cost no lookup. A retired token presented while its IP is over the limit has
  already revoked the session (and logged the warning) but answers that 429, which leaves the cookie; the next
  attempt gets the 401 that clears it.
  A 429 changes no cookie and no session, and the frontend treats it as a failure, never as the end of the session
- **Several cookies**: a cookie of the same name set for a parent domain or a longer path (cookie tossing from a
  sibling subdomain) is sent too, and first. Refresh looks at up to 4 `kkal_refresh` cookies: a current or previous
  token of any of them wins over a retired token (so a planted retired token cannot revoke the session of the real
  cookie behind it), and among equal matches the first cookie wins; login and logout end the sessions of all of
  them
- **Login** stores the new session first and only then deletes the sessions of the cookies it brought (best effort,
  `Warn` on failure): a login that fails with a 500 keeps the old cookie, and its session still works. Then the
  user keeps the `MaxSessionsPerUser` (50) most recently used sessions; the others are deleted
- **Logout** clears the cookie in every case. A database failure is a 500: the browser has forgotten the session,
  the row may remain until it expires
- **Cross-site requests**: besides `SameSite=Strict`, refresh and logout answer 403 to a request whose
  `Sec-Fetch-Site` header is present and not `same-origin`; a request without the header (non-browser clients,
  tests) is served. An `Origin` comparison with `APP_URL` was not chosen: it breaks the dev server over HTTP by IP.
  CORS has no `AllowCredentials`: the frontend is same-origin
- **Cleanup**: no background job. Every successful login deletes the expired rows of all users in one statement;
  an expired session is also deleted when its token is presented. Retired tokens go with their session (foreign
  key), so they live at most as long as it does (90 days). Deleting a user deletes the sessions (foreign key)
- **Revocation hook**: `authservice.Service.RevokeAllSessions(userID)` deletes every session of a user. A future
  password change or password reset **must call it**; nothing calls it yet, because neither flow exists
- `Register(skipActivation=true)` (the CLI path) issues no token and starts no session
- **Schema**: migrations `20261204072349_add_user_sessions` and `20261204094436_add_user_session_retired_tokens`.
  Nothing applies them automatically: in production they must be applied before a release with sessions serves
  traffic (login and refresh fail without the tables), see "Migrations" in `docs/infrastructure.md`
- **Frontend** (`web/src/api/client.ts`, the only module that holds or sends the access token):
  - `apiFetch` is the fetch of every authenticated route: it adds the Bearer token, answers a 401 with one refresh and
    repeats the request once (with the same `init`, so a body must be sendable twice, e.g. a string). Requests
    failing while a refresh runs wait for it (one refresh in flight per tab). Only a 401 of the refresh ends the
    session; a network error, 403, 429 or 5xx returns the original 401 to the caller and ends nothing. A refresh
    that answers with another user than the tab's does not repeat the request: the tab resets (reload). Without a
    session it sends nothing (`NoSessionError`); a request made during the start waits for the start's refresh
  - At start the app calls refresh before it renders anything but the loading screen: 200 → the app, 401 → the
    login screen (or the public register / activation page), anything else → tried again after 1 s and 2 s, then a
    retry screen (`SessionUnavailable`). A start attempt times out after 5 s and the whole start after 20 s, so a
    hanging server shows the retry screen within about 20 s; a refresh that cannot run at all (e.g. Web Locks
    refusing the request) shows it at once. `GET /api/auth/me` is retried twice and then shows the same screen: it
    never ends the session. The retries absorb a rate limit that tabs restored together at a browser start can hit
    for a moment. While a retry from that screen runs, its button is disabled and shows progress. The start also removes the `token` key that releases before the refresh-token
    sessions left in `sessionStorage`
  - Login, refresh and logout run one at a time across the tabs of the browser (Web Lock `kkal-tracker-session`), so
    a tab never presents a cookie that another tab has rotated meanwhile: a token two rotations old would get a 401
    and end the session of every tab. A tab that gets the lock after another tab refreshed or logged in (a message
    that arrived after it asked for its refresh) uses the token that tab shared instead of rotating again, also at
    start, so tabs restored together need fewer refreshes than tabs (when a message arrives after the lock, the tab
    simply refreshes). Web Locks need a secure context: over plain HTTP (the dev server by IP) the order holds
    within a tab only, and the 10 s grace window covers two tabs refreshing together
  - BroadcastChannel `kkal-tracker-session`: a tab shares every new token with its user (tabs of the same user take
    it, tabs of another user reset) and its logout (the other tabs end their session at once, unless their own
    session started after that logout). Nothing goes to web storage
  - `getSessionId()` identifies the session of the tab: it changes at every login and end of a session, never at a
    token refresh. The Reports settings saver uses it to drop a save of a session that ended

## Agent skill template
- `skills/kkal-tracker-food-log/SKILL.md` is a Go `text/template` with the delimiters `<<` and `>>` and two
  constructs: variant blocks `<<if .MCP>>...<<else>>...<<end>>` for what differs between the deliveries (the call
  syntax, the "production and dev" section, the API basics, the error handling) and operation references
  `<<op "add-weight">>`, which render the script command in the zip and the tool name over MCP. An unknown
  operation, a delimiter left in the result or a missing field fails the rendering
- `internal/skill.Render` builds the zip rendering and then applies the installation values (base URL, `-dev`
  name, description and banner; `WithAPIKey` the key). `RenderMCP` builds the MCP rendering: the same name on every
  server, the description as a YAML double-quoted scalar (MCP clients verify the frontmatter with a YAML parser),
  the DEV banner on a development server, the version from `SKILL_VERSION` of the client
- **Skill version** (`internal/skill/version.go`): `SKILL_VERSION` in the repository is a plain date, the date of
  the last change of the template. A file cannot hold the id of its own commit, so the build passes the short id
  of the last commit that changed `skills/kkal-tracker-food-log/` in `skill.TemplateCommit` (ldflags `-X`; see
  `docs/infrastructure.md`). The effective version is then `<date>+<commit>` in both deliveries: the MCP rendering
  (its text, `MCPSkill.Version`, the server version of `initialize`) and the zip, where `Render` rewrites the
  `SKILL_VERSION` line of the client like it rewrites the base URL. Without a value there is no suffix (tests, a
  plain `go build`: the golden files and the pinned zip hash are suffix-free); a value that is not 7–40 hex
  characters is never written into a skill and is logged once at startup. Nothing parses the version: it is shown
- **Golden files** in `internal/skill/testdata/`: the production zip rendering (`zip_production.golden.md`, the
  approved text of the zip skill: it began as `SKILL.md` of v5.19.0 and has changed since only on purpose, each
  change listed at `zipGoldenSHA256`; the zip text must not change by accident) and the MCP renderings for production
  and development. The two MCP files are generated, never edited by hand: `go test ./internal/skill -update-golden`;
  their diff in a review shows what a template edit does to the MCP delivery. The zip file is not regenerated by the
  flag: its sha256 is pinned in `TestZipGoldenFileIsTheApprovedText`, so a template edit that changes the zip text
  fails the tests until the file and the hash are replaced on purpose, with the user's approval of the new text

## Conventions
- **Handlers**: `handlers/<domain>/handler.go`, request/response types in `dto.go`
- **Services**: `services/<domain>/service.go`, DTOs in `types.go`, domain errors in `errors.go`
- **Repositories**: one file per entity plus shared `interfaces.go` (interfaces for testability), `queries.go` (all
  SQL, by dialect), `errors.go`, `SqlLoader.go`
- **Error handling**: domain errors in services, repository errors in `repositories/errors.go`; handlers map them to
  status codes and never pass internal error text to the client
- **Frontend API**: one `.ts` file per backend domain (`calories.ts`, `weight.ts`, `ai.ts`, ...); every
  authenticated request goes through `apiFetch` of `client.ts` (no file builds an `Authorization` header itself),
  only the public routes (`languages`, register, activation) use `fetch` directly; login, refresh and logout are
  sent by `client.ts`
- **Locale files**: JSON named by locale code, in `web/src/i18n/locales/` and `internal/i18n/locales/`
