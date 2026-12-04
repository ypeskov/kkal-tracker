# Acceptance Criteria: Refresh-token sessions

The timeouts (30 / 90 days) and the grace window (10 s) are the values of `requirements.md`; if the user changes
them at approval, the numbers below change with them.

Verified by the business analyst on 2026-12-04 against the code, the tests (QA: `go vet`, `go test ./...` and
`-race` green) and the docs. Frontend criteria: by reading `web/src/api/client.ts`, `web/src/App.tsx`,
`web/src/hooks/useReportPreferences.ts`, `web/src/api/auth.ts` and the API files, plus the frontend developer's manual
Chromium checks on the dev server (no frontend test runner, accepted by QA). Accepted deviations: `requirements.md`
→ "Accepted deviations".

## Backend

### Storage and migration
- [x] A new Goose migration creates the session table with a foreign key to `users` (`ON DELETE CASCADE`) and a
      unique index on the token hash; `make migrate-up` then `make migrate-down` then `make migrate-up` succeeds
      on a copy of the database and `PRAGMA foreign_key_check` reports nothing
      (`TestSessionMigrationAddsAndRemovesTheTable`, `TestRetiredTokenMigrationAddsAndRemovesTheTable`: up / down /
      up on a migrated database with data of the previous release, the migrator runs `foreign_key_check`. A run on a
      production snapshot is recommended to DevOps before the apply)
- [x] All new SQL is in `internal/repositories/queries.go`; no SQL string elsewhere
- [x] After a login the table holds a sha256 hash, and the raw value of the cookie appears in no column
- [x] Deleting a user deletes the user's session rows; the table is in the child-table list of
      `internal/database/database_test.go`
- [x] Nothing applies the migration automatically (server start and `deploy.sh` unchanged in this respect)

### Access token
- [x] The JWT returned by login and refresh expires 15 minutes after it is issued (`exp - iat = 900`)
- [x] A request with an expired access token to a `RequireAuth` route → 401, as today

### Login
- [x] Valid credentials → 200 `{"token": <jwt>, "user": {"id": <int>, "email": <email>}}`, one new session row, and
      a `Set-Cookie` with `HttpOnly`, `Secure`, `SameSite=Strict`, `Path=/api/auth`, no `Domain`, `Max-Age` of
      30 days
- [x] With `ENVIRONMENT=development` the same cookie has no `Secure`; with `ENVIRONMENT` unset or `production`
      it has `Secure`
- [x] Wrong password → 401 `Invalid credentials`; inactive account → 403; invalid body → 400: no cookie, no row
- [x] Two logins of one user (two clients) → two rows; both sessions refresh independently
- [x] Login with the cookie of an existing session → that row is gone, one new row exists
- [x] Login deletes the rows of any user that are past the idle or the absolute timeout
- [x] The response has `Cache-Control: no-store`

### Refresh
- [x] Current token → 200 `{"token", "user": {"id", "email"}}`; the token works on `GET /api/auth/me`; a new cookie
      with a different value is set; the row's token hash changed and the last-use time moved
- [x] The previous token within 10 s of the rotation → 200 with a working access token, **no `Set-Cookie`**, the
      row unchanged; the current token still refreshes afterwards
- [x] ~~The previous token more than 10 s after the rotation → 401, the row is deleted, the cookie is cleared, a
      `Warn` log line with the user id and the client IP; the current token of that session then also gets 401~~
      Superseded by "Changes after the security review" below (the previous token after 10 s rotates; a retired
      token revokes the session with this 401, cookie clearing and `Warn`); the replacement criteria are met
- [x] Two concurrent refreshes with the same current token → both answer 200, exactly one rotation happened (one
      `Set-Cookie`), the row is consistent; passes under `go test -race`
