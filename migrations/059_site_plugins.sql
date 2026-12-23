-- One public key namespace. The default row tracks the original project widget;
-- it never grants a second route to the legacy website inbox.
CREATE TABLE site_plugins (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 widget_key text NOT NULL UNIQUE,
 name text NOT NULL DEFAULT '',
 title text NOT NULL DEFAULT '',
 site_url text NOT NULL DEFAULT '',
 note text NOT NULL DEFAULT '',
 enabled boolean NOT NULL,
 version bigint NOT NULL DEFAULT 1,
 last_user_id text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 deleted_at timestamptz,
 PRIMARY KEY(project_id,id),
 CHECK(deleted_at IS NULL OR (id<>'default' AND NOT enabled))
);
INSERT INTO site_plugins(project_id,id,widget_key,enabled,created_at)
 SELECT id,'default',widget_key,widget_enabled,created_at FROM projects;

CREATE FUNCTION sync_default_site_plugin() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO site_plugins(project_id,id,widget_key,enabled,created_at)
 VALUES(NEW.id,'default',NEW.widget_key,NEW.widget_enabled,NEW.created_at)
 ON CONFLICT(project_id,id) DO UPDATE
 SET widget_key=excluded.widget_key,enabled=excluded.enabled,version=site_plugins.version+1;
 RETURN NULL;
END
$$;
CREATE TRIGGER sync_project_plugin AFTER INSERT OR UPDATE OF widget_enabled,widget_key,name ON projects
 FOR EACH ROW EXECUTE FUNCTION sync_default_site_plugin();

CREATE FUNCTION invalidate_default_site_plugin() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE site_plugins SET version=version+1 WHERE project_id=NEW.project_id AND id='default';
 RETURN NULL;
END
$$;
CREATE TRIGGER default_plugin_roster_change AFTER UPDATE OF version ON website_binding_settings
 FOR EACH ROW EXECUTE FUNCTION invalidate_default_site_plugin();

CREATE TABLE site_plugin_bindings (
 project_id text NOT NULL,
 plugin_id text NOT NULL CHECK(plugin_id<>'default'),
 user_id text NOT NULL,
 receiving boolean NOT NULL,
 PRIMARY KEY(project_id,plugin_id,user_id),
 FOREIGN KEY(project_id,plugin_id) REFERENCES site_plugins ON DELETE CASCADE,
 FOREIGN KEY(project_id,user_id) REFERENCES members(project_id,user_id) ON DELETE CASCADE
);
CREATE INDEX site_plugin_grants ON site_plugin_bindings(project_id,user_id);
CREATE FUNCTION site_plugin_access(pid text,wid text,uid text) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT CASE WHEN $2='default' THEN website_access($1,$3)
 ELSE EXISTS(SELECT FROM members m WHERE m.project_id=$1 AND m.user_id=$3
  AND (m.role='owner' OR EXISTS(SELECT FROM site_plugin_bindings b
   WHERE b.project_id=$1 AND b.plugin_id=$2 AND b.user_id=$3))) END
$$;

