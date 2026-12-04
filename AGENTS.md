# Kkal Tracker

Calorie and weight tracking web application: Go/Echo backend with a React/TanStack frontend embedded in a single binary.
Calorie diary, weight history and goals, ingredient database, health metrics, reports, AI insights, Excel export,
API keys for external access (including food logging and weight and goal management by AI agents, through `/api/v1`
with the downloadable skill or through the MCP server `/api/mcp`).
Details: [`docs/features.md`](docs/features.md).

## Map
- Go/Echo + SQLite backend in `internal/`: handler → service → repository, all SQL in `internal/repositories/queries.go`
- React/TanStack/Tailwind frontend in `web/`, built to `web/dist` and embedded into the single binary
- `skills/` is a product feature (skills for external agents that log food and manage weight and the goal), not the
  agent harness
- MCP server for AI clients (claude.ai connector, Claude Code) in `internal/handlers/mcpserver`: tools over the same
  services as `/api/v1` plus the skill itself; the tool names live in `internal/skill/operations.go`
- Stack, directory layout, conventions: [`docs/architecture.md`](docs/architecture.md)

## Commands
```bash
make watch                 # dev server with Air live reload (see the dev-server skill)
make build                 # frontend + backend; make build-frontend builds only web/dist
make migrate-up            # also: migrate-down, migrate-status, migrate-create NAME=...
make seed                  # seed ingredients; seed-clean re-seeds (dev only)
go vet ./... && go test ./...                          # tests need web/dist: run make build-frontend first
cd web && npx tsc --noEmit -p tsconfig.app.json && npm run lint
```
Go tests include an end-to-end smoke test (`internal/server/smoke_test.go`): the fully wired server on a temporary
migrated SQLite database with a fake SMTP server (register → activation → login → calories → weight → export).

## Rules
- **Never expose internal errors to clients.** Log `err`, return a generic message:
  ```go
  h.logger.Error("Export failed", "error", err, "user_id", userID)
  return echo.NewHTTPError(http.StatusInternalServerError, "Export failed")   // never "...: "+err.Error()
  ```
  Validation errors from `c.Validate()` (400) may pass through: they contain only field names and rules
- **Logging**: never import `log/slog` directly, use the injected logger
- **Comments, commit messages, docs**: English only
- **Git commits**: no "Co-Authored-By" or any other AI/assistant attribution, no mentions of AI tools
- **Libraries**: before writing code against a library, fetch its current docs for the version in `go.mod` /
  `package.json` (Context7 MCP server when available), do not rely on memory
- **Migrations** are never run automatically: neither the server nor the deploy applies them (see the `deploy` skill).
  They run with foreign keys off (the app enforces them), so a parent-table rebuild does not cascade-delete the
  children; afterwards `cmd/migrate` runs `PRAGMA foreign_key_check` and fails if the migration left orphaned rows
- **CSP** (`internal/server/security.go`): scripts only from the own origin, no inline scripts, no `eval`. Do not add
  inline `<script>`, external script/style/font hosts or eval-based code without updating the policy
- **No OAuth signal**: `/.well-known/*` answers 404 unless a real file exists there, never the SPA page, and the 401
  of `/api/mcp` has no `WWW-Authenticate` header. Otherwise Claude's connector dialog decides that the server wants
  a sign-in. Do not add a frontend route or a fallback under `/.well-known/`. For the same reason the frontend
  (files and the SPA fallback) answers only `GET` and `HEAD`: any other method outside `/api` is a 404, so
  `POST /register` or `POST /token` never returns the index page
- **Sessions**: the refresh cookie `kkal_refresh` stays `HttpOnly`, `SameSite=Strict`, `Path=/api/auth` (`Secure`
  except `ENVIRONMENT=development`); only its sha256 hash is stored, neither is ever logged. CORS never gets
  `AllowCredentials`. No token goes to `sessionStorage` / `localStorage`: the access token lives in JS memory only,
  in `web/src/api/client.ts`; every authenticated frontend request goes through its `apiFetch`.
  A future password change / reset must call `RevokeAllSessions` (see "Sessions" in `docs/architecture.md`)
