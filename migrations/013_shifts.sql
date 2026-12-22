CREATE TABLE shift_definitions(
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
 color text NOT NULL CHECK (color ~ '^#[a-fA-F0-9]{6}$'),
 starts text NOT NULL CHECK (starts ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
 ends text NOT NULL CHECK (ends ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$' AND ends <> starts),
 PRIMARY KEY(project_id,id),
 UNIQUE(project_id,name)
);

CREATE TABLE roster_settings(
 project_id text PRIMARY KEY REFERENCES projects ON DELETE CASCADE,
 enforced boolean NOT NULL DEFAULT false,
 version bigint NOT NULL DEFAULT 0
);

CREATE TABLE roster_slots(
 project_id text NOT NULL,
 member_id text NOT NULL,
 work_day date NOT NULL,
 shift_id text NOT NULL,
 zone text NOT NULL,
 starts_at timestamptz NOT NULL,
 ends_at timestamptz NOT NULL CHECK (ends_at > starts_at),
 PRIMARY KEY(project_id,member_id,work_day),
 FOREIGN KEY(project_id,member_id) REFERENCES members(project_id,user_id) ON DELETE CASCADE,
 FOREIGN KEY(project_id,shift_id) REFERENCES shift_definitions(project_id,id)
);
CREATE INDEX roster_period ON roster_slots(project_id,work_day);
CREATE INDEX roster_intervals ON roster_slots(project_id,member_id,starts_at,ends_at);
CREATE INDEX roster_shift ON roster_slots(project_id,shift_id);

CREATE TABLE roster_presence(
 project_id text NOT NULL,
 member_id text NOT NULL,
 expires_at timestamptz NOT NULL,
 PRIMARY KEY(project_id,member_id),
 FOREIGN KEY(project_id,member_id) REFERENCES members(project_id,user_id) ON DELETE CASCADE
);
