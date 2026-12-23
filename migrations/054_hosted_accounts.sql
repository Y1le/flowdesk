-- Retain the disconnect reference while the provider cannot confirm its outcome.
ALTER TABLE channel_accounts ADD COLUMN disconnect_ref text NOT NULL DEFAULT '';

CREATE TABLE hosted_authorizations (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 user_id text NOT NULL REFERENCES users,
 channel text NOT NULL CHECK(channel IN ('whatsapp','line')),
 provider text NOT NULL,
 state_hash text NOT NULL,
 account_id text,
 account_version integer,
 status text NOT NULL DEFAULT 'waiting' CHECK(status IN ('waiting','unknown','cancelling','cancelled','linked','denied','expired')),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 expires_at timestamptz NOT NULL DEFAULT clock_timestamp()+interval '10 minutes',
 PRIMARY KEY(project_id,id),
 FOREIGN KEY(project_id,account_id) REFERENCES channel_accounts
);
CREATE UNIQUE INDEX hosted_pending ON hosted_authorizations(project_id,user_id,channel)
 WHERE status IN ('waiting','unknown','cancelling');
