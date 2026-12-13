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
3. Set `GOOGLE_OAUTH_CLIENT_ID` to the Google OAuth Web/server client ID used by Android ID-token requests. To enable Google account linking, set this value; never put the Google client secret in Android.
4. To enable MCP locally, set `MCP_PUBLIC_BASE_URL` (for example `http://localhost:8080`), `GOOGLE_OAUTH_CLIENT_SECRET`, and a separate random `MCP_TOKEN_SIGNING_KEY` of at least 32 bytes. Register `MCP_PUBLIC_BASE_URL/oauth/google/callback` as an authorized redirect URI on the Google Web OAuth client. `MCP_ALLOWED_ORIGINS` is an optional comma-separated allowlist for browser-based MCP clients. If MCP settings are unset, the existing API still starts and `/mcp` returns `503`.
5. Apply migrations:
   ```
   go install github.com/pressly/goose/v3/cmd/goose@latest
   goose -dir migrations postgres "$DATABASE_URL" up
   ```

   In GitHub Actions the same command runs automatically before every Render
   deployment. Add the Neon pooled connection string as the repository secret
   `NEON_DATABASE_URL` (Settings → Secrets and variables → Actions).
6. Mint an invite for yourself:
   ```
   go run ./cmd/mint-invite -handle=denis
   ```
7. Start the server:
   ```
   go run ./cmd/server
   ```
8. Exchange the code for a token:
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
3. Configure `DATABASE_URL`, `TOKEN_SIGNING_KEY`, `GOOGLE_OAUTH_CLIENT_ID`, `GOOGLE_OAUTH_CLIENT_SECRET`, `MCP_PUBLIC_BASE_URL`, and `MCP_TOKEN_SIGNING_KEY` in Render. Use a separate random key for `MCP_TOKEN_SIGNING_KEY`; do not reuse `TOKEN_SIGNING_KEY`. `MCP_PUBLIC_BASE_URL` must be the public HTTPS origin without a trailing slash. In the Google Cloud OAuth Web client, add `<MCP_PUBLIC_BASE_URL>/oauth/google/callback` as an authorized redirect URI. `MCP_ALLOWED_ORIGINS` may be set to a comma-separated exact origin allowlist for browser clients.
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

`/healthz` is public. Existing `/v1` user-data routes use the NutriGrid Bearer token. MCP uses its own OAuth access tokens; the OAuth discovery, registration, authorization, token and revocation endpoints are public protocol endpoints.

| method | path                                  | auth   | body |
|--------|---------------------------------------|--------|------|
| GET    | /healthz                              | –      | – |
| GET    | /mcp                                  | MCP OAuth | SSE stream |
| POST   | /mcp                                  | MCP OAuth | Streamable HTTP JSON-RPC |
| DELETE | /mcp                                  | MCP OAuth | End MCP session |
| GET    | /.well-known/oauth-protected-resource/mcp | – | RFC 9728 metadata |
| GET    | /.well-known/oauth-authorization-server | – | RFC 8414 metadata |
| POST   | /oauth/register                       | –      | OAuth dynamic client registration |
| GET    | /oauth/authorize                      | –      | OAuth authorization code + PKCE |
| GET    | /oauth/google/callback                | –      | Google OAuth callback |
| POST   | /oauth/consent                        | –      | User consent form |
| POST   | /oauth/token                          | –      | Code exchange / refresh |
| POST   | /oauth/revoke                         | –      | Token/session revocation |
| POST   | /v1/auth/exchange                     | –      | JSON invite code |
| POST   | /v1/auth/google/link                  | bearer | Google ID token |
| POST   | /v1/sync/push                         | bearer | Products and recipes |
| POST   | /v1/log/push                          | bearer | Workout and meal logs |
| POST   | /v1/weight                            | bearer | Body-weight measurement |
| GET    | /v1/weight/latest                     | bearer | Latest body-weight measurement |
| GET    | /v1/profile/{handle}                  | bearer | – |
| GET    | /v1/profile/{handle}/recipe/{localId} | bearer | – |

## Connect an MCP client

Use a remote MCP client that supports Streamable HTTP and OAuth 2.1. Configure the server URL as `<MCP_PUBLIC_BASE_URL>/mcp`; the client discovers the OAuth server and registers itself via Dynamic Client Registration. Sign in using Google and approve access in the NutriGrid consent page. The Google account must already be linked to an existing NutriGrid profile in Android; MCP sign-in never creates or merges accounts. Request only the needed scopes (`weight:read`, `workouts:read`, `nutrition:read`); add `offline_access` only if the client supports securely storing rotated refresh tokens. If the MCP client sends browser `Origin` headers, list its exact HTTPS origin in `MCP_ALLOWED_ORIGINS`.

### Workout tools

All workout tools require `workouts:read`. They operate on the profile linked
to the OAuth token. No profile identifier is accepted as input.

