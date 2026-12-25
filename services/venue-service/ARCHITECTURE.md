# venue-service: Hexagonal Architecture LLD

## Context
The venue-service wraps Google Places API (New) but must allow swapping the provider in the future (Foursquare, HERE, etc.) with zero changes to business logic. Hexagonal architecture (ports & adapters) achieves this by keeping the domain at the centre, defining provider contracts as interfaces inside the domain package, and pushing all external concerns (HTTP, the cache, Postgres, Google Places) out to adapter packages.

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
│  transport/http/     │           │  adapters/places/         │
│    VenueHandler      │           │    GooglePlacesAdapter    │ ◄─ implements PlaceProvider
│    FavoriteHandler   │           │  adapters/cache/          │
│    HistoryHandler    │           │    MemoryCacheAdapter     │ ◄─ implements VenueCache
│    router.go (Fiber) │           │  adapters/persistence/    │
│                      │           │    PostgresVenueRepository│ ◄─ implements VenueRepository
└──────────┬───────────┘           └───────────────────────────┘
           │ calls                             ▲
           ▼                                   │ implements
┌──────────────────────────────────────────────┘
│  APPLICATION LAYER  internal/application/
│  VenueUseCase     — depends on PlaceProvider + VenueCache (ports)
│  FavoriteUseCase  — depends on VenueRepository + SquadDirectory (ports), VenueLookup
│  HistoryUseCase   — depends on VenueRepository + SquadDirectory (ports), VenueLookup
└──────────────────────────┬───────────────────
                           │ imports
                           ▼
┌──────────────────────────────────────────────────────────────────┐
│  DOMAIN  internal/domain/   — imports only the standard library  │
│  Structs: Venue, VenueDetail, VenueSnapshot, FavoriteGroup,      │
│           SquadFavorite, SquadSaved, VisitSummary,               │
│           SearchParams, *Command types                           │
│  Ports (interfaces owned here, not in adapters):                 │
│    PlaceProvider   — SearchNearby, GetDetail                     │
│    VenueCache      — GetNearby/Set, GetDetail/Set, Invalidate    │
│    VenueRepository — AddFavorite, RemoveFavorite,                │
│                      ListSquadFavorites,                         │
│                      SavedInSquads, RecordVisit, GetVisitHistory │
│    SquadDirectory  — Members, Squads                             │
│  Errors: sentinel vars, wrapped with shared/domainerr            │
└──────────────────────────────────────────────────────────────────┘
All dependency arrows point inward. Domain has no outward arrows.
```

---

## Directory Tree

```
services/venue-service/
├── cmd/
│   └── main.go                          # wiring only
│
├── internal/
│   ├── domain/
│   │   ├── venue.go                     # Venue, VenueDetail, VenueSnapshot, PhotoRef, Review, SearchParams
│   │   ├── favorite.go                  # FavoriteGroup, SquadFavorite, SquadSaved, commands
│   │   ├── visit.go                     # RecordVisitCommand, VisitSummary
│   │   ├── errors.go                    # sentinel errors (context added with shared/domainerr)
│   │   └── port.go                      # PlaceProvider, VenueCache, VenueRepository, SquadDirectory interfaces
│   │
│   ├── application/
│   │   ├── venue_usecase.go             # Search (cache-first), GetDetail (cache-first)
│   │   ├── favorite_usecase.go          # Add, Remove, List (grouped per venue), SavedIn
│   │   └── history_usecase.go           # Record, List
│   │
│   ├── adapters/
│   │   ├── places/
│   │   │   └── google_maps_adapter.go   # implements domain.PlaceProvider
│   │   ├── cache/
│   │   │   ├── memory_cache_adapter.go   # implements domain.VenueCache
│   │   │   └── prometheus_cache_adapter.go # cache hit/miss metrics decorator
│   │   └── persistence/
│   │       ├── postgres_venue_repository.go  # implements domain.VenueRepository
│   │       └── db/                      # sqlc-generated (db.go, models.go, *.sql.go)
│   │
│   ├── transport/
│   │   └── http/
│   │       ├── router.go                # route registration under /api/v1
│   │       ├── venue_handler.go
│   │       ├── favorite_handler.go
│   │       ├── history_handler.go
│   │       └── dtos/
│   │           ├── venue_dtos.go
│   │           ├── favorite_dtos.go
│   │           ├── history_dtos.go
│   │           └── mappers.go           # domain → response DTOs
│   │
│   └── config/
│       └── config.go                    # env-var loading (APP_ENV, PORT, POSTGRES_DSN, GOOGLE_MAPS_API_KEY, LOG_LEVEL)
│
├── db/
│   ├── migrations/
│   │   ├── 0001_create_saved_venues.sql
│   │   └── 0002_create_venue_visits.sql
│   └── queries/
│       ├── saved_venues.sql
│       └── venue_visits.sql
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

