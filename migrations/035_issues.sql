CREATE TABLE issue_runs (
 project_id text NOT NULL,
 session_id text NOT NULL,
 request_id text NOT NULL,
 user_id text NOT NULL REFERENCES users(id),
 provider text NOT NULL,
 model text NOT NULL,
 quote text NOT NULL,
 status text NOT NULL CHECK(status IN ('running','unknown','rejected','success')),
 topic text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(project_id,request_id),
 FOREIGN KEY(project_id,session_id) REFERENCES chat_sessions(project_id,id),
 CHECK ((status='success')=(topic<>''))
);
CREATE UNIQUE INDEX issue_once ON issue_runs(project_id,session_id) WHERE status<>'rejected';
