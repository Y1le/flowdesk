package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

func (a *App) viewRoutes(m *http.ServeMux) {
	const prefix = "/api/projects/{project}/views"
	a.project(m, "GET "+prefix, a.chatViews)
	a.project(m, "POST "+prefix, a.saveChatView)
	a.project(m, "PUT "+prefix+"/permissions", a.saveChatView)
	a.project(m, "PATCH "+prefix+"/{view}", a.saveChatView)
	a.project(m, "DELETE "+prefix+"/{view}", a.saveChatView)
}

type savedChatView struct {
	Name       string   `json:"name"`
	Query      string   `json:"query"`
	Flags      []string `json:"flags"`
	Member     string   `json:"member"`
	Tag        string   `json:"tag"`
	Archived   bool     `json:"archived"`
	Visibility string   `json:"visibility"`
	Shares     []string `json:"shares"`
	Version    int      `json:"version"`
}

func (v *savedChatView) validate(creator string) error {
	v.Name = strings.TrimSpace(v.Name)
	v.Query = strings.TrimSpace(v.Query)
	v.Tag = strings.TrimSpace(v.Tag)
	if v.Name == "" || !chatText(v.Name, 36) || !chatText(v.Query, 160) || !chatText(v.Tag, 64) || !chatText(v.Member, 128) || strings.ContainsAny(v.Name+v.Query+v.Tag, "\r\n") {
		return problem(400, "Invalid chat view")
	}
	if v.Flags == nil {
		v.Flags = []string{}
	}
	seen := map[string]bool{}
	for _, flag := range v.Flags {
		switch flag {
		case "read", "unread", "waiting", "individual", "group", "muted":
		default:
			return problem(400, "Invalid view filters")
		}
		if seen[flag] {
			return problem(400, "Invalid view filters")
		}
		seen[flag] = true
	}
	if seen["read"] && seen["unread"] || seen["individual"] && seen["group"] {
		return problem(400, "Invalid view filters")
	}
	return v.validateVisibility(creator)
}
func (v *savedChatView) validateVisibility(creator string) error {
	if v.Visibility == "" {
		v.Visibility = "private"
	}
	if (v.Visibility != "private" && v.Visibility != "all" && v.Visibility != "selected") || (v.Visibility == "selected") != (len(v.Shares) > 0) {
		return problem(400, "Invalid view recipients")
	}
	recipients := map[string]bool{}
	for _, uid := range v.Shares {
		if uid == "" || uid == creator || !chatText(uid, 128) || recipients[uid] {
			return problem(400, "Invalid view recipients")
		}
		recipients[uid] = true
	}
	return nil
}

func (a *App) chatViews(r *http.Request, s Scope) (any, error) {
	var items json.RawMessage
	e := a.db.QueryRowContext(r.Context(), `SELECT coalesce((SELECT json_agg(x ORDER BY x.mine DESC,x.name,x.id) FROM (
 SELECT v.id,v.name,v.query,v.flags,v.member_id AS member,v.tag,v.archived,v.version,v.created_at,
 v.creator_id=$2 AS mine,u.name AS creator,v.visibility,
 CASE WHEN m.role='owner' THEN coalesce((SELECT json_agg(user_id ORDER BY user_id)
  FROM chat_view_shares WHERE project_id=v.project_id AND view_id=v.id),'[]') ELSE '[]'::json END AS shares
 FROM chat_views v JOIN users u ON u.id=v.creator_id
 WHERE v.project_id=$1 AND ((v.visibility='private' AND v.creator_id=$2) OR v.visibility='all' OR (m.role='owner' AND v.visibility='selected') OR EXISTS(
  SELECT 1 FROM chat_view_shares g WHERE g.project_id=v.project_id AND g.view_id=v.id AND g.user_id=$2))
 ) x),'[]') FROM members m WHERE m.project_id=$1 AND m.user_id=$2`, s.Project, s.User).Scan(&items)
	if e == sql.ErrNoRows {
		return nil, problem(403, "Project access denied")
	}
	return items, e
}

