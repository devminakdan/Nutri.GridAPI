# nutrigrid-server

Backend for the NutriGrid Android app. Provides invite/bearer authentication, user profiles / published recipes, and durable workout and meal logs on Neon Postgres.

HTTP routing is [chi](https://github.com/go-chi/chi); the mount table in `cmd/server/main.go` is the single source of truth for which endpoints are open and which require bearer authentication.

## Layout

```
cmd/
  server/       long-running HTTP server (chi router)
  mint-invite/  CLI to create/rotate a user invite code
internal/
  auth/             bearer tokens (HMAC) + invite codes (bcrypt) + chi middleware
  config/           env → typed config
  db/               pgx pool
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
3. When prompted, fill in the secret env vars: `DATABASE_URL` and `TOKEN_SIGNING_KEY` (same values as `.env.example`).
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

`/healthz` is public for Render's health check. The other endpoints are authenticated as shown below.

| method | path                                  | auth   | body |
|--------|---------------------------------------|--------|------|
| GET    | /healthz                              | –      | – |
| POST   | /v1/auth/exchange                     | –      | JSON invite code |
| POST   | /v1/sync/push                         | bearer | Products and recipes |
| POST   | /v1/log/push                          | bearer | Workout and meal logs |
| POST   | /v1/weight                            | bearer | Body-weight measurement |
| GET    | /v1/weight/latest                     | bearer | Latest body-weight measurement |
| GET    | /v1/profile/{handle}                  | bearer | – |
| GET    | /v1/profile/{handle}/recipe/{localId} | bearer | – |

## Design notes

* **Sync** uses `(user_id, local_id)` composite keys and soft deletes via `deleted_at`; recipe items are replaced wholesale on push.
* **Daily logs** use the same per-user upsert convention. `/v1/log/push` stores workouts and meals; the app must use its bearer token when syncing or reading profile data.
* **AI service endpoints are not exposed**. Meal analysis, photo recognition, workout assessment, and weekly-plan generation are handled outside this server.
* The `keep-alive` GitHub Actions workflow pings `/healthz` using the `SERVER_URL` repository secret.
