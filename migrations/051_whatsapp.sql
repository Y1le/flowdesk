CREATE TABLE channel_accounts(
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 channel text NOT NULL CHECK(channel IN ('whatsapp','line','whatsapp_api')),
 provider text NOT NULL,
 external_id text NOT NULL,
 name text NOT NULL,
 expires_at timestamptz,
 secret_ref text NOT NULL DEFAULT '',
 status text NOT NULL CHECK(status IN ('active','offline','expired','revoked','disconnecting','unknown')),
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(project_id,id),
 UNIQUE(provider,channel,external_id)
);
CREATE TABLE channel_agents(
 project_id text NOT NULL,account_id text NOT NULL,user_id text NOT NULL,
 PRIMARY KEY(project_id,account_id,user_id),
 FOREIGN KEY(project_id,account_id) REFERENCES channel_accounts ON DELETE CASCADE,
 FOREIGN KEY(project_id,user_id) REFERENCES members ON DELETE CASCADE
);
CREATE FUNCTION channel_allowed(pid text,account text,uid text) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS (SELECT FROM channel_accounts a JOIN members m ON m.project_id=a.project_id
 WHERE a.project_id=pid AND a.id=account AND m.user_id=uid AND
 (m.role='owner' OR (a.status IN ('active','offline') AND (a.expires_at IS NULL OR a.expires_at>now()) AND EXISTS(SELECT FROM channel_agents b WHERE b.project_id=pid AND b.account_id=account AND b.user_id=uid))))
$$;
CREATE TABLE wa_people(
 project_id text NOT NULL,account_id text NOT NULL,id text NOT NULL,
 external_id text NOT NULL,name text NOT NULL,phone text NOT NULL DEFAULT '',
 one_id text NOT NULL DEFAULT '',source text NOT NULL DEFAULT '',language text NOT NULL DEFAULT '',country text NOT NULL DEFAULT '',source_group text NOT NULL DEFAULT '',
 tags text[] NOT NULL DEFAULT '{}',stage_id text,version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),last_at timestamptz,
 PRIMARY KEY(project_id,id),UNIQUE(project_id,account_id,external_id),
 UNIQUE(project_id,account_id,id),
 FOREIGN KEY(project_id,account_id) REFERENCES channel_accounts,
 FOREIGN KEY(project_id,stage_id) REFERENCES lifecycle_stages
);
CREATE TABLE wa_messages(
 project_id text NOT NULL,account_id text NOT NULL,contact_id text NOT NULL,
 id text NOT NULL,request_id text NOT NULL,actor text REFERENCES users,
 body text NOT NULL,direction text NOT NULL CHECK(direction IN ('in','out')),
 state text NOT NULL CHECK(state IN ('received','pending','accepted','failed','unknown','delivered')),
 receipt text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(project_id,id), UNIQUE(project_id,account_id,direction,request_id),
 FOREIGN KEY(project_id,account_id,contact_id) REFERENCES wa_people(project_id,account_id,id)
);
CREATE INDEX wa_history ON wa_messages(project_id,contact_id,created_at DESC);
CREATE INDEX wa_latest ON wa_people(project_id,last_at DESC);
