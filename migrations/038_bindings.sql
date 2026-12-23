CREATE TABLE website_bindings(
 project_id text NOT NULL,
 user_id text NOT NULL,
 receiving boolean NOT NULL DEFAULT false,
 PRIMARY KEY(project_id,user_id),
 FOREIGN KEY(project_id,user_id) REFERENCES members(project_id,user_id) ON DELETE CASCADE
);

-- Preserve access for the members of existing single-channel projects only.
-- Routing is an explicit, separate opt-in. Future invitations have no grant.
INSERT INTO website_bindings(project_id,user_id)
 SELECT project_id,user_id FROM members WHERE role='agent';

CREATE FUNCTION website_access(project text,uid text) RETURNS boolean
 LANGUAGE sql STABLE AS $$
 SELECT EXISTS(
   SELECT 1 FROM members m WHERE m.project_id=$1 AND m.user_id=$2
   AND (m.role='owner' OR EXISTS(
     SELECT 1 FROM website_bindings b WHERE b.project_id=m.project_id AND b.user_id=m.user_id))
 )
$$;

CREATE TABLE website_binding_settings(
 project_id text PRIMARY KEY REFERENCES projects ON DELETE CASCADE,
 version bigint NOT NULL DEFAULT 1
);
CREATE TABLE website_routing(
 project_id text PRIMARY KEY REFERENCES projects ON DELETE CASCADE,
 last_user_id text NOT NULL DEFAULT ''
);
INSERT INTO website_binding_settings(project_id) SELECT id FROM projects;
INSERT INTO website_routing(project_id) SELECT id FROM projects;
CREATE FUNCTION initialize_website_routing() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO website_binding_settings(project_id) VALUES(NEW.id);
 INSERT INTO website_routing(project_id) VALUES(NEW.id);
 RETURN NEW;
END
$$;
CREATE TRIGGER website_project_created AFTER INSERT ON projects
 FOR EACH ROW EXECUTE FUNCTION initialize_website_routing();

CREATE FUNCTION release_website_agent(pid text,uid text) RETURNS void LANGUAGE sql AS $$
 WITH released AS (
  UPDATE chat_conversations c SET status='unassigned',assignee_id=NULL,version=c.version+1,updated_at=clock_timestamp()
  FROM chat_contacts d WHERE c.project_id=$1 AND c.assignee_id=$2 AND c.status='open'
   AND d.project_id=c.project_id AND d.id=c.contact_id AND d.visitor_id IS NOT NULL
  RETURNING c.id
 )
 UPDATE chat_sessions SET assignee_id=NULL WHERE project_id=$1 AND closed_at IS NULL
 AND conversation_id IN (SELECT id FROM released)
$$;

CREATE FUNCTION invalidate_website_member_list() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN
  UPDATE website_binding_settings SET version=version+1 WHERE project_id=OLD.project_id;
 ELSE
  UPDATE website_binding_settings SET version=version+1 WHERE project_id=NEW.project_id;
  IF TG_OP='UPDATE' AND NEW.role<>OLD.role THEN
   DELETE FROM website_bindings WHERE project_id=NEW.project_id AND user_id=NEW.user_id;
   IF NEW.role='agent' THEN PERFORM release_website_agent(NEW.project_id,NEW.user_id); END IF;
  END IF;
 END IF;
 RETURN NULL;
END
$$;
CREATE TRIGGER website_member_list_changed AFTER INSERT OR UPDATE OF role OR DELETE ON members
 FOR EACH ROW EXECUTE FUNCTION invalidate_website_member_list();

CREATE FUNCTION unassign_unbound_agent() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF website_access(OLD.project_id,OLD.user_id) THEN RETURN NULL; END IF;
 PERFORM release_website_agent(OLD.project_id,OLD.user_id);
 RETURN NULL;
END
$$;
CREATE TRIGGER website_binding_removed AFTER DELETE ON website_bindings
 FOR EACH ROW EXECUTE FUNCTION unassign_unbound_agent();

CREATE FUNCTION website_agent_ready(pid text,uid text) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(
  SELECT 1 FROM online_intervals o JOIN roster_presence r
    ON r.project_id=o.project_id AND r.member_id=o.member_id
  WHERE o.project_id=$1 AND o.member_id=$2 AND r.expires_at>statement_timestamp()
   AND o.started_at<=statement_timestamp() AND o.ends_at>statement_timestamp()
   AND NOT EXISTS(SELECT 1 FROM busy_intervals b WHERE b.online_id=o.id AND b.ended_at IS NULL)
 ) AND (
  NOT EXISTS(SELECT 1 FROM roster_settings rs WHERE rs.project_id=$1 AND rs.enforced)
  OR EXISTS(SELECT 1 FROM roster_slots slot WHERE slot.project_id=$1 AND slot.member_id=$2
   AND slot.starts_at<=statement_timestamp() AND slot.ends_at>statement_timestamp())
 )
$$;
