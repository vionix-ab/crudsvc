-- Run as webapp_user. Prints PASS or FAIL for each check; changes nothing permanent.
--   psql -h localhost -U webapp_user -d webapp -f sql/03_verify_user.sql
SET client_min_messages = notice;

DO $$ BEGIN
  BEGIN EXECUTE 'DROP TABLE app.users';
    RAISE NOTICE 'FAIL drop table was allowed';
  EXCEPTION WHEN insufficient_privilege THEN RAISE NOTICE 'PASS cannot drop tables'; END;

  BEGIN EXECUTE 'CREATE TABLE app.t_probe (x int)';
    RAISE NOTICE 'FAIL create table was allowed';
  EXCEPTION WHEN insufficient_privilege THEN RAISE NOTICE 'PASS cannot create tables in app'; END;

  BEGIN EXECUTE 'CREATE TABLE audit.t_probe (x int)';
    RAISE NOTICE 'FAIL create table was allowed';
  EXCEPTION WHEN insufficient_privilege THEN RAISE NOTICE 'PASS cannot create tables in audit'; END;

  BEGIN EXECUTE 'UPDATE audit.events SET actor = actor';
    RAISE NOTICE 'FAIL audit update was allowed';
  EXCEPTION WHEN insufficient_privilege THEN RAISE NOTICE 'PASS cannot update audit rows'; END;

  BEGIN EXECUTE 'DELETE FROM audit.events';
    RAISE NOTICE 'FAIL audit delete was allowed';
  EXCEPTION WHEN insufficient_privilege THEN RAISE NOTICE 'PASS cannot delete audit rows'; END;

  BEGIN EXECUTE 'ALTER TABLE app.users ADD COLUMN x int';
    RAISE NOTICE 'FAIL alter table was allowed';
  EXCEPTION WHEN insufficient_privilege THEN RAISE NOTICE 'PASS cannot alter tables'; END;

  BEGIN EXECUTE $q$INSERT INTO app.users (email, full_name, status, created_by, modified_by)
                    VALUES ('x@example.com','X','root','probe','probe')$q$;
    RAISE NOTICE 'FAIL bad status accepted';
  EXCEPTION WHEN check_violation THEN RAISE NOTICE 'PASS bad status rejected'; END;

  BEGIN EXECUTE $q$INSERT INTO app.users (email, full_name, created_by, modified_by)
                    VALUES ('ann@example.com','Dup','probe','probe')$q$;
    RAISE NOTICE 'FAIL duplicate email accepted';
  EXCEPTION WHEN unique_violation THEN RAISE NOTICE 'PASS duplicate email rejected'; END;
END $$;

-- Allowed operations, rolled back so nothing is kept.
BEGIN;
UPDATE app.users SET full_name = 'Ann Archer-Probe', modified_by = 'verify' WHERE email = 'ann@example.com';
SELECT email, created_by, modified_by, modified_at > created_at AS modified_after_created
  FROM app.users WHERE email = 'ann@example.com';
ROLLBACK;
