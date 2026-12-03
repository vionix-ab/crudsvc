-- Run as webapp_user:
--   psql -h localhost -U webapp_user -d webapp -v ON_ERROR_STOP=1 -f sql/02_user_seed.sql
-- Every value is passed as a parameter of a prepared statement, never pasted into SQL text.
-- Each call inserts the user AND its audit event in ONE statement, so both succeed or neither does.
\set ON_ERROR_STOP on

PREPARE add_user (text, text, text, text) AS
WITH ins AS (
    INSERT INTO app.users (email, full_name, status, created_by, modified_by)
    VALUES (lower(btrim($1)), btrim($2), $3, $4, $4)
    RETURNING *
)
INSERT INTO audit.events (action, table_name, row_id, actor, new_data, created_by)
SELECT 'create', 'app.users', user_id, $4, to_jsonb(ins), $4 FROM ins;

--            email              full name         status     actor
EXECUTE add_user('ann@example.com',  'Ann Archer',     'active',    'seed');
EXECUTE add_user('bob@example.com',  'Bob Bellamy',    'active',    'seed');
EXECUTE add_user('cara@example.com', 'Cara Castellan', 'suspended', 'seed');

DEALLOCATE add_user;

SELECT email, full_name, status, created_by, created_at FROM app.users ORDER BY created_at, email;
SELECT action, table_name, actor, created_at FROM audit.events ORDER BY event_id;