| Tool | Arguments | Result |
| --- | --- | --- |
| `get_latest_workout` | none | Latest completed session with ordered exercises, sets, duration and totals |
| `get_recent_workouts` | optional `limit`, `offset` | Sessions in reverse chronological order |
| `get_workouts_by_period` | `start_date`, `end_date`, optional `limit`, `offset` | Sessions within the inclusive interval |
| `get_exercise_progress` | `exercise_name`, optional `equipment`, `kind` | Five most recent sessions per matching variant with sets and changes |
| `get_personal_records` | optional `exercise_name`, `offset` | Up to 50 all-time best sets per page, one per exercise variant |
| `get_muscle_group_volume` | `start_date`, `end_date` | Set counts, repetitions and tonnage per primary group across the entire interval |
| `get_workout_analysis` | none | Latest session with up to five earlier summaries per exercise, change from the previous session and all-time record checks |
| `get_workouts_by_date` | `date` | Original one-day format |

Use calendar dates in `YYYY-MM-DD` format. Workout pages default to five sessions
and accept 1–20. Pass `next_offset` as `offset` with the same filters to continue.
The seven new tools skip deleted sessions and sessions without logged sets.
The client syncs completed sessions and completed sets only. Within a date,
the higher local session ID comes first because start times are unavailable.
A missing latest session yields `workout: null`. Empty lists yield `[]`.

Exercise identity uses normalized name, equipment and kind. Search ignores
case, repeated whitespace and the distinction between е and ё. Progress
prefers exact names and otherwise matches all query words. Narrow searches
that match more than ten variants. The same exercise logged twice in one
session contributes one history entry. A rename can split history.

The best weighted set maximizes kg, then reps at that weight. Repetitions,
time and distance exercises use reps, seconds and meters respectively.
A first result is a baseline. A new record must strictly exceed every
previous result, including those before the five-session window.
Changes are current minus previous. Volume is the sum of weight times reps.
Working totals exclude warm-ups, cardio and time-distance exercises.
The server stores optional `set_type`, `rir` and `superset_id` in the
workout JSON. Older sets without a type count as work sets for strength
exercises. The original date tool keeps its existing field set.

## Design notes

* **Google account linking**: `POST /v1/auth/google/link` requires the current NutriGrid Bearer token and `{ "id_token": "<Google ID token>" }`. The API verifies the token signature, issuer, expiry and audience (`GOOGLE_OAUTH_CLIENT_ID`), then stores its stable `sub` against the authenticated user. It never selects a user by email or request-body ID. Identical repeated links return `200 { "linked": true }`; a conflicting account link returns `409`.
* **Sync** uses `(user_id, local_id)` composite keys and soft deletes via `deleted_at`; recipe items are replaced wholesale on push.
* **Daily logs** use the same per-user upsert convention. `/v1/log/push` stores workouts and meals; the app must use its bearer token when syncing or reading profile data.
* **MCP** uses the official `github.com/modelcontextprotocol/go-sdk` v1.8.0 and MCP protocol 2025-11-25 Streamable HTTP at `/mcp`. OAuth uses Authorization Code + PKCE (S256), RFC 9728 resource metadata, RFC 8414 authorization metadata, RFC 7591 Dynamic Client Registration, and resource-bound access tokens. Google is only the login provider: users must first link that Google `sub` to an existing NutriGrid account; Google ID/access tokens are never accepted as MCP bearer tokens. OAuth authorization requires user consent. Tools are read-only and separately scoped: `weight:read`, `workouts:read`, `nutrition:read`; `offline_access` enables rotated refresh tokens. All tool data is selected by the authenticated user ID from the OAuth token, never a tool argument. MCP remains disabled until the documented environment is configured and migrations are applied.
* **AI service endpoints are not exposed**. Meal analysis, photo recognition, workout assessment, and weekly-plan generation are handled outside this server.
* The `keep-alive` GitHub Actions workflow pings `/healthz` using the `SERVER_URL` repository secret.

## Workout muscle groups (contract revision 5)

Apply `007_muscle_groups.sql` before running this server version. It creates the
`muscle_groups` reference table and the many-to-many `workout_muscle_groups`
relation, keyed by `(user_id, workout_local_id, muscle_group_id)`. The composite
workout foreign key preserves user isolation; physical workout deletion cascades,
while deletion of a referenced group is restricted.

The shared initial catalog is:

| id | name | emoji | sort_order |
|---|---|---|---|
| chest | Грудь | 🏋️ | 10 |
| back | Спина | 🧗 | 20 |
| legs | Ноги | 🦵 | 30 |
| shoulders | Плечи | 🙋 | 40 |
| arms | Руки | 💪 | 50 |
| core | Кор | 🧘 | 60 |
| full_body | Всё тело | 🤸 | 70 |
| cardio | Кардио | 🏃 | 80 |

