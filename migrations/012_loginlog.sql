CREATE TABLE login_events (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 user_id text NOT NULL REFERENCES users,
 name text NOT NULL,
 mode text NOT NULL CHECK (mode IN ('login','register','sandbox')),
 success boolean NOT NULL,
 platform text NOT NULL CHECK (platform IN ('desktop','mobile','other')),
 browser text NOT NULL,
 network text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT statement_timestamp()
);
CREATE INDEX login_events_project ON login_events(project_id,created_at DESC,id DESC);
CREATE INDEX login_events_member ON login_events(project_id,user_id,created_at DESC,id DESC);
