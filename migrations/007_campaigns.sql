-- Drafts have no delivery state or reference to outbound jobs.
CREATE TABLE campaign_drafts (
    project_id text NOT NULL REFERENCES projects(id),
    id text NOT NULL,
    request_id text NOT NULL,
    created_by text NOT NULL REFERENCES users(id),
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 120),
    body text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 5000),
    tag text NOT NULL DEFAULT '',
    planned_at timestamptz,
    version integer NOT NULL DEFAULT 1,
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(project_id,id),
    UNIQUE(project_id,created_by,request_id)
);
CREATE INDEX campaign_draft_list ON campaign_drafts(project_id,updated_at DESC);