// PlaceProvider — swap Google Places for any provider by writing a new adapter
type PlaceProvider interface {
    SearchNearby(ctx context.Context, params SearchParams) (*SearchResult, error) // one page; Venues + NextPageToken
    GetDetail(ctx context.Context, placeID string) (*VenueDetail, error)
    PhotoURL(ctx context.Context, reference string, maxWidth int) (string, error) // keyless, expiring image URL
}

// VenueCache — all cache operations are best-effort; callers ignore write errors
type VenueCache interface {
    GetNearby(ctx context.Context, key string) (*SearchResult, error)
    SetNearby(ctx context.Context, key string, result *SearchResult) error
    GetDetail(ctx context.Context, placeID string) (*VenueDetail, error)
    SetDetail(ctx context.Context, placeID string, detail *VenueDetail) error
    GetPhotoURLs(ctx context.Context, refs []string, width int) (map[string]string, error) // misses absent
    SetPhotoURLs(ctx context.Context, urls map[string]string, width int) error
}

// VenueRepository — swap Postgres for any DB by writing a new adapter
type VenueRepository interface {
    AddFavorite(ctx context.Context, cmd AddFavoriteCommand, snapshot VenueSnapshot) error
    RemoveFavorite(ctx context.Context, cmd RemoveFavoriteCommand) error
    ListSquadFavorites(ctx context.Context, squadID string, memberIDs []string, page pagination.Page) ([]FavoriteGroup, string, error)
    SavedInSquads(ctx context.Context, userID, placeID string, squadIDs []string) ([]string, error)
    RecordVisit(ctx context.Context, cmd RecordVisitCommand, snapshot VenueSnapshot) error
    GetVisitHistory(ctx context.Context, squadID string, page pagination.Page) ([]VisitSummary, string, error)
}

// SquadDirectory — squads live in user-service
type SquadDirectory interface {
    Members(ctx context.Context, squadID, userID string) ([]SquadMember, error)
    Squads(ctx context.Context, userID string) ([]Squad, error)
}
```

`SquadMember`, `Squad`, `ErrSquadNotFound` and `ErrUserServiceUnavailable` are aliases of `shared/userclient`'s, so `userclient.UserServiceClient` implements `SquadDirectory` as is, with no adapter in this service.

---

## Domain Models

### `internal/domain/venue.go`
```go
type Venue struct {
    PlaceID       string
    Name          string
    Address       string
    Latitude      float64
    Longitude     float64
    AverageRating float32
    RatingCount   int
    PriceLevel    int        // 0-4, provider-normalised
    Types         []string
    IsOpen        *bool      // nil = unknown
    PhotoRefs     []PhotoRef // Reference, Width, Height, Attributions (authors to credit)
}

type VenueDetail struct {
    Venue
    PhoneNumber      string
    Website          string
    OpeningHours     []string
    Reviews          []Review // AuthorName, Rating, Text, PublishedAt
    EditorialSummary string
}

type SearchParams struct {
    Latitude       float64
    Longitude      float64
    RadiusInMeters int
    Query          string
    Type           string
}
```

### `internal/domain/favorite.go`
```go
// VenueSnapshot is copied from GetDetail (cached) on save and on visit,
// so lists render without a provider call.
type VenueSnapshot struct {
    Name, Address string
    AverageRating float32
    RatingCount   int
    PriceLevel    int
    Photo         PhotoRef // first photo; empty Reference = none
}

// FavoriteGroup is one venue as the database groups it (ListSquadFavorites):
// ARRAY_AGG picks the latest save's fields and lists the savers, and
// user_id = ANY(memberIDs) drops people who left the squad.
type FavoriteGroup struct {
    PlaceID     string
    VenueSnapshot
    SavedBy     []string // user IDs, most recent first
    LastSavedAt time.Time
}

