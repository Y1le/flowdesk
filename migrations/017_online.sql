CREATE TABLE online_intervals(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 member_id text NOT NULL,
 member_name text NOT NULL,
 member_email text NOT NULL,
 zone text NOT NULL,
 start_day date NOT NULL,
 started_at timestamptz NOT NULL,
 ends_at timestamptz NOT NULL CHECK (ends_at >= started_at),
 reason text NOT NULL CHECK (reason IN ('manual','removed','shift_changed','expiry')),
 partial_start boolean NOT NULL DEFAULT false
);
CREATE INDEX online_project_day ON online_intervals(project_id,start_day,started_at DESC,id DESC);
CREATE INDEX online_member_end ON online_intervals(project_id,member_id,ends_at);

LOCK TABLE roster_presence IN SHARE ROW EXCLUSIVE MODE;
INSERT INTO online_intervals(project_id,member_id,member_name,member_email,zone,start_day,started_at,ends_at,reason,partial_start)
 SELECT r.project_id,r.member_id,u.name,u.email,p.timezone,
 (statement_timestamp() AT TIME ZONE p.timezone)::date,statement_timestamp(),r.expires_at,'expiry',true
 FROM roster_presence r JOIN projects p ON p.id=r.project_id JOIN users u ON r.member_id=u.id
 WHERE r.expires_at>statement_timestamp();

CREATE FUNCTION capture_roster_presence() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 at_time timestamptz := statement_timestamp();
BEGIN
 IF TG_OP='DELETE' THEN
  UPDATE online_intervals SET ends_at=greatest(at_time,started_at),
   reason=CASE WHEN EXISTS(SELECT 1 FROM members WHERE project_id=OLD.project_id AND user_id=OLD.member_id)
               THEN 'manual' ELSE 'removed' END
   WHERE project_id=OLD.project_id AND member_id=OLD.member_id AND ends_at>at_time;
  RETURN OLD;
 END IF;
 IF TG_OP='UPDATE' AND OLD.expires_at>at_time THEN
  UPDATE online_intervals SET ends_at=greatest(NEW.expires_at,started_at),
   reason=CASE WHEN NEW.expires_at<=at_time THEN 'shift_changed' ELSE 'expiry' END
   WHERE project_id=NEW.project_id AND member_id=NEW.member_id AND ends_at>at_time;
  RETURN NEW;
 END IF;
 IF NEW.expires_at>at_time THEN
  INSERT INTO online_intervals(project_id,member_id,member_name,member_email,zone,start_day,started_at,ends_at,reason)
   SELECT p.id,NEW.member_id,u.name,u.email,p.timezone,(at_time AT TIME ZONE p.timezone)::date,
          at_time,NEW.expires_at,'expiry'
   FROM projects p JOIN users u ON u.id=NEW.member_id WHERE p.id=NEW.project_id;
 END IF;
 RETURN NEW;
END
$$;
CREATE TRIGGER roster_presence_history AFTER INSERT OR UPDATE OR DELETE ON roster_presence
 FOR EACH ROW EXECUTE FUNCTION capture_roster_presence();
