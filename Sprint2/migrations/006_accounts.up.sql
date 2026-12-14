BEGIN;
-- A standalone account is the supervisor. Other roles come from employee.
CREATE TABLE center_account (
 login text PRIMARY KEY CHECK(login ~ '^[a-z0-9._-]{3,48}$'),
 employee_id bigint UNIQUE REFERENCES employee(id),
 password_hash text NOT NULL,
 enabled boolean NOT NULL DEFAULT true
);
CREATE UNIQUE INDEX one_center_manager ON center_account ((1)) WHERE employee_id IS NULL;
CREATE TABLE center_session (
 digest bytea PRIMARY KEY,
 login text NOT NULL REFERENCES center_account(login) ON DELETE CASCADE ON UPDATE CASCADE,
 expires_at timestamptz NOT NULL
);
CREATE INDEX center_session_expiry ON center_session(expires_at);
CREATE INDEX center_session_login ON center_session(login);
COMMIT;
