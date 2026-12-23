CREATE TABLE alert_rules(
 project_id text NOT NULL REFERENCES projects(id),
 metric text NOT NULL CHECK(metric IN ('unassigned','first_wait')),
 enabled boolean NOT NULL DEFAULT false,
 threshold integer NOT NULL CHECK(threshold BETWEEN 1 AND 100000),
 version integer NOT NULL DEFAULT 1,
 checked_at timestamptz,
 last_value integer,
 PRIMARY KEY(project_id,metric)
);
CREATE TABLE alert_incidents(
 project_id text NOT NULL,
 id text NOT NULL,
 metric text NOT NULL,
 threshold integer NOT NULL,
 initial_value integer NOT NULL,
 peak_value integer NOT NULL,
 opened_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 ack_by text REFERENCES users(id),
 ack_at timestamptz,
 ended_at timestamptz,
 end_value integer,
 end_reason text CHECK(end_reason IN ('recovered','disabled')),
 PRIMARY KEY(project_id,id),
 FOREIGN KEY(project_id,metric) REFERENCES alert_rules(project_id,metric),
 CHECK ((ack_by IS NULL)=(ack_at IS NULL)),
 CHECK ((ended_at IS NULL)=(end_reason IS NULL) AND (ended_at IS NULL)=(end_value IS NULL))
);
CREATE UNIQUE INDEX alert_open ON alert_incidents(project_id,metric) WHERE ended_at IS NULL;
CREATE INDEX alert_history ON alert_incidents(project_id,ended_at DESC,id) WHERE ended_at IS NOT NULL;
