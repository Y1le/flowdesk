ALTER TABLE site_plugin_threads
 ADD COLUMN bot_paused boolean NOT NULL DEFAULT false,
 ADD COLUMN bot_revision bigint NOT NULL DEFAULT 0;

-- Keep the website worker's accounting and job states, but use the plugin's
-- own conversation and message keys. No grant is copied from the default site.
CREATE TABLE site_bot_settings (
 LIKE bot_settings INCLUDING DEFAULTS INCLUDING CONSTRAINTS,
 plugin_id text NOT NULL CHECK(plugin_id<>'default'),
 PRIMARY KEY(project_id,plugin_id),
 FOREIGN KEY(project_id,plugin_id) REFERENCES site_plugins ON DELETE CASCADE,
 FOREIGN KEY(owner_id) REFERENCES users,
 CHECK(mode<>'auto' OR candidates=1)
);
CREATE TABLE site_bot_jobs (
 LIKE bot_jobs INCLUDING DEFAULTS INCLUDING CONSTRAINTS INCLUDING IDENTITY,
 plugin_id text NOT NULL,
 PRIMARY KEY(seq),
 UNIQUE(project_id,plugin_id,incoming_id),
 FOREIGN KEY(project_id,plugin_id) REFERENCES site_bot_settings ON DELETE CASCADE,
 FOREIGN KEY(project_id,plugin_id,conversation_id,incoming_id) REFERENCES site_plugin_messages,
 FOREIGN KEY(project_id,plugin_id,conversation_id,output_id) REFERENCES site_plugin_messages
);
ALTER TABLE site_bot_jobs DROP COLUMN session_id;
CREATE INDEX site_bot_queue ON site_bot_jobs(updated_at,seq) WHERE status IN ('pending','running');
CREATE INDEX site_bot_recent ON site_bot_jobs(project_id,plugin_id,seq DESC);

CREATE FUNCTION revoke_site_bot() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_TABLE_NAME='site_plugins' THEN
  UPDATE site_bot_settings SET mode='off',version=version+1
  WHERE project_id=OLD.project_id AND plugin_id=OLD.id AND mode<>'off';
 ELSIF TG_TABLE_NAME='members' THEN
  UPDATE site_bot_settings SET mode='off',version=version+1
  WHERE project_id=OLD.project_id AND owner_id=OLD.user_id AND mode<>'off';
 ELSIF TG_TABLE_NAME='ai_staff' THEN
  UPDATE site_bot_settings SET mode='off',version=version+1
  WHERE project_id=OLD.project_id AND staff_id=OLD.id AND mode<>'off';
 ELSE
  UPDATE site_bot_settings SET mode='off',version=version+1 WHERE project_id=OLD.project_id AND mode<>'off';
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER revoke_site_bot_plugin AFTER UPDATE OF enabled,widget_key,site_url ON site_plugins
 FOR EACH ROW WHEN (NOT NEW.enabled OR OLD.widget_key<>NEW.widget_key OR OLD.site_url<>NEW.site_url)
 EXECUTE FUNCTION revoke_site_bot();
CREATE TRIGGER revoke_site_bot_owner AFTER UPDATE OF role OR DELETE ON members
 FOR EACH ROW WHEN (OLD.role='owner') EXECUTE FUNCTION revoke_site_bot();
CREATE TRIGGER revoke_site_bot_staff AFTER UPDATE OR DELETE ON ai_staff
 FOR EACH ROW EXECUTE FUNCTION revoke_site_bot();
CREATE TRIGGER revoke_site_bot_model AFTER UPDATE OR DELETE ON ai_settings
 FOR EACH ROW EXECUTE FUNCTION revoke_site_bot();
