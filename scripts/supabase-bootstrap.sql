-- One-time Supabase setup. Run as the `postgres` user in the SQL editor, or:
--   psql "$SUPABASE_ADMIN_DSN" \
--     -v auth_password=... -v user_password=... -v event_password=... -v venue_password=... \
--     -f scripts/supabase-bootstrap.sql
-- Passwords come from psql variables; nothing secret lives in this file. (The
-- SQL editor does not substitute :'var': replace the placeholders by hand there.)
--
-- Why schemas, not databases: a Supabase project is one database, and a
-- project per service would add about $10/month of compute each. Each service gets a role and a schema it owns, with search_path set
-- to that schema, so migrations, sqlc queries and goose's goose_db_version stay
-- unqualified. No role is granted USAGE on another's schema, so the services
-- cannot see each other's tables. A schema named "auth" would collide with
-- Supabase's own, hence the roundup_ prefix.
--
-- DSN per service, through the Supavisor pooler in session mode (port 5432:
-- IPv4 and supports pgx prepared statements; transaction mode 6543 does not):
--   postgres://roundup_auth.<project-ref>:<pw>@aws-0-ap-southeast-1.pooler.supabase.com:5432/postgres?sslmode=require&pool_max_conns=4
-- pool_max_conns is read only by pgxpool (the services). Leave it out of the
-- DSNs given to goose (the GitHub secrets deploy.yml uses), because goose would
-- send it to Postgres as a setting and Postgres rejects it.
--
-- Also disable the Data API (Project Settings, API): otherwise the public schema
-- is served over HTTP to anyone with the anon key.

CREATE ROLE roundup_auth  LOGIN PASSWORD :'auth_password';
CREATE ROLE roundup_user  LOGIN PASSWORD :'user_password';
CREATE ROLE roundup_event LOGIN PASSWORD :'event_password';
CREATE ROLE roundup_venue LOGIN PASSWORD :'venue_password';

-- Supabase's postgres is not a superuser, so it must be a member of a role to
-- create objects owned by it.
GRANT roundup_auth, roundup_user, roundup_event, roundup_venue TO postgres;

CREATE SCHEMA roundup_auth  AUTHORIZATION roundup_auth;
CREATE SCHEMA roundup_user  AUTHORIZATION roundup_user;
CREATE SCHEMA roundup_event AUTHORIZATION roundup_event;
CREATE SCHEMA roundup_venue AUTHORIZATION roundup_venue;

ALTER ROLE roundup_auth  SET search_path TO roundup_auth;
ALTER ROLE roundup_user  SET search_path TO roundup_user;
ALTER ROLE roundup_event SET search_path TO roundup_event;
ALTER ROLE roundup_venue SET search_path TO roundup_venue;
