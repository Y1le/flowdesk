-- Preserve the visitor and agent checks in 002_chat. Only bot output in
-- the existing server-reserved client ID namespace may omit a human author.
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_check2,
 ADD CONSTRAINT chat_message_actor CHECK (
  kind='activity' OR ((kind='incoming')=(user_id IS NULL))
  OR (kind='outgoing' AND user_id IS NULL AND client_id LIKE 'auto:bot:%' AND author LIKE 'AI · %')
 );
ALTER TABLE chat_conversations
 ADD COLUMN bot_paused boolean NOT NULL DEFAULT false,
 ADD COLUMN bot_revision bigint NOT NULL DEFAULT 0;

CREATE TABLE bot_settings (
 project_id text PRIMARY KEY REFERENCES projects ON DELETE CASCADE,
 channel text NOT NULL DEFAULT 'website' CHECK(channel='website'),
 owner_id text NOT NULL REFERENCES users,
 version integer NOT NULL,
 mode text NOT NULL CHECK(mode IN ('off','manual','suggest','auto')),
 candidates integer NOT NULL CHECK(candidates BETWEEN 1 AND 3),
 staff_id text NOT NULL,
 staff_version integer NOT NULL,
 ai_version integer NOT NULL,
 quote text NOT NULL,
 price bigint NOT NULL CHECK(price>0),
 rate text NOT NULL,
 cap bigint NOT NULL CHECK(cap BETWEEN 1 AND 9007199254740991),
 spent bigint NOT NULL DEFAULT 0 CHECK(spent>=0),
 frozen bigint NOT NULL DEFAULT 0 CHECK(frozen>=0),
 authorized_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 CHECK(spent+frozen<=cap)
);

CREATE TABLE bot_jobs (
 seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project_id text NOT NULL REFERENCES bot_settings ON DELETE CASCADE,
 conversation_id text NOT NULL,
 session_id text NOT NULL,
 incoming_id text NOT NULL,
 output_id text,
 settings_version integer NOT NULL,
 bot_revision bigint NOT NULL,
 mode text NOT NULL CHECK(mode IN ('manual','suggest','auto')),
 staff_id text NOT NULL,
 staff_version integer NOT NULL,
 provider text NOT NULL,
 model text NOT NULL,
 rate text NOT NULL,
 sources jsonb NOT NULL DEFAULT '[]',
 replies jsonb NOT NULL DEFAULT '[]',
 credits bigint NOT NULL DEFAULT 0 CHECK(credits>=0),
 status text NOT NULL CHECK(status IN ('manual','pending','stale','cap','insufficient','running',
   'rejected','unknown','invalid','handoff','no_match','superseded','candidate','sent')),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 UNIQUE(project_id,incoming_id),
 FOREIGN KEY(project_id,conversation_id,session_id) REFERENCES chat_sessions(project_id,conversation_id,id),
 FOREIGN KEY(project_id,incoming_id) REFERENCES chat_messages(project_id,id),
 FOREIGN KEY(project_id,output_id) REFERENCES chat_messages(project_id,id)
);
CREATE INDEX bot_pending ON bot_jobs(seq) WHERE status='pending';
CREATE INDEX bot_inflight ON bot_jobs(updated_at) WHERE status='running';
CREATE INDEX bot_recent ON bot_jobs(project_id,seq DESC);

CREATE FUNCTION release_bot_chats() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE chat_conversations SET status='unassigned',version=version+1,updated_at=clock_timestamp()
 WHERE project_id=NEW.project_id AND status='bot';
 RETURN NULL;
END
$$;
CREATE TRIGGER release_bot_after_settings AFTER UPDATE OF version ON bot_settings
 FOR EACH ROW EXECUTE FUNCTION release_bot_chats();

-- Re-enabling an employee, model or widget does not renew prior consent.
CREATE FUNCTION revoke_bot() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_TABLE_NAME='members' THEN
  UPDATE bot_settings SET mode='off',version=version+1
  WHERE project_id=OLD.project_id AND owner_id=OLD.user_id AND mode<>'off';
 ELSIF TG_TABLE_NAME='ai_staff' THEN
  UPDATE bot_settings SET mode='off',version=version+1
  WHERE project_id=OLD.project_id AND staff_id=OLD.id AND mode<>'off';
 ELSIF TG_TABLE_NAME='projects' THEN
  UPDATE bot_settings SET mode='off',version=version+1 WHERE project_id=OLD.id AND mode<>'off';
 ELSE
  UPDATE bot_settings SET mode='off',version=version+1 WHERE project_id=OLD.project_id AND mode<>'off';
 END IF;
 RETURN NULL;
END
$$;
CREATE TRIGGER revoke_bot_owner AFTER UPDATE OF role OR DELETE ON members
 FOR EACH ROW WHEN (OLD.role='owner') EXECUTE FUNCTION revoke_bot();
CREATE TRIGGER revoke_bot_employee AFTER UPDATE OR DELETE ON ai_staff
 FOR EACH ROW EXECUTE FUNCTION revoke_bot();
CREATE TRIGGER revoke_bot_model AFTER UPDATE OR DELETE ON ai_settings
 FOR EACH ROW EXECUTE FUNCTION revoke_bot();
CREATE TRIGGER revoke_bot_widget AFTER UPDATE OF widget_enabled ON projects
 FOR EACH ROW WHEN (NOT NEW.widget_enabled) EXECUTE FUNCTION revoke_bot();
