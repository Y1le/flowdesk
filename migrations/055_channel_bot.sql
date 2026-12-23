ALTER TABLE wa_people
 ADD COLUMN bot_paused boolean NOT NULL DEFAULT false,
 ADD COLUMN bot_revision bigint NOT NULL DEFAULT 0;

CREATE TABLE channel_bot_settings(
 project_id text NOT NULL,
 account_id text NOT NULL,
 account_version int NOT NULL,
 owner_id text NOT NULL REFERENCES users,
 version int NOT NULL DEFAULT 1,
 mode text NOT NULL CHECK(mode IN ('off','suggest','auto')),
 candidates int NOT NULL CHECK(candidates BETWEEN 1 AND 3 AND (mode<>'auto' OR candidates=1)),
 staff_id text NOT NULL,
 staff_version int NOT NULL,
 ai_version int NOT NULL,
 quote text NOT NULL,
 rate text NOT NULL,
 cap bigint NOT NULL CHECK(cap BETWEEN 1 AND 9007199254740991),
 spent bigint NOT NULL DEFAULT 0 CHECK(spent>=0),
 frozen bigint NOT NULL DEFAULT 0 CHECK(frozen>=0),
 authorized_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,account_id),
 FOREIGN KEY(project_id,account_id) REFERENCES channel_accounts,
 CHECK(spent+frozen<=cap)
);

CREATE TABLE channel_bot_jobs(
 seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project_id text NOT NULL,
 account_id text NOT NULL,
 contact_id text NOT NULL,
 incoming_id text NOT NULL,
 output_id text,
 settings_version int NOT NULL,
 revision bigint NOT NULL,
 mode text NOT NULL CHECK(mode IN ('suggest','auto')),
 status text NOT NULL CHECK(status IN ('pending','running','dispatching','stale','superseded','unknown',
 'candidate','handoff','cap','insufficient','no_match','invalid','rejected','delivery_unknown','delivery_failed','sent')),
 credits bigint NOT NULL DEFAULT 0 CHECK(credits>=0),
 rate text NOT NULL,
 provider text NOT NULL,
 model text NOT NULL,
 sources jsonb NOT NULL DEFAULT '[]',
 replies jsonb NOT NULL DEFAULT '[]',
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 FOREIGN KEY(project_id,account_id) REFERENCES channel_bot_settings,
 FOREIGN KEY(project_id,account_id,contact_id) REFERENCES wa_people(project_id,account_id,id),
 FOREIGN KEY(project_id,incoming_id) REFERENCES wa_messages,
 FOREIGN KEY(project_id,output_id) REFERENCES wa_messages,
 UNIQUE(project_id,incoming_id)
);
CREATE INDEX channel_bot_queue ON channel_bot_jobs(seq) WHERE status IN ('pending','running','dispatching');
CREATE INDEX channel_bot_recent ON channel_bot_jobs(project_id,account_id,seq DESC);

-- Both channels use the authenticated provider's message store. Only a fresh
-- insert can advance the thread. Delivery receipts and replays do not.
CREATE FUNCTION channel_bot_message() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE rev bigint; paused boolean;
BEGIN
 IF NEW.direction='out' AND NEW.actor IS NULL THEN RETURN NULL; END IF;
 UPDATE wa_people SET bot_revision=bot_revision+1,bot_paused=bot_paused OR NEW.direction='out'
 WHERE project_id=NEW.project_id AND account_id=NEW.account_id AND id=NEW.contact_id
 RETURNING bot_revision,bot_paused INTO rev,paused;
 IF paused THEN RETURN NULL; END IF;
 INSERT INTO channel_bot_jobs(project_id,account_id,contact_id,incoming_id,settings_version,revision,mode,status,rate,provider,model)
 SELECT b.project_id,b.account_id,NEW.contact_id,NEW.id,b.version,rev,b.mode,'pending',b.rate,m.provider,m.model
 FROM channel_bot_settings b JOIN channel_accounts a ON a.project_id=b.project_id AND a.id=b.account_id
 JOIN ai_settings m ON m.project_id=b.project_id AND m.version=b.ai_version
 WHERE b.project_id=NEW.project_id AND b.account_id=NEW.account_id AND b.mode<>'off'
 AND a.version=b.account_version AND a.status='active' AND (a.expires_at IS NULL OR a.expires_at>clock_timestamp())
 AND NEW.created_at>=b.authorized_at AND NEW.direction='in' AND NEW.state='received';
 RETURN NULL;
END $$;
CREATE TRIGGER channel_bot_message AFTER INSERT ON wa_messages FOR EACH ROW EXECUTE FUNCTION channel_bot_message();

CREATE FUNCTION revoke_channel_bot() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_TABLE_NAME='channel_accounts' THEN
  UPDATE channel_bot_settings SET mode='off',version=version+1
  WHERE project_id=OLD.project_id AND account_id=OLD.id AND mode<>'off';
 ELSIF TG_TABLE_NAME='members' THEN
  UPDATE channel_bot_settings SET mode='off',version=version+1
  WHERE project_id=OLD.project_id AND owner_id=OLD.user_id AND mode<>'off';
 ELSIF TG_TABLE_NAME='ai_staff' THEN
  UPDATE channel_bot_settings SET mode='off',version=version+1
  WHERE project_id=OLD.project_id AND staff_id=OLD.id AND mode<>'off';
 ELSE
  UPDATE channel_bot_settings SET mode='off',version=version+1 WHERE project_id=OLD.project_id AND mode<>'off';
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER revoke_channel_account AFTER UPDATE OF version,status,provider,external_id,channel,secret_ref,expires_at ON channel_accounts
 FOR EACH ROW EXECUTE FUNCTION revoke_channel_bot();
CREATE TRIGGER revoke_channel_owner AFTER UPDATE OF role OR DELETE ON members
 FOR EACH ROW WHEN (OLD.role='owner') EXECUTE FUNCTION revoke_channel_bot();
CREATE TRIGGER revoke_channel_staff AFTER UPDATE OR DELETE ON ai_staff
 FOR EACH ROW EXECUTE FUNCTION revoke_channel_bot();
CREATE TRIGGER revoke_channel_model AFTER UPDATE OR DELETE ON ai_settings
 FOR EACH ROW EXECUTE FUNCTION revoke_channel_bot();
