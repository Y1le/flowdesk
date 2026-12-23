CREATE TABLE diversion_links (
 id text PRIMARY KEY,
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 name text NOT NULL,
 enabled boolean NOT NULL,
 targets text[] NOT NULL CHECK(cardinality(targets) BETWEEN 1 AND 50),
 version integer NOT NULL DEFAULT 1,
 last_target text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX diversion_by_project ON diversion_links(project_id,updated_at DESC);
CREATE TABLE diversion_revisions (
 link_id text NOT NULL REFERENCES diversion_links ON DELETE CASCADE,
 version integer NOT NULL,
 actor_id text NOT NULL REFERENCES users,
 name text NOT NULL,
 enabled boolean NOT NULL,
 targets text[] NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(link_id,version)
);
CREATE TABLE diversion_hits (
 link_id text NOT NULL REFERENCES diversion_links ON DELETE CASCADE,
 target text NOT NULL,
 country text NOT NULL,
 day date NOT NULL,
 clicks bigint NOT NULL DEFAULT 1,
 PRIMARY KEY(link_id,day,target,country)
);
