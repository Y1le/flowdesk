CREATE TABLE tag_groups (
    project_id text NOT NULL REFERENCES projects(id),
    id text NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 150),
    sort integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    version integer NOT NULL DEFAULT 1,
    PRIMARY KEY (project_id,id),
    UNIQUE (project_id,name)
);

CREATE TABLE customer_tags (
    project_id text NOT NULL REFERENCES projects(id),
    id text NOT NULL DEFAULT replace(gen_random_uuid()::text,'-',''),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
    sort integer NOT NULL DEFAULT 0,
    kind text NOT NULL DEFAULT 'general' CHECK (kind IN ('general','ai','manual')),
    ai_rule text NOT NULL DEFAULT '' CHECK (char_length(ai_rule)<=2000),
    group_id text,
    color text NOT NULL DEFAULT '#2563eb' CHECK(color ~ '^#[A-Fa-f0-9]{6}$'),
    version integer NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (project_id,id),
    UNIQUE (project_id,name),
    FOREIGN KEY (project_id,group_id) REFERENCES tag_groups(project_id,id)
);

ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_check;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_value_check
    CHECK (char_length(value) BETWEEN 1 AND CASE WHEN action='tag' THEN 64 ELSE 5000 END);

INSERT INTO customer_tags(project_id,name)
    SELECT project_id, unnest(tags) FROM chat_contacts
    UNION SELECT project_id,value FROM automation_rules WHERE action='tag' AND deleted_at IS NULL
    UNION SELECT project_id,tag FROM campaign_drafts WHERE tag<>'';

CREATE FUNCTION register_customer_tags() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME='chat_contacts' THEN
        INSERT INTO customer_tags(project_id,name)
        SELECT NEW.project_id, unnest(NEW.tags)
        ON CONFLICT(project_id,name) DO NOTHING;
    ELSIF NEW.action='tag' AND NEW.deleted_at IS NULL THEN
        INSERT INTO customer_tags(project_id,name) VALUES (NEW.project_id,NEW.value)
        ON CONFLICT(project_id,name) DO NOTHING;
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER register_contact_tags AFTER INSERT OR UPDATE OF tags ON chat_contacts
    FOR EACH ROW EXECUTE FUNCTION register_customer_tags();
CREATE TRIGGER register_rule_tags AFTER INSERT OR UPDATE OF action,value ON automation_rules
    FOR EACH ROW EXECUTE FUNCTION register_customer_tags();