- **Secrets**: API keys never go to the repository (the skill template holds the `API_KEY_HERE` placeholder; a real
  key is put into the skill's client only inside the Settings → AI download zip; `skills/*/api_key` stays in
  `.gitignore` / `.dockerignore` as a safety net); `.env` / `.env.secret` exist only locally and on the server
- **Agent skill**: the agent skill (`kkal-tracker-food-log`: food logging, and also weight, the weight goal, the
  profile, health metrics and reports) is edited only in `skills/kkal-tracker-food-log/` in the repository. Never
  edit an installed copy (e.g. `~/.claude/skills/…`): the next download replaces it, which is how the macros step was
  lost once. The repository holds the template only; the base URL, the dev naming and the API key are filled in by
  the download. Every change to the template bumps `SKILL_VERSION` in `scripts/kkal_client.py` (the date of the
  change), so an outdated installed copy can be told apart. In the repository it is always a plain date; a build
  adds the short id of the last commit that changed the template (`<date>+<commit>`, e.g. `2026-12-03+8ef32b6`,
  from `make build` and `build-and-push.sh`), which tells two changes of one day apart. Never write the suffix
  into the file.
  `SKILL.md` is **one template with two renderings**: the zip (script commands) and the MCP server (tool names),
  see "Agent skill template" in [`docs/architecture.md`](docs/architecture.md). A change of the template changes
  both, bumps `SKILL_VERSION` (the version of both) and regenerates the two MCP golden files
  (`go test ./internal/skill -update-golden`); never edit them by hand, and read their diff. The zip golden file is
  not regenerated: its sha256 is pinned in `TestZipGoldenFileIsTheApprovedText`, and it changes only together with
  that hash, when the user approved the new text of the zip skill. Write a rule that does not depend on the delivery
  once, outside the variant blocks, and refer to a command as `<<op "name">>`. A tool is renamed in
  `internal/skill/operations.go` only
- **Frontend**: Tailwind utilities only, every user-facing string through `t()` in all 4 locales, units too
  (`common.kg`, `common.kcalPerDay`). Layout and component patterns: the `frontend-style` skill
- **API**: all routes under `/api`; list in [`docs/api.md`](docs/api.md)
- **Dependencies**: TypeScript stays on 6.0 (typescript-eslint supports < 6.1 only). The MCP SDK
  (`github.com/modelcontextprotocol/go-sdk`) is pinned to a pseudo-version of `main`, because its skills package is
  in no tagged release yet: replace it with a tag when one ships (known follow-up)
- **Production** runs only what is on `master` and is released only with `deploy.sh` (the `deploy` skill)

## Docs
- [`docs/architecture.md`](docs/architecture.md) — stack, directory layout, conventions
- [`docs/features.md`](docs/features.md) — features and their behavior
- [`docs/api.md`](docs/api.md) — API endpoints
- [`docs/infrastructure.md`](docs/infrastructure.md) — Docker, Kubernetes, backups, environment variables

## Skills
Procedures live in `.agents/skills/` (`.claude/skills` is a symlink to it): `deploy`, `dev-server`, `frontend-style`,
`prod-db-snapshot`, `prod-db-from-backup`, `sync-subagents`, `workflow`.

## Subagents
Subagents are maintained in `.claude/agents/` (source of truth, Claude Code format): `business-analyst`,
`backend-developer`, `backend-code-reviewer`, `frontend-developer`, `frontend-code-reviewer`, `security-reviewer`,
`qa-engineer`, `devops-engineer`. Change them only there. How they work together on a task (BA → dev → reviews →
QA → acceptance → DevOps, `task-specs/`, `agent-reviews/`): the `workflow` skill.

**Every task that changes code (feature, bug, refactoring) runs through the `workflow` skill by default.** If a task
looks small, propose to the user to skip the workflow and do it in the main session; skip it only when they agree.

If you are not Claude Code and your runtime supports subagents: at session start run the check from the
`sync-subagents` skill; if your runtime's subagents are missing or stale, offer the user to regenerate them.
