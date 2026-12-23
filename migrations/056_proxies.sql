CREATE TABLE proxies (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 host text NOT NULL CHECK (length(host) BETWEEN 1 AND 253),
 port integer NOT NULL CHECK (port BETWEEN 1 AND 65535),
 username text NOT NULL CHECK (length(username)<=256),
 password_cipher bytea,
 remark text NOT NULL CHECK (length(remark)<=128),
 protocol text NOT NULL DEFAULT '',
 country text NOT NULL DEFAULT '',
 detected_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 version integer NOT NULL DEFAULT 1,
 PRIMARY KEY (project_id,id),
 UNIQUE (project_id,host,port,username),
 CHECK ((detected_at IS NULL AND protocol='' AND country='') OR
        (detected_at IS NOT NULL AND protocol IN ('http','https','socks4','socks5') AND country ~ '^[A-Z]{2}$'))
);

CREATE TABLE proxy_bindings (
 project_id text NOT NULL,
 id text NOT NULL,
 proxy_id text NOT NULL,
 provider text NOT NULL,
 channel text NOT NULL CHECK (channel IN ('whatsapp','line','telegram','tiktok')),
 account_id text NOT NULL,
 account_provider text NOT NULL,
 external_id text NOT NULL,
 local_account text GENERATED ALWAYS AS (CASE WHEN channel IN ('whatsapp','line') THEN account_id END) STORED,
 status text NOT NULL CHECK (status IN ('binding','bound','unbinding')),
 request_id text NOT NULL UNIQUE,
 PRIMARY KEY (project_id,id),
 UNIQUE (project_id,channel,account_id),
 FOREIGN KEY (project_id,proxy_id) REFERENCES proxies,
 FOREIGN KEY (project_id,local_account) REFERENCES channel_accounts
);
CREATE INDEX proxy_accounts_by_proxy ON proxy_bindings(project_id,proxy_id);
