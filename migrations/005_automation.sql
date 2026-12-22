CREATE TABLE automation_rules (
  project_id text NOT NULL REFERENCES projects(id),
  id text NOT NULL,
  created_by text NOT NULL REFERENCES users(id),
  request_id text NOT NULL CHECK (char_length(request_id) BETWEEN 1 AND 128),
  name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  keyword text NOT NULL CHECK (char_length(keyword) BETWEEN 1 AND 100),
  action text NOT NULL CHECK (action IN ('reply','note','tag')),
  value text NOT NULL CHECK (char_length(value) BETWEEN 1 AND CASE WHEN action='tag' THEN 32 ELSE 5000 END),
  enabled boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  deleted_at timestamptz,
  PRIMARY KEY(project_id,id),
  UNIQUE(project_id,created_by,request_id)
);
CREATE INDEX automation_enabled ON automation_rules(project_id,created_at,id)
   WHERE enabled AND deleted_at IS NULL;

CREATE TABLE automation_runs (
  project_id text NOT NULL,
  rule_id text NOT NULL,
  incoming_id text NOT NULL,
  output_id text,
  outcome text NOT NULL CHECK (outcome IN ('applied','tag_limit','reply_already_sent')),
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY(project_id,rule_id,incoming_id),
  FOREIGN KEY(project_id,rule_id) REFERENCES automation_rules(project_id,id),
  FOREIGN KEY(project_id,incoming_id) REFERENCES chat_messages(project_id,id),
  FOREIGN KEY(project_id,output_id) REFERENCES chat_messages(project_id,id)
);
CREATE INDEX automation_recent ON automation_runs(project_id,rule_id,created_at DESC);
