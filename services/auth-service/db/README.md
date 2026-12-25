# db

Database schema, migrations, and sqlc query definitions.

| Directory | Purpose |
|---|---|
| `migrations/` | Ordered goose migrations that define the schema. |
| `queries/` | sqlc-annotated SQL used to generate type-safe Go query functions. |

`sqlc.yaml` (service root) writes generated code to `internal/adapters/persistence/db/`. Regenerate after changing a query or migration, from the monorepo root:

```bash
make auth-sqlc
```

## Tables

| Table | Purpose |
|---|---|
| `sessions` | One per login (device); `revoked_at` ends it |
| `refresh_tokens` | Hashed refresh tokens; `used_at` marks a rotated token |
| `passkeys` | Each user's passkeys: credential ID, the WebAuthn record, last use |
| `recovery_codes` | One hashed recovery code per account; transactions lock the row |
| `webauthn_challenges` | Hashed challenge tokens and add-passkey tokens; deleted when used |

## Running migrations

```bash
docker compose up -d postgres-auth
POSTGRES_DSN="postgres://auth_user:auth_pass@localhost:5433/auth?sslmode=disable" make auth-migrate-up
```
