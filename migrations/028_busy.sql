ALTER TABLE online_intervals ADD CONSTRAINT online_member_interval UNIQUE(project_id,member_id,id);

CREATE TABLE busy_intervals(
 project_id text NOT NULL,
 member_id text NOT NULL,
 online_id bigint NOT NULL,
 id text NOT NULL,
 start_request text NOT NULL,
 end_request text,
 zone text NOT NULL,
 start_day date NOT NULL,
 started_at timestamptz NOT NULL,
 ended_at timestamptz,
 reason text NOT NULL CHECK(char_length(reason) BETWEEN 1 AND 64),
 note text NOT NULL CHECK(char_length(note)<=500),
 PRIMARY KEY(project_id,id),
 FOREIGN KEY(project_id,member_id,online_id) REFERENCES online_intervals(project_id,member_id,id) ON DELETE CASCADE,
 UNIQUE(project_id,member_id,start_request),
 UNIQUE(project_id,member_id,end_request),
 CHECK((ended_at IS NULL)=(end_request IS NULL) AND (ended_at IS NULL OR ended_at>=started_at))
);
CREATE UNIQUE INDEX busy_once_per_online_interval ON busy_intervals(online_id) WHERE ended_at IS NULL;
CREATE INDEX busy_start_day ON busy_intervals(project_id,start_day,member_id,started_at DESC);
