CREATE TABLE followups (
    project_id text NOT NULL REFERENCES projects(id),
    id text NOT NULL,
    request_id text NOT NULL,
    request_hash text NOT NULL,
    created_by text NOT NULL REFERENCES users(id),
    assignee_id text NOT NULL REFERENCES users(id),
    conversation_id text,
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 150),
    note text NOT NULL CHECK (char_length(note) <= 500),
    category text NOT NULL CHECK (category IN ('contract','birthday','visit','meeting','renewal','other')),
    recurrence text NOT NULL CHECK (recurrence IN ('none','weekly','monthly','yearly')),
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    remind_minutes integer NOT NULL CHECK (remind_minutes IN (0,15,60,240,1440,4320,10080)),
    dismissed_at timestamptz,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','completed','cancelled')),
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    PRIMARY KEY (project_id,id),
    UNIQUE (project_id,created_by,request_id),
    FOREIGN KEY (project_id,conversation_id) REFERENCES chat_conversations(project_id,id),
    CHECK (ends_at > starts_at)
);
CREATE INDEX followups_calendar ON followups(project_id, starts_at, id) WHERE deleted_at IS NULL;
CREATE INDEX followups_due ON followups(project_id, assignee_id, starts_at)
    WHERE status='pending' AND dismissed_at IS NULL AND deleted_at IS NULL AND remind_minutes >= 0;
