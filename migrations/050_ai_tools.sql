CREATE TABLE ai_tool_settings (
 project_id text PRIMARY KEY REFERENCES projects ON DELETE CASCADE,
 owner_id text NOT NULL REFERENCES users,
 enabled boolean NOT NULL,
 version integer NOT NULL DEFAULT 1,
 policy jsonb NOT NULL,
 quote text NOT NULL,
 authorized_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 spent bigint NOT NULL DEFAULT 0 CHECK (spent >= 0),
 frozen bigint NOT NULL DEFAULT 0 CHECK (frozen >= 0),
 calls bigint NOT NULL DEFAULT 0 CHECK (calls >= 0)
);

CREATE TABLE ai_tool_runs (
 project_id text NOT NULL,
 request_id text NOT NULL,
 fingerprint text NOT NULL,
 conversation_id text NOT NULL,
 session_id text NOT NULL,
 user_id text NOT NULL REFERENCES users,
 settings_version integer NOT NULL,
 tool text NOT NULL,
 automatic boolean NOT NULL,
 provider text NOT NULL,
 model text NOT NULL,
 mode text NOT NULL CHECK (mode IN ('platform','byok')),
 rate text NOT NULL,
 credits bigint NOT NULL CHECK (credits >= 0),
 status text NOT NULL CHECK (status IN ('running','success','rejected','unknown','superseded')),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,request_id),
 FOREIGN KEY(project_id,conversation_id,session_id) REFERENCES chat_sessions(project_id,conversation_id,id)
);
CREATE INDEX ai_tool_recent ON ai_tool_runs(project_id,created_at DESC);
