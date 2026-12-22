CREATE TABLE materials (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 creator text NOT NULL REFERENCES users,
 name text NOT NULL,
 category text NOT NULL DEFAULT '',
 description text NOT NULL DEFAULT '',
 filename text NOT NULL,
 format text NOT NULL,
 kind text NOT NULL CHECK (kind IN ('image','video','file')),
 size integer NOT NULL CHECK (size BETWEEN 1 AND 20971520),
 payload bytea NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 0 CHECK (version >= 0),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 knowledge_id text,
 knowledge_version integer NOT NULL DEFAULT 0,
 PRIMARY KEY(project_id,id),
 CHECK ((knowledge_id IS NULL) = (knowledge_version=0)),
 CHECK ((version=0 AND octet_length(payload)<size) OR (version>0 AND octet_length(payload)=size))
);
CREATE INDEX materials_project ON materials(project_id,updated_at DESC,id) WHERE version>0;
