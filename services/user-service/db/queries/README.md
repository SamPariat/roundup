# db/queries

sqlc-annotated SQL query files. Each file groups queries for one table.

## Files

| File | Tables touched | Purpose |
|---|---|---|
| `users.sql` | `users` | Create, get by ID or username, username taken, partial profile update, soft delete |
| `device_tokens.sql` | `device_tokens` | Upsert by token, delete one (owner-checked), delete all for a user |
| `squads.sql` | `squads`, `squad_members`, `users` | Create, list, edit, membership changes and member profiles |

## sqlc annotation format

Every query must have a sqlc annotation comment immediately above it:

```sql
-- name: GetUserByUsername :one
SELECT *
FROM users
WHERE username = $1
  AND deleted_at IS NULL;
```

The annotation specifies:
- **name** — the Go method name generated for this query
- **return type** — `:exec` (no rows), `:execrows` (rows affected), `:one` (single row), `:many` (multiple rows)

After editing these files, run `make user-sqlc` from the monorepo root to regenerate the Go code in `internal/adapters/persistence/db/`.
