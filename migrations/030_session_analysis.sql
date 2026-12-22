CREATE TABLE analysis_categories (
 project_id text NOT NULL REFERENCES projects(id),
 id text NOT NULL,
 main text NOT NULL CHECK (char_length(main) BETWEEN 1 AND 64),
 sub text NOT NULL CHECK (char_length(sub) BETWEEN 1 AND 64),
 enabled boolean NOT NULL DEFAULT true,
 version integer NOT NULL DEFAULT 1 CHECK(version>0),
 PRIMARY KEY(project_id,id),
 UNIQUE(project_id,main,sub)
);

-- Preserve the wording at the time of each manual annotation.
CREATE TABLE session_annotations (
 project_id text NOT NULL,
 session_id text NOT NULL,
 version integer NOT NULL CHECK(version>0),
 actor_id text NOT NULL REFERENCES users(id),
 evidence_id text NOT NULL,
 category_id text NOT NULL,
 main text NOT NULL,
 sub text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('app','game','platform')),
 subject text NOT NULL CHECK(char_length(subject) BETWEEN 1 AND 120),
 sentiment text NOT NULL CHECK(sentiment IN ('positive','neutral','negative')),
 reason text NOT NULL CHECK(char_length(reason) BETWEEN 1 AND 2000),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,session_id,version),
 FOREIGN KEY(project_id,session_id) REFERENCES chat_sessions(project_id,id),
 FOREIGN KEY(project_id,evidence_id) REFERENCES chat_messages(project_id,id),
 FOREIGN KEY(project_id,category_id) REFERENCES analysis_categories(project_id,id)
);
