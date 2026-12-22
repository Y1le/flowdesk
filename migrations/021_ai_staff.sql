CREATE TABLE ai_staff (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 name text NOT NULL,
 language text NOT NULL,
 instructions text NOT NULL,
 handoff text NOT NULL,
 libraries text[] NOT NULL,
 enabled boolean NOT NULL,
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,id)
);

CREATE TABLE ai_staff_runs (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 request_id text NOT NULL,
 staff_id text NOT NULL,
 staff_version integer NOT NULL,
 user_id text NOT NULL REFERENCES users,
 provider text NOT NULL,
 model text NOT NULL,
 mode text NOT NULL CHECK(mode IN ('byok','platform')),
 rate text NOT NULL,
 credits bigint NOT NULL CHECK(credits >= 0),
 sources jsonb NOT NULL,
 status text NOT NULL CHECK(status IN ('running','blocked','success','rejected','unknown')),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,request_id)
);
CREATE INDEX ai_staff_recent ON ai_staff_runs(project_id,created_at DESC);
