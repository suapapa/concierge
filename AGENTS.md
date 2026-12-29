# AGENTS.md — Concierge

Guidance for coding agents working in this repository.

## Documentation (mandatory with code changes)

Whenever a change alters **user-visible behavior**, **HTTP APIs**, **CLI flags**, **defaults**, **build or run steps**, **project layout**, or **conventions** documented here or in `README.md`, update **`AGENTS.md`** and **`README.md` in the same editing session / pull request** so both stay accurate. Treat doc updates as part of the code change, not optional follow-up.

- **`README.md`**: end-user overview; Docker Compose quick start, then shorter alternatives and pointers to `.env.sample` / `internal/config/env.go`.
- **`AGENTS.md`**: agent-oriented architecture, commands, and repo conventions.

If only one file seems affected (e.g. a new flag), still check the other for stale references (flags, paths, endpoints) and fix them.

## What this is

**Concierge** is a small Gin HTTP service for temporary file hosting: uploads go under a configurable temp directory with per-object TTL recorded as **`luggage_objects.expires_at`**, **PostgreSQL** for sessions/metadata/quotas, and a **`luggage_active_refs`** table for in-flight download counts so multiple instances agree when expiry cleanup may remove an object. **Expiry cleanup** is DB-driven: a periodic sweep (optional interval `0` to disable in-process) selects expired keys and removes disk + refs + metadata when ref count is zero; **`CONCIERGE_LUGGAGE_EXPIRY_SWEEP_ONCE` / `-luggage-expiry-sweep-once`** runs sweeps until drained then exits with no HTTP server (Kubernetes CronJob).

**`CONCIERGE_DATABASE_URL`** is required at startup (connect or migrate failure exits the process). The database holds **generic OIDC** (Keycloak, Google, etc.) user identities keyed by `(oidc_issuer, oidc_subject)`, **`users`** (including `disabled` flag), **`sessions`** (sliding `expires_at`, `absolute_expires_at`, `last_used_at`, `user_agent`, `ip_address`, optional `id_token` for RP-Initiated Logout), **`api_keys`**, **`user_daily_uploads`** (daily upload counters), **`luggage_objects`** (per-key metadata: owner, filename, MIME type, payload size, `expires_at` RFC3339Nano UTC), **`luggage_active_refs`** (per-key download ref counts; FK to `luggage_objects` with `ON DELETE CASCADE`), **opaque session cookies** (`concierge_session`), **per-user API keys** (`concierge_…` bearer secrets, stored hashed), **roles** (`admin` / `guest`), and **per-user upload quotas** on `users` (pool size, single-file max, daily upload count; UTC day). Payload bytes live on disk at `TMP_DIR/<key>/<filename>`; production does **not** write `info.yaml` (unit tests may still use yaml when `MetaStore` is nil).

**`CONCIERGE_LUGGAGE_BACKFILL=1`**: one-shot at startup — scan `TMP_DIR` for legacy `info.yaml`, upsert into `luggage_objects`, delete each yaml file; then unset the variable.

Downloads `GET /api/v1/luggage/:key` remain public for anyone with the key.

Module path: `github.com/suapapa/concierge`.

## Layout

