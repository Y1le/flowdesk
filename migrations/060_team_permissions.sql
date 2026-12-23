ALTER TABLE project_roles
 ADD COLUMN description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 256),
 ADD COLUMN created_at timestamptz;

UPDATE project_roles r SET created_at = a.created_at
FROM (
 SELECT project_id, detail AS role_id, min(created_at) AS created_at
 FROM audit WHERE action = 'role.created' GROUP BY project_id, detail
) a
WHERE r.project_id = a.project_id AND r.id = a.role_id;

ALTER TABLE project_roles ALTER COLUMN created_at SET DEFAULT now();