func (a *App) saveChatView(r *http.Request, s Scope) (any, error) {
	var v savedChatView
	id := r.PathValue("view")
	var batch struct {
		Views []struct {
			ID      string `json:"id"`
			Version int    `json:"version"`
		} `json:"views"`
		Visibility string   `json:"visibility"`
		Shares     []string `json:"shares"`
	}
	if r.Method == "PUT" {
		if s.Role != "owner" {
			return nil, problem(403, "Owner access required")
		}
		if e := decode(r, &batch); e != nil || len(batch.Views) == 0 || len(batch.Views) > 100 || batch.Visibility == "" {
			return nil, problem(400, "Invalid view batch")
		}
		v.Visibility = batch.Visibility
		v.Shares = batch.Shares
		if e := v.validateVisibility(s.User); e != nil {
			return nil, e
		}
		sort.Slice(batch.Views, func(i, j int) bool { return batch.Views[i].ID < batch.Views[j].ID })
		for i, item := range batch.Views {
			if item.ID == "" || !chatText(item.ID, 128) || item.Version < 1 || i > 0 && item.ID == batch.Views[i-1].ID {
				return nil, problem(400, "Invalid view batch")
			}
		}
	} else if r.Method == "DELETE" {
		v.Version, _ = strconv.Atoi(r.URL.Query().Get("version"))
	} else {
		if e := decode(r, &v); e != nil {
			return nil, e
		}
		if e := v.validate(s.User); e != nil {
			return nil, e
		}
	}
	if v.Visibility != "" && v.Visibility != "private" && s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	users := append([]string{s.User}, v.Shares...)
	if v.Member != "" {
		users = append(users, v.Member)
	}
	list, _ := json.Marshal(users)
	var member, valid bool
	e = tx.QueryRow(`WITH requested AS (SELECT DISTINCT jsonb_array_elements_text($2::jsonb) AS uid),
 locked AS (SELECT user_id,role FROM members WHERE project_id=$1 AND user_id IN (SELECT uid FROM requested)
 ORDER BY user_id FOR SHARE)
 SELECT EXISTS(SELECT 1 FROM locked WHERE user_id=$3 AND role=$4),
 (SELECT count(*) FROM requested)=(SELECT count(*) FROM locked)
 AND NOT EXISTS(SELECT 1 FROM locked WHERE user_id=ANY($5::text[]) AND role<>'agent')`, s.Project, list, s.User, s.Role, v.Shares).Scan(&member, &valid)
	if e != nil {
		return nil, e
	}
	if !member {
		return nil, problem(403, "Project access denied")
	}
	if !valid {
		return nil, problem(400, "Invalid view recipients")
	}
	if r.Method == "PUT" {
		for _, item := range batch.Views {
			res, e := tx.Exec("UPDATE chat_views SET visibility=$4,version=version+1 WHERE project_id=$1 AND id=$2 AND version=$3 AND (creator_id=$5 OR visibility<>'private')", s.Project, item.ID, item.Version, v.Visibility, s.User)
			if e != nil {
				return nil, e
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return nil, problem(409, "View changed")
			}
			if e = replaceViewShares(tx, s, item.ID, v); e != nil {
				return nil, e
			}
		}
		if e = tx.Commit(); e != nil {
			return nil, e
		}
		a.changed(s.Project)
		return result{"updated": len(batch.Views)}, nil
	}
	changeShares := r.Method == "POST" && v.Visibility != "private"
	if id != "" {
		var revision int
		e = tx.QueryRow(`SELECT version, visibility<>$5 OR
 ARRAY(SELECT user_id FROM chat_view_shares WHERE project_id=$1 AND view_id=$2 ORDER BY user_id)
 <> ARRAY(SELECT unnest($6::text[]) ORDER BY 1)
 FROM chat_views WHERE project_id=$1 AND id=$2
 AND ((visibility='private' AND creator_id=$3) OR (visibility<>'private' AND $4)) FOR UPDATE`,
			s.Project, id, s.User, s.Role == "owner", v.Visibility, v.Shares).Scan(&revision, &changeShares)
		if e == sql.ErrNoRows {
			return nil, problem(404, "View not found")
		}
		if e != nil {
			return nil, e
		}
		if v.Version != revision {
			return nil, problem(409, "View changed")
		}
	}
	flags, _ := json.Marshal(v.Flags)
	action := "view.created"
	switch r.Method {
	case "POST":
		id = newID()
		_, e = tx.Exec(`INSERT INTO chat_views(project_id,id,creator_id,name,query,flags,member_id,tag,archived,visibility)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, s.Project, id, s.User, v.Name, v.Query, flags, v.Member, v.Tag, v.Archived, v.Visibility)
	case "PATCH":
		action = "view.updated"
		_, e = tx.Exec(`UPDATE chat_views SET name=$3,query=$4,flags=$5,member_id=$6,tag=$7,archived=$8,version=version+1,visibility=$9 WHERE project_id=$1 AND id=$2`, s.Project, id, v.Name, v.Query, flags, v.Member, v.Tag, v.Archived, v.Visibility)
	case "DELETE":
		action = "view.deleted"
		_, e = tx.Exec("DELETE FROM chat_views WHERE project_id=$1 AND id=$2", s.Project, id)
	}
	if e != nil {
		return nil, uniqueErr(e)
	}
	if e = record(tx, s, action, id); e != nil {
		return nil, e
	}
	if r.Method != "DELETE" && changeShares {
		if e = replaceViewShares(tx, s, id, v); e != nil {
			return nil, e
		}
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	a.changed(s.Project)
	return result{"id": id}, nil
}

func replaceViewShares(tx *sql.Tx, s Scope, id string, v savedChatView) error {
	if _, e := tx.Exec("DELETE FROM chat_view_shares WHERE project_id=$1 AND view_id=$2", s.Project, id); e != nil {
		return e
	}
	if len(v.Shares) > 0 {
		if _, e := tx.Exec("INSERT INTO chat_view_shares(project_id,view_id,user_id) SELECT $1,$2,unnest($3::text[])", s.Project, id, v.Shares); e != nil {
			return e
		}
	}
	return record(tx, s, "view.permissions", id+" "+v.Visibility+" "+strconv.Itoa(len(v.Shares)))
}