`GET /v1/muscle-groups` requires the existing NutriGrid Bearer token and returns
`200 {"muscle_groups":[{"id":"chest","name":"Грудь","emoji":"🏋️","sort_order":10},...]}`.
Authorization errors use the existing middleware; a database failure is `500`,
not an empty successful catalog. Catalogs and workout groups are sorted by
`sort_order ASC, id ASC`.

Exercises in `POST /v1/log/push` accept optional nullable `muscle_group_id`:

```json
{
  "workouts": [{
    "local_id": 1,
    "date": "2026-12-01",
    "duration_min": 40,
    "updated_at": "2026-12-01T10:00:00.123456Z",
    "exercises": [{
      "name": "Bench press",
      "muscle_group": "Грудь",
      "muscle_group_id": "chest",
      "equipment": "barbell",
      "kind": "strength",
      "sets": [{"weight_kg": 50, "reps": 10}]
    }]
  }],
  "meals": []
}
```

A known exact ID takes precedence over a contradictory legacy label. Explicit
IDs are not normalized. Missing/null IDs use legacy resolution: trim whitespace,
case-insensitive exact match of catalog codes and Russian names, plus `Пресс` for `core` (canonical name: `Кор`) and `все тело`
and `full body` for `full_body`. Original labels remain unchanged. Unknown legacy
labels are saved without a group; there is no fuzzy matching or automatic group
creation. Empty or unknown explicit IDs return `400`:

```json
{"error":"unknown muscle_group_id: BAD (workouts[0].exercises[0])"}
```

A non-string ID returns `400 {"error":"invalid body"}`. All exercises in the
entire workout batch are validated before any push writes, even for obsolete
updates. Validation failure writes neither workouts nor meals. Do not send a
separate derived group list: an input workout's `muscle_groups` is ignored.

Successful push responses preserve the existing input-count semantics of
`workouts` and `meals`, adding `workout_results`:

```json
{
  "workouts": 1,
  "meals": 0,
  "workout_results": [{
    "local_id": 1,
    "date": "2026-12-01",
    "duration_min": 40,
    "updated_at": "2026-12-01T10:00:00.123456Z",
    "exercises": [{
      "name": "Bench press", "muscle_group": "Грудь", "muscle_group_id": "chest",
      "equipment": "barbell", "kind": "strength",
      "sets": [{"weight_kg": 50, "reps": 10}]
    }],
    "muscle_groups": [{"id":"chest","name":"Грудь","emoji":"🏋️","sort_order":10}]
  }]
}
```

Results contain one current non-deleted workout per unique requested `local_id`,
sorted by `local_id ASC`; `deleted_at` is excluded. On an equal/obsolete update,
the response contains the persisted winning version and its exercises/groups.
An empty result list or group list is `[]`, never `null`. Group metadata is also
loaded by the existing workout data reader. The existing MCP
`get_workouts_by_date` projects this data to its original wire format: it excludes
`muscle_groups` and exercise `muscle_group_id` from both structured and text
content, and continues to omit `outputSchema`. REST responses and persisted
exercise IDs retain the new fields. Push results contain only requested workouts.
The MCP history tools read the synchronized workout log separately.

Only strictly newer `updated_at` replaces a workout and its complete group set,
in the same transaction. Accepted `exercises: []` clears groups; retries and equal
or older versions change neither exercises nor groups. Duplicate local IDs retain
their input order for version resolution. Timestamps are not replaced with server
time; the existing PostgreSQL TIMESTAMPTZ storage has microsecond precision, and
JSON uses Go's RFC3339 representation of the stored value.

All workouts in a batch commit together. Meals remain a separate subsequent
transaction: a meal failure may follow a committed workout batch. Clients must
retry with stable versions. Results reflect the workout transaction's snapshot,
not a promise that later requests cannot change those rows. Clients should apply
results only to the same authenticated owner and still-unchanged submitted local
version; input counters are not per-row acknowledgements.

The migration backfills distinct links from saved workout exercise JSONB while
blocking concurrent workout writes within its transaction. It skips malformed
legacy shapes and unknown explicit IDs (without falling back to labels), preserving
JSONB, timestamps, identities, and soft-deletion markers. The down migration drops
only the two new tables. Future exercise-catalog changes do not rebuild history;
reference names and emoji may be updated without changing historical group IDs.

### Server checks

```sh
go test ./...
go vet ./...
go build ./...
# Dedicated disposable PostgreSQL only: tests create and drop isolated schemas.
TEST_DATABASE_URL='postgres://postgres:test@127.0.0.1:55439/muscle_test?sslmode=disable' go test -race ./...
```

Without `TEST_DATABASE_URL`, database integration checks explicitly skip. With
it, checks cover migrations/backfill and rollback, runtime/SQL alias parity,
foreign keys, version conflicts, batch rollback, user isolation, soft deletion,
concurrent updates, HTTP authorization/validation, and push compatibility.