// SquadFavorite is a FavoriteGroup with the user IDs swapped for member
// names and avatars from user-service (they can't be JOINed: separate DB).
type SquadFavorite struct {
    PlaceID     string
    VenueSnapshot           // from the most recent save
    SavedBy     []SquadMember
    SavedByMe   bool
    LastSavedAt time.Time
}

type AddFavoriteCommand    struct { SquadID, UserID, PlaceID string }
type RemoveFavoriteCommand struct { SquadID, UserID, PlaceID string }
```

### `internal/domain/visit.go`
```go
type RecordVisitCommand struct {
    SquadID, UserID, EventID, PlaceID string
    VisitedAt                         time.Time
    AvgSpendInPaise                   int64 // 0 = unknown, stored as NULL
}

type VisitSummary struct {
    PlaceID         string
    Name, Address   string   // from the latest visit
    Photo           PhotoRef
    VisitCount      int64
    LastVisitedAt   time.Time
    AvgSpendInPaise int64    // average of known spends; 0 = none known
}
```

---

## Adapter Responsibilities

| Adapter | File | Implements |
|---|---|---|
| `GooglePlacesAdapter` | `adapters/places/google_places_adapter.go` (plain HTTP to `places.googleapis.com/v1`) | `domain.PlaceProvider` |
| `MemoryCacheAdapter` | `adapters/cache/memory_cache_adapter.go` | `domain.VenueCache` |
| `PostgresVenueRepository` | `adapters/persistence/postgres_venue_repository.go` | `domain.VenueRepository` |
| `userclient.UserServiceClient` | `shared/userclient` (shared with every service that checks squad membership) | `domain.SquadDirectory` |

To swap Google Places: write `adapters/places/foursquare_adapter.go` implementing `PlaceProvider`, change one line in `main.go`. Domain and application layers are untouched.

---

## main.go Wiring (outline)

```go
// 1. Load config
cfg := config.Load()

// 2. Infrastructure clients
pool, err := postgres.Connect(ctx, cfg.PostgresDSN) // shared/postgres — pings at startup

// 3. Driven adapters
venueRepo      := persistence.NewPostgresVenueRepository(pool)
placeProvider  := places.NewGooglePlacesAdapter(cfg.GoogleMapsAPIKey)
venueCache     := cache.NewMemoryCacheAdapter(...)
squadDirectory := userclient.NewUserServiceClient(cfg.UserServiceURL) // shared/userclient

// 4. Use-cases (depend on ports, not concrete adapters)
venueUC    := application.NewVenueUseCase(placeProvider, venueCache)
favoriteUC := application.NewFavoriteUseCase(venueRepo, squadDirectory, venueUC) // venueUC is the cached VenueLookup
historyUC  := application.NewHistoryUseCase(venueRepo, squadDirectory, venueUC)

// 5. Driving adapters
app := fiber.New()
app.Use(middleware.RequestID(), middleware.Logging(log))
transporthttp.RegisterRoutes(app, &transporthttp.Handlers{...})

