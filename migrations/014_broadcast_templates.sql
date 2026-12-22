CREATE TABLE broadcast_templates (
    project_id text NOT NULL REFERENCES projects(id),
    id text NOT NULL,
    created_by text NOT NULL REFERENCES users(id),
    request_id text NOT NULL,
    category text NOT NULL CHECK (category IN ('marketing','promotion','return','notice')),
    language text NOT NULL,
    disabled boolean NOT NULL DEFAULT false,
    title text,
    body text,
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    deleted_at timestamptz,
    PRIMARY KEY(project_id,id),
    UNIQUE(project_id,created_by,request_id),
    CHECK ((deleted_at IS NULL AND title IS NOT NULL AND body IS NOT NULL
            AND char_length(title) BETWEEN 1 AND 128 AND char_length(body) BETWEEN 1 AND 4096)
        OR (deleted_at IS NOT NULL AND title IS NULL AND body IS NULL))
);
CREATE UNIQUE INDEX broadcast_template_title ON broadcast_templates(project_id,lower(title)) WHERE deleted_at IS NULL;

ALTER TABLE campaign_drafts ADD COLUMN variants jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(variants)='array');
CREATE INDEX campaign_template_usage ON campaign_drafts USING gin (variants jsonb_path_ops);