-- NULL status is a visitor token with no first message. It has no inbox row
-- or statistics until a successful public send.
CREATE TABLE site_plugin_threads (
 project_id text NOT NULL,
 plugin_id text NOT NULL CHECK(plugin_id<>'default'),
 id text NOT NULL,
 token_hash bytea NOT NULL UNIQUE,
 expires_at timestamptz NOT NULL DEFAULT (now()+interval '30 days'),
 name text NOT NULL,
 email text NOT NULL,
 status text CHECK(status IN ('unassigned','open','closed')),
 assignee_id text REFERENCES users(id),
 version bigint NOT NULL DEFAULT 0,
 waiting_since timestamptz,
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,plugin_id,id),
 FOREIGN KEY(project_id,plugin_id) REFERENCES site_plugins ON DELETE CASCADE,
 CHECK((status<>'open' OR assignee_id IS NOT NULL) AND (status<>'unassigned' OR assignee_id IS NULL))
);
CREATE INDEX site_plugin_queue ON site_plugin_threads(project_id,plugin_id,status,waiting_since,updated_at);
CREATE TABLE site_plugin_messages (
 project_id text NOT NULL,
 plugin_id text NOT NULL,
 conversation_id text NOT NULL,
 id text NOT NULL,
 seq bigint GENERATED ALWAYS AS IDENTITY,
 kind text NOT NULL CHECK(kind IN ('incoming','outgoing','note','activity')),
 activity text NOT NULL DEFAULT '',
 author text NOT NULL,
 user_id text REFERENCES users(id),
 client_id text,
 body text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,plugin_id,conversation_id,id),
 FOREIGN KEY(project_id,plugin_id,conversation_id) REFERENCES site_plugin_threads ON DELETE CASCADE,
 CHECK((kind='activity')=(client_id IS NULL)),
 CHECK(kind='activity' OR (kind='incoming')=(user_id IS NULL))
);
CREATE UNIQUE INDEX site_plugin_dedup ON site_plugin_messages(project_id,plugin_id,conversation_id,coalesce(user_id,''),client_id)
 WHERE client_id IS NOT NULL;
CREATE INDEX site_plugin_history ON site_plugin_messages(project_id,plugin_id,conversation_id,seq);
CREATE TABLE site_plugin_closures (
 project_id text NOT NULL,
 plugin_id text NOT NULL,
 conversation_id text NOT NULL,
 id text NOT NULL,
 version bigint NOT NULL,
 rating integer CHECK(rating BETWEEN 1 AND 5),
 feedback text NOT NULL DEFAULT '',
 closed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,plugin_id,conversation_id,version),
 FOREIGN KEY(project_id,plugin_id,conversation_id) REFERENCES site_plugin_threads ON DELETE CASCADE
);
CREATE TABLE site_plugin_reads (
 project_id text NOT NULL,
 plugin_id text NOT NULL,
 conversation_id text NOT NULL,
 user_id text NOT NULL,
 seen_seq bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(project_id,plugin_id,conversation_id,user_id),
 FOREIGN KEY(project_id,plugin_id,conversation_id) REFERENCES site_plugin_threads ON DELETE CASCADE,
 FOREIGN KEY(project_id,user_id) REFERENCES members(project_id,user_id) ON DELETE CASCADE
);

CREATE FUNCTION release_plugin_binding() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT site_plugin_access(OLD.project_id,OLD.plugin_id,OLD.user_id) THEN
  UPDATE site_plugin_threads SET status='unassigned',assignee_id=NULL,version=version+1,updated_at=clock_timestamp()
   WHERE project_id=OLD.project_id AND plugin_id=OLD.plugin_id AND assignee_id=OLD.user_id AND status='open';
 END IF;
 RETURN NULL;
END
$$;
CREATE TRIGGER release_plugin_binding AFTER DELETE ON site_plugin_bindings
 FOR EACH ROW EXECUTE FUNCTION release_plugin_binding();

CREATE FUNCTION revoke_site_plugin_member() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE site_plugins p SET version=version+1 WHERE p.project_id=OLD.project_id AND EXISTS(
  SELECT FROM site_plugin_bindings b WHERE b.project_id=p.project_id AND b.plugin_id=p.id AND b.user_id=OLD.user_id);
 DELETE FROM site_plugin_bindings WHERE project_id=OLD.project_id AND user_id=OLD.user_id;
 IF TG_OP='DELETE' OR NEW.role='agent' THEN
  UPDATE site_plugin_threads SET status='unassigned',assignee_id=NULL,version=version+1,updated_at=clock_timestamp()
   WHERE project_id=OLD.project_id AND assignee_id=OLD.user_id AND status='open';
 END IF;
 RETURN OLD;
END
$$;
CREATE TRIGGER revoke_site_plugin_role AFTER UPDATE OF role ON members
 FOR EACH ROW WHEN (NEW.role<>OLD.role) EXECUTE FUNCTION revoke_site_plugin_member();
CREATE TRIGGER revoke_site_plugin_membership BEFORE DELETE ON members
 FOR EACH ROW EXECUTE FUNCTION revoke_site_plugin_member();
