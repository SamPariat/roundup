# Roundup — Backend Task Breakdown

> Check off tasks as you complete them. Each checkbox is one atomic unit of work.
> **Legend:** `[Go]` `[Infra]`
>
> **Language policy:** Backend is Go only. The client is one React Native + Expo app (TypeScript) for web, Android and iOS, built side by side in the separate `roundup-ui` repo. Its tasks live there.
>
> **Keep it simple:** services talk over REST (`/internal/v1/...` for service-to-service calls), each with its own Postgres database. No Kafka, gRPC or Pub/Sub. Scheduled work lives only in scheduler-service.
>
> **Later:** AI features are deferred, except receipt scanning for bills. Face recognition is still deferred.

---

## Table of contents

- [Infra & DevOps](#infra--devops)
- [API Gateway](#api-gateway--go)
- [Auth Service](#auth-service--go)
- [User Service](#user-service--go)
- [Event Service](#event-service--go)
- [Billing Service](#billing-service--go)
- [Scheduler Service](#scheduler-service--go)
- [Venue Service](#venue-service--go)
- [Notification Service](#notification-service--go)
- [Media Service](#media-service--go)
- [Realtime Service](#realtime-service--go)
- [Reservation Service](#reservation-service--go)
- [Analytics Service](#analytics-service--go)
- [Feature Flag Service](#feature-flag-service--go)
- [Admin Service](#admin-service--go)
- [Client contract](#client-contract)
- [Cross-cutting](#cross-cutting)

---

## Infra & DevOps `[Infra]`

### Local environment

- [x] Install Docker Desktop
- [x] Install Go 1.27+
- [x] Install goose (`make install`)
- [x] Install sqlc (`make install`)
- [x] Install golangci-lint

### Monorepo setup

- [x] Initialise git repository
- [x] Create root `docker-compose.yml`
- [x] Add `.gitignore`
- [x] Add `.editorconfig` for consistent formatting
- [x] Create `services/` directory for all microservices
- [x] Create `scripts/` for dev helper scripts
- [x] `make services-up` boots every service in Docker (compose `services` profile)

### Docker Compose — local services

- [x] Add PostgreSQL container (one per service, separate ports)
- [x] Remove Redis from Docker Compose and every env example (the venue cache is in-process)
- [x] Set up Docker networking so all services can communicate
- [ ] Add health checks to all containers

### CI/CD

- [x] Create GitHub Actions workflow directory `.github/workflows/`
- [x] Write `ci.yml` — runs on every PR
- [x] Add lint step (golangci-lint)
- [x] Add test step for each service
- [x] Add build step for each service (one Docker image of the root `Dockerfile`; `ci-ok` is the required check)
- [x] Write `deploy.yml` — after CI succeeds on main: goose migrations per service, then the Render deploy hook
- [x] Root `Dockerfile`: one image with the five services + supervisor (Render runs the supervisor; compose overrides the entrypoint)
- [ ] Set up environment secrets in GitHub (DB URLs, API keys)
- [ ] Write `CODEOWNERS` file

### Render + Supabase production setup

A test deploy. All five services run in one container on one Render Starter web service (Singapore, $7/mo, 512 MB, always on); only the gateway is public. The UI is a Render static site that rewrites `/api/*` to the backend, so the refresh cookie stays first-party without a custom domain. One Supabase Pro project (Singapore) holds a role and a schema per service. Paid plans throughout: Render Pro workspace, Supabase Pro. No Redis: the venue cache is in-process.

- [x] `shared/cmd/supervisor`: starts the five services, gives `PORT` to the gateway and loopback ports to the rest
- [x] `HOST` bind address in `shared/server` and the service configs; proxy trust in the gateway
- [x] `render.yaml` Blueprint (secrets as `sync: false`)
- [x] `scripts/supabase-bootstrap.sql`: roles, schemas, search_path
- [ ] Create the Supabase project (Singapore), disable the Data API, run the bootstrap SQL
- [ ] Create the Render Blueprint from the repo and enter the secrets (pooler DSNs, JWT keys, WebAuthn domain and origins, Maps key, CORS origin)
- [ ] Create the deploy hook; add `RENDER_DEPLOY_HOOK_URL` and the four `*_POSTGRES_DSN` secrets to GitHub
- [ ] Create the UI static site from `roundup-ui/render.yaml`; set the backend URL in its `/api/*` rewrite
- [ ] Move the Render workspace and the Supabase organization to Pro before the first deploy

### Observability

- [x] Graceful shutdown on SIGTERM and panic recovery on every service (`shared/server.Run`, `shared/middleware.Recover`)
- [x] Structured request/response logs with the gateway's request ID on every service

- [x] Self-hosted Prometheus + Grafana in local compose (`observability` profile, started by `make services-up`)
- [x] Self-hosted Loki + Alloy in local compose: search logs by request ID in Grafana
- [x] Set up Prometheus metrics endpoint per service
- [x] Create Grafana dashboards — Roundup services in seven rows: Service health (open: gateway requests, 5xx and p95, avg req/s, p95 and 5xx gauges per app, Go version, uptime) and collapsed Requests by app and Requests by endpoint with the same panels (rate by status class, rate per app or endpoint, 2xx/3xx/4xx/5xx area graphs, counts table with a bar per 2xx/3xx/4xx/5xx cell, latency p50/p95/p99 lines; endpoints filtered by a `$route` variable), Memory (heap, RSS, RSS vs container limit), Runtime (CPU, goroutines, GC, file descriptors, with gauges), Database pool (in-use % gauges, in use vs idle per service), Cache (hit-rate gauges); restart annotations; per-service panels link to Request logs
- [x] Container memory from the cgroup (`shared/cgroup`): `cgroup_memory_usage_bytes`, `cgroup_memory_working_set_bytes` (usage minus inactive file cache, what the OOM killer weighs) and `cgroup_memory_limit_bytes`; the limit comes from the deployment and is absent locally
- [x] DB pool metrics (pgxpool) on every DB service (`shared/postgres/metrics.go`)
- [x] Venue cache hit/miss metrics (`PrometheusCacheAdapter`)
- [ ] Configure alert — error rate > 1% for 5min → Discord
- [ ] Configure alert — service down → Discord
- [ ] Add OpenTelemetry tracing to each service, keyed on the request ID
- [x] Production logs and metrics: Render's built-in log search (14 days on Pro, with HTTP request logs) and CPU, memory, request and latency graphs; the Prometheus/Grafana/Loki stack stays local

---

## API Gateway `[Go]`

Access tokens are Ed25519 JWTs: the gateway verifies them locally with auth-service's **public** key (no per-request call to auth, no shared secret).

### Project setup

- [x] `go mod init github.com/SamPariat/roundup/services/gateway`
- [x] Add Fiber v3 dependency (`gofiber/fiber/v3`)
- [x] Create `cmd/main.go` entry point
- [x] Create `internal/config/` — env var loading with validation
- [x] Create `.env.beta.example` and `.env.prod.example` with all required vars
- [x] Add to the root `Dockerfile` and the supervisor's services list

### Routing

- [x] Proxy `/api/v1/auth`, `/users`, `/venues`, `/squads`, `/events` to their upstream service URLs (config per service)
- [x] Answer 501 for route groups whose service isn't built yet
- [ ] Proxy the billing routes once billing-service exists
- [x] Block external `POST /api/v1/users` (only auth-service creates users, directly)
- [x] Internal routes need `X-Internal-Caller`, which the gateway deletes from every client request
- [x] `/internal/v1/*` is unreachable through the gateway (it only mounts `/api/v1`)
- [x] Upstream down or slow → 502
- [x] Request ID generation (UUID v4) and forwarding as `X-Request-Id`
- [x] Forward `X-User-ID` after auth validation
- [x] Refresh token in an httpOnly `roundup_refresh` cookie for web clients, CORS from `CORS_ALLOWED_ORIGINS`

### Auth middleware

- [x] Strip any client-sent `X-User-ID` on every request
- [x] Read `Authorization: Bearer <token>`, verify with `shared/authtoken` (EdDSA only, iss/aud/exp)
- [x] Return 401 if the token is missing or invalid
- [x] Public routes: `/api/v1/auth/*` (except the signed-in routes below), `/health`
- [x] Protect `DELETE /api/v1/auth/sessions` (log out everywhere) and the passkey management routes (`/auth/passkeys`, `/auth/passkeys/add/*`)
- [x] Trust several public keys (`JWT_PUBLIC_KEYS`, picked by the token's `kid`), so the signing key can be replaced

### Rate limiting

- [x] Rate limit `/api/v1/auth/*` by IP: 20 requests per 15 minutes, in memory per gateway instance (slows mass signups and guessing)
- [x] Separate limit for refresh and logout: 300 per 15 minutes (many mobile users share one IP)
- [x] Count IPv6 clients by /64 network
- [ ] Rate limit by user ID for authenticated routes
- [x] Return `429 Too Many Requests` with `Retry-After` header

### Observability

- [x] Log every request: method, path, status, duration, requestId
- [x] Expose `/health` (liveness) and `/ready` (readiness) on every service via `shared/server`
- [x] Expose `/metrics` endpoint for Prometheus (behind `METRICS_ENABLED`)
- [x] Request count, latency histogram and upstream error count per route
- [x] Keep login tokens out of logs: no bodies that fail to parse, redaction ignores key case
- [ ] Keep push tokens out of logs: the register body, the delete path and the not-found error still show them

---

## Auth Service `[Go]`

Custom auth — passkeys (WebAuthn) + JWT. No passwords, no SMS, no Firebase Auth.

### Project setup

- [x] `go mod init github.com/SamPariat/roundup/services/auth-service` and add to `go.work`
- [x] Copy the `services/user-service` layout (`cmd/`, `internal/{domain,application,adapters,transport,config}`, `db/`)
- [x] Add `gofiber/fiber/v3`, `jackc/pgx/v5`, `golang-jwt/jwt/v5` (via `shared/authtoken`)
- [x] Create `internal/config/` — `PORT`, `POSTGRES_DSN`, `USER_SERVICE_URL`, `JWT_PRIVATE_KEY`, TTLs, `WEBAUTHN_RP_ID`, `WEBAUTHN_ORIGINS` via `shared/env`
- [x] Write `.env.beta.example` and `.env.prod.example`
- [x] Add to the root `Dockerfile` and the supervisor's services list
- [x] `make jwt-keys` — Ed25519 keypair (private → auth, public → gateway); adds a missing gateway key from the existing private key

### Passkeys & recovery

- [x] WebAuthn behind a domain port (`go-webauthn/webauthn`): user verification and discoverable credentials required
- [x] Sign up with name + unique username and a passkey; log in with the passkey alone
- [x] One-time recovery code, stored hashed; using it replaces the passkeys, the code and all sessions
- [x] Add and remove passkeys, gated by a fresh `addPasskeyToken`; the last one cannot be removed
- [x] Single-use challenges and tokens; an account row lock orders logins, recovery and deletion

### Tokens & sessions

- [x] `0002_create_sessions.sql` — `sessions` (one per login) + `refresh_tokens` (hashed, `used_at`)
- [x] Issue short-lived access JWT (5 min, `sub` = user ID), Ed25519-signed with a `kid` header
- [x] Issue refresh token (30 days) — store only its SHA-256 hash
- [x] Rotate refresh token on every refresh; a repeat within 10 seconds gets the same new token, later reuse revokes the session
- [x] Revoke session on logout
- [x] End a session 90 days after login, however often it was refreshed
- [x] Log out everywhere: revoke all of a user's sessions

### Controllers (REST)

- [x] `POST /api/v1/auth/passkeys/register/begin` and `…/register/finish` — signup (and the end of a recovery)
- [x] `POST /api/v1/auth/passkeys/login/begin` and `…/login/finish`
- [x] `POST /api/v1/auth/recovery/begin`
- [x] `POST /api/v1/auth/passkeys/add/begin` and `…/add/finish`; `GET /api/v1/auth/passkeys`, `DELETE …/passkeys/:passkeyID`
- [x] `POST /internal/v1/users/:userID/revoke` — remove everything that can log in to an account
- [x] `POST /api/v1/auth/refresh` — rotate refresh token, return a new pair
- [x] `POST /api/v1/auth/logout` — revoke session
- [x] `DELETE /api/v1/auth/sessions` — revoke all the user's sessions

### Tests

- [x] Unit test signup, login, recovery and passkey changes — replayed or expired challenges are refused
- [x] Unit test refresh rotation — a repeat within 10 seconds works, later reuse revokes the session
- [x] Repository tests against real Postgres (`postgrestest`)
- [ ] E2E sign up → log out → log in → recover (manual, through the gateway, with a virtual authenticator)

---

## User Service `[Go]`

### Project setup

- [x] `go mod init github.com/SamPariat/roundup/services/user-service` and add to `go.work`
- [x] Copy the `services/venue-service` layout
- [x] Add `gofiber/fiber/v3`, `jackc/pgx/v5`, `stretchr/testify`
- [x] Create `internal/config/` — `PORT=3002`, `POSTGRES_DSN`, `LOG_LEVEL`
- [x] Add `sqlc.yaml`
- [x] Add `postgres-user` (port 5434) to `docker-compose.yml`
- [x] Add `user-*` targets to the `Makefile`
- [x] Write `.env.beta.example` and `.env.prod.example`
- [x] Add to the root `Dockerfile` and the supervisor's services list

### Database schema (goose migrations)

- [x] `0001_create_users.sql` — id (from auth-service), username (unique, never reused), name, avatar_url, deleted_at, created_at, updated_at
- [x] `0002_create_device_tokens.sql` — id, user_id, token, platform, created_at
- [x] `0003_create_squads.sql` — id, name, avatar_url, created_by, created_at
- [x] `0004_create_squad_members.sql` — squad_id, user_id, role, joined_at
- [x] `0005_create_squad_invites.sql` — table only; the invite routes are below
- [ ] `0006_create_friend_connections.sql` — user_id_a, user_id_b, created_at (unique pair)
- [x] Indexes: unique users(username), squad_members(squad_id, user_id) and (user_id), squad_invites(squad_id)

### Domain & repositories

- [x] `domain/user.go`, `domain/device_token.go`, `domain/squad.go`, `domain/errors.go`
- [x] `domain/port.go` — `UserRepository`, `DeviceTokenRepository`, `SquadRepository`
- [x] sqlc queries in `db/queries/*.sql`
- [x] Postgres repository adapters in `internal/adapters/persistence/`

### Use cases

- [x] `UserUseCase.Create` — idempotent by the ID auth-service picks; a taken username is a 409
- [x] `UserUseCase.Get(id)` — excludes soft-deleted
- [x] `UserUseCase.UpdateProfile(id, name, avatarURL)`
- [x] `UserUseCase.Delete(id)` — revokes the logins on auth-service, then sets deleted_at
- [x] `DeviceTokenUseCase.Register(userID, token, platform)` — upsert by token
- [x] `DeviceTokenUseCase.Remove(userID, token)`
- [ ] `DeviceTokenUseCase.ListForUsers(userIDs)` — batch for notification service
- [x] `SquadUseCase` — create, get, edit, add/remove member, change role, list my squads (with member previews)
- [x] Squad permissions from a Casbin policy (`internal/policy/policy.csv`, loaded into `shared/authz`); see `services/user-service/docs/PERMISSIONS.md`
- [ ] Squad invite links: create, revoke, preview and accept (7-day expiry, token stored hashed)
- [ ] `FriendUseCase` — connect, list friends

### Controllers (REST)

- [x] `POST /api/v1/users` — create a user, safe to repeat (called by Auth Service)
- [x] `GET /internal/v1/usernames/:username` — is a username free (called by Auth Service)
- [x] `GET /api/v1/users/me` — get own profile
- [x] `PATCH /api/v1/users/me` — update name, avatar
- [x] `DELETE /api/v1/users/me` — soft delete account
- [x] `POST /api/v1/users/me/device-tokens` — register FCM token
- [x] `DELETE /api/v1/users/me/device-tokens/:token` — deregister token
- [x] `POST /api/v1/squads` — create squad
- [x] `GET /api/v1/squads` — get my squads
- [x] `GET /api/v1/squads/:id` — get squad with members, my role, `isMe` and `permissions`
- [x] `PATCH /api/v1/squads/:id` — rename or change picture (needs `squad:edit`)
- [x] `POST /api/v1/squads/:id/members` — add member by username
- [x] `PATCH /api/v1/squads/:id/members/:userId` — make admin or demote
- [x] `DELETE /api/v1/squads/:id/members/:userId` — remove member, or leave with your own ID
- [ ] `POST` / `DELETE /api/v1/squads/:id/invites` — create a link, revoke all links
- [ ] `POST /api/v1/squad-invites/preview` and `/accept` (plus the gateway route)
- [ ] `POST /internal/v1/device-tokens/batch` — device tokens for a list of users (notification service)
- [ ] `GET /api/v1/users/me/friends` — get friend list

### Tests

- [x] Unit test `Create` — duplicate calls return the same user
- [x] Test device token upsert — token moves to the new user (repository test)
- [x] Integration test repository against local Postgres
- [ ] E2E test `PATCH /api/v1/users/me` → updates name

---

## Event Service `[Go]`

See `services/event-service/ARCHITECTURE.md`. Other services are called directly; invites and guests are deferred.

### Project setup

- [x] `go mod init github.com/SamPariat/roundup/services/event-service` — venue-service layout
- [x] Hand-rolled state machine (no external lib)
- [x] Add to the root `Dockerfile` and the supervisor's services list

### Database schema (goose migrations)

- [x] `0001_create_events.sql` — status, times, winner place
- [x] `0002_create_event_rsvps.sql` — one answer per member; no row = pending
- [x] `0003_create_nominations.sql` — suggested places with a venue snapshot
- [x] `0004_create_votes.sql` — one vote per member, kept after close
- [x] Indexes for the squad list and the due sweeps

### State machine

- [x] `Status`: `DRAFT`, `VOTING`, `CONFIRMED`, `ACTIVE`, `CLOSED`; `CanMoveTo` allows only the next step
- [x] Unit test every status pair
- [x] Status checks repeated inside each guarded SQL write

### Use cases

- [x] Create, list (paged, open first), get, edit
- [x] RSVP (GOING / MAYBE / NOT_GOING)
- [x] Suggest and withdraw places (snapshot from venue-service)
- [x] Open votes; winner = most votes, tie → earliest suggestion
- [x] Start/close voting, start the night, close the night (records the visit)
- [x] Internal `confirm-due` and `close-due` sweeps for scheduler-service
- [x] Permissions from `policy.csv` (MEMBER, ADMIN, CREATOR)
- [ ] `ACTIVE` = bill open: closing the night closes the bills in billing-service (direct call)
- [ ] Invite links and guests — deferred

### Controllers (REST)

- [x] `GET/POST /api/v1/squads/:squadID/events`
- [x] `GET/PATCH /api/v1/events/:eventID`
- [x] `PUT /api/v1/events/:eventID/rsvp`
- [x] `POST /api/v1/events/:eventID/nominations`, `DELETE …/nominations/:placeID`
- [x] `PUT /api/v1/events/:eventID/vote`
- [x] `POST /api/v1/events/:eventID/voting/start`, `…/voting/close`, `…/start`, `…/close`
- [x] `POST /internal/v1/events/confirm-due`, `…/close-due`

### Tests

- [x] Domain, policy, use cases (fakes), Postgres repository, venue client, routes vs spec
- [x] Concurrent sweeps move each event exactly once

---

## Billing Service `[Go]`

The bill is why you open an event. Scan the receipt, one payer per bill, several bills per night, equal split, and the bills are netted into one debt per pair. People settle outside the app and mark the debt paid. No payments.

### Project setup

- [ ] `go mod init github.com/SamPariat/roundup/services/billing-service` — venue-service layout
- [ ] Add to the root `Dockerfile` and the supervisor's services list, `.env.*.example`, compose Postgres, `billing-*` Makefile targets

### Database schema (goose migrations)

- [ ] `0001_create_bills.sql` — id, event_id, paid_by, total_paise, receipt_ref, created_at, deleted_at
- [ ] `0002_create_bill_items.sql` — id, bill_id, name, amount_paise (from the scanned receipt, editable)
- [ ] `0003_create_bill_shares.sql` — bill_id, user_id (who splits this bill)
- [ ] `0004_create_debts.sql` — id, event_id, from_user, to_user, amount_paise, status (PENDING/SETTLED), settled_at

### Domain

- [ ] Equal split in paise; the leftover paise go to a fixed order of members so the totals always match
- [ ] Net all of a night's bills into one debt per pair of people
- [ ] Unit tests: ₹900 across 3 → ₹300 each; ₹1000 across 3 (leftover paise); two payers in one night net out

### Receipt scanning

- [ ] `ReceiptScanner` port — photo → line items + total
- [ ] OCR adapter (provider still to be chosen)
- [ ] User confirms or edits items before the bill is saved

### Use cases

- [ ] `BillUseCase` — add, edit and remove a bill while the event is `ACTIVE`, choose who shares it
- [ ] Close the event's bills → generate the netted debts (idempotent)
- [ ] `DebtUseCase` — my debts across events, mark as paid (only the person owed can confirm), totals owed / owing

### Controllers (REST)

- [ ] `GET/POST /api/v1/events/:eventID/bills`
- [ ] `GET/PATCH/DELETE /api/v1/bills/:billID`
- [ ] `POST /api/v1/events/:eventID/bills/scan` — receipt photo → proposed items
- [ ] `GET /api/v1/events/:eventID/debts`
- [ ] `GET /api/v1/debts/me`
- [ ] `POST /api/v1/debts/:debtID/mark-paid`
- [ ] `POST /internal/v1/events/:eventID/bills/close` — called by event-service when the night closes
- [ ] Add every route to `shared/api/openapi.yaml`

### Tests

- [ ] Use cases with fakes, Postgres repository, routes vs spec
- [ ] Integration test full bill lifecycle

---

## Scheduler Service `[Go]`

No database and no domain logic. It calls each service's idempotent `/internal/v1` endpoint on a schedule.

- [ ] `go mod init github.com/SamPariat/roundup/services/scheduler-service`
- [ ] Job: event `confirm-due` (voting deadline passed)
- [ ] Job: event `close-due` (night over)
- [ ] Config: target URLs and interval per job via `shared/env`
- [ ] Log each run with its outcome; one failed job never stops the others
- [ ] Add to the root `Dockerfile` and the supervisor's services list
- [ ] Prod: trigger the jobs from a Render cron job or an in-process ticker

---

## Venue Service `[Go]`

### Project setup

- [x] `go mod init github.com/SamPariat/roundup/services/venue-service`
- [x] Add `gofiber/fiber/v3`
- [x] Places API (New) over plain HTTP (no Google client library)
- [x] Add to the root `Dockerfile` and the supervisor's services list

### Google Places integration

- [x] `internal/adapters/places/google_places_adapter.go` — implements `domain.PlaceProvider` with Places API (New)
- [x] Search (lat, lng, radius, query, type) → `[]Venue`, as Text Search (New) inside the square around the radius
- [x] Place details → `VenueDetail` (phone, website, hours, reviews, summary)
- [x] Photos as direct, keyless Google image URLs in each response (`skipHttpRedirect`), looked up per response since they expire, with author credits
- [x] Map Google responses to domain `Venue`, including `ratingCount` from `userRatingCount`
- [x] Field masks on search and details to fetch only needed fields (cost control)
- [x] Paging with Google's `nextPageToken` as the cursor (20 per page, 60 per search)
- [ ] Structured opening hours / open-status labels / distance: kept in the same stash

### In-memory cache layer

- [x] In-memory venue cache (Redis removed): `internal/adapters/cache/memory_cache_adapter.go` — `MemoryCacheAdapter` implements `domain.VenueCache`, 10 min TTL per entry (expired entries are deleted when read), bounded entry count that evicts the soonest-to-expire entry when full, values stored as JSON so callers get independent copies; per instance, so it empties on scale-to-zero
- [x] Search key `venue:search:v1:{lat}:{lng}:{radius}:{query}:{type}:{pageToken}` and detail key `venue:detail:v1:{placeID}`, both 10 min TTL
- [x] On a cache miss, fetch from Google, then cache

### Database schema

- [x] `0001_create_saved_venues.sql` — id, squad_id, user_id, place_id, name, saved_at
- [x] `0002_create_venue_visits.sql` — id, squad_id, event_id, place_id, name, visited_at, avg_spend_in_paise
- [x] Both tables keep a venue snapshot (address, rating, rating_count, price_level, photo and its author), so lists render without a Google call

### Use cases

- [x] `VenueUseCase.Search` and `GetDetail` — cache-first
- [x] `FavoriteUseCase.Add` — stores a venue snapshot from the cached details; the client sends only `placeID`
- [x] `FavoriteUseCase.List` — one entry per venue with `savedBy` names and `savedByMe`; Postgres groups and skips former members
- [x] `FavoriteUseCase.SavedIn` — which of my squads saved this venue (one user-service call, one query)
- [x] `HistoryUseCase.Record` and `List` — per venue, most recently visited first, with average known spend
- [x] Squad membership checked through user-service (`SquadDirectory.Members`) before every squad operation
- [ ] Fill a visit's spend from the night's bills once billing-service exists

### Controllers (REST)

- [x] `GET /api/v1/venues?lat=&lng=&radius=&query=&type=` — nearby search
- [x] `GET /api/v1/venues/:placeID` — place details plus `savedIn`
- [x] `POST /internal/v1/venues/photo-urls` — fresh URLs for stored photo refs (event-service)
- [x] `GET` / `POST /api/v1/squads/:squadID/favorites`, `DELETE /api/v1/squads/:squadID/favorites/:placeID`
- [x] `GET` / `POST /api/v1/squads/:squadID/history`

### Recording visits automatically

- [x] Record a visit when an event closes (event-service calls it directly)

### Tests

- [x] Unit test cache hit — Places API not called
- [x] Unit test cache miss — Places API called, result cached
- [x] Repository tests against Postgres (snapshots, grouping, former members, average spend)
- [x] User-service client tests (membership, squads, timeouts, path escaping)
- [ ] Integration test search with the real Places API (dev key)

---

## Notification Service `[Go]`

Other services call `POST /internal/v1/notifications` directly when something happens.

### Project setup

- [ ] `go mod init github.com/SamPariat/roundup/services/notification-service` — venue-service layout
- [ ] Add Firebase Admin SDK for Go (FCM only)
- [ ] Add to the root `Dockerfile` and the supervisor's services list

### FCM integration

- [ ] `Send(token, title, body, data)` and `SendMulticast(tokens, …)`
- [ ] Unregistered token → ask user-service to remove it
- [ ] Log every send (success + failure)

### WhatsApp Business API

Accounts have no phone number, so this first needs an opt-in one.

- [ ] `SendTemplate(phone, templateName, params)`
- [ ] Templates: `debt_reminder`, `outing_invite`, `debt_settled`

### Triggers (direct calls)

- [ ] Event-service: RSVP changed → organiser; voting opened / venue confirmed → squad
- [ ] Billing-service: debts ready → everyone in the night; debt created → debtor; debt marked paid → the other person
- [ ] Scheduler-service: debt reminders

### Routing & log

- [ ] `NotificationRouter` — FCM vs WhatsApp by notification type and user preference
- [ ] Quiet hours check before sending
- [ ] `0001_create_notification_log.sql` — id, user_id, channel, type, status, sent_at

### Tests

- [ ] Unit test `NotificationRouter` — correct channel selection
- [ ] Unit test quiet hours enforcement

---

## Media Service `[Go]`

Face tagging is deferred with the other AI features.

### Project setup

- [ ] `go mod init github.com/SamPariat/roundup/services/media-service` — venue-service layout
- [ ] Add `cloudinary/cloudinary-go`
- [ ] Add to the root `Dockerfile` and the supervisor's services list

### Database schema

- [ ] `0001_create_photos.sql` — id, event_id, uploaded_by, cloudinary_id, width, height, created_at
- [ ] `0002_create_download_tokens.sql` — token, user_id, event_id, expires_at, used_at

### Cloudinary & upload

- [ ] Signed upload params per event and user
- [ ] `POST /api/v1/webhooks/cloudinary` — verify signature, insert photo row, return 200
- [ ] Delete asset when a photo is removed

### QR & download

- [ ] Signed download token (7-day TTL), stored in `download_tokens`
- [ ] QR PNG for the token (`skip2/go-qrcode`)
- [ ] `GET /api/v1/media/download/:token` — stream a ZIP of the event's photos, never buffered to disk

### Controllers (REST)

- [ ] `GET /api/v1/media/upload-params?eventId=`
- [ ] `GET /api/v1/media/qr/:eventId`
- [ ] `GET /api/v1/events/:id/photos`

### Tests

- [ ] Unit test ZIP streaming — no disk buffering
- [ ] Unit test download token signing + expiry
- [ ] Integration test Cloudinary webhook parsing

---

## Realtime Service `[Go]`

Other services POST to `/internal/v1/realtime/publish` and realtime fans the update out to connected clients.

### Project setup

- [ ] `go mod init github.com/SamPariat/roundup/services/realtime-service` — venue-service layout
- [ ] Add a WebSocket library
- [ ] Add to the root `Dockerfile` and the supervisor's services list

### Connection management

- [ ] `Hub` — connections per user, guarded by `sync.RWMutex`
- [ ] `Register`, `Unregister`, `BroadcastToEvent`, `SendToUser`
- [ ] `GET /ws` — upgrade, authenticate with the access token via `shared/authtoken`
- [ ] Ping/pong; drop dead connections; drain on shutdown

### Messages

- [ ] `WsMessage` — `{ type, payload, eventId, timestamp }`
- [ ] Types: `RSVP_UPDATE`, `VOTE_UPDATE`, `VENUE_CONFIRMED`, `BILL_UPDATED`, `DEBT_SETTLED`
- [ ] Decide how fan-out works if the backend ever runs more than one instance

### Tests

- [ ] Unit test Hub concurrent register/unregister
- [ ] Unit test broadcast to event — only connected users receive

---

## Reservation Service `[Go]`

- [ ] Research Dineout / EazyDiner partner API access — submit request
- [ ] `go mod init github.com/SamPariat/roundup/services/reservation-service` — venue-service layout, root `Dockerfile` and supervisor entry
- [ ] `0001_create_reservations.sql` — id, event_id, venue_place_id, provider, reservation_ref, status, party_size, reservation_time, created_at
- [ ] State machine: `PENDING`, `CONFIRMED`, `CANCELLED`, `NO_SHOW` (unit test every transition)
- [ ] Partner client — availability, book, cancel (API key + HMAC)
- [ ] `POST /api/v1/webhooks/dineout` — verify signature, update status
- [ ] REST: availability, book, cancel, get for event

---

## Analytics Service `[Go]`

Reads from the other services' internal endpoints. No event stream.

- [ ] `go mod init github.com/SamPariat/roundup/services/analytics-service` — venue-service layout, root `Dockerfile` and supervisor entry
- [ ] Squad stats — outings, total spend, average per outing, most visited venues
- [ ] User stats across squads
- [ ] Yearly wrapped
- [ ] Nightly refresh via a scheduler-service job (not `pg_cron`)
- [ ] REST: `GET /api/v1/analytics/squads/:id/stats`, `…/wrapped?year=`, `GET /api/v1/analytics/users/me/stats`

---

## Feature Flag Service `[Go]`

- [ ] `go mod init github.com/SamPariat/roundup/services/feature-flag-service` — venue-service layout, root `Dockerfile` and supervisor entry
- [ ] `0001_create_feature_flags.sql` — key, enabled, rollout (0-100), updated_at
- [ ] `0002_create_user_overrides.sql` — flag_key, user_id, enabled
- [ ] `IsEnabled(key, userId)` — override, then global, then deterministic rollout bucket
- [ ] `POST /internal/v1/flags/evaluate` — several keys for one user
- [ ] Admin REST: list, create, update, delete flags; set/remove overrides
- [ ] Unit test: same user always lands in the same bucket; override beats global

---

## Admin Service `[Go]`

- [ ] `go mod init github.com/SamPariat/roundup/services/admin-service` — venue-service layout, root `Dockerfile` and supervisor entry
- [ ] Admin login — email + password (bcrypt), separate short-lived admin JWT
- [ ] Roles: `SUPER_ADMIN`, `OPS`, `SUPPORT`
- [ ] Users: search, detail, ban/unban, squads, open debts
- [ ] Flags: manage through feature-flag-service
- [ ] Abuse: unusually large debts, flag user for review
- [ ] Audit log for every admin action
- [ ] Unit test role-based access — OPS cannot reach SUPER_ADMIN routes

---

## Client contract

The client (`roundup-ui`) generates its typed API client from `shared/api/openapi.yaml`. Web and native are built side by side there, so the spec must ship with each backend change.

- [x] Every public route in `shared/api/openapi.yaml`, served by Swagger UI at the gateway
- [x] `TestRoutesAreDocumented` in auth, user, event and venue services (CI fails until the spec matches)
- [ ] Same test in every new service
- [ ] Land the billing spec before the handlers so the bill screens can start early
- [ ] Passkey signup, login, recovery and passkey settings in `roundup-ui` (needed before this backend is deployed)
- [ ] Add squad members by username, invite links and the `/join` screen in `roundup-ui`
- [ ] Serve `apple-app-site-association` and `assetlinks.json` from the web app's domain

---

## Cross-cutting

### Security

- [ ] HTTPS only (Render terminates TLS); only the gateway listens publicly, the rest bind loopback
- [ ] Add Content Security Policy headers
- [x] CORS — gateway `CORS_ALLOWED_ORIGINS`; set the real web origin in prod, and the admin domain once it exists
- [ ] Penetration test auth flow (JWT forgery, challenge replay, recovery code guessing)
- [ ] Scan Docker images for vulnerabilities (Trivy in CI)

### Data & compliance

- [ ] GDPR data export — all user data as JSON
- [ ] Account deletion — purge from every service
- [ ] Data retention policy — delete inactive data after 2 years
- [ ] Encrypt PII at rest (names)

### Performance

- [x] Load test the gateway locally — 150 users, ~140 req/s, no errors; findings and scaling order in [CAPACITY.md](CAPACITY.md)
- [ ] Stepped load test against deployed beta (200 → 500 → 1,000 users) to find the real ceiling
- [ ] Cache squad membership briefly in event-service and venue-service (about halves user-service traffic; keep the TTL short, a removed member keeps access until it expires)
- [ ] Fetch an event list in one query instead of four (event-service has the highest CPU and queries per request)
- [ ] `EXPLAIN ANALYZE` on list queries and N+1 suspects
- [ ] Check Supabase pooler connection limits; `pool_max_conns=4` per service in the DSN

### Documentation

- [x] `ARCHITECTURE.md` for auth, user, venue and event services
- [ ] `ARCHITECTURE.md` for each new service
- [ ] `RUNBOOK.md` — deploy, roll back, run a migration, rerun a scheduler job
- [ ] `CONTRIBUTING.md` — branching, PR, code review process

---

_Backend: 14 Go services (gateway, auth, user, event, billing, scheduler, venue, notification, media, realtime, reservation, analytics, flags, admin) · Client: React Native + Expo in `roundup-ui` (web, Android, iOS side by side)_
