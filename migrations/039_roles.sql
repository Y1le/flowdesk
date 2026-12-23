CREATE TABLE project_roles (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 name text NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
 export_contacts boolean NOT NULL DEFAULT false,
 export_sessions boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1 CHECK (version>0),
 PRIMARY KEY(project_id,id)
);
CREATE UNIQUE INDEX project_role_names ON project_roles(project_id,lower(name));

CREATE TABLE project_role_assignments (
 project_id text NOT NULL,
 user_id text NOT NULL,
 role_id text,
 version integer NOT NULL DEFAULT 1 CHECK (version>0),
 PRIMARY KEY(project_id,user_id),
 FOREIGN KEY(project_id,user_id) REFERENCES members(project_id,user_id) ON DELETE CASCADE,
 FOREIGN KEY(project_id,role_id) REFERENCES project_roles(project_id,id)
);
CREATE INDEX assigned_project_roles ON project_role_assignments(project_id,role_id);

CREATE FUNCTION reset_project_role() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE project_role_assignments SET role_id=NULL,version=version+1
 WHERE project_id=NEW.project_id AND user_id=NEW.user_id AND role_id IS NOT NULL;
 RETURN NULL;
END
$$;
CREATE TRIGGER reset_role_on_membership_change AFTER UPDATE OF role ON members
 FOR EACH ROW WHEN (OLD.role IS DISTINCT FROM NEW.role) EXECUTE FUNCTION reset_project_role();
