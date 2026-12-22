ALTER TABLE chat_sessions
    ADD CONSTRAINT chat_session_lookup UNIQUE (project_id,id),
    ADD COLUMN session_note text NOT NULL DEFAULT '' CHECK(char_length(session_note)<=2000),
    ADD COLUMN session_tags text[] NOT NULL DEFAULT '{}',
    ADD COLUMN labels_version bigint NOT NULL DEFAULT 1,
    ADD COLUMN rating smallint CHECK (rating BETWEEN 1 AND 5),
    ADD COLUMN feedback text NOT NULL DEFAULT '' CHECK(char_length(feedback)<=1000),
    ADD COLUMN rated_at timestamptz,
    ADD CONSTRAINT chat_rating_closed CHECK (
        (rating IS NULL AND rated_at IS NULL AND feedback='') OR
        (rating IS NOT NULL AND rated_at IS NOT NULL AND closed_at IS NOT NULL)
    );

CREATE INDEX chat_session_start ON chat_sessions(project_id,started_at DESC,id DESC);
CREATE INDEX chat_session_messages ON chat_messages(project_id,session_id,seq);

CREATE TABLE session_transfers (
    project_id text NOT NULL,
    session_id text NOT NULL,
    seq bigint GENERATED ALWAYS AS IDENTITY,
    from_id text NOT NULL REFERENCES users(id),
    to_id text NOT NULL REFERENCES users(id),
    operator_id text NOT NULL REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (project_id,session_id,seq),
    FOREIGN KEY (project_id,session_id) REFERENCES chat_sessions(project_id,id),
    CHECK (from_id<>to_id)
);
