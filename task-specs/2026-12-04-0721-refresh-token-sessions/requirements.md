# Refresh-token sessions (short access token + rotating refresh cookie)

## Overview
Today a web session is one JWT with a fixed 24 h lifetime kept in `sessionStorage`. The user is logged out exactly
24 h after login and whenever the tab closes, and a session cannot be ended on the server.

The user chose to replace this with a short access token plus a refresh token:
- the user stays logged in across tab closes and browser restarts, for as long as they keep using the app
  (sliding window), up to an absolute limit;
- the long-lived credential is no longer readable by JavaScript (HttpOnly cookie), and the short-lived one is not
  written to web storage;
- logout really ends the session on the server.

API-key access (`/api/v1`, `/api/mcp`) is not part of this task and must not change.

## Current State
Verified in the code on `develop` (commit `fd3d36b`).

**Backend**
- `internal/auth/jwt.go`: `GenerateToken(userID, email)` issues an HS256 JWT with `user_id`, `email`, `iat` and
  `exp = now + 24h` (line 31). `ValidateToken` checks the signature and the expiry only; there is no server-side
  session state.
- `internal/middleware/auth.go`: `RequireAuth` reads `Authorization: Bearer <jwt>`, answers 401 (`Authorization
  header required` / `Bearer token required` / `Invalid token`) and sets `user_id` and `user_email` in the context.
- `internal/services/auth/service.go`:
  - `Login` (line 64) returns the user and a JWT.
  - `Register(..., skipActivation=true)` (line 123) also issues a JWT, but nothing uses it: the only caller of
    `Register` is the web handler, which passes `false` and discards the token; `scripts/create_user.go` writes the
    user through the repository directly.
  - `ActivateUser` issues no token.
- `internal/handlers/auth/handler.go`: routes `POST /login`, `POST /register`, `GET /activate/:token`, `GET /me`.
  - Login answers `200 {"token": "<jwt>", "user": {"email": "..."}}`.
  - Register answers `201 {"message", "email"}`; Activate answers `200 {"message"}`. Neither logs the user in.
  - There is **no logout route** (logout is client-side only) and **no refresh route**.
- **No password change and no password reset flow exists**: no route, no service method, no repository method, no
  query that updates `password_hash`, no frontend page. `models.User.SetPassword` exists but has no caller that
  stores the result. There is also no account deletion route.
- `internal/server/server.go`:
  - the `/api/auth` group has one rate limiter, 5 req/s per client IP (the comment there notes that the load
    balancer hides client addresses, so the bucket may be shared by all users);
  - CORS allows only `APP_URL`, methods GET/POST/PUT/DELETE/OPTIONS, headers `Origin`, `Content-Type`,
    `Authorization`, `X-API-Key`; **`AllowCredentials` is not set**;
  - no background goroutine or scheduled job exists anywhere in the server (`cmd/web/main.go` only starts the
    HTTP server). `ActivationTokenRepository.DeleteExpired` exists but is never called.
- `internal/config/config.go`: environments are told apart by `ENVIRONMENT`; unset means production (fail closed);
  `IsDevelopment()` is true only for `ENVIRONMENT=development`. The dev server (the `dev-server` skill) runs with
  `ENVIRONMENT=development` behind nginx at `https://dev-kcal.peskov.info/` and is also reachable directly over
  plain HTTP at `http://<VM IP>:<port>`.
- API keys: only the sha256 hash of a key is stored (`internal/services/apikey/service.go`), table `api_keys` with
  `ON DELETE CASCADE` on `user_id`. The same pattern fits the refresh token.
- `internal/database/database_test.go` keeps a list of the child tables of `users` (line 31) for the cascade and
  foreign-key tests.
- Smoke test `internal/server/smoke_test.go`: `smokeClient` holds one `token` and sends it as Bearer; it has no
  cookie handling. Its config leaves `Environment` empty, i.e. production behaviour.

