-- A visitor can open a widget without creating a contact or unread task.
CREATE TABLE chat_visitors (
    project_id text NOT NULL REFERENCES projects(id),
    id text NOT NULL,
    token_hash bytea NOT NULL UNIQUE,
    name text NOT NULL,
    email text NOT NULL DEFAULT '',
    expires_at timestamptz NOT NULL DEFAULT (now() + interval '30 days'),
    PRIMARY KEY(project_id,id)
);
CREATE INDEX chat_visitor_expiry ON chat_visitors(expires_at);

CREATE TABLE chat_contacts (
    project_id text NOT NULL REFERENCES projects(id),
    id text NOT NULL,
    visitor_id text,
    name text NOT NULL,
    email text NOT NULL DEFAULT '',
    tags text[] NOT NULL DEFAULT '{}',
    note text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (project_id,id),
    UNIQUE(project_id,visitor_id),
    FOREIGN KEY (project_id,visitor_id) REFERENCES chat_visitors(project_id,id)
);

CREATE TABLE chat_conversations (
    project_id text NOT NULL REFERENCES projects(id),
    id text NOT NULL,
    contact_id text NOT NULL,
    status text NOT NULL DEFAULT 'unassigned' CHECK(status IN ('unassigned','open','closed','bot')),
    assignee_id text REFERENCES users(id),
    version bigint NOT NULL DEFAULT 1,
    archived boolean NOT NULL DEFAULT false,
    waiting_since timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (project_id,id),
    UNIQUE (project_id,contact_id),
    FOREIGN KEY (project_id,contact_id) REFERENCES chat_contacts(project_id,id),
    CHECK ((status <> 'open' OR assignee_id IS NOT NULL) AND
           (status <> 'unassigned' OR assignee_id IS NULL))
);
CREATE INDEX chat_queue ON chat_conversations(project_id,updated_at DESC,id);

-- A conversation can have many historical sessions but only one active session.
CREATE TABLE chat_sessions (
    project_id text NOT NULL,
    conversation_id text NOT NULL,
    id text NOT NULL,
    assignee_id text REFERENCES users(id),
    started_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    first_reply_at timestamptz,
    closed_at timestamptz,
    PRIMARY KEY(project_id,conversation_id,id),
    FOREIGN KEY (project_id,conversation_id) REFERENCES chat_conversations(project_id,id)
);
CREATE UNIQUE INDEX chat_active_session ON chat_sessions(project_id,conversation_id) WHERE closed_at IS NULL;

CREATE TABLE chat_messages (
    project_id text NOT NULL,
    conversation_id text NOT NULL,
    session_id text NOT NULL,
    id text NOT NULL,
    seq bigint GENERATED ALWAYS AS IDENTITY,
    kind text NOT NULL CHECK(kind IN ('incoming','outgoing','activity','note')),
    activity text NOT NULL DEFAULT '',
    body text NOT NULL CHECK(char_length(body) <= 5000),
    author text NOT NULL,
    user_id text REFERENCES users(id),
    client_id text,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(project_id,id),
    FOREIGN KEY (project_id,conversation_id,session_id) REFERENCES chat_sessions(project_id,conversation_id,id),
    CHECK ((kind='activity') = (client_id IS NULL)),
    CHECK ((kind='activity') = (activity <> '')),
    CHECK (kind='activity' OR ((kind='incoming') = (user_id IS NULL)))
);
-- Incoming deliveries have a NULL user. One visitor per thread.
CREATE UNIQUE INDEX chat_dedup ON chat_messages(project_id,conversation_id,coalesce(user_id,''),client_id)
    WHERE client_id IS NOT NULL;
CREATE INDEX chat_history ON chat_messages(project_id,conversation_id,seq);
CREATE INDEX chat_unread ON chat_messages(project_id,conversation_id,seq) WHERE kind='incoming';

CREATE TABLE chat_reads (
    project_id text NOT NULL,
    conversation_id text NOT NULL,
    user_id text NOT NULL,
    seen_seq bigint NOT NULL DEFAULT 0,
    muted boolean NOT NULL DEFAULT false,
    PRIMARY KEY(project_id,conversation_id,user_id),
    FOREIGN KEY (project_id,conversation_id) REFERENCES chat_conversations(project_id,id),
    FOREIGN KEY (project_id,user_id) REFERENCES members(project_id,user_id) ON DELETE CASCADE
);
