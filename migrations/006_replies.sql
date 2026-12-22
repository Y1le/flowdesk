CREATE TABLE canned_replies (
    project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
    id text NOT NULL,
    title text NOT NULL CHECK (length(title) BETWEEN 1 AND 100),
    category text NOT NULL DEFAULT '' CHECK (length(category) <= 64),
    body text NOT NULL CHECK (length(body) BETWEEN 1 AND 5000),
    edited_by text NOT NULL REFERENCES users,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, id)
);

CREATE UNIQUE INDEX canned_replies_name ON canned_replies(project_id, lower(title));
