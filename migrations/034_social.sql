CREATE TABLE social_posts (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 creator text NOT NULL REFERENCES users,
 request_id text NOT NULL,
 title text NOT NULL,
 body text NOT NULL,
 attachments text[] NOT NULL,
 planned_at timestamptz,
 status text NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','scheduled','publishing','published','attention')),
 issue text NOT NULL DEFAULT '' CHECK(issue IN ('','authorization','attachment','unknown','rejected')),
 account text,
 queued_by text REFERENCES users,
 receipt text,
 version integer NOT NULL DEFAULT 1 CHECK(version>0),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 deleted_at timestamptz,
 PRIMARY KEY(project_id,id),
 UNIQUE(project_id,creator,request_id),
 CHECK ((status='draft')=(account IS NULL)),
 CHECK ((status='draft')=(queued_by IS NULL)),
 CHECK ((status='attention')=(issue<>'')),
 CHECK ((status='published')=(receipt IS NOT NULL)),
 CHECK (deleted_at IS NULL OR status='draft')
);
CREATE INDEX social_recent ON social_posts(project_id,updated_at DESC,id) WHERE deleted_at IS NULL;
CREATE INDEX social_due ON social_posts(planned_at) WHERE status='scheduled';
