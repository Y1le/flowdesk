CREATE TABLE quality_labels (
    project_id text NOT NULL REFERENCES projects(id),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 32),
    enabled boolean NOT NULL DEFAULT true,
    version integer NOT NULL DEFAULT 1 CHECK (version>0),
    PRIMARY KEY(project_id,name)
);

CREATE TABLE quality_events (
    project_id text NOT NULL,
    session_id text NOT NULL,
    version integer NOT NULL CHECK (version > 0),
    action text NOT NULL CHECK (action IN ('score','dispute','review')),
    actor_id text NOT NULL REFERENCES users(id),
    assignee_id text NOT NULL REFERENCES users(id),
    evidence_id text NOT NULL,
    score smallint NOT NULL CHECK (score BETWEEN 0 AND 100),
    result text NOT NULL CHECK (result IN ('pass','fail')),
    labels text[] NOT NULL DEFAULT '{}' CHECK (cardinality(labels) <= 20),
    reason text NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 2000),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (project_id,session_id,version),
    FOREIGN KEY (project_id,session_id) REFERENCES chat_sessions(project_id,id),
    FOREIGN KEY (project_id,evidence_id) REFERENCES chat_messages(project_id,id),
    CHECK ((version=1)=(action='score')),
    CHECK (action<>'dispute' OR actor_id=assignee_id)
);
CREATE UNIQUE INDEX quality_dispute_once ON quality_events(project_id,session_id) WHERE action='dispute';
