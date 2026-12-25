# user-service: Hexagonal Architecture LLD

## Context
The user-service owns user profiles and the FCM device tokens used for push notifications. Login lives in auth-service, which uses passkeys. At signup it picks the user ID and calls `POST /api/v1/users`, so both services share it. Users are found by a unique username. The service follows the same hexagonal layout as venue-service — the domain sits at the centre, port interfaces are declared in the domain package, and Postgres and HTTP are pushed out to adapter packages.

---

## Layer Diagram

```
┌──────────────────────────────────────────────────────────────────┐
│  cmd/main.go — wiring only, no logic                             │
│  constructs adapters → injects into use-cases → into handlers    │
└──────────┬───────────────────────────────────┬───────────────────┘
           │                                   │
           ▼                                   ▼
┌──────────────────────┐           ┌───────────────────────────┐
│  DRIVING ADAPTERS    │           │  DRIVEN ADAPTERS          │
│  transport/http/     │           │  adapters/persistence/    │
│    UserHandler       │           │    PostgresUserRepository │ ◄─ implements UserRepository
│    DeviceTokenHandler│           │                           │    and DeviceTokenRepository
│    router.go (Fiber) │           │  adapters/auth/           │
│                      │           │    AuthServiceClient      │ ◄─ implements CredentialRevoker
└──────────┬───────────┘           └───────────────────────────┘
           │                                   ▲
           │ calls                             │ implements
           ▼                                   │
┌──────────────────────────────────────────────┘
│  APPLICATION LAYER  internal/application/
│  UserUseCase        — depends on UserRepository + DeviceTokenRepository
│                       + CredentialRevoker (ports)
│  DeviceTokenUseCase — depends on DeviceTokenRepository (port)
└──────────────────────────┬───────────────────
                           │ imports
                           ▼
┌──────────────────────────────────────────────────────────────────┐
│  DOMAIN  internal/domain/   — imports only the standard library  │
│  Structs: User, DeviceToken, Platform, *Command types            │
│  Ports (interfaces owned here, not in adapters):                 │
│    UserRepository        — Create, GetByID, GetByUsername,       │
│                            UsernameTaken, Exists,                │
│                            UpdateProfile, SoftDelete             │
│    DeviceTokenRepository — Upsert, Delete, DeleteAllForUser      │
│    CredentialRevoker     — Revoke                                │
│  Errors: sentinel vars, wrapped with shared/domainerr            │
└──────────────────────────────────────────────────────────────────┘
All dependency arrows point inward. Domain has no outward arrows.
```

---

## Directory Tree

```
services/user-service/
├── cmd/
│   └── main.go                          # wiring only
│
├── internal/
│   ├── domain/
│   │   ├── user.go                      # User, Create/UpdateProfileCommand
│   │   ├── device_token.go              # DeviceToken, Platform, Register/RemoveDeviceTokenCommand
│   │   ├── errors.go                    # sentinel errors (context added with shared/domainerr)
│   │   └── port.go                      # repository, authorizer and revoker interfaces
│   │
│   ├── application/
│   │   ├── user_usecase.go              # Create (idempotent by ID), UsernameAvailable, Get, UpdateProfile, Delete
│   │   └── device_token_usecase.go      # Register (upsert), Remove
│   │
│   ├── adapters/
│   │   ├── auth/
│   │   │   └── auth_service_client.go       # revokes a deleted account's logins
│   │   └── persistence/
│   │       ├── postgres_user_repository.go  # implements both domain repositories
│   │       └── db/                      # sqlc-generated (db.go, models.go, *.sql.go)
│   │
│   ├── transport/
│   │   └── http/
│   │       ├── router.go                # route registration under /api/v1
│   │       ├── user_handler.go          # POST /users, GET /usernames/:username, GET/PATCH/DELETE /users/me
│   │       ├── device_token_handler.go  # POST/DELETE /users/me/device-tokens
│   │       └── dtos/
│   │           ├── user_dtos.go
│   │           ├── device_token_dtos.go
│   │           └── mappers.go           # domain → response DTOs
│   │
│   └── config/
│       └── config.go                    # env-var loading (APP_ENV, PORT, POSTGRES_DSN, AUTH_SERVICE_URL, LOG_LEVEL)
│
├── db/
│   ├── migrations/
│   │   ├── 0001_create_users.sql
│   │   ├── 0002_create_device_tokens.sql
│   │   ├── 0003_create_squads.sql
│   │   ├── 0004_create_squad_members.sql
│   │   └── 0005_create_squad_invites.sql
│   └── queries/
│       ├── users.sql
│       ├── device_tokens.sql
│       └── squads.sql
│
├── sqlc.yaml
├── go.mod
├── go.sum
├── .env.beta.example                # template for .env.beta (local + beta)
└── .env.prod.example                # template for .env.prod
```

