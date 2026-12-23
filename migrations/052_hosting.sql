CREATE TABLE hosting_quotes (
 project_id text NOT NULL,
 id text NOT NULL,
 account_id text NOT NULL,
 account_version integer NOT NULL,
 user_id text NOT NULL REFERENCES users,
 provider text NOT NULL,
 quote_ref text NOT NULL,
 rate_version text NOT NULL,
 reserved bigint NOT NULL CHECK (reserved BETWEEN 1 AND 9007199254740991),
 valid_until timestamptz NOT NULL,
 expires_at timestamptz NOT NULL,
 unit_name text, max_units bigint, unit_price bigint,
 CHECK (num_nonnulls(unit_name,max_units,unit_price) IN (0,3)),
 CHECK (unit_name='quota' AND unit_price=1 AND max_units=reserved),
 PRIMARY KEY(project_id,id),
 FOREIGN KEY(project_id,account_id) REFERENCES channel_accounts
);

CREATE TABLE hosting_tasks (
 project_id text NOT NULL,
 id text NOT NULL,
 account_id text NOT NULL,
 user_id text NOT NULL REFERENCES users,
 provider text NOT NULL,
 rate_version text NOT NULL,
 reserved bigint NOT NULL CHECK (reserved > 0),
 charged bigint CHECK (charged BETWEEN 0 AND reserved),
 hold_ref text NOT NULL,
 status text NOT NULL CHECK (status IN ('pending','unknown','running','paused','stopped','rejected')),
 action text NOT NULL CHECK (action IN ('start','pause','resume','stop')),
 request_id text NOT NULL,
 previous_status text NOT NULL DEFAULT '',
 revision integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 expires_at timestamptz NOT NULL,
 finished_at timestamptz,
 unit_name text, max_units bigint, unit_price bigint, actual_units bigint,
 CHECK (num_nonnulls(unit_name,max_units,unit_price) IN (0,3)),
 CHECK (unit_name='quota' AND unit_price=1 AND max_units=reserved),
 CHECK (unit_name IS NULL OR (charged IS NULL)=(actual_units IS NULL)),
 CHECK (actual_units BETWEEN 0 AND max_units AND actual_units=charged),
 PRIMARY KEY(project_id,id),
 FOREIGN KEY(project_id,id) REFERENCES hosting_quotes,
 FOREIGN KEY(project_id,account_id) REFERENCES channel_accounts,
 FOREIGN KEY(project_id,hold_ref) REFERENCES credit_holds,
 UNIQUE(project_id,hold_ref),
 CHECK ((charged IS NULL) = (finished_at IS NULL)),
 CHECK ((status IN ('stopped','rejected')) = (charged IS NOT NULL))
);
CREATE UNIQUE INDEX hosting_one_active ON hosting_tasks(project_id,account_id) WHERE finished_at IS NULL;
CREATE INDEX hosting_latest ON hosting_tasks(project_id,account_id,created_at DESC);

CREATE TABLE hosting_events (
 id bigserial PRIMARY KEY,
 project_id text NOT NULL,
 task_id text NOT NULL,
 user_id text NOT NULL REFERENCES users,
 action text NOT NULL CHECK (action IN ('start','pause','resume','stop','reconcile')),
 status text NOT NULL CHECK (status IN ('pending','unknown','running','paused','stopped','rejected')),
 request_id text NOT NULL,
 receipt text NOT NULL DEFAULT '',
 charged bigint CHECK (charged >= 0),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 FOREIGN KEY(project_id,task_id) REFERENCES hosting_tasks
);
CREATE UNIQUE INDEX hosting_command ON hosting_events(project_id,request_id) WHERE status='pending';
CREATE INDEX hosting_timeline ON hosting_events(project_id,task_id,id DESC);
CREATE INDEX hosting_by_time ON hosting_events(project_id,created_at DESC);