| Path | Role |
|------|------|
| `main.go` | Process entry: flags, `config.ApplyEnv()`, signal-aware root `context`, **always** `store.Connect` + `Migrate`, optional luggage yaml→DB backfill, `store.ActiveRefDB()` + `luggagestore.Meta` wired into `luggage.NewService`, optional **luggage expiry sweep loop** (interval `>0`, also cleans expired sessions) or fallback session cleanup loop (`15m`), or **`-luggage-expiry-sweep-once`** (drains luggage + expired sessions) then exit; otherwise HTTP routes: public `GET /luggage/:key`, OIDC `/auth/login` + `/auth/callback` (plus legacy `/auth/google*` aliases), `GET /auth/me`, `POST /auth/logout`, protected group (session, `Bearer concierge_…` API key, or legacy Bearer), `GET/POST/DELETE /api-keys`, `GET/DELETE /sessions`, `DELETE /sessions/:id`, admin group (`GET/PATCH /admin/users`), Swagger in non-release mode |
| `handler.go` | Gin handlers on `Handlers`; auth status (`/auth/me`), logout (with optional RP-Initiated Logout URL), active session management, authz for delete/stat, upload pool quota via `SumLuggageBytesByOwner`, admin user role/disabled/quota APIs |
| `internal/staticui` | Serves Vite `fe/dist` at `/` and `/assets`; `NoRoute` SPA fallback (skips `/api/…`, `/swagger…`, `/docs` in dev) |
| `fe/` | Vite + React + TypeScript dashboard: `GET /api/v1/auth/me` bootstrap, `auth_error` redirect banner handling, header user/role badge, `GET /api/v1/stat`, upload, delete, copy public URLs, 401 auto sign-out reset, and a header Settings toggle (next to Sign Out) that opens a dedicated settings view for API keys, active sessions, and admin “Users & quotas” (including account Active/Disabled status); `npm run dev` proxies `/api` to Concierge (see `fe/.env.example`) |
| `fe/public/` | Root static assets (favicon, Apple touch icon); Vite copies into `fe/dist` on build (`index.html` links them under `/`) |
| `internal/config` | `Config`, flags, `ApplyEnv()` for `CONCIERGE_*` variables (generic `OIDC_*`, session sliding/max TTL, legacy `GOOGLE_*` fallbacks) |
| `internal/store` | PostgreSQL pool, **goose** embedded migrations (`internal/store/migrations/`, `goose_db_version`), **sqlc** queries (`internal/store/queries/` → generated `internal/store/sqlcdb/`), OIDC user (`(oidc_issuer, oidc_subject)`) / session (sliding + absolute expiry, metadata, cleanup, revoke) / API-key CRUD, `LookupAPIKey` (rejects disabled users), `SetUserDisabled`, per-user quotas + daily upload reservation, **`luggage_objects`** CRUD/list/sum/`ListLuggageKeysExpiredBefore`, index on **`expires_at`**, **`ActiveRefDB`** (`luggage_active_refs` increment/decrement/read) |
| `sqlc.yaml` | `sqlc` v2 config (`pgx/v5`, `emit_interface`, `emit_json_tags`, `emit_empty_slices`, `emit_pointers_for_null_types`, `timestamptz` → `time.Time` overrides) generating `internal/store/sqlcdb` from `internal/store/migrations` and `internal/store/queries` |
| `internal/luggagestore` | `Meta` implements `luggage.MetaStore` (Put/Get/Delete/List); **`BackfillYAMLToDB`** for legacy sidecars |
| `internal/auth` | Generic OIDC discovery login/callback (`go-oidc/v3` + `oauth2` PKCE S256, cookie-bound signed `concierge_oidc_tx` carrying `state`/`nonce`/`code_verifier`, `email_verified` bootstrap-admin guard, optional RP-Initiated Logout URL builder), `AuthenticateRequest` / `RequireUserOrLegacy` (legacy Bearer → API key → session with sliding touch) / `RequireAdmin` |
| `internal/activerefs` | File-backed `ActiveRefKeeper` for **unit tests** only (YAML + flock); production uses **`store.ActiveRefDB`** |
| `internal/luggage` | Core behavior: upload (with owner), `ReadFileInfo`, `Delete`, open/get lease, stats (optional owner filter), health, **`SweepExpired`** (DB `expires_at` + disk + refs + meta); **`ActiveRefKeeper`** + optional **`MetaStore`** (production: PostgreSQL via `internal/luggagestore` + `store.ActiveRefDB`). Without `MetaStore`, automatic expiry via sweep is a no-op (tests use `tryExpire` directly or yaml-only dirs). |
| `docs/` | Generated Swagger (`swag`); do not hand-edit `docs/docs.go` |
| `docker-compose.yml` | Local **PostgreSQL**; optional **`concierge`** service via `--profile app` (sets **`CONCIERGE_DATABASE_URL`**). Compose reads repo-root **`.env`** for `${CONCIERGE_*}` interpolation (or **`docker compose --env-file …`**); copy **`.env.sample`** to `.env` and fill secrets. Both services use **`restart: unless-stopped`** so they come back after a host reboot unless you stopped them explicitly. |
| `.github/workflows/docker-publish.yml` | On **push to `main`** or **any git tag**, **Buildx** + **QEMU** publish a **multi-arch** image (**`linux/amd64`**, **`linux/arm64`**) from the root **`Dockerfile`** to **`ghcr.io/<owner>/<repo>`** with tags **`latest`** (default branch only), **`main`**, **`sha-<commit>`**, and the **git tag name** when applicable (**`GITHUB_TOKEN`**). |

New application logic belongs under `internal/`; keep `main` and handlers as wiring unless there is a strong reason to grow them.

## Commands (run from repo root)

```sh
go vet ./...
go test -race ./...
golangci-lint run ./...   # or: make lint
```

Frontend (`fe/`): `npm install`, `npm run dev`, `npm run build` (TypeScript check + Vite bundle to `fe/dist/`).

Regenerate `sqlc` code after editing `internal/store/migrations/*.sql` or `internal/store/queries/*.sql` (do not hand-edit `internal/store/sqlcdb/*.go`):

```sh
make sqlc
make sqlc-vet
# requires: brew install sqlc
```

Regenerate API docs after changing handler Swagger comments or `internal/luggage` / `internal/store` types referenced in annotations:

