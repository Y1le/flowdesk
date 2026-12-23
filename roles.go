package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode"
)

func (a *App) roleRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}"
	a.project(m, "GET "+root+"/roles", a.listRoles)
	a.project(m, "POST "+root+"/roles", a.writeRole)
	a.project(m, "PATCH "+root+"/roles/{role}", a.writeRole)
	a.project(m, "DELETE "+root+"/roles/{role}", a.writeRole)
	a.project(m, "PUT "+root+"/roles/members/{member}", a.assignRole)
	a.project(m, "GET "+root+"/permissions", a.permissions)
	a.project(m, "POST "+root+"/contacts/export", a.exportContacts)
}

type projectExportRights struct {
	Website  bool `json:"website_access"`
	Contacts bool `json:"export_contacts"`
	Sessions bool `json:"export_sessions"`
}

func lockRoleScope(tx *sql.Tx, s Scope, write bool) error {
	lock := " FOR SHARE OF p,m"
	if write {
		lock = " FOR UPDATE OF p FOR SHARE OF m"
	}
	var role string
	err := tx.QueryRow(`SELECT m.role FROM projects p JOIN members m ON m.project_id=p.id
  WHERE p.id=$1 AND m.user_id=$2`+lock, s.Project, s.User).Scan(&role)
	if err == sql.ErrNoRows || err == nil && role != s.Role {
		return problem(403, "Project access denied")
	}
	return err
}

func exportRights(tx *sql.Tx, s Scope) (projectExportRights, error) {
	var rights projectExportRights
	if err := lockRoleScope(tx, s, false); err != nil {
		return rights, err
	}
	if s.Role != "owner" {
		var bound bool
		err := tx.QueryRow("SELECT true FROM website_bindings WHERE project_id=$1 AND user_id=$2 FOR SHARE", s.Project, s.User).Scan(&bound)
		if err == sql.ErrNoRows {
			return rights, nil
		}
		if err != nil {
			return rights, err
		}
	}
	err := tx.QueryRow(`SELECT website_access(m.project_id,m.user_id),m.role='owner' OR COALESCE(r.export_contacts,false),
   m.role='owner' OR COALESCE(r.export_sessions,false)
   FROM members m LEFT JOIN project_role_assignments x ON x.project_id=m.project_id AND x.user_id=m.user_id
   LEFT JOIN project_roles r ON r.project_id=x.project_id AND r.id=x.role_id
   WHERE m.project_id=$1 AND m.user_id=$2`, s.Project, s.User).Scan(&rights.Website, &rights.Contacts, &rights.Sessions)
	if err != nil || !rights.Website {
		return projectExportRights{}, err
	}
	return rights, nil
}

func (a *App) permissions(r *http.Request, s Scope) (any, error) {
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return exportRights(tx, s)
}

func (a *App) roleTx(r *http.Request, s Scope, fn func(*sql.Tx) (any, error)) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	write := r.Method != "GET" && r.Method != "HEAD"
	if err = lockRoleScope(tx, s, write); err != nil {
		return nil, err
	}
	out, err := fn(tx)
	if err == sql.ErrNoRows {
		return nil, problem(409, "Role or assignment changed")
	}
	if err != nil {
		return nil, uniqueErr(err)
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if write {
		a.changed(s.Project)
	}
	return out, nil
}

func (a *App) listRoles(r *http.Request, s Scope) (any, error) {
	return a.roleTx(r, s, func(tx *sql.Tx) (any, error) {
		var data json.RawMessage
		err := tx.QueryRow(`WITH roles AS (
    SELECT id,name,'custom' AS type,description,created_at,export_contacts,export_sessions,version
    FROM project_roles WHERE project_id=$1 ORDER BY lower(name),id
   ), people AS (
    SELECT m.user_id AS id,u.name,m.role,website_access(m.project_id,m.user_id) AS website_access,
     COALESCE(x.role_id,'') AS role_id,COALESCE(x.version,0) AS version
    FROM members m JOIN users u ON u.id=m.user_id
    LEFT JOIN project_role_assignments x ON x.project_id=m.project_id AND x.user_id=m.user_id
    WHERE m.project_id=$1 ORDER BY m.role DESC,u.name,m.user_id
   )
   SELECT json_build_object('project_created_at',(SELECT created_at FROM projects WHERE id=$1),
    'roles',COALESCE((SELECT json_agg(roles) FROM roles),'[]'),
    'members',COALESCE((SELECT json_agg(people) FROM people),'[]'))`, s.Project).Scan(&data)
		return data, err
	})
}