**Frontend**
- 13 files in `web/src/api/` build their own authenticated `fetch`: `ai.ts`, `apikeys.ts`, `auth.ts`, `calories.ts`,
  `export.ts`, `ingredients.ts`, `mcp.ts`, `metrics.ts`, `preferences.ts`, `profile.ts`, `reports.ts`, `skills.ts`,
  `weight.ts` (36 `fetch` calls with `languages.ts`, which is public and sends no token). Nine read
  `sessionStorage.getItem('token')` themselves, three go through `authService.getToken()`.
- None of them reacts to a 401. The only automatic logout is in `web/src/App.tsx`: when the `['user']` query
  (`GET /api/auth/me`) fails for **any** reason (also a network error), `endSession()` runs.
- `App.tsx`: on mount it reads the token synchronously from `sessionStorage`; `endSession` = `authService.logout()`
  (removes the token) + `resetClientState()` (`queryClient.clear()` + `ingredientService.clearCache()`);
  `startSession` resets the client state again at login.
- `web/src/hooks/useReportPreferences.ts` (lines 123 and 148) uses **the token string as the identity of the
  session**: a pending Reports-settings save is dropped when the token at flush time differs from the token at
  schedule time. With a token that changes every 15 minutes this check would drop legitimate saves.
- `web/src/api/preferences.ts` sends the settings save with `keepalive: true` from `pagehide`.
- The ingredient cache (`user_ingredients`) lives in `sessionStorage` and is cleared on logout and login.
- `web/src/api/auth.ts` types the login response as `{token, user: ProfileData}`, the server sends only
  `user.email`; the `user` of the response is not used.
- The frontend has no test runner (`package.json` has only `build` and `lint`; there are no test files).

**Docs**
- `docs/architecture.md` line 15 ("token in sessionStorage") and lines 108-111 (the MCP endpoint needs no CSRF
  protection because "the endpoint has no cookie or other ambient credential").
- `docs/features.md` lines 3-6 ("Persistent Sessions").
- `docs/api.md` lines 6-10 (the auth routes).

## Requirements

### Session model
- A **session** is one row per login. A user may have any number of sessions (devices, browsers). Tabs of one
  browser share the cookie and therefore the session.
- **Access token**: the existing JWT, lifetime **15 minutes**. Sent as `Authorization: Bearer`. `RequireAuth` keeps
  working as today and stays stateless.
- **Refresh token**: at least 32 random bytes from `crypto/rand`, opaque to the client. Only its sha256 hash is
  stored. The raw token and its hash are never logged.
- **Timeouts** (constants in the code, not environment variables):
  - idle: **30 days** without a successful refresh ends the session;
  - absolute: **90 days** after login the session ends, whatever the activity.
  Both values were confirmed by the user on 2026-12-04.
- **Accepted limitation**: an access token already issued stays valid until it expires (at most 15 minutes) after
  logout or revocation, because the Bearer check is stateless.

### Backend

**Storage**
- New table (suggested name `user_sessions`) with a Goose migration with `Up` and `Down`: user id (foreign key to
  `users`, `ON DELETE CASCADE`), hash of the current refresh token (unique), hash of the previous refresh token and
  the time of the last rotation (for the reuse rule), creation time, time of the last use, and what is needed to
  apply the two timeouts. The exact columns are the developer's choice.
- All SQL in `internal/repositories/queries.go`; a model in `internal/models/`, a repository with its interface in
  `interfaces.go`, like the other entities.
- The migration is not applied automatically by anything. `migrate-down` must leave a schema the previous release
  runs on.
- Add the table to the child-table list of `internal/database/database_test.go`.

**Cookie**
- Name: one fixed name (suggested `kkal_refresh`), attributes `HttpOnly; SameSite=Strict; Path=/api/auth`, no
  `Domain`, and `Secure` (see below). It is persistent: `Max-Age` is the remaining lifetime of the session (the
  smaller of the idle window and the time left to the absolute limit), so it survives a browser restart.
- `Secure` is set everywhere except when `ENVIRONMENT=development` (`cfg.IsDevelopment()`), so the dev server also
  works over plain HTTP by IP. No new environment variable. Unset `ENVIRONMENT` means `Secure` (fail closed).
- Clearing the cookie uses the same name, path and attributes with an expiry in the past.
- The cookie is set and read only by `/api/auth/login`, `/api/auth/refresh` and `/api/auth/logout`.

