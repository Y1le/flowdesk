CREATE TABLE project_digests(
 project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 id text NOT NULL,
 request_id text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('day','week','custom','scheduled')),
 first_day date NOT NULL,
 last_day date NOT NULL CHECK(last_day BETWEEN first_day AND first_day+365),
 zone text NOT NULL,
 snapshot jsonb NOT NULL,
 notes text NOT NULL DEFAULT '' CHECK(char_length(notes)<=10000),
 version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(project_id,id),
 UNIQUE(project_id,request_id)
);
CREATE INDEX project_digests_history ON project_digests(project_id,created_at DESC,id DESC);

CREATE TABLE digest_schedule(
 project_id text PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
 enabled boolean NOT NULL DEFAULT false,
 weekday integer NOT NULL CHECK(weekday BETWEEN 1 AND 7),
 local_time time NOT NULL,
 changed_at timestamptz NOT NULL DEFAULT now(),
 last_week date,
 version integer NOT NULL DEFAULT 1
);
