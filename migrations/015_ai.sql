CREATE TABLE ai_settings (
 project_id text PRIMARY KEY REFERENCES projects ON DELETE CASCADE,
 version integer NOT NULL CHECK (version > 0),
 mode text NOT NULL CHECK (mode IN ('disabled','platform','byok')),
 model text NOT NULL,
 key_cipher bytea,
 CHECK ((mode = 'disabled') = (model = '')),
 CHECK ((mode = 'byok') = (key_cipher IS NOT NULL))
);

CREATE TABLE ai_probes (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 request_id text NOT NULL,
 user_id text NOT NULL REFERENCES users,
 version integer NOT NULL,
 mode text NOT NULL CHECK (mode IN ('platform','byok')),
 model text NOT NULL,
 status text NOT NULL CHECK (status IN ('running','blocked','success','rejected','unknown')),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY (project_id,request_id)
);
CREATE INDEX ai_probes_recent ON ai_probes(project_id,created_at DESC);