- [x] No cookie → 401; an unknown / garbage token → 401; both clear the cookie and change no row
- [x] No refresh for more than 30 days → 401, the row is deleted, the cookie is cleared
- [x] More than 90 days after login, with a refresh every day before that → 401, the row is deleted
- [x] A session close to the absolute limit gets a cookie whose `Max-Age` does not exceed the time left to it
- [x] The session of a user who was deleted or deactivated → 401
- [x] Every 401 of the route has the same body and no `WWW-Authenticate` header
- [x] A database failure → 500 with a generic message (no internal error text), the cookie is **not** cleared
- [x] A request marked cross-site by the browser (per the check chosen by the developers, e.g.
      `Sec-Fetch-Site: cross-site`) → refused, no rotation; the same request without that marker → served
      (`Sec-Fetch-Site` present and not `same-origin` → 403)
- [x] The response has `Cache-Control: no-store`
- [x] A Bearer access token alone (no cookie) does not refresh → 401

### Logout
- [x] With the cookie of a session → 204, the row is deleted, the cookie is cleared (same name, path, attributes,
      expiry in the past); a following refresh with the old cookie → 401
- [x] Without a cookie or with an unknown token → 204, the cookie is cleared, no row changed
- [x] Works without an `Authorization` header
- [x] Logging out one session leaves the user's other sessions working

### Revocation hook
- [x] The auth service has "revoke all sessions of a user"; a test shows that after it every refresh token of that
      user gets 401 and the sessions of other users are untouched
- [x] `docs/architecture.md` names it as what a future password change / reset must call

### Unchanged behaviour and project rules
- [x] `GET /api/auth/me`, `POST /api/auth/register`, `GET /api/auth/activate/:token` answer as before; activation
      sets no cookie and creates no session
- [x] `/api/v1/*` with `X-API-Key` and `/api/mcp` with a key behave as before: the existing tests
      (`mcp_access_test.go`, `v1_mirror_test.go`, `skill_client*_test.go`, ...) pass unchanged; the refresh cookie
      alone authenticates nothing outside `/api/auth/refresh` and `/api/auth/logout`
- [x] The 401 of `/api/mcp` still has no `WWW-Authenticate`; no route was added outside `/api`; `/.well-known/*`
      still answers 404; `POST /refresh` and `POST /logout` outside `/api` still answer 404
- [x] CORS has no `AllowCredentials`; allowed origin is still only `APP_URL`
- [x] No handler returns internal error text; no raw refresh token or hash in any log line at any level
- [x] Only the injected logger is used
- [x] `go vet ./...` and `go test ./...` are green

### Smoke test
- [x] `TestSmokeUserJourney` (or a sibling using the same environment) covers: login sets the cookie → refresh
      returns a working token and rotates the cookie → logout → refresh is 401; and the reuse case (old cookie
      after the grace window ends the session) (`TestSmokeSessionJourney`; the reuse case is the retired token per
      the security-review change)

## Frontend
- [x] `grep -rn "sessionStorage\|localStorage" web/src` shows no read or write of a token: only the ingredient
      cache, the i18n language setting and the one-time removal of the legacy `token` key
- [x] No file in `web/src` other than the wrapper module builds an `Authorization` header or calls `fetch` for an
      authenticated route (the public `languages.ts`, `login`, `register`, `activate` may call `fetch` directly)
- [x] After login, reloading the page keeps the user logged in without a login screen flash (the loading screen is
      shown until refresh answers)
- [x] After login, closing the tab or the whole browser and opening the app again shows the app, not the login
      screen
- [x] With an expired access token (wait 15 minutes, or shorten the lifetime locally), the next action succeeds
      without any visible error: the network log shows the 401, one `POST /api/auth/refresh`, and the repeated
      request with 200
- [x] A page that fires several requests at once with an expired access token produces exactly one
      `POST /api/auth/refresh` in that tab, and every request is repeated once
- [x] A request that still gets 401 after the refresh is not repeated again (no loop)
- [x] Refresh answering 401 (session row deleted on the server) → login screen; the TanStack Query cache and
      `user_ingredients` in `sessionStorage` are empty
- [x] Refresh failing with a network error, 429 or 5xx → the user is not logged out, nothing is cleared; at app
      start a translated message with a retry action is shown instead of the login screen (after the start
      retries, accepted deviation 1)
