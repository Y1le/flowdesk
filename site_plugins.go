package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (a *App) sitePluginRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/site-plugins"
	const plugin = root + "/{plugin}"
	const threads = plugin + "/conversations"
	a.project(m, "GET "+root, a.listSitePlugins)
	a.project(m, "POST "+root, a.manageSitePlugin)
	a.project(m, "PATCH "+plugin, a.manageSitePlugin)
	a.project(m, "DELETE "+plugin, a.manageSitePlugin)
	a.project(m, "PUT "+root+"/bindings", a.manageSitePlugin)
	a.project(m, "POST "+plugin+"/distribute", a.manageSitePlugin)
	a.project(m, "GET "+threads, a.sitePluginChat)
	a.project(m, "GET "+threads+"/{id}/messages", a.sitePluginChat)
	a.project(m, "POST "+threads+"/{id}/messages", a.sitePluginChat)
	a.project(m, "POST "+threads+"/{id}/action", a.sitePluginChat)
}

func (a *App) listSitePlugins(r *http.Request, s Scope) (any, error) {
	var data json.RawMessage
	err := a.db.QueryRowContext(r.Context(), `
 WITH actor AS (
  SELECT role='owner' AS admin FROM members WHERE project_id=$1 AND user_id=$2
 ), visible AS (
  SELECT w.id,w.id='default' AS is_default,coalesce(nullif(w.name,''),p.name) AS name,
   coalesce(nullif(w.title,''),nullif(w.name,''),p.name) AS title,w.site_url,w.note,
   w.widget_key,w.enabled,w.version,w.created_at,w.deleted_at IS NOT NULL AS deleted
  FROM site_plugins w JOIN projects p ON p.id=w.project_id CROSS JOIN actor
  WHERE w.project_id=$1 AND (w.deleted_at IS NULL OR actor.admin AND $3)
   AND site_plugin_access($1,w.id,$2)
 ), grants AS (
  SELECT b.plugin_id,b.user_id,b.receiving FROM site_plugin_bindings b JOIN visible v ON v.id=b.plugin_id WHERE b.project_id=$1
  UNION ALL SELECT 'default',user_id,receiving FROM website_bindings WHERE project_id=$1 AND EXISTS(SELECT FROM visible WHERE is_default)
 ), threads AS (
  SELECT c.plugin_id,c.id,c.status,c.waiting_since IS NOT NULL AS waiting,false AS archived
  FROM site_plugin_threads c JOIN visible v ON v.id=c.plugin_id WHERE c.project_id=$1 AND c.status IS NOT NULL
  UNION ALL
  SELECT 'default',c.id,c.status,c.waiting_since IS NOT NULL,c.archived
  FROM chat_conversations c JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
  WHERE c.project_id=$1 AND d.visitor_id IS NOT NULL AND EXISTS(SELECT FROM visible WHERE is_default)
 ), counts AS (
  SELECT plugin_id,count(*) AS total,count(*) FILTER(WHERE status='unassigned' AND NOT archived) AS queued,
   count(*) FILTER(WHERE status='open') AS opened,count(*) FILTER(WHERE status='closed') AS closed,
   count(*) FILTER(WHERE waiting) AS waiting FROM threads GROUP BY plugin_id
 ), messages AS (
  SELECT m.plugin_id,m.kind FROM site_plugin_messages m JOIN visible v ON v.id=m.plugin_id WHERE m.project_id=$1
  UNION ALL SELECT 'default',m.kind FROM chat_messages m JOIN threads t ON t.plugin_id='default' AND t.id=m.conversation_id WHERE m.project_id=$1
 ), totals AS (
  SELECT plugin_id,count(*) FILTER(WHERE kind='incoming') AS incoming,count(*) FILTER(WHERE kind='outgoing') AS outgoing
  FROM messages GROUP BY plugin_id
 ), plugins AS (
  SELECT v.*,coalesce((SELECT json_agg(json_build_object('user_id',user_id,'receiving',receiving) ORDER BY user_id)
   FROM grants g WHERE g.plugin_id=v.id),'[]') AS bindings,
   json_build_object('total',coalesce(c.total,0),'queued',coalesce(c.queued,0),'open',coalesce(c.opened,0),
    'closed',coalesce(c.closed,0),'waiting',coalesce(c.waiting,0),'incoming',coalesce(t.incoming,0),'outgoing',coalesce(t.outgoing,0)) AS stats
  FROM visible v LEFT JOIN counts c ON c.plugin_id=v.id LEFT JOIN totals t ON t.plugin_id=v.id
 )
 SELECT json_build_object('can_manage',admin,
 'plugins',coalesce((SELECT json_agg(plugins ORDER BY is_default DESC,created_at,id) FROM plugins),'[]'),
 'members',coalesce((SELECT json_agg(json_build_object('id',m.user_id,'role',m.role,'name',u.name,
  'email',CASE WHEN admin OR m.user_id=$2 THEN u.email ELSE '' END,
  'available',(admin OR m.user_id=$2) AND website_agent_ready($1,m.user_id)) ORDER BY u.name,u.id)
  FROM members m JOIN users u ON u.id=m.user_id WHERE m.project_id=$1 AND
   (admin OR m.role='owner' OR m.user_id IN (SELECT user_id FROM grants))),'[]')) FROM actor`,
		s.Project, s.User, r.URL.Query().Get("deleted") == "1").Scan(&data)
	if err == sql.ErrNoRows {
		return nil, problem(403, "Project access denied")
	}
	return data, err
}

