# nutrigrid-server

Backend for the NutriGrid Android app. Provides meal analysis via **Gemini** (Google Generative AI), user profiles / published recipes, and durable workout and meal logs on Neon Postgres.

HTTP routing is [chi](https://github.com/go-chi/chi); the mount table in `cmd/server/main.go` is the single source of truth for which endpoints are open and which sit behind shared-secret or bearer authentication.

## Layout

```
cmd/
  server/       long-running HTTP server (chi router)
  mint-invite/  CLI to create/rotate a user invite code
internal/
  auth/             bearer tokens (HMAC) + invite codes (bcrypt) + chi middleware
  config/           env → typed config
  db/               pgx pool
  gemini/           google.golang.org/genai client for meal analysis
  mealanalysis/     request/response types, JSON schema, prompt, length clamp for meal analysis (no store — one-shot)
  dailylog/         durable per-user workout/meal logs, pushed from the Android app (store + models)
  handlers/         HTTP handlers wired in cmd/server/main.go
  models/           JSON DTOs shared across handlers
migrations/         goose SQL migrations
```

## Local dev

1. Create a Neon project and copy the pooled connection string.
2. `cp .env.example .env` and fill it in.
3. Apply migrations:
   ```
   go install github.com/pressly/goose/v3/cmd/goose@latest
   goose -dir migrations postgres "$DATABASE_URL" up
   ```

   In GitHub Actions the same command runs automatically before every Render
   deployment. Add the Neon pooled connection string as the repository secret
   `NEON_DATABASE_URL` (Settings → Secrets and variables → Actions).
4. Mint an invite for yourself:
   ```
   go run ./cmd/mint-invite -handle=denis
   ```
5. Start the server:
   ```
   go run ./cmd/server
   ```
6. Exchange the code for a token:
   ```
   curl -sX POST localhost:8080/v1/auth/exchange \
     -H content-type:application/json \
     -d '{"code":"invite_..."}'
   ```

## Deploy (Render)

One-off:
1. Push this repo to GitHub — Render's Blueprint sync reads `render.yaml` from a connected repo.
2. Render dashboard → **New +** → **Blueprint** → point it at this repo. It creates the `nutrigrid-server`
   web service (Docker, free plan, Frankfurt) from `render.yaml`.
3. When prompted, fill in the secret env vars: `DATABASE_URL`, `GEMINI_API_KEY`, `TOKEN_SIGNING_KEY`,
   `AI_SHARED_SECRET` (same values as `.env.example`).
4. Service → **Settings** → copy the **Deploy Hook** URL → add it to the GitHub repo as secret
   `RENDER_DEPLOY_HOOK_URL` (repo Settings → Secrets and variables → Actions, or `gh secret set`).
5. Add the service's public URL as the GitHub repo secret `SERVER_URL` (no trailing slash) — the
   `keep-alive` workflow pings `$SERVER_URL/healthz` every 10 minutes so the free-tier instance doesn't
   spin down; without this secret set that workflow just fails, nothing else depends on it.

Then commit and push — the `deploy` workflow runs `go vet`/`go build`, and only on success calls the
Deploy Hook to build and release. `render.yaml` sets `autoDeploy: false` so Render never deploys directly
off a push; the Actions job is the only trigger.

**Free-tier notes:**
* The instance spins down after 15 min with no inbound traffic; the next request cold-starts in 30–60s.
  There's no free equivalent of Fly's `min_machines_running = 1`.

## Endpoints

The meal-analysis request and response types are defined in `internal/mealanalysis`.

**AI endpoints** — no user identity, gated by a single shared `X-Api-Key` header (`AI_SHARED_SECRET`) instead of a bearer token. `/healthz` is the one exception (Render's health check hits it with no headers at all).

| method | path             | auth      | body                         |
|--------|------------------|-----------|------------------------------|
| GET    | /healthz         | –         | –                            |
| POST   | /v1/meal/analyze | X-Api-Key | JSON: `mealanalysis.Request` |

**Deferred recipe-sharing track** — bearer auth via `POST /v1/auth/exchange`.

| method | path                                        | auth   |
|--------|---------------------------------------------|--------|
| POST   | /v1/auth/exchange                           | –      |
| POST   | /v1/sync/push                               | bearer |
| POST   | /v1/log/push                                | bearer |
| GET    | /v1/profile/{handle}                        | bearer |
| GET    | /v1/profile/{handle}/recipe/{localId}       | bearer |

## Design notes

* **Meal analysis is synchronous and one-shot**: `/v1/meal/analyze` returns a comment directly and does not persist the result; the Android client stores it. `mealanalysis.Clamp` truncates an over-length model response.
* **Schema**: meal analysis uses a structured JSON schema (`ResponseMIMEType = "application/json"` + `ResponseSchema`) defined in `internal/mealanalysis/prompt.go`.
* **Sync (deferred track)**: `(user_id, local_id)` composite keys keep Room's autoinc IDs; soft-delete via `deleted_at`; recipe items replaced wholesale on push.
* **Daily logs (`internal/dailylog`)**: workouts and meals are pushed from the Android app via `/v1/log/push`, using the same `(user_id, local_id)` upsert and soft-delete convention as recipe sync.
* **AI routes are shared-secret, not bearer**: this repo is public, and `render.yaml`'s `name:` field makes the Render URL predictable — `X-Api-Key` (`AI_SHARED_SECRET`, `internal/auth.RequireSharedSecret`) exists to stop a stranger who finds the URL from burning Gemini quota on the AI endpoints, which otherwise carry no identity to gate on. The `keep-alive` GitHub Actions workflow pings the URL from a secret (`SERVER_URL`) rather than putting it directly in the workflow file.