- [x] The Logout menu item sends `POST /api/auth/logout`, shows the login screen, clears the query cache and
      `user_ingredients`; a reload still shows the login screen; with the server unreachable the user still ends
      on the login screen (local-first order, accepted deviation 2)
- [x] Login as user A, logout, login as user B in the same tab: no data of A is shown (diary, ingredients
      autocomplete, reports settings)
- [x] Tab 1 shows user A; tab 2 logs out and logs in as user B; after tab 1's next refresh it shows only B's data
      or the login screen, never A's cached data under B's session (the logout broadcast ends tab 1 at once; a
      refresh with another user reloads the tab, accepted deviation 4)
- [x] A Reports settings change made shortly before a token refresh is saved (not dropped); one made right before
      a logout, or before a login as another user, is not saved to the other account
- [x] The existing error behaviour is intact: duplicate ingredient (409) dialog, skill download errors, export
      download and email
- [x] Register and activation pages work without a session; `/register` and `/activate/<token>` do not show the
      retry message when there is simply no session
- [x] New strings exist in `en_US`, `uk_UA`, `ru_UA`, `bg_BG` and go through `t()`; Tailwind utilities only
- [x] (Confirmed by the user, required) Logging out in one tab brings the other open tabs of that browser
      to the login screen without a user action
- [x] `npx tsc --noEmit -p tsconfig.app.json`, `npm run lint` and `npm run build` pass; the CSP is unchanged

## Integration
- [x] On the dev server over `https://dev-kcal.peskov.info/`: login → reload → browser restart → still logged in;
      logout → reload → login screen (frontend developer's Chromium check)
- [x] On the dev server over plain HTTP by IP the same flow works (the cookie has no `Secure` in development)
      (frontend developer's Chromium check; `TestSmokeSessionCookieInDevelopmentIsNotSecure`)
- [x] In the browser's cookie view the cookie is `HttpOnly`, `SameSite=Strict`, path `/api/auth`, and is not sent
      with requests to `/api/calories` or `/api/mcp`
- [x] Two browsers logged in as the same user: logout in one leaves the other working
- [x] A browser that still holds a 24 h token of the previous release in `sessionStorage` shows the login screen
      once after loading the new version, and the `token` key is gone afterwards
- [x] `docs/features.md`, `docs/architecture.md` (Auth line, sessions, the CSRF paragraph of the MCP section),
      `docs/api.md` and `AGENTS.md` describe the new behaviour; no document still says "token in sessionStorage"
      (`README.md` still described the 24 h token in `sessionStorage`: updated by the BA at acceptance)
- [ ] Release: the migration was applied before the new version served traffic; on production the cookie has
      `Secure` and login → browser restart keeps the session (**DevOps, workflow step 8**: both migrations,
      `docs/infrastructure.md` → "Migrations")

## Changes after the security review (approved by the user on 2026-12-04)
These replace the criteria above about reuse of the previous token after the grace window.

- [x] The previous token presented after 10 s rotates the session (new access token and new `Set-Cookie`), logs no
      theft warning, and the session stays valid; covered by a test of the lost-response scenario.
- [x] A token two or more rotations old revokes the session, answers 401 `Invalid session` with the cookie cleared,
      and logs the theft `Warn`; the attacker-refreshes-twice-then-victim-returns scenario is tested.
- [x] Retired hashes are deleted with their session (cascade) and by the expired-row cleanup; the migration passes
      up/down/up and `foreign_key_check`.
- [x] Refresh and logout are not limited by the shared `/api/auth` bucket; a flood of cookieless refreshes from one IP
      is limited without returning 429 to a valid refresh of another user; valid refreshes are limited per session.
      (Refined in review: requests without any refresh cookie are not counted at all; a flood of invalid cookies is
      limited per IP, `TestFloodOfInvalidRefreshesDoesNotBlockValidOnes`)
- [x] With two `kkal_refresh` cookies in one request, the one matching a session is used.
- [x] A user has at most 50 sessions after a login; the oldest are removed. (Least recently used)
- [x] Start-up: a rejected `restoreSession` shows the unavailable screen; the wait before it is at most about 20 s with
      a hanging server; the retry button is disabled with visible progress while retrying.
