ALTER TABLE session_annotations
 ALTER COLUMN actor_id DROP NOT NULL,
 ADD COLUMN source text NOT NULL DEFAULT 'manual',
 ADD COLUMN provider text,
 ADD COLUMN model text,
 ADD CONSTRAINT annotation_source CHECK (
  (source='manual' AND actor_id IS NOT NULL AND model IS NULL AND provider IS NULL) OR
  (source='ai' AND actor_id IS NULL AND model IS NOT NULL AND provider IS NOT NULL AND version=1)
 );

CREATE TABLE analysis_ai_settings (
 project_id text PRIMARY KEY REFERENCES projects(id),
 owner_id text NOT NULL REFERENCES users(id),
 version integer NOT NULL CHECK(version>0),
 enabled boolean NOT NULL,
 history integer NOT NULL CHECK(history BETWEEN 1 AND 50),
 cap bigint NOT NULL CHECK(cap BETWEEN 1 AND 9007199254740991),
 spent bigint NOT NULL DEFAULT 0 CHECK(spent>=0),
 frozen bigint NOT NULL DEFAULT 0 CHECK(frozen>=0),
 ai_version integer NOT NULL,
 quote text NOT NULL,
 catalog jsonb NOT NULL,
 authorized_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 CHECK(spent+frozen<=cap)
);
CREATE TABLE analysis_ai_jobs (
 seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project_id text NOT NULL REFERENCES analysis_ai_settings(project_id),
 session_id text NOT NULL,
 settings_version integer NOT NULL,
 provider text NOT NULL,
 model text NOT NULL,
 status text NOT NULL DEFAULT 'pending' CHECK(status IN (
 'pending','stale','empty','cap','insufficient','running','unknown','rejected','applied','abstained','superseded')),
 credits bigint NOT NULL DEFAULT 0 CHECK(credits>=0),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 UNIQUE(project_id,session_id),
 FOREIGN KEY(project_id,session_id) REFERENCES chat_sessions(project_id,id)
);
CREATE INDEX analysis_ai_pending ON analysis_ai_jobs(seq) WHERE status='pending';
CREATE INDEX analysis_ai_running ON analysis_ai_jobs(updated_at) WHERE status='running';
CREATE INDEX analysis_ai_history ON analysis_ai_jobs(project_id,seq DESC);

CREATE FUNCTION analysis_ai_catalog(pid text) RETURNS jsonb LANGUAGE sql STABLE AS $$
 SELECT coalesce(jsonb_agg(x ORDER BY x.id),'[]') FROM
 (SELECT id,main,sub,version FROM analysis_categories WHERE project_id=pid AND enabled ORDER BY id LIMIT 101) x
$$;

CREATE FUNCTION queue_analysis_ai() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO analysis_ai_jobs(project_id,session_id,settings_version,provider,model)
 SELECT NEW.project_id,NEW.id,s.version,a.provider,a.model FROM analysis_ai_settings s
 JOIN ai_settings a ON a.project_id=s.project_id AND a.version=s.ai_version AND a.mode='platform'
 JOIN members m ON m.project_id=s.project_id AND m.user_id=s.owner_id AND m.role='owner'
 WHERE s.project_id=NEW.project_id AND s.enabled AND NEW.closed_at>=s.authorized_at
 AND s.catalog=analysis_ai_catalog(NEW.project_id)
 ON CONFLICT(project_id,session_id) DO NOTHING;
 RETURN NEW;
END $$;
CREATE TRIGGER analysis_ai_on_close AFTER UPDATE OF closed_at ON chat_sessions
 FOR EACH ROW WHEN (OLD.closed_at IS NULL AND NEW.closed_at IS NOT NULL) EXECUTE FUNCTION queue_analysis_ai();

-- Keep accumulated charges and holds when the grant is revoked or replaced.
CREATE FUNCTION revoke_analysis_ai() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_TABLE_NAME='members' THEN
  UPDATE analysis_ai_settings SET enabled=false,version=version+1
  WHERE project_id=OLD.project_id AND owner_id=OLD.user_id AND enabled;
 ELSE
  UPDATE analysis_ai_settings SET enabled=false,version=version+1
  WHERE project_id=coalesce(NEW.project_id,OLD.project_id) AND enabled;
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER analysis_ai_owner_revoked AFTER UPDATE OF role OR DELETE ON members
 FOR EACH ROW WHEN (OLD.role='owner') EXECUTE FUNCTION revoke_analysis_ai();
CREATE TRIGGER analysis_ai_model_changed AFTER UPDATE OR DELETE ON ai_settings
 FOR EACH ROW EXECUTE FUNCTION revoke_analysis_ai();
CREATE TRIGGER analysis_ai_category_edited AFTER UPDATE ON analysis_categories
 FOR EACH ROW WHEN (OLD.enabled OR NEW.enabled) EXECUTE FUNCTION revoke_analysis_ai();
CREATE TRIGGER analysis_ai_category_added AFTER INSERT ON analysis_categories
 FOR EACH ROW WHEN (NEW.enabled) EXECUTE FUNCTION revoke_analysis_ai();
CREATE TRIGGER analysis_ai_category_removed AFTER DELETE ON analysis_categories
 FOR EACH ROW WHEN (OLD.enabled) EXECUTE FUNCTION revoke_analysis_ai();
