# auth-service Architecture

## Context

auth-service logs users in with their phone number and issues the tokens every other service relies on. A user requests a one-time code (sent by SMS; logged in beta), verifies it, and receives:

- an **access token**: a 5-minute JWT signed with **Ed25519** (`shared/authtoken`). The gateway verifies it with the public key and turns its `sub` into the `X-User-ID` header for upstream services.
- a **refresh token**: 256 bits, random at login and then derived from the one before it, valid 30 days (never past 90 days after login), **rotated on every use**. Only its SHA-256 hash is stored.

Users themselves live in user-service. At login, auth-service calls user-service's internal `POST /api/v1/users` (create-or-get) to turn a verified phone into a user ID. The routes are public, since they are how a client gets a token in the first place; only logging out everywhere needs a logged-in caller.

---

## Layer Diagram

```
┌──────────────────────────────────────────────────────────────────┐
│  TRANSPORT   internal/transport/http/                            │
│  AuthHandler: otp/request, otp/verify, refresh, logout, sessions │
└──────────────────────────┬───────────────────────────────────────┘
                           ▼
┌──────────────────────────────────────────────────────────────────┐
│  APPLICATION internal/application/                               │
│  OTPUseCase (Request, Verify) · TokenUseCase (Refresh, Logout,   │
│  LogoutAll)                                                      │
│  TokenIssuer (access JWTs + refresh tokens)                      │
└──────────────────────────┬───────────────────────────────────────┘
                           ▼
┌──────────────────────────────────────────────────────────────────┐
│  DOMAIN      internal/domain/   — imports only the standard lib  │
│  OTPCode, StoredRefreshToken, TokenPair, LoginResult, errors     │
│  Ports: OTPRepository, SessionRepository, OTPSender, UserDirectory│
└──────────────────────────▲───────────────────────────────────────┘
                           │ implemented by
┌──────────────────────────┴───────────────────────────────────────┐
│  ADAPTERS    internal/adapters/                                  │
│  persistence/ PostgresOTPRepository, PostgresSessionRepository   │
│  sms/         ConsoleSender (beta)                               │
│  users/       UserServiceClient (HTTP, 3 s timeout)              │
└──────────────────────────────────────────────────────────────────┘
```

---

## Login Flow

```
POST /otp/request {phone}
  ├─ phone valid (shared/phone)?               no → 400
  ├─ < 3 codes for this phone in 15 min?       no → 429
  └─ store sha256(phone:code), expires 5 min → OTPSender.Send → 202

POST /otp/verify {phone, code}
  ├─ newest code for phone, unused, unexpired? no → 401
  ├─ 5 wrong guesses already on this code?    yes → 429 (even for the right code)
  ├─ code matches (constant time; or OTP_DEV_CODE in beta)?  no → attempts++, 401
  ├─ user-service create-or-get                fails → 503 (code NOT consumed; retry works)
  ├─ consume code (only once, enforced in SQL)
  └─ new session + first refresh token → 200 {tokens, userID, isNewUser}
```

---

## Refresh Rotation and Reuse Detection

Each refresh marks the presented token **used** and issues a new one on the same session, in one transaction that also deletes the session's expired tokens. Used tokens stay until they expire, so reuse can still be detected.

A used token still works for **10 seconds after its first use** (`reuseWindow`), and each repeat gets the **same new token** again. Honest clients do repeat themselves: two browser tabs refresh at once with the same cookie, or a phone loses the response and tries again. Repeats do not extend the window.

Only hashes are stored, so the new token cannot be looked up. It is derived instead: `HMAC-SHA256(signing key, "refresh-token:" + old token)`. Without the key, an old token reveals nothing about later ones. Because everyone who repeats a token shares the next one, a thief who gets in within the 10 seconds is caught when the second of the two uses that next token, normally about 5 minutes later. The cost is rare: if a slow response puts an already used token back in the browser's cookie, for example during quick page reloads, the user has to log in again.

If a used token is presented **later than that**, it was probably copied: the legitimate client should already hold the newer one. We can't tell which party is the thief, so the **whole session is revoked**; both must log in again. A phone that lost the response and retries after the 10 seconds looks the same, so its user must log in again too. Logout revokes the session the same way.

Access tokens are not revoked by logout. They expire within 5 minutes; that is the cost of the gateway verifying them without a database lookup.

