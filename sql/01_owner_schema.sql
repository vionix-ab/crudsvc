-- Run as webapp_owner:
--   psql -h localhost -U webapp_owner -d webapp -v ON_ERROR_STOP=1 -f sql/01_owner_schema.sql
-- Assumes the guide's setup (steps 2.3-2.4): schema app exists and
-- webapp_user already receives CRUD on future tables in app by default.
BEGIN;

CREATE SCHEMA IF NOT EXISTS app AUTHORIZATION webapp_owner;   -- user details
CREATE SCHEMA IF NOT EXISTS audit AUTHORIZATION webapp_owner; -- audit records

CREATE TABLE app.users (
    user_id     uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    email       text        NOT NULL UNIQUE CHECK (length(email) BETWEEN 3 AND 254),
    full_name   text        NOT NULL CHECK (length(full_name) BETWEEN 1 AND 200),
    status      text        NOT NULL DEFAULT 'active' CHECK (status IN ('active','suspended')),
    created_by  text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    modified_by text        NOT NULL,
    modified_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE audit.events (
    event_id    bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    action      text        NOT NULL CHECK (action IN ('create','update','delete')),
    table_name  text        NOT NULL,
    row_id      uuid        NOT NULL,
    actor       text        NOT NULL,
    old_data    jsonb,
    new_data    jsonb,
    created_by  text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    modified_by text,       -- audit rows are append-only, so these stay NULL
    modified_at timestamptz
);
CREATE INDEX events_table_row_idx ON audit.events (table_name, row_id);
CREATE INDEX events_created_at_idx ON audit.events (created_at);

-- Keep modified_at honest and stop clients forging created_*.
CREATE FUNCTION app.touch_modified() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
    NEW.created_by  := OLD.created_by;
    NEW.created_at  := OLD.created_at;
    NEW.modified_at := now();
    RETURN NEW;
END $$;
CREATE TRIGGER users_touch BEFORE UPDATE ON app.users
    FOR EACH ROW EXECUTE FUNCTION app.touch_modified();

-- Audit rows can never be changed or removed.
CREATE FUNCTION audit.block_changes() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
    RAISE EXCEPTION 'audit.events is append-only';
END $$;
CREATE TRIGGER events_immutable BEFORE UPDATE OR DELETE ON audit.events
    FOR EACH ROW EXECUTE FUNCTION audit.block_changes();

REVOKE ALL ON FUNCTION app.touch_modified(), audit.block_changes() FROM PUBLIC;

-- Privileges for webapp_user.
-- app.users: SELECT/INSERT/UPDATE/DELETE already come from the default privileges
-- set in the guide; the explicit grant below makes this script self-contained.
GRANT USAGE ON SCHEMA app, audit TO webapp_user;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.users TO webapp_user;
-- audit.events: append and read only. No UPDATE, no DELETE.
GRANT SELECT, INSERT ON audit.events TO webapp_user;

COMMIT;