type sitePluginRef struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}
type sitePluginEdit struct {
	Version  int64            `json:"version"`
	Name     *string          `json:"name"`
	Title    *string          `json:"title"`
	URL      *string          `json:"site_url"`
	Note     *string          `json:"note"`
	Enabled  *bool            `json:"enabled"`
	Bindings []websiteBinding `json:"bindings"`
}

func (p *sitePluginEdit) normalize(create bool) error {
	if create && (p.Name == nil || p.Version != 0) || !create && (p.Bindings != nil || p.Name == nil && p.Title == nil && p.URL == nil && p.Note == nil && p.Enabled == nil) {
		return problem(400, "Invalid plugin settings")
	}
	for _, s := range []*string{p.Name, p.Title, p.URL, p.Note} {
		if s != nil {
			*s = strings.TrimSpace(*s)
		}
	}
	if p.Name != nil && (*p.Name == "" || !chatText(*p.Name, 100) || strings.ContainsAny(*p.Name, "\r\n")) ||
		p.Title != nil && (!chatText(*p.Title, 120) || strings.ContainsAny(*p.Title, "\r\n")) ||
		p.Note != nil && !chatText(*p.Note, 1000) {
		return problem(400, "Invalid plugin text")
	}
	if p.URL != nil && *p.URL != "" {
		u, err := url.Parse(*p.URL)
		if err != nil || !chatText(*p.URL, 2048) || u.Hostname() == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
			return problem(400, "Invalid website URL")
		}
	}
	return nil
}

func validateSiteAgents(tx *sql.Tx, project string, bindings []websiteBinding) error {
	seen := map[string]bool{}
	for _, b := range bindings {
		if b.User == "" || !chatText(b.User, 128) || seen[b.User] {
			return problem(400, "Invalid plugin bindings")
		}
		seen[b.User] = true
	}
	rows, err := tx.Query("SELECT user_id FROM members WHERE project_id=$1 AND role='agent' ORDER BY user_id FOR SHARE", project)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return err
		}
		delete(seen, id)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(seen) != 0 {
		return problem(400, "Invalid plugin bindings")
	}
	return nil
}

func replaceSiteAgents(tx *sql.Tx, s Scope, id string, bindings []websiteBinding) error {
	if id == "default" {
		return replaceBindings(tx, s, bindings)
	}
	raw, _ := json.Marshal(bindings)
	_, err := tx.Exec(`DELETE FROM site_plugin_bindings b WHERE project_id=$1 AND plugin_id=$2
  AND NOT EXISTS(SELECT FROM jsonb_to_recordset($3::jsonb) AS i(user_id text) WHERE i.user_id=b.user_id)`, s.Project, id, raw)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO site_plugin_bindings(project_id,plugin_id,user_id,receiving)
  SELECT $1,$2,user_id,receiving FROM jsonb_to_recordset($3::jsonb) AS i(user_id text,receiving boolean)
  ON CONFLICT(project_id,plugin_id,user_id) DO UPDATE SET receiving=excluded.receiving`, s.Project, id, raw)
	return err
}

func lockSitePlugin(tx *sql.Tx, s Scope, ref sitePluginRef) error {
	if ref.ID == "" || !chatText(ref.ID, 64) || ref.Version <= 0 {
		return problem(400, "Invalid plugin version")
	}
	var version int64
	err := tx.QueryRow(`SELECT version FROM site_plugins WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, s.Project, ref.ID).Scan(&version)
	if err == sql.ErrNoRows {
		return problem(404, "Plugin not found")
	}
	if err == nil && version != ref.Version {
		return problem(409, "Plugin changed")
	}
	return err
}

