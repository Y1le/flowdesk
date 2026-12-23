CREATE TABLE sms_campaigns (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 creator text NOT NULL REFERENCES users,
 request_id text NOT NULL,
 fingerprint text NOT NULL,
 title text NOT NULL,
 body text NOT NULL,
 provider text NOT NULL CHECK(provider IN ('twilio','messagebird','vonage','telnyx','custom')),
 account text,
 submitted_by text REFERENCES users,
 version integer NOT NULL DEFAULT 1 CHECK(version>0),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 deleted_at timestamptz,
 PRIMARY KEY(project_id,id),
 UNIQUE(project_id,creator,request_id),
 CHECK((submitted_by IS NULL)=(account IS NULL)),
 CHECK(deleted_at IS NULL OR account IS NULL)
);
CREATE INDEX sms_latest ON sms_campaigns(project_id,updated_at DESC) WHERE deleted_at IS NULL;

CREATE TABLE sms_consent_batches (
 project_id text NOT NULL,
 campaign text NOT NULL,
 id text NOT NULL,
 confirmed_by text NOT NULL REFERENCES users,
 confirmed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 imported_count integer NOT NULL CHECK(imported_count>0),
 unique_count integer NOT NULL CHECK(unique_count BETWEEN 1 AND imported_count),
 number_digest text NOT NULL,
 PRIMARY KEY(project_id,campaign,id),
 FOREIGN KEY(project_id,campaign) REFERENCES sms_campaigns(project_id,id) ON DELETE CASCADE
);

CREATE TABLE sms_recipients (
 project_id text NOT NULL,
 campaign text NOT NULL,
 id text NOT NULL,
 phone text NOT NULL CHECK(phone ~ '^[+][1-9][0-9]{6,14}$'),
 batch_id text NOT NULL,
 state text NOT NULL DEFAULT 'draft' CHECK(state IN ('draft','suppressed','queued','sending','accepted','delivered','failed','unknown')),
 reason text NOT NULL DEFAULT '',
 remote_id text,
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,id),
 UNIQUE(project_id,campaign,phone),
 FOREIGN KEY(project_id,campaign,batch_id) REFERENCES sms_consent_batches(project_id,campaign,id) ON DELETE CASCADE,
 CHECK (state NOT IN ('accepted','delivered') OR remote_id IS NOT NULL)
);
CREATE INDEX sms_queued ON sms_recipients(project_id,phone) WHERE state='queued';

CREATE TABLE sms_optouts (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 phone text NOT NULL,
 source text NOT NULL CHECK(source IN ('owner','provider')),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,phone)
);
CREATE TABLE sms_events (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 provider text NOT NULL,
 account text NOT NULL,
 event_id text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,provider,account,event_id)
);
CREATE VIEW sms_status AS
 SELECT r.*, CASE
  WHEN r.state='draft' AND o.phone IS NOT NULL THEN 'suppressed'
  ELSE r.state END AS effective
 FROM sms_recipients r LEFT JOIN sms_optouts o ON o.project_id=r.project_id AND o.phone=r.phone;