func (a *App) writeRole(r *http.Request, s Scope) (any, error) {
	return a.roleTx(r, s, func(tx *sql.Tx) (any, error) {
		var p struct {
			Name        string  `json:"name"`
			Description *string `json:"description"`
			Contacts    bool    `json:"export_contacts"`
			Sessions    bool    `json:"export_sessions"`
			Version     int     `json:"version"`
		}
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		p.Name = strings.TrimSpace(p.Name)
		if r.Method != "DELETE" {
			if p.Description != nil {
				*p.Description = strings.TrimSpace(*p.Description)
				if !chatText(*p.Description, 256) {
					return nil, problem(400, "Invalid role description")
				}
			}
			if !validTitle(p.Name) || strings.IndexFunc(p.Name, unicode.IsControl) >= 0 {
				return nil, problem(400, "Invalid role name")
			}
			switch strings.ToLower(p.Name) {
			case "owner", "admin", "administrator", "project owner", "agent", "管理员", "项目管理员", "项目所有者", "客服", "普通客服":
				return nil, problem(400, "Reserved role name")
			}
		}
		id, action := r.PathValue("role"), "role.created"
		var err error
		switch r.Method {
		case "POST":
			if p.Version != 0 {
				return nil, problem(400, "Invalid version")
			}
			id = newID()
			_, err = tx.Exec(`INSERT INTO project_roles(project_id,id,name,export_contacts,export_sessions,description)
    VALUES($1,$2,$3,$4,$5,COALESCE($6,''))`, s.Project, id, p.Name, p.Contacts, p.Sessions, p.Description)
		case "PATCH":
			action = "role.updated"
			err = tx.QueryRow(`UPDATE project_roles SET name=$4,export_contacts=$5,export_sessions=$6,
    description=COALESCE($7,description),version=version+1
    WHERE project_id=$1 AND id=$2 AND version=$3 RETURNING id`, s.Project, id, p.Version, p.Name, p.Contacts, p.Sessions, p.Description).Scan(&id)
		case "DELETE":
			action = "role.deleted"
			if _, err = tx.Exec(`UPDATE project_role_assignments SET role_id=NULL,version=version+1 WHERE project_id=$1 AND role_id=$2`, s.Project, id); err != nil {
				return nil, err
			}
			err = tx.QueryRow("DELETE FROM project_roles WHERE project_id=$1 AND id=$2 AND version=$3 RETURNING id", s.Project, id, p.Version).Scan(&id)
		}
		if err != nil {
			return nil, err
		}
		return result{"id": id}, record(tx, s, action, id)
	})
}

func (a *App) assignRole(r *http.Request, s Scope) (any, error) {
	return a.roleTx(r, s, func(tx *sql.Tx) (any, error) {
		var p struct {
			RoleID      *string `json:"role_id"`
			RoleVersion int     `json:"role_version"`
			Version     *int    `json:"version"`
		}
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		if p.RoleID == nil || p.Version == nil || *p.Version < 0 || *p.RoleID != "" && len(*p.RoleID) != 32 {
			return nil, problem(400, "Invalid role assignment")
		}
		user := r.PathValue("member")
		var accountRole string
		if err := tx.QueryRow("SELECT role FROM members WHERE project_id=$1 AND user_id=$2 FOR SHARE", s.Project, user).Scan(&accountRole); err != nil {
			return nil, err
		}
		if accountRole != "agent" {
			return nil, problem(403, "Cannot modify owner")
		}
		action := "role.unassigned"
		if *p.RoleID != "" {
			action = "role.assigned"
			var exists bool
			if err := tx.QueryRow("SELECT true FROM project_roles WHERE project_id=$1 AND id=$2 AND version=$3", s.Project, *p.RoleID, p.RoleVersion).Scan(&exists); err != nil {
				return nil, err
			}
		}
		var version int
		var err error
		if *p.Version == 0 {
			err = tx.QueryRow(`INSERT INTO project_role_assignments(project_id,user_id,role_id) VALUES($1,$2,NULLIF($3,''))
    ON CONFLICT DO NOTHING RETURNING version`, s.Project, user, *p.RoleID).Scan(&version)
		} else {
			err = tx.QueryRow(`UPDATE project_role_assignments SET role_id=NULLIF($3,''),version=version+1
    WHERE project_id=$1 AND user_id=$2 AND version=$4 RETURNING version`, s.Project, user, *p.RoleID, *p.Version).Scan(&version)
		}
		if err != nil {
			return nil, err
		}
		detail := user
		if *p.RoleID != "" {
			detail += " " + *p.RoleID
		}
		return result{"version": version}, record(tx, s, action, detail)
	})
}

func (a *App) exportContacts(r *http.Request, s Scope) (any, error) {
	var p struct{ IDs []string }
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if len(p.IDs) == 0 || len(p.IDs) > 5000 {
		return nil, problem(400, "Select up to 5000 contacts")
	}
	seen := map[string]bool{}
	for _, id := range p.IDs {
		if len(id) != 32 || strings.ContainsRune(id, 0) {
			return nil, problem(400, "Invalid contact ID")
		}
		if seen[id] {
			return nil, problem(404, "Missing or duplicate contacts")
		}
		seen[id] = true
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rights, err := exportRights(tx, s)
	if err != nil {
		return nil, err
	}
	if !rights.Contacts {
		return nil, problem(403, "Contact export denied")
	}
	rows, err := tx.QueryContext(r.Context(), `SELECT json_build_object('id',d.id,'name',d.name,'email',d.email,'tags',d.tags,'note',d.note)
  FROM unnest($2::text[]) WITH ORDINALITY wanted(id,position)
  JOIN chat_contacts d ON d.project_id=$1 AND d.id=wanted.id
  JOIN chat_conversations c ON c.project_id=d.project_id AND c.contact_id=d.id
  ORDER BY wanted.position`, s.Project, p.IDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]json.RawMessage, 0, len(p.IDs))
	for rows.Next() {
		var row json.RawMessage
		if err = rows.Scan(&row); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(out) != len(p.IDs) {
		return nil, problem(404, "Missing or duplicate contacts")
	}
	if err = record(tx, s, "contact.export", strconv.Itoa(len(out))); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}