**`POST /api/auth/login`** (changed)
- Same request and same error answers as today (400, 401 `Invalid credentials`, 403 not activated, 500).
- On success: creates a session row, sets the refresh cookie, answers
  `200 {"token": "<access jwt>", "user": {"id": <int>, "email": "..."}}`. The field name `token` is kept; `user.id`
  is new (the frontend needs it to notice an account change, see Frontend).
- If the request carries a refresh cookie of an existing session, that session is deleted (a login replaces the
  session of this browser instead of leaving an orphan row).
- A failed login sets no cookie and creates no row.

**`POST /api/auth/refresh`** (new)
- No body, no Bearer token required. The credential is the cookie.
- Outcomes:
  1. The cookie holds the **current** token of a session that is within both timeouts → the token is rotated (new
     token, the old one becomes "previous"), the last-use time is updated, a new cookie is set, answer
     `200 {"token": "<access jwt>", "user": {"id", "email"}}`.
  2. The cookie holds the **previous** token of a session and the rotation happened **at most 10 seconds ago**
     (benign race: two tabs, a retried request) → `200` with a new access token in the same shape, **no rotation
     and no `Set-Cookie`**. The browser already has, or is about to receive, the current token from the request
     that won.
  3. The cookie holds the **previous** token and the rotation is **older than 10 seconds** → reuse of a rotated
     token, treated as theft: the session row is deleted (the holder of the current token is logged out too), the
     cookie is cleared, answer `401`. Logged at `Warn` with the user id, the session id and the client IP.
  4. No cookie, an unknown token (including one older than "previous"), an expired session (idle or absolute), a
     session of a user who no longer exists or is not active → `401`, the cookie is cleared; an expired row is
     deleted.
- Rotation is atomic: of two simultaneous requests with the same current token exactly one rotates; the other is
  handled by rule 2.
- Every 401 of this route has the same body (`{"message": "Invalid session"}` or similar): the client cannot tell
  the reasons apart. No `WWW-Authenticate` header.
- A storage failure is a `500` with a generic message, not a 401, and does not clear the cookie (a 401 logs the
  user out, a 500 must not).

**`POST /api/auth/logout`** (new)
- The credential is the cookie; a Bearer token is not required (the access token may have expired).
- Deletes the session of the presented token (current or previous), clears the cookie, answers `204`.
- Idempotent: without a cookie or with an unknown token it still clears the cookie and answers `204`.

**All three cookie routes**
- Responses carry `Cache-Control: no-store`.
- Defence in depth against cross-site requests, in addition to `SameSite=Strict`: `refresh` and `logout` refuse a
  request that the browser marks as not same-origin (suggested: `Sec-Fetch-Site` present and not `same-origin`
  → 403, nothing changed). A request without the header (non-browser client, tests) is served. The exact check is
  the developer's and the security reviewer's choice, see Open Questions.
- CORS stays as it is: **`AllowCredentials` must not be enabled** (the frontend is same-origin).
- They stay inside the existing `/api/auth` rate-limited group.

**Revocation**
- The auth service offers "revoke all sessions of a user" (deletes all rows of the user). Nothing calls it from a
  route in this task, because no password change or reset flow exists (see Current State); it is the hook that
  such a flow must call, covered by a test, and documented in `docs/architecture.md`.
- Deleting a user removes the sessions through the foreign key.

**Cleanup of expired rows**
- No background job. On every successful login, rows that are past either timeout are deleted for all users with
  one statement. (A session that expired is also deleted when its token is presented.)

**Unchanged**
- `GET /api/auth/me`, `POST /api/auth/register`, `GET /api/auth/activate/:token`: same requests and answers.
  Activation still does not log the user in.
- `RequireAuth` and every route behind it; `X-API-Key` auth of `/api/v1`; key auth of `/api/mcp` (a session JWT
  there is still a 401 without `WWW-Authenticate`); nothing new outside `/api`, nothing under `/.well-known/`.
- The CLI path of `Register` (`skipActivation=true`) must not create a session. Whether it keeps returning the
  unused JWT is the developer's choice.

