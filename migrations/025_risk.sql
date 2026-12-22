CREATE TABLE risk_settings (
 project_id text PRIMARY KEY REFERENCES projects(id),
 enabled boolean NOT NULL,
 one integer NOT NULL CHECK(one BETWEEN 0 AND 10000),
 five integer NOT NULL CHECK(five BETWEEN 0 AND 10000),
 thirty integer NOT NULL CHECK(thirty BETWEEN 0 AND 10000),
 repeated integer NOT NULL CHECK(repeated BETWEEN 0 AND 10000),
 version integer NOT NULL DEFAULT 1
);
CREATE INDEX risk_time ON chat_messages(project_id,conversation_id,created_at DESC) WHERE kind='incoming';
CREATE TABLE risk_rules (
 project_id text NOT NULL REFERENCES projects(id),
 id text NOT NULL,
 keyword text NOT NULL CHECK (char_length(keyword) BETWEEN 1 AND 120),
 level text NOT NULL CHECK (level IN ('low','medium','high')),
 enabled boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1,
 PRIMARY KEY(project_id,id)
);
CREATE UNIQUE INDEX risk_keyword ON risk_rules(project_id,lower(keyword));

CREATE TABLE risk_contacts (
 project_id text NOT NULL,
 contact_id text NOT NULL,
 mode text NOT NULL CHECK (mode IN ('normal','allow','block')),
 history jsonb NOT NULL,
 version integer NOT NULL DEFAULT 1,
 PRIMARY KEY(project_id,contact_id),
 FOREIGN KEY(project_id,contact_id) REFERENCES chat_contacts(project_id,id)
);

CREATE TABLE risk_events (
 project_id text NOT NULL,
 message_id text NOT NULL,
 origin text NOT NULL CHECK (origin IN ('manual','keyword','block','one','five','thirty','repeated')),
 level text NOT NULL CHECK (level IN ('low','medium','high')),
 status text NOT NULL CHECK (status IN ('pending','confirmed','dismissed')),
 matches jsonb NOT NULL DEFAULT '[]',
 history jsonb NOT NULL,
 version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,message_id),
 FOREIGN KEY(project_id,message_id) REFERENCES chat_messages(project_id,id)
);
CREATE INDEX risk_event_list ON risk_events(project_id,created_at DESC);

CREATE FUNCTION risk_match(p text,c text,sample text,skip_id text DEFAULT '') RETURNS jsonb LANGUAGE sql STABLE AS $$
 WITH pref AS (SELECT coalesce((SELECT mode FROM risk_contacts WHERE project_id=p AND contact_id=c),'normal') AS mode),
 cfg AS (SELECT * FROM risk_settings WHERE project_id=p AND enabled AND (SELECT mode FROM pref)<>'allow'),
 recent AS (SELECT 1+count(*) FILTER(WHERE m.created_at>statement_timestamp()-interval '1 minute') AS one,
  1+count(*) FILTER(WHERE m.created_at>statement_timestamp()-interval '5 minutes') AS five,
  1+count(*) AS thirty,
  1+count(*) FILTER(WHERE m.created_at>statement_timestamp()-interval '5 minutes' AND lower(trim(m.body))=lower(trim(sample))) AS repeated
  FROM chat_messages m JOIN chat_conversations t ON (m.project_id,m.conversation_id)=(t.project_id,t.id)
  WHERE m.project_id=p AND t.contact_id=c AND m.kind='incoming' AND m.id<>skip_id
    AND m.created_at>statement_timestamp()-interval '30 minutes'
    AND EXISTS(SELECT FROM cfg WHERE greatest(one,five,thirty,repeated)>0)),
 hits AS (SELECT id,keyword,level,version,'keyword' AS kind, NULL::bigint AS observed,NULL::integer AS threshold FROM risk_rules
          WHERE project_id=p AND enabled AND EXISTS(SELECT FROM cfg) AND strpos(lower(sample),lower(keyword))>0
   UNION ALL SELECT v.kind,'',v.level,cfg.version,v.kind,v.observed,v.threshold FROM cfg,recent,
   LATERAL (VALUES ('one','high',recent.one,cfg.one),('five','medium',recent.five,cfg.five),
                   ('thirty','medium',recent.thirty,cfg.thirty),('repeated','high',recent.repeated,cfg.repeated))
   AS v(kind,level,observed,threshold) WHERE v.threshold>0 AND v.observed>=v.threshold),
 matched AS (SELECT coalesce(jsonb_agg(h ORDER BY CASE h.level WHEN 'high' THEN 0 WHEN 'medium' THEN 1 ELSE 2 END,h.id),'[]') AS items FROM hits h)
 SELECT jsonb_build_object('mode',mode,'matches',items,
  'level',CASE WHEN mode='block' AND EXISTS(SELECT FROM cfg) THEN 'high' WHEN mode='normal' THEN items->0->>'level' END) FROM pref,matched
$$;

-- Isolate local detection errors from delivery and never call an external service.
CREATE FUNCTION detect_website_risk() RETURNS trigger LANGUAGE plpgsql SET lock_timeout='150ms' AS $$
DECLARE contact text; decision jsonb; source text; outcome text;
BEGIN
 SELECT d.id INTO contact FROM chat_conversations c JOIN chat_contacts d
 ON (d.project_id,d.id)=(c.project_id,c.contact_id)
 WHERE c.project_id=NEW.project_id AND c.id=NEW.conversation_id AND d.visitor_id IS NOT NULL;
 IF contact IS NULL THEN RETURN NULL; END IF;
 IF NOT EXISTS(SELECT FROM risk_settings WHERE project_id=NEW.project_id AND enabled) THEN RETURN NULL; END IF;
 decision:=risk_match(NEW.project_id,contact,NEW.body,NEW.id);
 IF decision->>'level' IS NULL THEN RETURN NULL; END IF;
 source:=CASE WHEN decision->>'mode'='block' THEN 'block' ELSE decision->'matches'->0->>'kind' END;
 outcome:=CASE WHEN source='block' THEN 'confirmed' ELSE 'pending' END;
 INSERT INTO risk_events(project_id,message_id,origin,level,status,matches,history)
 VALUES(NEW.project_id,NEW.id,source,decision->>'level',outcome,decision->'matches',
  jsonb_build_array(jsonb_build_object('status',outcome,'at',clock_timestamp())));
 INSERT INTO audit(project_id,action,detail) VALUES(NEW.project_id,'risk.'||source,NEW.id);
 RETURN NULL;
EXCEPTION WHEN OTHERS THEN
 RAISE WARNING 'Website risk detection skipped, SQLSTATE %',SQLSTATE;
 RETURN NULL;
END $$;
CREATE TRIGGER detect_website_risk AFTER INSERT ON chat_messages
 FOR EACH ROW WHEN (NEW.kind='incoming') EXECUTE FUNCTION detect_website_risk();
