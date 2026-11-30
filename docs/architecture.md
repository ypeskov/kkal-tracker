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
- **Auth**: JWT + bcrypt, token in sessionStorage, email activation; `X-API-Key` auth for `/api/v1`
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
  handlers/<domain>/    # HTTP handlers
  i18n/                 # backend translator with embedded locale files
  logger/               # slog setup
  middleware/           # auth, API key, logger, validator
  models/               # user, calorie_entry, ingredient, weight_history, activation_token, api_key, user_preference
  repositories/         # data access, one file per entity
  server/               # wiring, routes, security (CSP, rate limits), end-to-end tests
  services/<domain>/    # business logic
  skill/                # renders the agent skill for a download: -dev variant, base URL and API key
migrations/             # Goose SQL migrations
scripts/                # utility scripts (create_user.go, install-local-db.sh)
skills/                 # product feature: skills for external agents (food, weight, goal, metrics, reports via /api/v1)
  kkal-tracker-food-log/      # the skill template (SKILL.md + scripts/kkal_client.py with the API_KEY_HERE placeholder)
  embed.go                    # embeds the two template files, listed one by one
web/
  src/api/              # API service classes, one per backend domain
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
preferences (per-user UI preferences: key → JSON validated per key, table `user_preferences`), profile (incl. weight
goals), reports, skill (agent skill download with a new API key), static (embedded frontend), weight.

Four handlers serve `/api/v1` (API key) next to their session routes, as the same handler methods registered a second
time in `internal/server/server.go`: weight, metrics and reports with their `RegisterRoutes`, profile with
`RegisterV1Routes` (the profile itself is read-only for API keys: no `PUT /api/v1/profile`). There is no separate
service layer for the external API in these areas: a change of a web route changes its `/api/v1` twin.

## Conventions
- **Handlers**: `handlers/<domain>/handler.go`, request/response types in `dto.go`
- **Services**: `services/<domain>/service.go`, DTOs in `types.go`, domain errors in `errors.go`
- **Repositories**: one file per entity plus shared `interfaces.go` (interfaces for testability), `queries.go` (all
  SQL, by dialect), `errors.go`, `SqlLoader.go`
- **Error handling**: domain errors in services, repository errors in `repositories/errors.go`; handlers map them to
  status codes and never pass internal error text to the client
- **Frontend API**: one `.ts` file per backend domain (`calories.ts`, `weight.ts`, `ai.ts`, ...)
- **Locale files**: JSON named by locale code, in `web/src/i18n/locales/` and `internal/i18n/locales/`
