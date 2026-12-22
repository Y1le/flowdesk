CREATE TABLE tenants(id text PRIMARY KEY, name text NOT NULL);
CREATE TABLE users(
 id text PRIMARY KEY, name text NOT NULL, email text NOT NULL UNIQUE,
 digest bytea, salt text, sandbox boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE auth_sessions(
 digest text PRIMARY KEY, user_id text NOT NULL REFERENCES users ON DELETE CASCADE,
 expires_at timestamptz NOT NULL
);
CREATE TABLE projects(
 id text PRIMARY KEY, tenant_id text NOT NULL REFERENCES tenants,
 name text NOT NULL, timezone text NOT NULL DEFAULT 'Asia/Shanghai',
 widget_key text UNIQUE NOT NULL, widget_enabled boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL DEFAULT now(), UNIQUE(tenant_id,name)
);
CREATE TABLE members(
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 user_id text NOT NULL REFERENCES users, role text NOT NULL CHECK (role IN ('owner','agent')),
 PRIMARY KEY(project_id,user_id)
);
CREATE INDEX members_user ON members(user_id);
CREATE TABLE invites(
 digest text PRIMARY KEY, project_id text NOT NULL REFERENCES projects,
 created_by text NOT NULL REFERENCES users, expires_at timestamptz NOT NULL
);
CREATE TABLE changes(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE audit(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 actor_id text REFERENCES users, action text NOT NULL, detail text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_project ON audit(project_id,id DESC);
