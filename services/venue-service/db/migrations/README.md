# db/migrations

goose migration files for the venue-service database. Applied in filename order.

## Naming convention

```
{sequence}_{description}.sql
```

Examples:
- `0001_create_saved_venues.sql`
- `0002_create_venue_visits.sql`
- `0003_add_index_saved_venues_user.sql` (an example, not a real file)

Always use a 4-digit zero-padded sequence number. Never rename or reorder existing migration files — goose tracks which files have been applied by version number.

## Rules

- Every file has a `-- +goose Up` section and a `-- +goose Down` section that undoes it.
- Each file should be idempotent where possible (use `CREATE TABLE IF NOT EXISTS`, `CREATE INDEX IF NOT EXISTS`).
- Never modify an already-applied migration. Create a new migration to alter a table.
- Keep migrations small and focused — one logical change per file.
- Give every `CREATE INDEX`, and every `UNIQUE` that also serves a query, a one-line reason.

The files were rewritten as final-shape `CREATE TABLE`s before launch. A database migrated by the older files must be reset: goose tracks version numbers, so it would silently skip the new ones.
