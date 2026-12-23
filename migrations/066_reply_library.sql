CREATE TABLE reply_libraries (
    project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
    id text NOT NULL,
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
    PRIMARY KEY (project_id,id)
);
CREATE UNIQUE INDEX reply_library_names ON reply_libraries(project_id,lower(name));

CREATE FUNCTION create_default_reply_library() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO reply_libraries VALUES (NEW.id,'default','默认话术库');
    RETURN NEW;
END
$$;

CREATE TRIGGER project_reply_library AFTER INSERT ON projects
FOR EACH ROW EXECUTE FUNCTION create_default_reply_library();

INSERT INTO reply_libraries SELECT id,'default','默认话术库' FROM projects;

ALTER TABLE canned_replies
    ADD COLUMN library_id text NOT NULL DEFAULT 'default',
    ADD CONSTRAINT canned_reply_library_fk FOREIGN KEY (project_id,library_id) REFERENCES reply_libraries(project_id,id);
DROP INDEX canned_replies_name;
CREATE UNIQUE INDEX canned_replies_name ON canned_replies(project_id,library_id,lower(title));

CREATE TABLE reply_knowledge_links (
    project_id text NOT NULL,
    reply_id text NOT NULL,
    entry_id text NOT NULL,
    entry_version integer NOT NULL,
    PRIMARY KEY (project_id,reply_id),
    UNIQUE (project_id,entry_id),
    FOREIGN KEY (project_id,reply_id) REFERENCES canned_replies ON DELETE CASCADE,
    FOREIGN KEY (project_id,entry_id,entry_version) REFERENCES knowledge_versions ON DELETE CASCADE
);
