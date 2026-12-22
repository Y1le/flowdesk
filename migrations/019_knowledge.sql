CREATE TABLE knowledge_entries (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 library text NOT NULL,
 kind text NOT NULL CHECK (kind IN ('document','faq')),
 title text NOT NULL,
 body text NOT NULL,
 enabled boolean NOT NULL,
 version integer NOT NULL DEFAULT 1,
 editor text NOT NULL REFERENCES users,
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,id)
);
CREATE INDEX knowledge_list ON knowledge_entries(project_id,enabled,updated_at DESC);

CREATE TABLE knowledge_versions (
 project_id text NOT NULL,
 id text NOT NULL,
 version integer NOT NULL,
 library text NOT NULL,
 kind text NOT NULL,
 title text NOT NULL,
 body text NOT NULL,
 enabled boolean NOT NULL,
 editor text NOT NULL REFERENCES users,
 updated_at timestamptz NOT NULL,
 PRIMARY KEY(project_id,id,version),
 FOREIGN KEY(project_id,id) REFERENCES knowledge_entries ON DELETE CASCADE
);

CREATE TABLE knowledge_questions (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 library text NOT NULL,
 title text NOT NULL,
 body text NOT NULL,
 author text NOT NULL REFERENCES users,
 status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected')),
 response text NOT NULL DEFAULT '',
 reviewer text REFERENCES users,
 entry_id text,
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,id),
 CHECK ((status='approved')=(entry_id IS NOT NULL)),
 CHECK ((status='pending')=(reviewer IS NULL))
);
CREATE INDEX knowledge_queue ON knowledge_questions(project_id,status,updated_at DESC);
