CREATE TABLE lifecycle_stages(
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 name text NOT NULL CHECK(char_length(name) BETWEEN 1 AND 64),
 name_en text NOT NULL CHECK(char_length(name_en)<=64),
 color text NOT NULL CHECK(color ~ '^#[0-9a-fA-F]{6}$'),
 sort integer NOT NULL,
 enabled boolean NOT NULL DEFAULT true,
 version integer NOT NULL DEFAULT 1,
 PRIMARY KEY(project_id,id),
 UNIQUE(project_id,name)
);
CREATE UNIQUE INDEX lifecycle_english ON lifecycle_stages(project_id,lower(name_en)) WHERE name_en<>'';

ALTER TABLE projects
 ADD COLUMN lifecycle_enabled boolean NOT NULL DEFAULT false,
 ADD COLUMN lifecycle_version integer NOT NULL DEFAULT 1;

CREATE FUNCTION initialize_lifecycle(pid text) RETURNS void LANGUAGE sql AS $$
 INSERT INTO lifecycle_stages(project_id,id,name,name_en,color,sort)
 SELECT pid,replace(gen_random_uuid()::text,'-',''),name,en,color,sort
 FROM (VALUES
 ('新客户','New customer','#3981db',1),
 ('询价中','Inquiring','#d78b1f',2),
 ('已成交','Won','#17946f',3),
 ('老客户','Returning customer','#7350cc',4),
 ('已流失','Lost','#8b95a3',5)
 ) AS d(name,en,color,sort);
$$;
SELECT initialize_lifecycle(id) FROM projects;
CREATE FUNCTION initialize_project_lifecycle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM initialize_lifecycle(NEW.id);
 RETURN NEW;
END
$$;
CREATE TRIGGER project_lifecycle_defaults AFTER INSERT ON projects
 FOR EACH ROW EXECUTE FUNCTION initialize_project_lifecycle();

ALTER TABLE chat_contacts
 ADD COLUMN stage_id text,
 ADD COLUMN stage_version bigint NOT NULL DEFAULT 0,
 ADD FOREIGN KEY(project_id,stage_id) REFERENCES lifecycle_stages(project_id,id);
CREATE INDEX contact_lifecycle ON chat_contacts(project_id,stage_id,id);

CREATE TABLE lifecycle_history(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project_id text NOT NULL,
 contact_id text NOT NULL,
 version bigint NOT NULL,
 previous_stage jsonb,
 next_stage jsonb,
 source text NOT NULL CHECK(source IN ('manual','ai')),
 actor_id text REFERENCES users(id),
 actor_name text,
 model text,
 credits bigint,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 FOREIGN KEY(project_id,contact_id) REFERENCES chat_contacts(project_id,id) ON DELETE CASCADE,
 UNIQUE(project_id,contact_id,version),
 CHECK((source='manual' AND actor_id IS NOT NULL AND model IS NULL AND credits IS NULL)
   OR (source='ai' AND actor_id IS NULL AND model IS NOT NULL AND credits IS NOT NULL AND credits>=0))
);
CREATE INDEX lifecycle_changes ON lifecycle_history(project_id,id);
