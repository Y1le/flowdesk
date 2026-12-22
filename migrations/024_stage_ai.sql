CREATE TABLE stage_ai_settings(
 project_id text PRIMARY KEY REFERENCES projects ON DELETE CASCADE,
 owner_id text NOT NULL REFERENCES users,
 version integer NOT NULL,
 enabled boolean NOT NULL,
 history integer NOT NULL CHECK(history BETWEEN 0 AND 50),
 cap bigint NOT NULL CHECK(cap BETWEEN 1 AND 9007199254740991),
 committed bigint NOT NULL DEFAULT 0 CHECK(committed BETWEEN 0 AND cap),
 ai_version integer NOT NULL,
 lifecycle_version integer NOT NULL,
 quote text NOT NULL,
 authorized_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE stage_ai_jobs(
 seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project_id text NOT NULL REFERENCES stage_ai_settings ON DELETE CASCADE,
 session_id text NOT NULL,
 contact_id text NOT NULL,
 contact_version bigint NOT NULL,
 settings_version integer NOT NULL,
 candidates jsonb NOT NULL,
 status text NOT NULL DEFAULT 'pending' CHECK(status IN
 ('pending','stale','empty','cap','insufficient','running','unknown','rejected','applied','unchanged','superseded')),
 provider text NOT NULL,
 model text NOT NULL,
 credits bigint NOT NULL DEFAULT 0 CHECK(credits>=0),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 UNIQUE(project_id,session_id),
 FOREIGN KEY(project_id,session_id) REFERENCES chat_sessions(project_id,id),
 FOREIGN KEY(project_id,contact_id) REFERENCES chat_contacts(project_id,id)
);
CREATE INDEX stage_ai_pending ON stage_ai_jobs(seq) WHERE status='pending';
CREATE INDEX stage_ai_recent ON stage_ai_jobs(project_id,seq DESC);

CREATE FUNCTION stage_ai_candidates(pid text) RETURNS jsonb LANGUAGE sql STABLE AS $$
 SELECT coalesce(jsonb_agg(jsonb_build_object('id',id,'version',version) ORDER BY sort,id),'[]')
 FROM lifecycle_stages WHERE project_id=pid AND enabled
$$;

CREATE FUNCTION queue_stage_ai() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO stage_ai_jobs(project_id,session_id,contact_id,contact_version,settings_version,candidates,provider,model)
 SELECT NEW.project_id,NEW.id,c.contact_id,d.stage_version,s.version,stage_ai_candidates(NEW.project_id),a.provider,a.model
 FROM stage_ai_settings s JOIN ai_settings a ON a.project_id=s.project_id AND a.version=s.ai_version
 JOIN projects p ON p.id=s.project_id AND p.lifecycle_version=s.lifecycle_version
 JOIN members m ON m.project_id=s.project_id AND m.user_id=s.owner_id AND m.role='owner'
 JOIN chat_conversations c ON c.project_id=s.project_id AND c.id=NEW.conversation_id
 JOIN chat_contacts d ON d.project_id=c.project_id AND d.id=c.contact_id
 WHERE s.project_id=NEW.project_id AND s.enabled AND p.lifecycle_enabled AND a.mode='platform'
 AND NEW.closed_at>=s.authorized_at
 AND NOT EXISTS(SELECT 1 FROM lifecycle_history h WHERE h.project_id=d.project_id AND h.contact_id=d.id
 AND h.version=d.stage_version AND h.source='manual')
 ON CONFLICT(project_id,session_id) DO NOTHING;
 RETURN NEW;
END
$$;
CREATE TRIGGER stage_ai_on_close AFTER UPDATE OF closed_at ON chat_sessions
 FOR EACH ROW WHEN (OLD.closed_at IS NULL AND NEW.closed_at IS NOT NULL) EXECUTE FUNCTION queue_stage_ai();

CREATE FUNCTION revoke_stage_ai_owner() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE stage_ai_settings SET enabled=false,version=version+1
 WHERE project_id=OLD.project_id AND owner_id=OLD.user_id AND enabled;
 RETURN NULL;
END
$$;
CREATE TRIGGER stage_ai_owner_removed AFTER UPDATE OF role OR DELETE ON members
 FOR EACH ROW WHEN (OLD.role='owner') EXECUTE FUNCTION revoke_stage_ai_owner();
