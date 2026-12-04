# Infrastructure

## Build
1. The frontend builds to `web/dist/` (Vite); Go embeds it via `web/embed.go` (`//go:embed`)
2. A single binary serves both the API and the static files
3. Air (`.air.toml`) watches go, tsx, ts, html, css, js, json; excludes `web/dist`, `web/node_modules`, `tmp`, `bin`,
   `data` and `web/package-lock.json` (npm install touches it on every build). Build errors go to `tmp/build-errors.log`.
   It also watches the two skill files embedded into the binary (`include_file`: `skills/kkal-tracker-food-log/SKILL.md`
   and `scripts/kkal_client.py`), without watching every `.md`/`.py` file

## Docker
- `Dockerfile`: multi-stage (node → golang → distroless static, non-root); no `.env` in the image
- `.dockerignore` excludes `skills/*/api_key` as a safety net: the repository no longer uses `api_key` files (the key
  goes into the client at download), but a stray one from an old setup must not reach the build context. The binary
  embeds only the two listed skill files anyway
- `build-and-push.sh TAG [--push] [--platform=PLATFORM]`: always `--no-cache`, removes `web/dist/` first, tags `TAG`
  and `latest`, writes `vTAG` to `version.txt`. Called by `deploy.sh`; production images are built only from `master`
- **Build argument `SKILL_COMMIT`**: the short id of the last commit that changed the skill template
  (`git log -1 --format=%h -- skills/kkal-tracker-food-log/`), the suffix of the skill version
  (`2026-12-03+8ef32b6`). `.git` is not in the Docker context, so `build-and-push.sh` computes it on the host and
  passes `--build-arg SKILL_COMMIT=...`; the `Dockerfile` puts it into the binary with
  `-ldflags "-X ypeskov/kkal-tracker/internal/skill.TemplateCommit=..."`. `deploy.sh` builds from the `master`
  checkout after the merge, so the id is the one of the released commit. `make build` (and Air, which runs it)
  passes the same flag. Without a value (a plain `docker build`, `go build`, `go run`, the tests) the version is
  the date alone; a value that is not 7–40 hex characters is ignored with a warning in the log at startup
- Image: `ypeskov/kcal-tracker`. Build for the host architecture, without `--platform`

## Kubernetes
- Ingress controller: Traefik v3.3, cluster-level, deployed separately via the k8s infra repo and shared with other
  apps (IngressClass `traefik`, controller `traefik.io/ingress-controller`)
- `kubernetes/base/`: Deployment, Service, Ingress (`ingressClassName: nginx` for local dev), PV/PVC, backup ConfigMap
  and CronJob
- `kubernetes/overlays/prod/`: ingress patched to `ingressClassName: traefik` with TLS
  (`traefik.ingress.kubernetes.io/router.tls: "true"`); ConfigMap `kkal-tracker-env` generated from `.env`
  (non-sensitive settings) and Secret `kkal-tracker-secrets` from `.env.secret` (`JWT_SECRET`, `SMTP_PASSWORD`,
  `OPENAI_API_KEY`, `GDRIVE_OAUTH_TOKEN`); both files exist only on the server, see the `*.sample` files
- Server: `SSH_HOST` and `K8S_REPO_SERVER` from `.deploy.env` (git-ignored, see `.deploy.env.sample`); the server repo
  is on `master`; kubectl needs `KUBECONFIG=/home/kuber/.kube/config`
- The PV is a hostPath: the production database is `<K8S_REPO_SERVER>/data/app.db` on the server (`/data/app.db` in
  the pod)

## Migrations
- Neither the server nor `deploy.sh` applies migrations; they are applied by hand with `cmd/migrate` against the
  production database (the `deploy` skill: agree with the user first)
- **Refresh-token sessions** (the first release with `POST /api/auth/refresh`): the migrations
  `20261204072349_add_user_sessions.sql` and `20261204094436_add_user_session_retired_tokens.sql` must be applied
  to the production database **before** the new version serves traffic. Without `user_sessions` every login fails
  with a 500; without `user_session_retired_tokens` every refresh does. Both only add tables, which the previous
  release ignores, so applying them before the rollout is safe; `migrate-down` of both leaves the schema of the
  previous release

## Backups
- CronJob (image `ypeskov/kkal-tracker-backup`, built from `kubernetes/backup/Dockerfile`: pinned rclone + sqlite3;
  receives only the `GDRIVE_*` settings) runs nightly at 02:00 Europe/Sofia (file names carry the UTC time):
  `sqlite3 .backup` → gzip →
  `<K8S_REPO_SERVER>/data/backups/kkal_tracker_backup_YYYYMMDD_HHMMSS.db.gz` → upload to Google Drive
  `services/kkal-tracker/backups`
- Retention: `RETENTION_DAYS` (7): files older than that are deleted on the server (`find -mtime +7`, so 8-9 files
  remain) and on Google Drive
- The database stays in rollback-journal mode (`delete`). WAL is deliberately not used: it would add `-wal`/`-shm`
  files that every process opening the database, including the backup pod (another image and user on the same
  hostPath), must be able to write, and change what a plain file copy contains

## Environment variables
See `.env.sample`. The main ones:
```
PORT=8080
JWT_SECRET=...                 # unset ENVIRONMENT means production: a strong JWT_SECRET (32+ chars) is then required
LOG_LEVEL=debug
ENVIRONMENT=development        # also makes Settings → AI download the -dev variant of the agent skill and marks the
                               # MCP server (/api/mcp) and its skill with [DEV], and drops Secure from the session
                               # cookie (the dev server is also opened over plain HTTP by IP)
APP_URL=https://...            # public URL: activation links, CORS origin, base URL of the downloaded skill and of the
                               # MCP endpoint shown in Settings → AI (no trailing /)
# TRUSTED_PROXIES=10.42.0.0/16 # CIDR ranges whose X-Forwarded-For is trusted (default: loopback and private networks);
                               # the client IP keys the per-IP rate limits (/api/v1, failed key checks on /api/mcp)
DATABASE_PATH=./data/app.db
OPENAI_API_KEY=sk-...          # AI providers are activated when their keys are set; OPENAI_BASE_URL is optional
GDRIVE_OAUTH_TOKEN={...}       # backups; rclone OAuth2 token
GDRIVE_FOLDER_PATH=/services/kkal-tracker/backups
```
