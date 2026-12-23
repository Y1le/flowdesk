CREATE TABLE tiktok_report_accounts (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 external_id text NOT NULL UNIQUE,
 display_name text NOT NULL,
 active boolean NOT NULL,
 checked_at timestamptz NOT NULL,
 PRIMARY KEY(project_id,id)
);

CREATE TABLE tiktok_daily_snapshots (
 project_id text NOT NULL,
 account_id text NOT NULL,
 day date NOT NULL,
 observed_at timestamptz NOT NULL,
 followers bigint CHECK (followers BETWEEN 0 AND 9007199254740991),
 following bigint CHECK (following BETWEEN 0 AND 9007199254740991),
 likes bigint CHECK (likes BETWEEN 0 AND 9007199254740991),
 videos bigint CHECK (videos BETWEEN 0 AND 9007199254740991),
 PRIMARY KEY(project_id,account_id,day),
 FOREIGN KEY(project_id,account_id) REFERENCES tiktok_report_accounts ON DELETE CASCADE,
 CHECK (day=(observed_at AT TIME ZONE 'UTC')::date),
 CHECK (num_nonnulls(followers,following,likes,videos)>0)
);
CREATE INDEX tiktok_daily_report ON tiktok_daily_snapshots(project_id,day);
