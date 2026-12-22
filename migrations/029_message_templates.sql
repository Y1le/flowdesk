CREATE TABLE message_templates (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 created_by text NOT NULL REFERENCES users,
 request_id text NOT NULL,
 template jsonb,
 version integer NOT NULL DEFAULT 1 CHECK (version>0),
 status text NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','pending','approved','rejected','paused','disabled')),
 remote_id text,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 deleted_at timestamptz,
 PRIMARY KEY(project_id,id),
 UNIQUE(project_id,created_by,request_id),
 CHECK ((deleted_at IS NULL)=(template IS NOT NULL)),
 CHECK (deleted_at IS NULL OR status='draft'),
 CHECK ((status='draft')=(remote_id IS NULL))
);
CREATE INDEX message_template_recent ON message_templates(project_id,updated_at DESC,id) WHERE deleted_at IS NULL;