```sh
make swagger
# requires: go install github.com/swaggo/swag/cmd/swag@latest
```

`swag init` **must** include `--parseInternal` (see `Makefile`) so definitions under `internal/` resolve.

## Conventions

- **Static UI**: Default bundle path `fe/dist` (override `CONCIERGE_STATIC_UI_DIR`). If `index.html` is missing there, `GET /` is not registered until the bundle exists (`cd fe && npm run build`).
- **Context**: Blocking/domain boundaries accept `context.Context`; background work uses the process-level context cancelled on SIGINT/SIGTERM.
- **Errors**: Prefer sentinel errors in `internal/luggage` (e.g. `ErrNotFound`) and `errors.Is` in handlers for HTTP status mapping. Wrap with `%w` where appropriate.
- **Keys**: Luggage keys are restricted to safe characters (alphanumeric, `_`, `-`); reject path segments and `..`.
- **Concurrency**: Background luggage expiry **sweep** goroutine (when enabled) must respect process `context` cancellation; do not spawn unbounded goroutines without a clear shutdown path.
- **Docker**: Multi-stage build runs `npm ci` + `npm run build` in `fe/`, copies **`fe/dist`** into the Go builder, then the runtime image ships the binary and **`fe/dist`**. The container starts as **root** only for **`docker-entrypoint.sh`**, which `mkdir -p` + `chown`s **`CONCIERGE_TMP_DIR`** (default `/app/concierge_archive`) so named/bind volumes are writable by **`appuser`**, then **`su-exec`** runs **`./concierge`**. `GET /` serves the React bundle when `fe/dist/index.html` exists. The Go builder still runs `swag init ... --parseInternal`; adding packages only under `internal/` does not require Dockerfile path tweaks beyond the `fe` stage if `fe/` dependencies change.

## Configuration surface

- CLI flags: `-t` temp dir, `-l` max upload bytes (default equals `internal/store.DefaultMaxSingleFileBytes`, 10 MiB, so it does not undercut new-user DB single-file quotas; tighten with `-l` for a lower global ceiling), `-p` port, `-r` release mode, `-token` legacy bearer token file path, **`-luggage-expiry-sweep-interval`** (default `1m`, `0` disables in-process periodic sweep), **`-luggage-expiry-sweep-once`** (sweep until no expired rows then exit; no HTTP; minimal validate: DB + tmp + size limit), **`-luggage-expiry-sweep-batch`** (default `500`, max keys per DB query) (see `main.go` / README).
- Environment: `CONCIERGE_*` — see `internal/config/env.go`, `.env.sample`, and README (Compose quick start) for **`DATABASE_URL` (required)**, generic OIDC (`OIDC_ISSUER_URL`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_REDIRECT_URL`, `OIDC_SCOPES`, `OIDC_PROVIDER_NAME`, `OIDC_END_SESSION`, `OIDC_POST_LOGOUT_REDIRECT_URL`, plus legacy `GOOGLE_*` / `OAUTH_REDIRECT_URL` fallbacks), `SESSION_SECRET`, `SESSION_TTL`, `SESSION_MAX_TTL`, `SESSION_SLIDING`, **`LUGGAGE_BACKFILL`** (one-shot yaml import), **`LUGGAGE_EXPIRY_SWEEP_INTERVAL`**, **`LUGGAGE_EXPIRY_SWEEP_ONCE`**, **`LUGGAGE_EXPIRY_SWEEP_BATCH`**, `BOOTSTRAP_ADMIN_EMAILS`, `POST_LOGIN_REDIRECT`, `COOKIE_SECURE`, `STATIC_UI_DIR`, `TMP_DIR`, `TOKEN_PATH`.
- **Legacy bearer token**: optional file at `-token` / `TokenPath` default `/secret/token`. When present, its value is matched first against `Authorization: Bearer …` and, if it matches, the request is treated as **admin** (user id 0 for uploads). Non-matching `Bearer` values starting with `concierge_` are looked up as **user API keys** (role from `users.role`); otherwise the **session cookie** is used. Missing or empty token file means no legacy token.
- **Migrations**: Embedded SQL under `internal/store/migrations` managed by **`github.com/pressly/goose/v3`** (`-- +goose Up` / `-- +goose Down`, tracked in `goose_db_version`). `Store.Migrate` runs `goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(s.pool), subFS).Up(ctx)` on every startup. CLI helpers: `make migrate-status`, `make migrate-up`, `make migrate-down` (requires `brew install goose`). Note: `sqlc` parses the same directory and ignores everything after `-- +goose Down`.

## Skills / deeper Go guidance

Project-local Go conventions and workflow expectations are summarized in `.agents/skills/golang-pro/SKILL.md` (vet → golangci-lint → tests with `-race`, table-driven tests, etc.). Prefer aligning non-trivial Go changes with that skill.