---

## Port Interfaces (`internal/domain/port.go`)

```go
package domain

import "context"

// UserRepository — all lookups ignore soft-deleted users
type UserRepository interface {
    Create(ctx context.Context, cmd CreateUserCommand) (*User, bool, error)  // idempotent by ID; ErrUsernameTaken
    GetByID(ctx context.Context, id string) (*User, error)                   // ErrUserNotFound
    GetByUsername(ctx context.Context, username string) (*User, error)       // ErrUserNotFound
    UsernameTaken(ctx context.Context, username string) (bool, error)        // deleted users count
    Exists(ctx context.Context, id string) (bool, error)                     // deleted users count
    UpdateProfile(ctx context.Context, cmd UpdateProfileCommand) (*User, error)
    SoftDelete(ctx context.Context, id string) error
}

// DeviceTokenRepository — a token identifies a device, so it is unique across users
type DeviceTokenRepository interface {
    Upsert(ctx context.Context, cmd RegisterDeviceTokenCommand) (*DeviceToken, error)
    Delete(ctx context.Context, cmd RemoveDeviceTokenCommand) error          // ErrDeviceTokenNotFound
    DeleteAllForUser(ctx context.Context, userID string) error
}

// CredentialRevoker removes everything that can log in to an account
type CredentialRevoker interface {
    Revoke(ctx context.Context, userID string) error                         // ErrAuthServiceUnavailable
}
```

---

## Domain Models

### `internal/domain/user.go`

| Field | Type | Notes |
|---|---|---|
| `ID` | `string` | UUID, shared with auth-service |
| `Username` | `string` | Unique, lowercase: 3-20 of `a-z 0-9 _` (`shared/profile`) |
| `Name` | `string` | 1-50 characters |
| `AvatarURL` | `string` | Empty until an avatar is uploaded |
| `CreatedAt`, `UpdatedAt` | `time.Time` | UTC |

`UpdateProfileCommand` uses `*string` fields: `nil` means "leave unchanged".

### `internal/domain/device_token.go`

| Field | Type | Notes |
|---|---|---|
| `ID` | `int64` | Database primary key |
| `UserID` | `string` | User currently logged in on the device |
| `Token` | `string` | FCM registration token |
| `Platform` | `Platform` | `PlatformIOS` or `PlatformAndroid` |
| `CreatedAt` | `time.Time` | UTC |

---

## Adapter Responsibilities

| Adapter | File | Implements |
|---|---|---|
| `PostgresUserRepository` | `adapters/persistence/postgres_user_repository.go` | `domain.UserRepository`, `domain.DeviceTokenRepository` |
| `PostgresSquadRepository` | `adapters/persistence/postgres_squad_repository.go` | `domain.SquadRepository` |
| `AuthServiceClient` | `adapters/auth/auth_service_client.go` | `domain.CredentialRevoker` |
| `authz.Enforcer[Role, Action]` | `shared/authz`, built in `cmd/main.go` over `internal/policy/policy.csv` | `domain.Authorizer` |

Domain IDs are plain strings. The adapter parses them into `uuid.UUID` for sqlc and maps sqlc rows (with nullable `*string` columns) back into domain structs, so sqlc and pgx types never reach the application layer.

---

## main.go Wiring (outline)

```go
// 1. Load config
cfg := config.Load()

// 2. Infrastructure clients
pool, err := postgres.Connect(ctx, cfg.PostgresDSN) // shared/postgres — pings at startup

// 3. Driven adapters
userRepo  := persistence.NewPostgresUserRepository(pool) // UserRepository + DeviceTokenRepository
squadRepo := persistence.NewPostgresSquadRepository(pool)
revoker   := auth.NewAuthServiceClient(cfg.AuthServiceURL)

// 4. Use-cases (depend on ports, not concrete adapters)
userUC        := application.NewUserUseCase(userRepo, userRepo, revoker)
deviceTokenUC := application.NewDeviceTokenUseCase(userRepo)
authorizer, _ := authz.New[domain.Role, domain.Action](policy.CSV) // shared/authz; see docs/PERMISSIONS.md
squadUC       := application.NewSquadUseCase(squadRepo, userRepo, authorizer)

// 5. Driving adapters
app := fiber.New()
app.Use(middleware.RequestID(), middleware.Logging(log))
transporthttp.RegisterRoutes(app, &transporthttp.Handlers{...})

// 6. Run
app.Listen(":" + cfg.Port) // 3002
```

---

## HTTP Routes

