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

## Design notes

* **Google account linking**: `POST /v1/auth/google/link` requires the current NutriGrid Bearer token and `{ "id_token": "<Google ID token>" }`. The API verifies the token signature, issuer, expiry and audience (`GOOGLE_OAUTH_CLIENT_ID`), then stores its stable `sub` against the authenticated user. It never selects a user by email or request-body ID. Identical repeated links return `200 { "linked": true }`; a conflicting account link returns `409`.
* **Sync** uses `(user_id, local_id)` composite keys and soft deletes via `deleted_at`; recipe items are replaced wholesale on push.
* **Daily logs** use the same per-user upsert convention. `/v1/log/push` stores workouts and meals; the app must use its bearer token when syncing or reading profile data.
* **MCP** uses the official `github.com/modelcontextprotocol/go-sdk` v1.8.0 and MCP protocol 2025-11-25 Streamable HTTP at `/mcp`. OAuth uses Authorization Code + PKCE (S256), RFC 9728 resource metadata, RFC 8414 authorization metadata, RFC 7591 Dynamic Client Registration, and resource-bound access tokens. Google is only the login provider: users must first link that Google `sub` to an existing NutriGrid account; Google ID/access tokens are never accepted as MCP bearer tokens. OAuth authorization requires user consent. Tools are read-only and separately scoped: `weight:read`, `workouts:read`, `nutrition:read`; `offline_access` enables rotated refresh tokens. All tool data is selected by the authenticated user ID from the OAuth token, never a tool argument. MCP remains disabled until the documented environment is configured and migrations are applied.
* **AI service endpoints are not exposed**. Meal analysis, photo recognition, workout assessment, and weekly-plan generation are handled outside this server.
* The `keep-alive` GitHub Actions workflow pings `/healthz` using the `SERVER_URL` repository secret.
