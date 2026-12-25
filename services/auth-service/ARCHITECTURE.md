# auth-service Architecture

## Context

auth-service signs users in with passkeys and issues the tokens every other service relies on. There is no password and nothing is sent to the user: a passkey logs in, and a one-time recovery code is the only way back without one. Signing in gives:

- an **access token**: a 5-minute JWT signed with **Ed25519** (`shared/authtoken`). The gateway verifies it with the public key and turns its `sub` into the `X-User-ID` header for upstream services.
- a **refresh token**: 256 bits, random at login and then derived from the one before it, valid 30 days (never past 90 days after login), **rotated on every use**. Only its SHA-256 hash is stored.

Users themselves (username, name) live in user-service; auth-service holds only what can log in to them. Signing up, logging in and recovering are public, since they are how a client gets a token; managing passkeys and logging out everywhere need a logged-in caller.

---

## Layer Diagram

```
┌──────────────────────────────────────────────────────────────────┐
│  TRANSPORT   internal/transport/http/                            │
│  AuthHandler: passkeys, recovery, refresh, logout, sessions,     │
│  internal revoke                                                 │
└──────────────────────────┬───────────────────────────────────────┘
                           ▼
┌──────────────────────────────────────────────────────────────────┐
│  APPLICATION internal/application/                               │
│  PasskeyUseCase (signup, login, recovery, add, list, remove,     │
│  revoke) · TokenUseCase (Refresh, Logout, LogoutAll)             │
│  TokenIssuer (access JWTs + refresh tokens)                      │
└──────────────────────────┬───────────────────────────────────────┘
                           ▼
┌──────────────────────────────────────────────────────────────────┐
│  DOMAIN      internal/domain/   — no HTTP, SQL or WebAuthn types │
│  User, Passkey, Challenge, session and token types, errors       │
│  Ports: AccountRepository, ChallengeRepository,                  │
│  SessionRepository, PasskeyAuthenticator, UserDirectory          │
└──────────────────────────▲───────────────────────────────────────┘
                           │ implemented by
┌──────────────────────────┴───────────────────────────────────────┐
│  ADAPTERS    internal/adapters/                                  │
│  persistence/ PostgresAccountRepository,                         │
│               PostgresChallengeRepository,                       │
│               PostgresSessionRepository                          │
│  webauthn/    WebAuthnPasskeyAdapter (go-webauthn/webauthn)      │
│  users/       UserServiceClient (HTTP, 3 s timeout)              │
└──────────────────────────────────────────────────────────────────┘
```

---

## Flows

Every ceremony is two calls. `begin` returns `{challengeToken, options}`; the client passes `options` to the platform's passkey API and sends the result to `finish`. The token is 32 random bytes, stored as SHA-256, valid 5 minutes, and used up by deleting its row in the same transaction as what `finish` stores. A wrong, expired, used or wrong-kind challenge is one 401.

Passkeys must be discoverable and must verify the user (biometrics or PIN). Attestation is not requested. The user handle is the user ID's 16 bytes. All verification is the library's.

```
Sign up  register/begin {name, username}: validate, user-service says the name is free, pick the user ID
         register/finish: verify passkey -> user-service creates the user (idempotent by ID)
                          -> one transaction: use challenge, store passkey, recovery code, session
Log in   login/begin (nothing typed, so it reveals nothing about accounts)
         login/finish: verify against the user's passkeys -> one transaction: lock account, use challenge,
                       record sign count and last use, session, add-passkey token
Recover  recovery/begin {recoveryCode}: the code is looked up, not used up
         register/finish: one transaction: replace code, use challenge, delete passkeys and challenges,
                          revoke sessions, store new passkey and session
Add      add/begin {addPasskeyToken}: token checked, not used up; existing passkeys excluded
         add/finish: one transaction: lock account, use challenge and token, store passkey
Remove   DELETE passkeys/{id}: one transaction: lock account, use token, delete; 404 if not yours,
         409 if it is the only one (either keeps the token)
Revoke   POST /internal/v1/users/{id}/revoke (account deletion): passkeys, recovery code, challenges, sessions
```

A signup that fails after the passkey was verified (user-service or database down) can be sent again unchanged: the challenge is still unused.

A sign count that goes backwards (a possibly copied key) is refused. Synced passkeys always report zero, which is allowed.

### The account lock

Every account has exactly one `recovery_codes` row. Every transaction that changes or relies on an existing account's credentials locks it first (`FOR UPDATE`; recovery's `UPDATE` of it does the same). No row means no account. So a login or add already in flight, for example by a thief, either commits before a recovery or deletion, which then removes what it made, or runs after and finds the passkey, token or account gone.

### Add-passkey token

A login returns a single-use `addPasskeyToken`, valid 10 minutes. Adding or removing a passkey needs it, so a stolen access token alone can do neither. Removing a passkey and logging out everywhere cancel the user's unused tokens and unfinished adds, so a thief being locked out cannot first add a passkey of their own.

### Recovery code

16 random bytes in Crockford base32, shown once in groups of four. Input ignores case, spaces and dashes, and reads O as 0 and I or L as 1. Only the SHA-256 of the bytes is stored.

---

## Refresh Rotation and Reuse Detection

Each refresh marks the presented token **used** and issues a new one on the same session, in one transaction that also deletes the session's expired tokens. Used tokens stay until they expire, so reuse can still be detected.

