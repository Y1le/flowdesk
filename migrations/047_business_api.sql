CREATE TABLE business_api_tools (
    project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
    id text NOT NULL,
    name text NOT NULL,
    description text NOT NULL,
    destination text NOT NULL,
    endpoint text NOT NULL DEFAULT '',
    authorized boolean NOT NULL DEFAULT false,
    access text NOT NULL CHECK (access IN ('read','write')),
    parameters jsonb NOT NULL CHECK (jsonb_typeof(parameters) = 'array'),
    timeout_ms integer NOT NULL CHECK (timeout_ms BETWEEN 100 AND 10000),
    enabled boolean NOT NULL,
    deleted boolean NOT NULL DEFAULT false CHECK (NOT deleted OR NOT enabled),
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id,id),
    CHECK ((endpoint='' AND NOT authorized) OR (endpoint<>'' AND authorized=enabled))
);
CREATE UNIQUE INDEX business_api_name ON business_api_tools(project_id,lower(name)) WHERE NOT deleted;

CREATE TABLE business_api_versions (
    project_id text NOT NULL,
    tool_id text NOT NULL,
    version integer NOT NULL,
    snapshot jsonb NOT NULL,
    editor text NOT NULL REFERENCES users,
    request_id text NOT NULL,
    fingerprint text NOT NULL,
    PRIMARY KEY (project_id,tool_id,version),
    UNIQUE (project_id,request_id),
    FOREIGN KEY (project_id,tool_id) REFERENCES business_api_tools ON DELETE CASCADE
);

CREATE TABLE business_api_runs (
    project_id text NOT NULL,
    request_id text NOT NULL,
    tool_id text NOT NULL,
    version integer NOT NULL,
    actor text NOT NULL REFERENCES users,
    fingerprint text NOT NULL,
    status text NOT NULL CHECK (status IN ('approved','running','succeeded','rejected','unknown')),
    reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    approved_at timestamptz,
    started_at timestamptz,
    finished_at timestamptz,
    PRIMARY KEY (project_id,request_id),
    FOREIGN KEY (project_id,tool_id,version) REFERENCES business_api_versions ON DELETE CASCADE
);
CREATE INDEX business_api_recent ON business_api_runs(project_id,created_at DESC,request_id DESC);

-- An interrupted worker can never turn an old reservation into a retry.
CREATE VIEW business_api_history AS
SELECT r.project_id,r.request_id,r.tool_id,r.version,r.actor,r.fingerprint,
       r.created_at,r.approved_at,r.started_at,r.finished_at,
       CASE WHEN r.status='approved' AND r.approved_at + interval '5 minutes' <= statement_timestamp() THEN 'expired'
            WHEN r.status='approved' AND (t.version<>r.version OR NOT t.enabled) THEN 'revoked'
            WHEN r.status='running' AND r.started_at + interval '30 seconds' <= statement_timestamp() THEN 'unknown'
            ELSE r.status END AS status,
       CASE WHEN r.status='running' AND r.started_at + interval '30 seconds' <= statement_timestamp() THEN 'interrupted'
            ELSE r.reason END AS reason
FROM business_api_runs r JOIN business_api_tools t ON t.project_id=r.project_id AND t.id=r.tool_id;