**Project rules that apply**
- Internal errors are logged and never returned; the injected logger only; English comments.
- The current docs of the libraries in use are fetched for the versions in `go.mod` (Echo v5 cookie API,
  golang-jwt v5) before coding.

### Frontend

**One API wrapper**
- A single module in `web/src/api/` (suggested `client.ts`) through which every authenticated request of the 13
  files listed in Current State goes. After the change no file outside that module reads or writes a token, and
  nothing reads or writes `token` in `sessionStorage` or `localStorage`.
- The access token is held in a module variable only (JS memory).
- The wrapper attaches `Authorization: Bearer <token>`. On a `401` of a request it runs a refresh and repeats the
  request **once** with the new token. Requests that get a 401 while a refresh is running wait for that same
  refresh: at most one `POST /api/auth/refresh` is in flight per tab.
- A request made while there is no access token (e.g. right after start) triggers or awaits the refresh first
  instead of being sent without a token.
- Refresh outcome:
  - `401` → the session is over: the token is dropped, the client state is reset (below) and the login screen is
    shown. The logout endpoint is not needed here.
  - any other failure (network error, 429, 5xx) → the original request fails with its normal error; the session
    is **not** ended and no client state is cleared.
- The existing error contracts of the API files stay: `DuplicateIngredientError`, `IngredientRequestError`,
  `SkillDownloadError`, the blob / JSON answers of the export and the skill download, `keepalive` of the settings
  save. Request bodies can be sent again on the retry.
- `login`, `register`, `activate`, `refresh`, `logout` and `GET /api/languages` are not retried through the
  refresh logic.

**Start, login, logout**
- On app start the frontend calls refresh once before deciding what to render; the loading screen stays until it
  answers. `200` → authenticated; `401` → login screen (or the public register / activation page, as today).
  Another failure → a message with a retry action instead of the login screen (new strings in all 4 locales through
  `t()`, Tailwind only, patterns of the `frontend-style` skill).
- Login stores the returned access token in memory; the browser stores the cookie.
- User-initiated logout calls `POST /api/auth/logout` (best effort: a failure does not keep the user logged in
  locally), then drops the token and resets the client state.
- The automatic logout changes: today any failure of `GET /api/auth/me` ends the session. Now only a failed
  refresh with `401` ends it; a transient failure of `/me` must not destroy a 90-day session.
- The start removes a leftover `token` key from `sessionStorage` (written by the previous release).

**Client state (the "Persistent Sessions" behaviour of `docs/features.md` must keep working)**
- Every end of a session (logout, refresh `401`) and every login still clears the TanStack Query cache and the
  ingredient cache in `sessionStorage` (`ingredientService.clearCache()`), so nothing of the previous account is
  shown or used in the tab.
- New case, because tabs now share one cookie: if a refresh answers with a **different user id** than the one the
  tab is showing (another tab logged in as someone else), the tab resets its client state before using the new
  token (a full reload is acceptable).
- `useReportPreferences.ts` must stop using the token string as the session identity. A pending save is still
  dropped after a logout or after a login as another user, and is still sent after a mere token refresh within the
  same session.
- Other tabs after a logout return to the login screen at once (confirmed by the user, required).

**Checks**: `npx tsc --noEmit -p tsconfig.app.json`, `npm run lint`, `npm run build` from `web/`.

