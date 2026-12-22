CREATE TABLE efficiency_parameters(
 project_id text PRIMARY KEY REFERENCES projects ON DELETE CASCADE,
 hourly_cents integer NOT NULL CHECK(hourly_cents BETWEEN 0 AND 100000000),
 classification_seconds integer NOT NULL CHECK(classification_seconds BETWEEN 0 AND 86400),
 day_minutes integer NOT NULL CHECK(day_minutes BETWEEN 1 AND 1440),
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL REFERENCES users,
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX stage_ai_report_period ON stage_ai_jobs(project_id,updated_at);