The full request/response contract is in [`shared/api/openapi.yaml`](../../shared/api/openapi.yaml) (Swagger UI at `localhost:8080/docs`); this table is an overview.

Public routes are under `/api/v1`. Routes under `/users/me` require the `X-User-ID` header (set by the gateway after token validation) and are wrapped in `middleware.UserID()`.

| Method | Path | Handler | Use-case | Success |
|---|---|---|---|---|
| POST | /api/v1/users | UserHandler.Create | UserUseCase.Create | 201 new / 200 existing |
| GET | /internal/v1/usernames/:username | UserHandler.UsernameAvailability | UserUseCase.UsernameAvailable | 200 |
| GET | /api/v1/users/me | UserHandler.GetMe | UserUseCase.Get | 200 |
| PATCH | /api/v1/users/me | UserHandler.UpdateMe | UserUseCase.UpdateProfile | 200 |
| DELETE | /api/v1/users/me | UserHandler.DeleteMe | UserUseCase.Delete | 204 |
| POST | /api/v1/users/me/device-tokens | DeviceTokenHandler.Register | DeviceTokenUseCase.Register | 201 |
| DELETE | /api/v1/users/me/device-tokens/:token | DeviceTokenHandler.Remove | DeviceTokenUseCase.Remove | 204 |
| POST | /api/v1/squads | SquadHandler.Create | SquadUseCase.Create | 201 |
| GET | /api/v1/squads | SquadHandler.List | SquadUseCase.List | 200 |
| GET | /api/v1/squads/:squadID | SquadHandler.Get | SquadUseCase.Get | 200 |
| PATCH | /api/v1/squads/:squadID | SquadHandler.Update | SquadUseCase.Update | 200 |
| POST | /api/v1/squads/:squadID/members | SquadHandler.AddMember | SquadUseCase.AddMember | 201 |
| PATCH | /api/v1/squads/:squadID/members/:userID | SquadHandler.ChangeRole | SquadUseCase.ChangeRole | 204 |
| DELETE | /api/v1/squads/:squadID/members/:userID | SquadHandler.RemoveMember | SquadUseCase.RemoveMember | 204 |

`POST /api/v1/users` and `GET /internal/v1/usernames/:username` are called only by auth-service. Both are behind `middleware.InternalCaller()`, which answers 404 without the `X-Internal-Caller` header (the gateway strips it from client requests).

- **Create** takes `{id, username, name}`. Retrying with an ID that exists returns the stored user with 200 and changes nothing, so a deleted user stays deleted. A username another ID has, deleted users included, is 409. The database constraints decide, so racing requests cannot both win.
- **Username availability** answers `{available}`; a deleted user's username is never available.

### Deleting an account

`UserUseCase.Delete` first revokes every login on auth-service (`POST /internal/v1/users/:userID/revoke`), then soft-deletes the user, then removes device tokens. If revoking fails nothing is deleted and the answer is 503. Every step is safe to repeat, so a delete that failed part way is finished by retrying it; an ID that never existed is 404 and auth-service is not called.

### Squads

A squad is a group of friends, with WhatsApp-group rules:

- **Roles:** `ADMIN` and `MEMBER`; a squad can have several admins. The creator is the first admin.
- **Adding:** any member can add a Roundup user by exact username. A squad holds at most `domain.MaxSquadMembers` (50).
- **Permissions:** which role may add, remove, leave, change roles or edit is set in the Casbin policy (`internal/policy/policy.csv`), not in code. Today, admins may do everything, and members may add people and leave. See [docs/PERMISSIONS.md](docs/PERMISSIONS.md) for how to read and change it. A denied action returns `ErrForbidden` (403).
- **Last admin:** demoting the only admin is refused (`ErrLastAdmin`).
- **Unknown usernames:** adding a username that no active user has returns 404. There are no pending invites.
- **Leaving:** anyone can leave, by removing their own user ID. If the last admin leaves, the member who joined earliest becomes admin. If the last member leaves, the squad is deleted.
- **Privacy:** every squad route answers 404 to non-members, so a squad you are not in looks the same as one that does not exist.

What clients get, so they never re-derive these rules:

- **Squad list:** paged (`limit` default 25, max 100; `cursor`; `nextCursor`), newest first, with keyset `(created_at, id)`. Each entry has the caller's `role`, `memberCount` and `memberPreview` (the first `domain.MemberPreviewSize` = 4 members). Previews for every listed squad come from one `ROW_NUMBER() OVER (PARTITION BY squad_id)` query, so listing n squads costs two queries, not n+1.
- **Squad detail:** `myRole`, `memberCount`, `createdByName` (null if the creator left), `members[].isMe`, and `permissions`. `domain.PermissionsFor` builds `permissions` by asking the same `Authorizer` the use case enforces with, so a button the app shows never meets a 403.

