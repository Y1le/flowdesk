CREATE TABLE open_clients(
 id text PRIMARY KEY,
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 name text NOT NULL,
 enabled boolean NOT NULL,
 scopes text[] NOT NULL,
 generation text NOT NULL,
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(project_id,id)
);
CREATE UNIQUE INDEX open_client_name ON open_clients(project_id,lower(name));
CREATE TABLE open_hooks(
 client_id text NOT NULL REFERENCES open_clients ON DELETE CASCADE,
 label text NOT NULL,
 destination text NOT NULL,
 enabled boolean NOT NULL,
 events text[] NOT NULL,
 PRIMARY KEY(client_id,label),
 UNIQUE(client_id,destination)
);
CREATE TABLE open_requests(
 client_id text NOT NULL REFERENCES open_clients ON DELETE CASCADE,
 nonce text NOT NULL,
 received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(client_id,nonce)
);
CREATE INDEX open_requests_expiry ON open_requests(received_at);
CREATE TABLE open_deliveries(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project_id text NOT NULL,
 client_id text NOT NULL,
 version integer NOT NULL,
 label text NOT NULL,
 destination text NOT NULL,
 event text NOT NULL,
 subject text NOT NULL,
 origin text NOT NULL,
 state text NOT NULL DEFAULT 'queued' CHECK(state IN ('queued','sending','delivered','retry','failed','cancelled')),
 attempts integer NOT NULL DEFAULT 0,
 status integer NOT NULL DEFAULT 0,
 due timestamptz NOT NULL DEFAULT now(),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 FOREIGN KEY(project_id,client_id) REFERENCES open_clients(project_id,id) ON DELETE CASCADE,
 UNIQUE(client_id,label,event,origin)
);
CREATE INDEX open_delivery_due ON open_deliveries(due,id) WHERE state IN ('queued','retry','sending');
CREATE INDEX open_delivery_history ON open_deliveries(project_id,id DESC);

CREATE FUNCTION open_emit(pid text,topic text,resource text,source_key text) RETURNS void LANGUAGE sql AS $$
 INSERT INTO open_deliveries(project_id,client_id,version,label,destination,event,subject,origin)
 SELECT pid,c.id,c.version,h.label,h.destination,topic,resource,source_key
 FROM open_clients c JOIN open_hooks h ON c.id=h.client_id
 WHERE c.project_id=pid AND c.enabled AND h.enabled AND 'events' = ANY(c.scopes)
   AND (cardinality(h.events)=0 OR topic = ANY(h.events))
 ON CONFLICT(client_id,label,event,origin) DO NOTHING
$$;

CREATE FUNCTION open_chat_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_TABLE_NAME='chat_messages' THEN
   IF NEW.kind IN ('incoming','outgoing') THEN
     PERFORM open_emit(NEW.project_id,CASE NEW.kind WHEN 'incoming' THEN 'message.received' ELSE 'message.sent' END,NEW.id,'m:'||NEW.id);
   END IF;
 ELSIF TG_TABLE_NAME='chat_contacts' THEN
   IF NEW.stage_id IS DISTINCT FROM OLD.stage_id THEN
     PERFORM open_emit(NEW.project_id,'stage.changed',NEW.id,'s:'||NEW.id||':'||gen_random_uuid());
   END IF;
   IF (NEW.name,NEW.email,NEW.tags) IS DISTINCT FROM (OLD.name,OLD.email,OLD.tags) THEN
     PERFORM open_emit(NEW.project_id,'contact.updated',NEW.id,'c:'||NEW.id||':'||gen_random_uuid());
   END IF;
 ELSIF TG_TABLE_NAME='chat_conversations' THEN
   IF NEW.assignee_id IS DISTINCT FROM OLD.assignee_id THEN
     PERFORM open_emit(NEW.project_id,'conversation.assigned',NEW.id,'a:'||NEW.id||':'||gen_random_uuid());
   END IF;
   IF NEW.status='closed' AND OLD.status<>'closed' THEN
     PERFORM open_emit(NEW.project_id,'conversation.closed',NEW.id,'x:'||NEW.id||':'||gen_random_uuid());
   END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER open_msg AFTER INSERT ON chat_messages FOR EACH ROW EXECUTE FUNCTION open_chat_event();
CREATE TRIGGER open_contact AFTER UPDATE OF name,email,tags,stage_id ON chat_contacts FOR EACH ROW EXECUTE FUNCTION open_chat_event();
CREATE TRIGGER open_chat AFTER UPDATE OF status,assignee_id ON chat_conversations FOR EACH ROW EXECUTE FUNCTION open_chat_event();
