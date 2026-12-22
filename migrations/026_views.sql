CREATE TABLE chat_views(
 project_id text NOT NULL,
 id text NOT NULL,
 creator_id text NOT NULL,
 name text NOT NULL CHECK(char_length(name) BETWEEN 1 AND 36),
 query text NOT NULL CHECK(char_length(query)<=160),
 flags jsonb NOT NULL CHECK(jsonb_typeof(flags)='array'),
 member_id text NOT NULL,
 tag text NOT NULL CHECK(char_length(tag)<=64),
 archived boolean NOT NULL,
 visibility text NOT NULL DEFAULT 'private' CHECK(visibility IN ('private','all','selected')),
 version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(project_id,id),
 FOREIGN KEY(project_id,creator_id) REFERENCES members(project_id,user_id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX chat_views_names ON chat_views(project_id,creator_id,lower(name));
CREATE TABLE chat_view_shares(
 project_id text NOT NULL,
 view_id text NOT NULL,
 user_id text NOT NULL,
 PRIMARY KEY(project_id,view_id,user_id),
 FOREIGN KEY(project_id,view_id) REFERENCES chat_views(project_id,id) ON DELETE CASCADE,
 FOREIGN KEY(project_id,user_id) REFERENCES members(project_id,user_id) ON DELETE CASCADE
);
CREATE INDEX chat_view_access ON chat_view_shares(project_id,user_id,view_id);

CREATE FUNCTION revoke_chat_view_shares() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE chat_views v SET version=version+1 WHERE v.project_id=OLD.project_id AND
 (v.member_id=OLD.user_id OR EXISTS(SELECT 1 FROM chat_view_shares s
 WHERE s.project_id=OLD.project_id AND s.view_id=v.id AND s.user_id=OLD.user_id));
 RETURN OLD;
END
$$;
CREATE TRIGGER chat_view_member_removed BEFORE DELETE ON members
 FOR EACH ROW EXECUTE FUNCTION revoke_chat_view_shares();
