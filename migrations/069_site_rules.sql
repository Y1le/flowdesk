ALTER TABLE site_plugin_threads ADD COLUMN tags text[] NOT NULL DEFAULT '{}';

-- The existing automation_rules.enabled switch belongs to the default inbox.
-- Every other inbox needs an explicit grant for each rule.
CREATE TABLE site_plugin_rules (
 project_id text NOT NULL,
 plugin_id text NOT NULL CHECK(plugin_id<>'default'),
 rule_id text NOT NULL,
 enabled_by text NOT NULL,
 PRIMARY KEY(project_id,plugin_id,rule_id),
 FOREIGN KEY(project_id,plugin_id) REFERENCES site_plugins ON DELETE CASCADE,
 FOREIGN KEY(project_id,rule_id) REFERENCES automation_rules,
 FOREIGN KEY(project_id,enabled_by) REFERENCES members(project_id,user_id) ON DELETE CASCADE
);

CREATE FUNCTION revoke_site_plugin_rules() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM site_plugin_rules WHERE project_id=OLD.project_id AND enabled_by=OLD.user_id;
 RETURN NULL;
END
$$;
CREATE TRIGGER revoke_site_plugin_rules AFTER UPDATE OF role ON members
 FOR EACH ROW WHEN (OLD.role='owner' AND NEW.role<>'owner') EXECUTE FUNCTION revoke_site_plugin_rules();

CREATE TABLE site_plugin_rule_runs (
 project_id text NOT NULL,
 plugin_id text NOT NULL,
 conversation_id text NOT NULL,
 rule_id text NOT NULL,
 incoming_id text NOT NULL,
 output_id text,
 outcome text NOT NULL CHECK(outcome IN ('applied','tag_limit','reply_already_sent')),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,plugin_id,conversation_id,incoming_id,rule_id),
 FOREIGN KEY(project_id,rule_id) REFERENCES automation_rules,
 FOREIGN KEY(project_id,plugin_id,conversation_id,incoming_id) REFERENCES site_plugin_messages,
 FOREIGN KEY(project_id,plugin_id,conversation_id,output_id) REFERENCES site_plugin_messages
);
CREATE INDEX site_plugin_rule_recent ON site_plugin_rule_runs(project_id,plugin_id,rule_id,created_at DESC);