### DevOps
- The release contains two new migrations (`migrations/20261204072349_add_user_sessions.sql`,
  `migrations/20261204094436_add_user_session_retired_tokens.sql`, the second from "Changes after the security
  review"). Per the `deploy` skill, neither the deploy nor the server applies them: agree with the user when they
  are applied; both must be applied **before** the new version serves traffic (login fails without the first table,
  refresh without the second). The new tables do not affect the previous version, so applying them first is safe.
  Recorded in `docs/infrastructure.md` → "Migrations".
- No new environment variable, no change to the Kubernetes manifests expected.
- After the release verify on production: login sets the cookie with `HttpOnly; Secure; SameSite=Strict;
  Path=/api/auth`; a reload and a browser restart keep the user logged in; logout clears it.

### Rollout
- A user logged in at release time holds a 24 h token in `sessionStorage`. The new frontend does not read it: on the
  first load of the new version there is no refresh cookie, so the user sees the login screen **once** and logs in
  again. Accepted.
- A tab that still runs the old frontend keeps working with its old token until that token expires (at most 24 h)
  or the tab is reloaded: the server keeps accepting those tokens, they are signed with the same secret.
- Rolling back to the previous version: its login still works (the response keeps `token`); the cookie is ignored.

### Documentation
- `docs/features.md`: rewrite "Persistent Sessions" (survives tab close and browser restart, the two timeouts,
  server-side logout, cache clearing on logout / login / account change).
- `docs/architecture.md`: the Auth line (line 15), the models / middleware lists, a short "Sessions" section
  (token lifetimes, rotation and the reuse rule, the revocation hook for a future password change, cleanup, cookie
  attributes and the dev exception). Reword lines 108-111: the application now has a cookie, but it is scoped to
  `Path=/api/auth` and is never sent to `/api/mcp`, so the MCP reasoning still holds; state how `/api/auth/refresh`
  and `/api/auth/logout` are protected against cross-site requests and that CORS has no `AllowCredentials`.
- `docs/api.md`: `POST /api/auth/refresh`, `POST /api/auth/logout`, the changed login answer and cookie.
- `docs/infrastructure.md`: only if an environment variable appears after all; otherwise one line under
  `ENVIRONMENT` that development also drops `Secure` from the session cookie.
- `AGENTS.md`: a short rule under Rules (the session cookie stays `HttpOnly`, `SameSite=Strict`,
  `Path=/api/auth`; no `AllowCredentials` in CORS; tokens never in web storage).

## Subtasks

### Backend Developer
1. Migration for the session table (`make migrate-create NAME=...`), model, repository + interface, queries in
   `queries.go`; add the table to the child-table list in `internal/database/database_test.go`.
2. `internal/auth/jwt.go`: access-token lifetime 15 minutes (a named constant).
3. Auth service: create a session at login, refresh with rotation and the reuse rule (current / previous within
   10 s / previous after 10 s / unknown), idle and absolute timeouts, logout, "revoke all sessions of a user",
   cleanup of expired rows at login. Time must be controllable in tests.
4. Auth handler: cookie set / clear helpers (`Secure` by environment), `POST /refresh`, `POST /logout`, the changed
   login answer (`user.id`), `Cache-Control: no-store`, the same-origin check; wiring in `internal/server/server.go`.
5. Tests: service and handler unit tests for every outcome of refresh, the timeouts, the atomic rotation (two
   concurrent refreshes, run with `-race`), logout idempotency, revoke-all, cookie attributes in production and in
   development; update `fakeAuthService` in `internal/handlers/auth/handler_test.go`.
6. Smoke test `internal/server/smoke_test.go`: teach `smokeClient` to keep cookies and extend the journey: login
   sets the cookie → refresh returns a working token and a new cookie → the old cookie within the grace window →
   the old cookie after it revokes the session → login again → logout → refresh is 401. Existing tests that log in
   keep passing.
7. Regression tests that `/api/v1` and `/api/mcp` behave as before (existing tests stay green; no
   `WWW-Authenticate` on any new 401).
8. Docs: `docs/api.md`, `docs/architecture.md`, `AGENTS.md` rule.
9. `go vet ./...` and `go test ./...` green (`make build-frontend` first).

### Frontend Developer
1. The API wrapper module: in-memory token, Bearer header, single-flight refresh, one retry, refresh outcome
   handling, session-ended notification to `App.tsx`.
2. Move all 13 API files to the wrapper; remove every direct token read; keep their error contracts.
3. `auth.ts`: login without `sessionStorage`, `refresh()`, `logout()` calling the server; fix the login response
   type (`user: {id, email}`).
4. `App.tsx`: asynchronous start through refresh, the retry state for a non-401 failure, user-initiated logout
   through the server, automatic logout only on refresh `401`, removal of the legacy `sessionStorage` token, reset on
   an account change detected at refresh.
5. `useReportPreferences.ts`: a session identity that does not change on a token refresh.
6. Cross-tab logout (confirmed by the user, required).
7. New strings in `en_US`, `uk_UA`, `ru_UA`, `bg_BG`.
8. Docs: `docs/features.md`; the `frontend-style` skill if a new pattern (the wrapper) should be recorded there.
9. `tsc`, `lint`, `build` pass; manual check on the dev server (reload, browser restart, two tabs, logout).

### DevOps Engineer
1. Agree with the user on applying the migration, apply it before the rollout, release with `deploy.sh`.
2. Post-release verification of the cookie attributes and of the session surviving a browser restart.

### Reviews
- `backend-code-reviewer`, `frontend-code-reviewer`: as usual.
- `security-reviewer`: the cookie attributes, the same-origin check and CORS, token generation and hashing, the
  reuse rule and its grace window, atomic rotation, nothing sensitive in logs or error bodies, no token in web
  storage, the unchanged API-key routes and the "No OAuth signal" rule.
- `qa-engineer`: coverage of every outcome in `acceptance-criteria.md`, the race detector on the rotation tests.

## Open Questions

### For the user (all seven recommendations were confirmed by the user on 2026-12-04; they are requirements now)
1. **Timeouts**: idle 30 days, absolute 90 days. Recommended: confirm as proposed.
2. **Reuse of a rotated refresh token**: within 10 seconds of the rotation it is treated as a harmless race (a new
   access token, no new cookie); later it is treated as theft and the whole session is ended, so the real user has
   to log in again on that browser. Recommended: confirm.
3. **Access token outlives logout by up to 15 minutes** (a copy of it would keep working until it expires; the
   browser itself forgets it at once). Recommended: accept; the alternative is a database lookup on every API
   request.
4. **Logout in one tab and the other tabs of the same browser**: they now share the session. Recommended: the
   other tabs return to the login screen at once (a small cross-tab message). Without it they keep working for up
   to 15 minutes and then show the login screen.
5. **Forced re-login once at release** for everybody who is logged in. Recommended: accept.
6. **Activation does not log the user in** (as today: the user activates, then logs in). Recommended: keep.
7. **No "log out of all devices" button and no session list** in this task; the server-side "revoke all" exists
   only as a hook for a future password change. Recommended: out of scope.

### For the developers / security reviewer (technical, not blocking approval)
1. The same-origin check on `refresh` / `logout`: `Sec-Fetch-Site` (suggested: works on the dev server by IP), an
   `Origin` comparison with `APP_URL` (breaks plain-HTTP access by IP on dev), or a required custom header.
2. `Secure` by `IsDevelopment()` (suggested) versus by the scheme of `APP_URL`. The dev server's `APP_URL` is
   https while it is also opened over HTTP by IP, which is why the environment is suggested.
3. The grace window length (10 s suggested) and whether the frontend additionally serializes refreshes across tabs
   (Web Locks) to make the race rarer.
4. Only the immediately previous token is recognized as reuse; a token two or more rotations old is just a 401
   without revoking anything. Recognizing older tokens needs a session identifier inside the token.
5. `/api/auth` shares one 5 req/s limiter per client IP, and the comment in `server.go` says the load balancer may
   hide client addresses. Refresh adds one request per active tab per 15 minutes plus one per page load: expected
   to be fine at the current scale; the frontend must treat a 429 of refresh as "not ended" (required above).
6. The settings save sent with `keepalive` on `pagehide` cannot be retried after a 401 once the page is gone: it
   stays best effort.
7. Whether the dead JWT of `Register(skipActivation=true)` is removed.

## Changes after the security review (approved by the user on 2026-12-04)
Source: `agent-reviews/security-review.md`. These override earlier statements of this document where they conflict.

1. **Reuse detection (M1, M2)** replaces the "previous token after 10 s revokes the session" rule:
   - A child table of retired token hashes (`token_hash` PK, `session_id` FK `ON DELETE CASCADE`, `retired_at`); every
     hash that stops being the current or the previous token of a session goes there.
   - Current token: rotation as before. Previous token within 10 s of the rotation: access token only, no new cookie,
     as before.
   - Previous token after 10 s: a normal rotation (compare-and-swap on the current hash; the replaced current hash is
     retired), new access token and new cookie. No revocation, no theft warning. This is how a lost refresh response
     recovers.
   - A token found among the retired hashes: proven reuse. Revoke the session, 401 `Invalid session` with the cookie
     cleared, theft `Warn` log (user, session, IP, `session_revoked`), as the current reuse path does.
   - Unknown token: plain 401 as before.
2. **Rate limiting (M3)**: refresh and logout leave the shared 5 req/s `/api/auth` bucket. Per IP, count only rejected
   refreshes (the `newRejectionCounter` pattern of `api-mcp-auth`); limit valid refreshes per session. Neither limit
   ever ends a session (429 stays non-terminal for the client).
3. **Cookie tossing (L1)**: read every `kkal_refresh` cookie of the request and use the first one that matches a
   session. HSTS with `includeSubDomains` is a separate infrastructure task, out of scope here.
4. **Sessions per user (L2)**: at login, delete the oldest sessions of the user beyond 50.
5. **Frontend robustness** (frontend review suggestions): the start-up never stays on "Loading…" forever (a rejected
   `restoreSession`, e.g. Web Locks `SecurityError`, leads to the unavailable screen); the worst-case wait before the
   unavailable screen is bounded to roughly 20 s; the retry button shows progress and cannot be pressed again while a
   retry is running.

### Refinements approved through the reviews
- Retired tokens are capped at the newest 3000 per session (`MaxRetiredTokensPerSession`), pruned inside the rotation
  transaction; an older retired token is an ordinary unknown token (401, nothing revoked).
- Refresh and logout requests without any `kkal_refresh` cookie are not counted against the per-IP rejection bucket.
- `findSession` prefers a current / previous match of any cookie over a retired match.
- Login keeps the 50 most recently used sessions of the user (`MaxSessionsPerUser`, by `last_used_at`).
- Frontend start-up: every attempt times out after 5 s, the whole start after 20 s.

## Accepted deviations (BA acceptance, 2026-12-04)
Implemented differently from the text above; accepted by the frontend code reviewer and recorded here, so the text
of "Frontend" is read with them:
1. **Start-up retries** (vs. "calls refresh once before deciding what to render"): a refresh failure other than 401
   is retried twice more after 1 s and 2 s before the retry screen; `GET /api/auth/me` is retried twice more
   (`retry: 2`) before the same screen. Reason: tabs restored together at a browser start can hit a rate limit for a
   moment. Bounded by the 5 s / 20 s timeouts above.
2. **Logout clears the tab first** (vs. "calls `POST /api/auth/logout`, then drops the token and resets the client
   state"): the tab drops the token and resets its state at once, then broadcasts the logout and calls the server
   (best effort). The user never waits for the network; the outcome required by the spec (login screen also with the
   server unreachable) is unchanged.
3. **A refresh 401 is not broadcast** to the other tabs; only an explicit logout is. The other tabs reach the same
   result at their own next refresh (the cookie has been cleared, so it is a 401 too), at most 15 minutes later. The
   required cross-tab behaviour ("Other tabs after a logout return to the login screen at once") concerns logout and
   is met.
4. **An account change detected by a refresh reloads the tab without retrying the request** (vs. "resets its client
   state before using the new token"): `apiFetch` returns the original 401 and the tab reloads (allowed by "a full
   reload is acceptable"); after the reload the tab starts with the new account's session.

## Follow-ups (outside this task)
1. **Vitest tests for `web/src/api/client.ts`**: the project has no frontend test runner; the frontend criteria rest
   on manual Playwright / Node checks. Add Vitest and cover single-flight refresh, one repeat, refresh outcomes
   (401 / network / 429 / 5xx), epoch checks, the BroadcastChannel messages and the start-up timeouts.
2. **HSTS with `includeSubDomains`** (infrastructure, from security review item L1): closes cookie tossing from a
   sibling subdomain at the source; the server-side mitigation (every `kkal_refresh` cookie is read) is in place.
3. **`max-w-md` bug in `web/src/components/UnsavedChangesDialog.tsx`** (existing, found during the frontend
   review): the theme resolves `max-w-md` to `--spacing-md` (0.75rem) instead of the container width, so the dialog
   is far too narrow; use a fixed width as `SessionUnavailable.tsx` does, and check the other `max-w-<size>` uses.
