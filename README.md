# nutrigrid-server

Backend for the NutriGrid Android app. Runs the weekly-plan generation and photo recognition against **Gemini** (Google Generative AI), and hosts user profiles / published recipes on top of Neon Postgres.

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
  gemini/           google.golang.org/genai client — Plan / RecognizeDish / RecognizeLabel / AnalyzeMeal / AnalyzeWorkout
  plan/             request/response types, JSON schema, worker, store, validator
  mealanalysis/     request/response types, JSON schema, prompt, length clamp for meal analysis (no store — one-shot)
  workoutanalysis/  request/response types, JSON schema, prompt, length clamp for workout analysis (no store — one-shot)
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
* If Render restarts the instance mid plan-generation, the in-memory goroutine dies the same way it would
  on a Fly machine stop. The existing stale-job sweep (`plan/store.go`, 3 min) already turns that into a
  clean `failed` status instead of a stuck `pending` — no code changes needed for the move.

## Endpoints

Contract for the AI-facing endpoints lives in `../NutriGrid/docs/backend-contract.md`.

**AI endpoints** — no user identity, gated by a single shared `X-Api-Key` header (`AI_SHARED_SECRET`) instead of a bearer token. `/healthz` is the one exception (Render's health check hits it with no headers at all).

| method | path                                    | auth        | body                          |
|--------|-----------------------------------------|-------------|-------------------------------|
| GET    | /healthz                                | –           | –                             |
| POST   | /v1/plan/week                           | X-Api-Key   | JSON: `PlanRequest`           |
| GET    | /v1/plan/{planId}                       | X-Api-Key   | –                             |
| POST   | /v1/recognize/dish                      | X-Api-Key   | multipart form field `image`  |
| POST   | /v1/recognize/label                     | X-Api-Key   | multipart form field `image`  |
| POST   | /v1/meal/analyze                        | X-Api-Key   | JSON: `mealanalysis.Request`  |
| POST   | /v1/workout/analyze                     | X-Api-Key   | JSON: `workoutanalysis.Request` |

**Deferred recipe-sharing track** — bearer auth via `POST /v1/auth/exchange`.

| method | path                                        | auth   |
|--------|---------------------------------------------|--------|
| POST   | /v1/auth/exchange                           | –      |
| POST   | /v1/sync/push                               | bearer |
| POST   | /v1/log/push                                | bearer |
| GET    | /v1/profile/{handle}                        | bearer |
| GET    | /v1/profile/{handle}/recipe/{localId}       | bearer |

## Design notes

* **Plan generation is async**: POST returns 202 with a ULID immediately; a detached goroutine calls Anthropic and stores the result. Client polls GET every 2 s until `ready` or `failed`. Idempotency is keyed on `week_start` — second POST returns the existing planId unless `force: true`.
* **Restart safety**: goroutines die with the process. On startup a sweep marks any `pending` job older than 3 minutes as `failed`; the client sees a real error instead of polling forever.
* **Validation**: the model's output is checked against `Targets` (kcal within slack) and the day-shape invariants from the contract. On mismatch the worker retries once, then fails with a message the user can read.
* **Photos**: streamed into memory, forwarded to Gemini as `Blob` parts (`image/jpeg`), discarded. No disk, no S3. 8 MiB cap.
* **Meal/workout analysis is synchronous and one-shot**: unlike plan, `/v1/meal/analyze` and `/v1/workout/analyze` answer directly (no 202/polling) and are not persisted server-side — the client saves the result and, by design, never re-requests it for the same meal/workout. No retry-on-invalid either; `mealanalysis.Clamp`/`workoutanalysis.Clamp` just hard-truncate an over-length model response instead.
* **Schemas**: plain OpenAPI-subset (no `additionalProperties`, nullable via `"nullable": true`). See `internal/plan/prompt.go` and `internal/gemini/prompts.go`. Structured output is set via `ResponseMIMEType = "application/json"` + `ResponseSchema`.
* **Single-tenant AI**: the contract does not carry user identity. Fine for personal use; if a second household ever hits the same URL they will collide on `week_start`.
* **Sync (deferred track)**: `(user_id, local_id)` composite keys keep Room's autoinc IDs; soft-delete via `deleted_at`; recipe items replaced wholesale on push.
* **Daily logs (`internal/dailylog`)**: workouts and meals are pushed from the Android app via `/v1/log/push`, using the same `(user_id, local_id)` upsert and soft-delete convention as recipe sync.
* **AI routes are shared-secret, not bearer**: this repo is public, and `render.yaml`'s `name:` field makes the Render URL predictable — `X-Api-Key` (`AI_SHARED_SECRET`, `internal/auth.RequireSharedSecret`) exists to stop a stranger who finds the URL from burning Gemini quota on the AI endpoints, which otherwise carry no identity to gate on. The `keep-alive` GitHub Actions workflow pings the URL from a secret (`SERVER_URL`) rather than putting it directly in the workflow file.
