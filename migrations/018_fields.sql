CREATE TABLE customer_fields (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 key text NOT NULL CHECK(key ~ '^[a-z][a-z0-9_]{0,47}$'),
 name text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('text','number','date','boolean','select','multi')),
 options jsonb NOT NULL DEFAULT '[]',
 visible boolean NOT NULL,
 agent_edit boolean NOT NULL,
 sdk_write boolean NOT NULL,
 sort integer NOT NULL,
 version integer NOT NULL DEFAULT 1,
 PRIMARY KEY(project_id,key),
 UNIQUE(project_id,name)
);

CREATE TABLE customer_field_values (
 project_id text NOT NULL,
 field_key text NOT NULL,
 visitor_id text,
 contact_id text,
 subject text GENERATED ALWAYS AS (CASE WHEN visitor_id IS NULL THEN 'c:'||contact_id ELSE 'v:'||visitor_id END) STORED,
 value jsonb,
 revision bigint NOT NULL DEFAULT 1,
 source text NOT NULL CHECK(source IN ('agent','sdk')),
 updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK(num_nonnulls(visitor_id,contact_id)=1),
 PRIMARY KEY(project_id,subject,field_key),
 FOREIGN KEY(project_id,field_key) REFERENCES customer_fields(project_id,key) ON DELETE CASCADE,
 FOREIGN KEY(project_id,visitor_id) REFERENCES chat_visitors(project_id,id) ON DELETE CASCADE,
 FOREIGN KEY(project_id,contact_id) REFERENCES chat_contacts(project_id,id) ON DELETE CASCADE
);
CREATE INDEX customer_field_usage ON customer_field_values(project_id,field_key);