// 6. Run
app.Listen(":" + cfg.Port) // 3006
```

---

## HTTP Routes

The full request/response contract is in [`shared/api/openapi.yaml`](../../shared/api/openapi.yaml) (Swagger UI at `localhost:8080/docs`); this table is an overview.

All routes are versioned under `/api/v1`.

| Method | Path | Handler | Use-case | Success |
|---|---|---|---|---|
| GET | /api/v1/venues | VenueHandler.Search | VenueUseCase.Search | 200 |
| GET | /api/v1/venues/:placeID | VenueHandler.GetDetail | VenueUseCase.GetDetail + FavoriteUseCase.SavedIn | 200 |
| GET | /api/v1/squads/:squadID/favorites | FavoriteHandler.List | FavoriteUseCase.List | 200 |
| POST | /api/v1/squads/:squadID/favorites | FavoriteHandler.Add | FavoriteUseCase.Add | 201 |
| DELETE | /api/v1/squads/:squadID/favorites/:placeID | FavoriteHandler.Remove | FavoriteUseCase.Remove | 204 |
| GET | /api/v1/squads/:squadID/history | HistoryHandler.List | HistoryUseCase.List | 200 |
| POST | /api/v1/squads/:squadID/history | HistoryHandler.Record | HistoryUseCase.Record | 201 |
| POST | /internal/v1/venues/photo-urls | VenueHandler.PhotoURLs | VenueUseCase.PhotoURLs | 200 (internal; event-service; 404 without `X-Internal-Caller`) |

Search takes query params `lat`, `lng`, `radius`, `query`, `type` and `cursor`.

**Paging** (see the root README):
- **Favorites and history:** take `limit` (default 25, max 100) and `cursor`, and return `nextCursor`. The keyset is `(last_saved_at, place_id)` / `(last_visited_at, place_id)`. It is applied in an outer query, because it compares grouped values.
- **Search:** every search is a Text Search (New), because Nearby Search (New) can't page. The text is `query`, else the `type`, else "bars and restaurants"; `type` also filters strictly. The circle becomes the square around it, since Text Search only restricts to rectangles. Google's `nextPageToken` is the cursor (20 per page, 60 per search); a token Google rejects is `ErrInvalidSearch` (400).
- **`savedIn`:** `UserServiceClient.Squads` follows user-service's `nextCursor` with `limit=100`, so it covers every squad.

All `/squads/:squadID/*` routes, and `GET /venues/:placeID` (for `savedIn`), require a UUID `X-User-ID` header (`shared/middleware.UserID()`); without it they return 401. Handlers read the caller with `middleware.UserIDFrom(c)` — the user ID is never taken from the body or query string.

---

## Error Mapping (transport/http layer only)

| Domain sentinel | HTTP status |
|---|---|
| request body / query fails to bind, `ErrInvalidSearch`, `ErrInvalidPhotoOptions` | 400 |
| missing or invalid `X-User-ID` on squad routes and venue details (middleware) | 401 |
| `ErrVenueNotFound`, `ErrNotSaved`, `ErrSquadNotFound` | 404 |
| `ErrAlreadySaved`, `ErrVisitAlreadyRecorded` | 409 |
| `ErrProviderUnavailable`, `ErrUserServiceUnavailable` | 503 |
| anything else | 500 |

---

## Database Schema

```sql
-- saved_venues: see db/migrations/0001_create_saved_venues.sql
-- venue_visits: see db/migrations/0002_create_venue_visits.sql
--
-- Each row carries a snapshot of the venue's display fields:
-- address, rating, rating_count, price_level, photo_ref, photo_width,
-- photo_height, photo_author_name, photo_author_uri (for Google's credit).
--
-- uq_saved_venues (squad_id, user_id, place_id): no duplicate favorites.
-- uq_venue_visits (squad_id, event_id, place_id): no duplicate visits.
-- Both start with squad_id, so they also serve the per-squad lists.
```

---

## Error Propagation Chain

Library errors are translated into domain sentinels at the adapter boundary. The use-case layer never sees `pgx` or Google response types.

```
┌───────────────┐   wrap    ┌──────────────────────┐  pass-through  ┌────────────┐  *ErrorStatus  ┌──────────┐
│ External lib  │ ────────► │ Adapter (driven)     │ ─────────────► │ Use-case   │ ─────────────► │ Handler  │
│ pgx / Google  │           │ returns domain error │                │ returns    │                │ → HTTP   │
│ Google HTTP   │           └──────────────────────┘                └────────────┘                └──────────┘
└───────────────┘
```

| Adapter | Library error | Mapped domain sentinel |
|---|---|---|
| `PostgresVenueRepository` | unique violation (`postgres.IsUniqueViolation`) | `domain.ErrAlreadySaved` |
| `PostgresVenueRepository` | favorite does not exist on remove | `domain.ErrNotSaved` |
| `PostgresVenueRepository` | unique violation on visits | `domain.ErrVisitAlreadyRecorded` |
| `MemoryCacheAdapter` | missing or expired key | `nil` return — a cache miss, not an error |
| `MemoryCacheAdapter` | value that will not marshal or unmarshal as JSON | logged with zap, swallowed (best-effort) |
| `GooglePlacesAdapter` | 404, or 400 for an unparseable ID, on details | `domain.ErrVenueNotFound` |
| `GooglePlacesAdapter` | 404 or 400 on a photo, or a reference it did not issue | `domain.ErrPhotoNotFound`; `PhotoURLs` leaves that photo out |
| `GooglePlacesAdapter` | 400 on search (a stale cursor, an unknown type) | `domain.ErrInvalidSearch` |
| `GooglePlacesAdapter` | no `places` in the answer | not an error — empty result list |
| `GooglePlacesAdapter` | 400 `API_KEY_INVALID`, 401, 403, 429, 5xx, network failure | `domain.ErrProviderUnavailable` |

**Rule:** If an adapter cannot map a library error to a known sentinel, it returns it as-is so the handler's default branch returns 500.

---

## Middleware Chain

```
request ──► RequestID ──► Logging ──► [UserID — squad routes, venue details] ──► route handler ──► response
```

| Middleware | Source | Responsibility |
|---|---|---|
| `RequestID` | `shared/middleware` | Reads or generates `X-Request-Id`, stores it in locals, echoes it on the response |
| `Logging` | `shared/middleware` | Logs method, path, status, latency, and request ID |
| `UserID` | `shared/middleware` | Squad routes and venue details: requires a UUID `X-User-ID` header (401 otherwise) and stores it for `UserIDFrom` |
| `InternalCaller` | `shared/middleware` | `/internal` routes: 404 without `X-Internal-Caller`, which the gateway deletes from client requests |

**Token validation is not in this chain.** It happens in the API gateway, which sets `X-User-ID` from the verified access token. The service trusts that header, so it must only be reachable through the gateway.

---

## Caching Strategy

The `MemoryCacheAdapter` implements `domain.VenueCache` in process: every entry expires after 10 minutes and is deleted when read after that, and the entry count is bounded (a full cache drops its expired entries, then evicts the soonest-to-expire one). Values are stored as JSON so callers get independent copies. The cache is per instance, so it empties on scale-to-zero and cold starts. All cache operations are best-effort — see Key Design Rule 5.

| Data | Key | TTL |
|---|---|---|
| Search (one page) | `venue:search:v1:{lat}:{lng}:{radius}:{query}:{type}:{pageToken}` | 10 min |
| Venue detail | `venue:detail:v1:{placeID}` | 10 min |
| Photo URL | `venue:photo:v1:{width}:{reference}` | 10 min |

Every key is namespaced under `venue:` so the three kinds of entry never collide. The TTL is `cache.DefaultTTL`, passed to `NewMemoryCacheAdapter` in `main.go` and applied to every write.

`main.go` wraps the memory cache in `PrometheusCacheAdapter`, which counts hits and misses (`cache_lookups_total{cache="venue"}`) through the `VenueCache` port, so any cache store gets metrics.

### Cache Miss Flow

```
Client ──► VenueUseCase.Search()
               │
               ├── cached, _ := cache.GetNearby(key)
               │       ├── cached != nil  → return cached
               │       └── cached == nil  ↓
               │
               ├── provider.SearchNearby(params)      // Google Places call
               │
               ├── _ = cache.SetNearby(key, results)  // best-effort write
               │
               └── return results
```

There is no active invalidation — entries expire via TTL. Values are stored as JSON via `encoding/json`.

---

## Testing Strategy

| Layer | Test type | Technique | External deps |
|---|---|---|---|
| `domain/` | Unit | Pure structs and error constructors | None |
| `application/` | Unit | Hand-rolled fakes implementing `PlaceProvider`, `VenueCache`, `VenueRepository` | None |
| `adapters/places/` | Unit | Response-mapping tests in `google_maps_adapter_test.go` | None |
| `adapters/cache/` | Unit | `MemoryCacheAdapter` TTL, eviction and copy semantics in `memory_cache_adapter_test.go` | None |
| `adapters/persistence/` | Integration (future) | Real Postgres | Docker |
| `transport/http/` | Unit (future) | `fiber.Test()` with use-cases backed by fakes | None |

Unit tests live alongside source (`venue_usecase_test.go` next to `venue_usecase.go`). Run with `make venue-test`.

---

## Lifecycle

- `GET /health` is liveness and never touches dependencies. `GET /ready` pings Postgres only: the cache is in-process and the use case ignores its errors, so it never makes the service unready.
- On SIGTERM/SIGINT, `shared/server.Run` stops accepting connections and waits up to 8s for in-flight requests, then `main` closes the pool.
- `shared/middleware.Recover` turns a handler panic into a logged 500.

## Squad Membership Check

Squads live in user-service. Before any favorites or history operation, `FavoriteUseCase` and `HistoryUseCase` call `domain.SquadDirectory.Members(squadID, userID)`. One call both checks membership and returns the names and avatars shown next to each favorite. It is implemented by `adapters/users.UserServiceClient`, which calls user-service's `GET /api/v1/squads/{squadID}` directly (with `X-User-ID` and `X-Request-ID`), using `USER_SERVICE_URL` and a 3s timeout.

`SquadDirectory.Squads(userID)` calls `GET /api/v1/squads` the same way. Venue details use it for `savedIn`, then check every squad in one query (`squad_id = ANY($3)`).

| user-service answers | Result | HTTP status here |
|---|---|---|
| 200 | member, carry on | — |
| 404 | `ErrSquadNotFound` (not a member, or no such squad) | 404 |
| anything else, timeout | `ErrUserServiceUnavailable` | 503 |

`squad_id` stays `TEXT` in this service's tables; membership, not the column type, decides access. Rows of a deleted squad stay behind but are unreachable, because the check answers 404.

---

## Not Yet Implemented

- Tracing and Prometheus metrics

---

## Key Design Rules

1. **Interfaces live in `domain/port.go`**, not in adapter packages — the consumer (use-case) owns the contract
2. **DTOs live in `transport/http/dtos/`** — domain structs never carry `json:` tags or HTTP concerns
3. **Status-code mapping lives in the handlers** — domain never knows about HTTP status codes
4. **sqlc types never cross into application/domain** — the repository adapter maps them at the boundary
5. **Cache writes are best-effort** — `_ = cache.SetNearby(...)` so a cache failure never degrades an API response

## Photo references

Google names a photo `places/{placeId}/photos/{ref}`, which has slashes, so the adapter stores and hands it out base64url-encoded as one opaque `reference` (a photo's `ref` in responses). `PhotoURL` decodes it and asks only for names of exactly that shape, so a crafted reference can't make venue-service call another Google path with its key. References saved before the move to Places API (New) don't decode, so those photos are left out.

## Photo URLs

Responses carry each photo's image URL on Google's servers, so clients load images directly and never call venue-service per image. `PhotoURL` asks Google's photo media endpoint with `skipHttpRedirect=true`, which answers with the image's `photoUri` (no API key in it) instead of the image.

- **The client says how big and how many.** Every route that returns photos takes `?photoWidth=`, one of `api.PhotoWidths` (200, 400, 600, 800, 1200, 1600; 800 when omitted), which the client picks from the slot's size times the screen's pixel density. A venue's page also takes `?photoCount=` (1–5; 5 when omitted). Anything else is 400 (`ErrInvalidPhotoOptions`), checked in `photoOptions` before any Google call.
- **Only what the screen draws is looked up**, since Google bills every photo: the first photo per search card, `photoCount` on a venue's page, one per favorite or history row.
- **`VenueUseCase.PhotoURLs` looks them up at once**, at most `maxPhotoLookups` in flight. A photo Google no longer has is left out of the response; Google itself failing (`ErrProviderUnavailable`) fails the response with 503, so an outage or a bad key shows instead of hiding behind cards without photos. That first failure cancels the lookups still running, and the ones waiting for a slot never start.
- **URLs are cached for 10 minutes, never stored.** `PhotoURLs` reads `venue:photo:v1:{width}:{reference}` for every photo in one MGET, looks up only the misses, and writes them back in one pipeline, with the same TTL as the search results that name them (the URLs expire on Google's side). The favorite and visit snapshots keep the `reference`, never a URL. event-service does the same with `POST /internal/v1/venues/photo-urls`.
- **Credits:** Google requires showing a photo's authors with it, so each photo carries `attributions`; snapshots keep the first author.
- **Shared contract:** the photo response, `POST /internal/v1/venues/photo-urls` and its bodies live in `shared/api` (`PhotoResponse`, `VenuePhotoURLsPath`, `PhotoURLsRequest`), since event-service answers with the same photo and calls the route.
- **Connections:** the shared service client speaks HTTP/1.1 (see `shared/serviceclient`), one request per connection, so it keeps up to 16 idle connections per host to reuse across a page of lookups.
