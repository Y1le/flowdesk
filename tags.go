package main

import (
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
)

func (a *App) tagRoutes(m *http.ServeMux) {
	const prefix = "/api/projects/{project}/tags"
	a.project(m, "GET "+prefix, a.tagCatalog)
	a.project(m, "POST "+prefix+"/{id}/contacts", a.tagContact)
	for _, path := range []string{prefix, prefix + "/groups"} {
		a.project(m, "POST "+path, a.editTags)
		a.project(m, "PATCH "+path+"/{id}", a.editTags)
		a.project(m, "DELETE "+path+"/{id}", a.editTags)
	}
}

func (a *App) tagContact(r *http.Request, s Scope) (any, error) {
	var body struct {
		Contact string `json:"contact_id"`
		Version int    `json:"version"`
		Add     *bool  `json:"add"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.Contact == "" || body.Add == nil || body.Version < 1 {
		return nil, problem(400, "Invalid tag")
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var name string
	var version int
	id := r.PathValue("id")
	err = tx.QueryRow(`SELECT t.name,t.version FROM customer_tags t JOIN members m ON m.project_id=t.project_id
 WHERE t.project_id=$1 AND t.id=$2 AND m.user_id=$3 FOR SHARE OF m,t`, s.Project, id, s.User).Scan(&name, &version)
	if err = tagLockError(err, body.Version, version); err != nil {
		return nil, err
	}
	var present, full bool
	err = tx.QueryRow("SELECT $3=ANY(tags),cardinality(tags)>=20 FROM chat_contacts WHERE project_id=$1 AND id=$2 FOR UPDATE", s.Project, body.Contact, name).Scan(&present, &full)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(404, "Contact not found")
	}
	if err != nil {
		return nil, err
	}
	if present == *body.Add {
		return nil, nil
	}
	if full && *body.Add {
		return nil, problem(409, "Tag limit")
	}
	action := "tag.unlinked"
	if *body.Add {
		action = "tag.linked"
	}
	_, err = tx.Exec(`UPDATE chat_contacts SET tags=CASE WHEN $4 THEN array_append(tags,$3) ELSE array_remove(tags,$3) END
 WHERE project_id=$1 AND id=$2`, s.Project, body.Contact, name, *body.Add)
	if err != nil {
		return nil, err
	}
	if err = record(tx, s, action, id+" "+body.Contact); err != nil {
		return nil, err
	}
	return nil, tx.Commit()
}

type tagValue struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	GroupID string `json:"group_id"`
	Color   string `json:"color"`
	Kind    string `json:"kind"`
	AIRule  string `json:"ai_rule"`
	Sort    int32  `json:"sort"`
	Version int    `json:"version"`
}
type tagInfo struct {
	tagValue
	Created time.Time `json:"created_at"`
	Count   int       `json:"count"`
}
type tagGroup struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Sort    int32     `json:"sort"`
	Version int       `json:"version"`
	Created time.Time `json:"created_at"`
	Count   int       `json:"count"`
}

func (a *App) tagCatalog(r *http.Request, s Scope) (any, error) {
	tx, err := a.db.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var owner bool
	err = tx.QueryRow("SELECT role='owner' FROM members WHERE project_id=$1 AND user_id=$2", s.Project, s.User).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(403, "Project access denied")
	}
	if err != nil {
		return nil, err
	}
	groups := []tagGroup{}
	rows, err := tx.Query(`SELECT g.id,g.name,g.sort,g.version,g.created_at,count(DISTINCT c.id)
 FROM tag_groups g LEFT JOIN customer_tags t ON t.project_id=g.project_id AND t.group_id=g.id
 LEFT JOIN chat_contacts c ON c.project_id=g.project_id AND t.name=ANY(c.tags)
 WHERE g.project_id=$1 GROUP BY g.project_id,g.id ORDER BY g.sort DESC,g.created_at DESC,g.id`, s.Project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var g tagGroup
		if err = rows.Scan(&g.ID, &g.Name, &g.Sort, &g.Version, &g.Created, &g.Count); err != nil {
			return nil, err
		}
		groups = append(groups, g)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	tags := []tagInfo{}
	rows, err = tx.Query(`WITH counts AS (
    SELECT label,count(DISTINCT id) AS total FROM chat_contacts CROSS JOIN LATERAL unnest(tags) AS t(label)
    WHERE project_id=$1 GROUP BY label
 )
 SELECT t.id,t.name,coalesce(t.group_id,''),t.color,t.kind,CASE WHEN $2 THEN t.ai_rule ELSE '' END,
 t.sort,t.version,t.created_at,coalesce(c.total,0)
 FROM customer_tags t LEFT JOIN counts c ON t.name=c.label
 WHERE project_id=$1 ORDER BY t.sort DESC,t.created_at,t.id`, s.Project, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v tagInfo
		if err = rows.Scan(&v.ID, &v.Name, &v.GroupID, &v.Color, &v.Kind, &v.AIRule, &v.Sort, &v.Version, &v.Created, &v.Count); err != nil {
			return nil, err
		}
		tags = append(tags, v)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return result{"tags": tags, "groups": groups}, tx.Commit()
}

func tagLockError(err error, version, actual int) error {
	if errors.Is(err, sql.ErrNoRows) {
		return problem(404, "Tag not found")
	}
	if err != nil {
		return err
	}
	if version != actual {
		return problem(409, "Tag changed")
	}
	return nil
}

var tagColor = regexp.MustCompile("^#[a-fA-F0-9]{6}$")

func writeTag(tx *sql.Tx, project string, v tagValue, remove bool) (string, error) {
	var old string
	if v.ID != "" {
		var ver int
		err := tx.QueryRow("SELECT name,version FROM customer_tags WHERE project_id=$1 AND id=$2 FOR UPDATE", project, v.ID).Scan(&old, &ver)
		if err = tagLockError(err, v.Version, ver); err != nil {
			return "", err
		}
	}
	if remove {
		var inUse bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT FROM campaign_drafts WHERE project_id=$1 AND tag=$2)
       OR EXISTS(SELECT FROM automation_rules WHERE project_id=$1 AND action='tag' AND value=$2 AND deleted_at IS NULL)`, project, old).Scan(&inUse)
		if err != nil {
			return "", err
		}
		if inUse {
			return "", problem(409, "Tag in use")
		}
		if _, err = tx.Exec("UPDATE chat_contacts SET tags=array_remove(tags,$2) WHERE project_id=$1 AND $2=ANY(tags)", project, old); err != nil {
			return "", err
		}
		if _, err = tx.Exec("UPDATE site_plugin_threads SET tags=array_remove(tags,$2) WHERE project_id=$1 AND $2=ANY(tags)", project, old); err != nil {
			return "", err
		}
		_, err = tx.Exec("DELETE FROM customer_tags WHERE project_id=$1 AND id=$2", project, v.ID)
		return v.ID, err
	}
	v.Name = strings.TrimSpace(v.Name)
	if v.Color == "" {
		v.Color = "#2563eb"
	}
	if v.Kind == "" {
		v.Kind = "general"
	}
	if v.Name == "" || !chatText(v.Name, 64) || strings.ContainsAny(v.Name, "\r\n") || !tagColor.MatchString(v.Color) || !chatText(v.AIRule, 2000) ||
		(v.Kind != "manual" && v.Kind != "general" && v.Kind != "ai") {
		return "", problem(400, "Invalid tag")
	}
	if v.Kind == "manual" {
		v.AIRule = ""
		var inUse bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT FROM automation_rules WHERE project_id=$1 AND action='tag' AND value=$2 AND deleted_at IS NULL)`, project, old).Scan(&inUse)
		if err != nil {
			return "", err
		}
		if inUse {
			return "", problem(409, "Tag in use")
		}
	}
	if v.GroupID != "" {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT FROM tag_groups WHERE project_id=$1 AND id=$2)", project, v.GroupID).Scan(&exists); err != nil {
			return "", err
		}
		if !exists {
			return "", problem(404, "Tag not found")
		}
	}
	if v.ID == "" {
		v.ID = newID()
		_, err := tx.Exec(`INSERT INTO customer_tags(project_id,id,name,group_id,color,kind,sort,ai_rule) VALUES($1,$2,$3,NULLIF($4,''),$5,$6,$7,$8)`, project, v.ID, v.Name, v.GroupID, v.Color, v.Kind, v.Sort, v.AIRule)
		return v.ID, uniqueErr(err)
	}
	_, err := tx.Exec(`UPDATE customer_tags SET name=$3,group_id=NULLIF($4,''),color=$5,kind=$6,sort=$7,ai_rule=$8,version=version+1
 WHERE project_id=$1 AND id=$2`, project, v.ID, v.Name, v.GroupID, v.Color, v.Kind, v.Sort, v.AIRule)
	if err != nil {
		return "", uniqueErr(err)
	}
	if old != v.Name {
		for _, q := range []string{
			`UPDATE automation_rules SET value=$3 WHERE project_id=$1 AND action='tag' AND value=$2 AND deleted_at IS NULL`,
			`UPDATE campaign_drafts SET tag=$3,version=version+1,updated_at=clock_timestamp() WHERE project_id=$1 AND tag=$2`,
			`UPDATE chat_contacts SET tags=array_replace(tags,$2,$3) WHERE project_id=$1 AND $2=ANY(tags)`,
			`UPDATE site_plugin_threads SET tags=array_replace(tags,$2,$3) WHERE project_id=$1 AND $2=ANY(tags)`,
		} {
			if _, err = tx.Exec(q, project, old, v.Name); err != nil {
				return "", err
			}
		}
	}
	return v.ID, nil
}

type tagGroupChange struct {
	Name    string     `json:"name"`
	Sort    int32      `json:"sort"`
	Version int        `json:"version"`
	Values  []tagValue `json:"values"`
	Removed []tagValue `json:"removed"`
}

func writeGroup(tx *sql.Tx, project, id string, g tagGroupChange, remove bool) (string, error) {
	if id != "" {
		var actual int
		err := tx.QueryRow("SELECT version FROM tag_groups WHERE project_id=$1 AND id=$2 FOR UPDATE", project, id).Scan(&actual)
		if err = tagLockError(err, g.Version, actual); err != nil {
			return "", err
		}
	}
	if remove {
		if _, err := tx.Exec("UPDATE customer_tags SET group_id=NULL,version=version+1 WHERE project_id=$1 AND group_id=$2", project, id); err != nil {
			return "", err
		}
		_, err := tx.Exec("DELETE FROM tag_groups WHERE project_id=$1 AND id=$2", project, id)
		return id, err
	}
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" || !chatText(g.Name, 150) || strings.ContainsAny(g.Name, "\r\n") || len(g.Values)+len(g.Removed) > 500 {
		return "", problem(400, "Invalid tag")
	}
	var err error
	if id == "" {
		id = newID()
		_, err = tx.Exec("INSERT INTO tag_groups(project_id,id,name,sort) VALUES($1,$2,$3,$4)", project, id, g.Name, g.Sort)
	} else {
		_, err = tx.Exec("UPDATE tag_groups SET name=$3,sort=$4,version=version+1 WHERE project_id=$1 AND id=$2", project, id, g.Name, g.Sort)
	}
	if err != nil {
		return "", uniqueErr(err)
	}
	for _, v := range g.Removed {
		var valid bool
		if err = tx.QueryRow("SELECT EXISTS (SELECT FROM customer_tags WHERE project_id=$1 AND id=$2 AND group_id=$3)", project, v.ID, id).Scan(&valid); err != nil {
			return "", err
		}
		if !valid {
			return "", problem(409, "Tag changed")
		}
		if _, err = writeTag(tx, project, v, true); err != nil {
			return "", err
		}
	}
	for _, v := range g.Values {
		v.GroupID = id
		if _, err = writeTag(tx, project, v, false); err != nil {
			return "", err
		}
	}
	return id, nil
}

func (a *App) editTags(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var allowed bool
	err = tx.QueryRow(`SELECT m.role='owner' FROM members m JOIN projects p ON m.project_id=p.id
 WHERE m.project_id=$1 AND m.user_id=$2 FOR NO KEY UPDATE OF p FOR SHARE OF m`, s.Project, s.User).Scan(&allowed)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !allowed {
		return nil, problem(403, "Owner access required")
	}
	if err != nil {
		return nil, err
	}
	remove := r.Method == http.MethodDelete
	id := r.PathValue("id")
	subject := "tag"
	if strings.Contains(r.Pattern, "/tags/groups") {
		subject = "tag_group"
		var g tagGroupChange
		if err = decode(r, &g); err != nil {
			return nil, err
		}
		id, err = writeGroup(tx, s.Project, id, g, remove)
	} else {
		var v tagValue
		if err = decode(r, &v); err != nil {
			return nil, err
		}
		v.ID = id
		id, err = writeTag(tx, s.Project, v, remove)
	}
	if err != nil {
		return nil, err
	}
	action := map[string]string{"POST": "created", "PATCH": "updated", "DELETE": "deleted"}[r.Method]
	if err = record(tx, s, subject+"."+action, id); err != nil {
		return nil, err
	}
	return result{"id": id}, tx.Commit()
}