`DELETE /api/v1/auth/sessions` logs out everywhere: it revokes every session of the caller, named by the `X-User-ID` header the gateway sets. It is idempotent.

---

## Session Lifetime

A refresh token expires at the earlier of now + `REFRESH_TOKEN_TTL` and login + `SESSION_MAX_AGE`, so a session ends after 90 days however often it was refreshed. Refresh also checks the session's age itself, which covers tokens issued with a later expiry.

---

## Rotating the signing key

Every access token carries a `kid` header, a hash of the public key that verifies it. The gateway's `JWT_PUBLIC_KEYS` holds one or more PEM public keys, one after another. To rotate:

1. Add the new public key to `JWT_PUBLIC_KEYS` and deploy.
2. Switch `JWT_PRIVATE_KEY` to the new private key and deploy.
3. After the access token lifetime has passed, remove the old public key.

If a private key leaks, skip straight to replacing both. Everyone's app gets a new access token through its refresh token.

---

## HTTP Routes

The full request/response contract is in [`shared/api/openapi.yaml`](../../shared/api/openapi.yaml) (Swagger UI at `localhost:8080/docs`); this table is an overview.

| Method | Path | Success | Errors |
|---|---|---|---|
| POST | `/api/v1/auth/otp/request` | 202 | 400 bad phone, 429 too many requests |
| POST | `/api/v1/auth/otp/verify` | 200 `LoginResponse` | 400, 401 invalid code, 429 too many attempts, 503 user-service down |
| POST | `/api/v1/auth/refresh` | 200 `TokenPairResponse` | 401 invalid / expired / reused after 10 seconds |
| POST | `/api/v1/auth/logout` | 204 | 401 unknown token |
| DELETE | `/api/v1/auth/sessions` | 204 | 401 missing `X-User-ID` |

## Error Mapping

| Domain sentinel | HTTP status |
|---|---|
| `ErrInvalidPhone`, body fails to bind | 400 |
| `ErrInvalidCode`, `ErrInvalidRefreshToken` | 401 |
| `ErrTooManyRequests`, `ErrTooManyAttempts` | 429 |
| `ErrUserServiceUnavailable` | 503 |
| anything else | 500 |

---

## Database Schema

| Table | Purpose |
|---|---|
| `otp_codes` | Hash of each code sent, with attempts, expiry and consumed time. Only the newest per phone is valid; older rows are kept for the request rate limit. |
| `sessions` | One per login (device): `user_id`, `revoked_at`. |
| `refresh_tokens` | `token_hash` (unique), `expires_at`, `used_at`; belongs to a session. |

## Configuration

| Variable | Default | Notes |
|---|---|---|
| `APP_ENV` | — | Required: `beta` or `prod` |
| `PORT` | 3001 | |
| `POSTGRES_DSN` | — | Required |
| `USER_SERVICE_URL` | — | Required; called directly, not via the gateway |
| `JWT_PRIVATE_KEY` | — | Required; Ed25519 PEM from `make jwt-keys` |
| `ACCESS_TOKEN_TTL` / `REFRESH_TOKEN_TTL` | 5m / 720h | Go durations |
| `SESSION_MAX_AGE` | 2160h | Go duration; a session ends this long after login |
| `OTP_DEV_CODE` | — | Beta only; startup panics if set in prod |

In prod, `cmd/main.go` refuses to start until a real SMS provider adapter exists; the console sender is beta-only.

## Testing Strategy

| Layer | Tests |
|---|---|
| application | In-memory fakes (`domain/domaintest`) and an injected clock: rate limit, wrong/expired/old/used codes, attempt counting, dev code, user-service outage, rotation, the 10-second reuse window, reuse revoking the session, the 90-day cap, logging out everywhere |
| persistence | `postgrestest` against real Postgres (needs `TEST_POSTGRES_DSN`): counting, newest code, consume-once, repeated and concurrent rotation, expired-token cleanup, revoke, revoke all |
| users client | `httptest` user-service: 201/200, error statuses, bad bodies, unreachable, timeout |
| transport/http | `fiber.Test()` on the real use cases over the `domaintest` fakes: the native body token, the web refresh cookie (attributes, rotation, body over cookie), missing tokens, logout clearing the cookie, logging out everywhere |
| config | Defaults, and panics for dev code in prod, bad key, bad TTLs |
