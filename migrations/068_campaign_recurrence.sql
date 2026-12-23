-- Earlier planned times are annotations. Only an explicit schedule can arm a draft.
ALTER TABLE campaign_drafts
 ADD COLUMN recurrence text NOT NULL DEFAULT 'once' CHECK (recurrence IN ('once','daily','weekly','monthly')),
 ADD COLUMN status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','scheduled','paused','completed')),
 ADD COLUMN deleted_at timestamptz,
 ADD COLUMN next_run_at timestamptz,
 ADD COLUMN scheduled_by text REFERENCES users(id),
 ADD COLUMN schedule_zone text,
 ADD COLUMN authorized_version integer,
 ADD COLUMN account_id text,
 ADD COLUMN stage_id text,
 ADD FOREIGN KEY(project_id,account_id) REFERENCES channel_accounts(project_id,id),
 ADD FOREIGN KEY(project_id,stage_id) REFERENCES lifecycle_stages(project_id,id),
 ADD CHECK ((status='scheduled')=(next_run_at IS NOT NULL)),
 ADD CHECK (status<>'scheduled' OR (scheduled_by IS NOT NULL AND schedule_zone IS NOT NULL AND deleted_at IS NULL)),
 ADD CHECK (recurrence='once' OR planned_at IS NOT NULL);
CREATE INDEX campaign_due ON campaign_drafts(next_run_at,project_id,id) WHERE next_run_at IS NOT NULL;

CREATE TABLE campaign_occurrences (
 project_id text NOT NULL,
 campaign_id text NOT NULL,
 id text NOT NULL,
 UNIQUE(project_id,campaign_id,id),
 due_at timestamptz NOT NULL,
 evaluated_at timestamptz NOT NULL,
 draft_version integer NOT NULL,
 title text NOT NULL,
 body text NOT NULL,
 variants jsonb NOT NULL,
 tag text NOT NULL,
 stage_id text,
 account_id text,
 matched integer NOT NULL CHECK (matched>=0),
 reason text NOT NULL CHECK (reason IN ('delivery_disabled','owner_revoked','account_unavailable','no_matches','stage_disabled','submitted','authorization_required','no_consent','verification_failed')),
 PRIMARY KEY(project_id,campaign_id,due_at),
 FOREIGN KEY(project_id,campaign_id) REFERENCES campaign_drafts ON DELETE CASCADE
);

CREATE VIEW campaign_contacts AS
 SELECT c.project_id, NULL::text AS account_id, c.id, c.tags, c.stage_id, COALESCE(r.mode='block',false) AS blocked
 FROM chat_contacts c LEFT JOIN risk_contacts r ON (r.project_id,r.contact_id)=(c.project_id,c.id)
 WHERE c.customer_deleted_at IS NULL
 UNION ALL
 SELECT project_id,account_id,id,tags,stage_id,false FROM wa_people WHERE customer_deleted_at IS NULL;

CREATE TABLE campaign_recipients (
 project_id text NOT NULL,
 campaign_id text NOT NULL,
 occurrence_id text NOT NULL,
 contact_id text NOT NULL,
 state text NOT NULL CHECK (state IN ('blocked','unsubscribed','no_consent','duplicate','accepted','unknown')),
 receipt text NOT NULL DEFAULT '',
 PRIMARY KEY(project_id,campaign_id,occurrence_id,contact_id),
 FOREIGN KEY(project_id,campaign_id,occurrence_id) REFERENCES campaign_occurrences(project_id,campaign_id,id) ON DELETE CASCADE
);

-- Renaming a tag can update a scheduled draft outside the campaign editor.
CREATE FUNCTION revoke_campaign_authorization() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.status<>'scheduled' OR
   (OLD.title,OLD.body,OLD.variants,OLD.account_id,OLD.tag,OLD.stage_id,OLD.recurrence,OLD.planned_at)
   IS DISTINCT FROM (NEW.title,NEW.body,NEW.variants,NEW.account_id,NEW.tag,NEW.stage_id,NEW.recurrence,NEW.planned_at)
 THEN
  NEW.authorized_version:=NULL;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER campaign_revoke BEFORE UPDATE ON campaign_drafts
 FOR EACH ROW EXECUTE FUNCTION revoke_campaign_authorization();