The member cap, admin succession and deleting an empty squad are enforced in `PostgresSquadRepository`, inside a transaction that first locks the squad row (`SELECT … FOR UPDATE`). That way concurrent joins or leaves on one squad are applied one at a time and can't overshoot the cap or leave it without an admin.

venue-service calls `GET /api/v1/squads/:squadID` directly, as the caller, to check membership before touching a squad's favorites or history.

---

## Error Mapping (transport/http layer only)

| Domain sentinel | HTTP status |
|---|---|
| `ErrInvalidUsername`, `ErrInvalidName`, `ErrInvalidUserID`, `ErrInvalidToken`, `ErrInvalidPlatform` | 400 |
| missing / invalid `X-User-ID` header (middleware) | 401 |
| `ErrUserNotFound`, `ErrDeviceTokenNotFound` | 404 |
| `ErrUsernameTaken` | 409 |
| `ErrAuthServiceUnavailable` | 503 |
| anything else | 500 |

---

## Database Schema

The migrations in [`db/migrations/`](db/migrations/) are the full schema (`squads`, `squad_members` and `squad_invites` included). The user tables:

```sql
-- users
CREATE TABLE users (
    id         UUID        PRIMARY KEY, -- chosen by auth-service
    username   TEXT        NOT NULL UNIQUE, -- deleted users included, so never reused
    name       TEXT        NOT NULL,
    avatar_url TEXT,
    deleted_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- device_tokens
CREATE TABLE device_tokens (
    id         BIGSERIAL   PRIMARY KEY,
    user_id    UUID        NOT NULL REFERENCES users (id),
    token      TEXT        NOT NULL UNIQUE,
    platform   TEXT        NOT NULL CHECK (platform IN ('iOS', 'Android')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
```

---

## Error Propagation Chain

Library errors are translated into domain sentinels at the adapter boundary. The use-case layer never sees `pgx` types.

| Adapter | Library error | Mapped domain sentinel |
|---|---|---|
| `PostgresUserRepository` | `pgx.ErrNoRows` (`postgres.IsNoRows`) | `domain.ErrUserNotFound` |
| `PostgresUserRepository` | no row from `INSERT ... ON CONFLICT DO NOTHING` and no user with that ID | `domain.ErrUsernameTaken` |
| `PostgresUserRepository` | 0 rows affected on soft delete | `domain.ErrUserNotFound` |
| `PostgresUserRepository` | 0 rows affected on token delete | `domain.ErrDeviceTokenNotFound` |
| `PostgresUserRepository` | ID that is not a valid UUID | `domain.ErrUserNotFound` (`ErrInvalidUserID` on create) |
| `AuthServiceClient` | unreachable, timeout or not 204 | `domain.ErrAuthServiceUnavailable` |

---

## Middleware Chain

```
request ──► RequestID ──► Logging ──► [UserID on /users/me/* and /squads/*, InternalCaller on internal routes] ──► route handler ──► response
```

| Middleware | Source | Responsibility |
|---|---|---|
| `RequestID` | `shared/middleware` | Reads or generates `X-Request-Id`, stores it in locals, echoes it on the response |
| `Logging` | `shared/middleware` | Logs method, path, status, latency, and request ID |
| `InternalCaller` | `shared/middleware` | Answers 404 unless `X-Internal-Caller` is set |
| `UserID` | `shared/middleware` | Requires a UUID in `X-User-ID`, returns 401 otherwise, stores it for `middleware.UserIDFrom(c)` |

---

## Testing Strategy

| Layer | Test type | Technique | External deps |
|---|---|---|---|
| `domain/` | Unit | Pure structs and validation helpers | None |
| `application/` | Unit | Hand-rolled fakes implementing the ports | None |
| `adapters/persistence/` | Integration | Real Postgres with migrations applied; skipped without `TEST_POSTGRES_DSN` | Postgres |
| `adapters/auth/` | Unit | `httptest` server | None |
| `transport/http/` | Unit | `fiber.Test()` with use-cases backed by fakes | None |

Unit tests live alongside source (`user_usecase_test.go` next to `user_usecase.go`). Run with `make user-test`.

---

## Key Design Rules

1. **Interfaces live in `domain/port.go`**, not in adapter packages — the consumer (use-case) owns the contract
2. **DTOs live in `transport/http/dtos/`** — domain structs never carry `json:` tags or HTTP concerns
3. **Status-code mapping lives in the handlers** — domain never knows about HTTP status codes
4. **sqlc types never cross into application/domain** — the repository adapter maps them at the boundary
5. **Identity comes from the gateway** — handlers read the caller via `middleware.UserIDFrom(c)`, never from the request body