func (a *App) manageSitePlugin(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = lockRoster(tx, s, true); err != nil {
		return nil, err
	}
	id := r.PathValue("plugin")
	out := result{"id": id}
	action := r.Method
	switch {
	case r.Method == "PUT":
		var p struct {
			Plugins  []sitePluginRef  `json:"plugins"`
			Bindings []websiteBinding `json:"bindings"`
		}
		if err = decode(r, &p); err != nil || len(p.Plugins) == 0 || p.Bindings == nil {
			return nil, problem(400, "Invalid plugin bindings")
		}
		if err = validateSiteAgents(tx, s.Project, p.Bindings); err != nil {
			return nil, err
		}
		ids := []string{}
		seen := map[string]bool{}
		for _, ref := range p.Plugins {
			if seen[ref.ID] {
				return nil, problem(400, "Repeated plugin")
			}
			seen[ref.ID] = true
			ids = append(ids, ref.ID)
			if err = lockSitePlugin(tx, s, ref); err != nil {
				return nil, err
			}
		}
		for _, ref := range p.Plugins {
			if err = replaceSiteAgents(tx, s, ref.ID, p.Bindings); err != nil {
				return nil, err
			}
			if ref.ID != "default" {
				if _, err = tx.Exec("UPDATE site_plugins SET version=version+1 WHERE project_id=$1 AND id=$2", s.Project, ref.ID); err != nil {
					return nil, err
				}
			}
		}
		id, action = strings.Join(ids, ","), "bindings"
		out = result{"ok": true}
	case r.Method == "DELETE":
		v, _ := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
		if id == "default" {
			return nil, problem(400, "Default plugin cannot be deleted")
		}
		if err = lockSitePlugin(tx, s, sitePluginRef{id, v}); err != nil {
			return nil, err
		}
		_, err = tx.Exec("UPDATE site_plugins SET enabled=false,deleted_at=clock_timestamp(),version=version+1 WHERE project_id=$1 AND id=$2", s.Project, id)
		action = "deleted"
	case r.Method == "POST" && id != "":
		var count int
		if id == "default" {
			count, err = distributeWebsite(tx, s)
		} else {
			count, err = distributeSitePlugin(tx, s, id)
		}
		out = result{"assigned": count}
		action = "distributed"
	default:
		var p sitePluginEdit
		create := r.Method == "POST"
		if err = decode(r, &p); err != nil {
			return nil, err
		}
		if err = p.normalize(create); err != nil {
			return nil, err
		}
		if create {
			if p.Bindings != nil {
				if err = validateSiteAgents(tx, s.Project, p.Bindings); err != nil {
					return nil, err
				}
			}
			id = newID()
			_, err = tx.Exec(`INSERT INTO site_plugins(project_id,id,widget_key,name,title,site_url,note,enabled)
    VALUES($1,$2,$3,$4,coalesce($5,''),coalesce($6,''),coalesce($7,''),coalesce($8,true))`, s.Project, id, newID(), p.Name, p.Title, p.URL, p.Note, p.Enabled)
			if err == nil && p.Bindings != nil {
				err = replaceSiteAgents(tx, s, id, p.Bindings)
			}
			action, out["id"] = "created", id
		} else {
			if err = lockSitePlugin(tx, s, sitePluginRef{id, p.Version}); err != nil {
				return nil, err
			}
			if id == "default" && p.Enabled != nil {
				if _, err = tx.Exec("UPDATE projects SET widget_enabled=$2 WHERE id=$1", s.Project, p.Enabled); err != nil {
					return nil, err
				}
				p.Enabled = nil
			}
			_, err = tx.Exec(`UPDATE site_plugins SET name=coalesce($3,name),title=coalesce($4,title),site_url=coalesce($5,site_url),
    note=coalesce($6,note),enabled=coalesce($7,enabled),version=version+1 WHERE project_id=$1 AND id=$2`,
				s.Project, id, p.Name, p.Title, p.URL, p.Note, p.Enabled)
			action = "updated"
		}
	}
	if err != nil {
		return nil, err
	}
	if err = record(tx, s, "site_plugin."+action, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err == nil {
		a.changed(s.Project)
	}
	return out, err
}