A used token still works for **10 seconds after its first use** (`reuseWindow`), and each repeat gets the **same new token** again. Honest clients do repeat themselves: two browser tabs refresh at once with the same cookie, or a phone loses the response and tries again. Repeats do not extend the window.

Only hashes are stored, so the new token cannot be looked up. It is derived instead: `HMAC-SHA256(signing key, "refresh-token:" + old token)`. Without the key, an old token reveals nothing about later ones. Because everyone who repeats a token shares the next one, a thief who gets in within the 10 seconds is caught when the second of the two uses that next token, normally about 5 minutes later. The cost is rare: if a slow response puts an already used token back in the browser's cookie, for example during quick page reloads, the user has to log in again.

If a used token is presented **later than that**, it was probably copied: the legitimate client should already hold the newer one. We can't tell which party is the thief, so the **whole session is revoked**; both must log in again. A phone that lost the response and retries after the 10 seconds looks the same, so its user must log in again too. Logout revokes the session the same way.

Access tokens are not revoked by logout. They expire within 5 minutes; that is the cost of the gateway verifying them without a database lookup.

`DELETE /api/v1/auth/sessions` logs out everywhere: it revokes every session of the caller, and cancels their unused add-passkey tokens. The caller is named by the `X-User-ID` header the gateway sets. It is idempotent.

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

The full request/response contract is in [`shared/api/openapi.yaml`](../../shared/api/openapi.yaml) (Swagger UI at `localhost:8080/docs`); this table is an overview. Public paths are under `/api/v1/auth`.

| Method | Path | Success | Errors |
|---|---|---|---|
| POST | `/passkeys/register/begin` | 200 challenge | 400, 409 username taken, 503 |
| POST | `/passkeys/register/finish` | 201 tokens + recovery code | 401, 409 username taken or passkey already registered, 503 |
| POST | `/passkeys/login/begin` | 200 challenge | |
| POST | `/passkeys/login/finish` | 200 tokens + add-passkey token | 401 |
| POST | `/recovery/begin` | 200 challenge | 401 invalid code, 503 |
| POST | `/passkeys/add/begin` (signed in) | 200 challenge | 401, 503 |
| POST | `/passkeys/add/finish` (signed in) | 201 passkey | 401, 409 already registered |
| GET | `/passkeys` (signed in) | 200 list, oldest first | 401 |
| DELETE | `/passkeys/{passkeyID}` (signed in, `X-Add-Passkey-Token`) | 204 | 401, 404, 409 last passkey |
| POST | `/refresh` | 200 tokens | 401 invalid / expired / reused after 10 seconds |
| POST | `/logout` | 204 | 401 unknown token |
| DELETE | `/sessions` (signed in) | 204 | 401 |
| POST | `/internal/v1/users/{userID}/revoke` | 204 | 400, 404 without `X-Internal-Caller` |

A web client (`X-Client: web`) gets the refresh token as an httpOnly cookie instead of in the body.

## Error Mapping

| Domain sentinel | HTTP status |
|---|---|
| `ErrInvalidName`, `ErrInvalidUsername`, body fails to bind | 400 |
| `ErrInvalidChallenge`, `ErrInvalidPasskey`, `ErrInvalidRecoveryCode`, `ErrInvalidRefreshToken` | 401 |
| `ErrPasskeyNotFound` | 404 |
| `ErrUsernameTaken`, `ErrPasskeyRegistered`, `ErrLastPasskey` | 409 |
| `ErrUserServiceUnavailable` | 503 |
| anything else | 500 |

---

## Database Schema

| Table | Purpose |
|---|---|
| `sessions` | One per login (device): `user_id`, `revoked_at`. |
| `refresh_tokens` | `token_hash` (unique), `expires_at`, `used_at`; belongs to a session. |
| `passkeys` | `credential_id` (unique), `user_id`, `credential` (the library's record), `last_used_at`. |
| `recovery_codes` | `user_id` (primary key), `code_hash` (unique). Also the account lock. |
| `webauthn_challenges` | `token_hash`, `kind` (signup, login, recovery, add, add_token), `user_id`, `data`, `expires_at`. Expired rows are deleted when a challenge is created. |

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
| `WEBAUTHN_RP_ID` | — | Required; the domain passkeys belong to. Changing it breaks every passkey |
| `WEBAUTHN_ORIGINS` | — | Required, comma-separated: web origins and `android:apk-key-hash:...` |

## Testing Strategy

| Layer | Tests |
|---|---|
| application | In-memory fakes (`domain/domaintest`) and an injected clock: signup and its retries, challenge kind, expiry and single use, add, remove, recovery, revoke, refresh rotation and reuse, the 90-day cap |
| persistence | `postgrestest` against real Postgres (needs `TEST_POSTGRES_DSN`): every transaction and its rollbacks, and races (login or add against recovery, one challenge twice, two removals) |
| webauthn | Real ceremonies with a software authenticator (`descope/virtualwebauthn`): origin, relying party ID, user verification, wrong key, sign count going backwards |
| users client | `httptest` user-service: statuses, bad bodies, unreachable, timeout |
| transport/http | `fiber.Test()` on the real use cases over the fakes: every route and status, the web refresh cookie |
| config | Defaults, and panics for missing or bad settings |
