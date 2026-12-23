package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

func (a *App) bindingRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}"
	a.project(m, "GET "+root+"/binding-targets", a.websiteTargets)
	a.project(m, "GET "+root+"/bindings", a.websiteBindings)
	a.project(m, "PUT "+root+"/bindings", a.websiteBindings)
	a.project(m, "POST "+root+"/bindings/distribute", a.websiteBindings)
}

func (a *App) websiteTargets(r *http.Request, s Scope) (any, error) {
	var ids json.RawMessage
	e := a.db.QueryRowContext(r.Context(), `SELECT coalesce((SELECT json_agg(user_id ORDER BY user_id)
 FROM members m WHERE m.project_id=$1 AND website_access($1,m.user_id)),'[]') WHERE website_access($1,$2)`, s.Project, s.User).Scan(&ids)
	if e == sql.ErrNoRows {
		return nil, problem(403, "Website access denied")
	}
	return ids, e
}

type websiteBinding struct {
	User      string `json:"user_id"`
	Receiving bool   `json:"receiving"`
}
type websiteBindingUpdate struct {
	Version  *int64           `json:"version"`
	Bindings []websiteBinding `json:"bindings"`
}

func (a *App) websiteBindings(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var input websiteBindingUpdate
	write := r.Method != "GET"
	if write {
		if e := decode(r, &input); e != nil || input.Version == nil {
			return nil, problem(400, "Missing binding version")
		}
		if r.Method == "PUT" && input.Bindings == nil || r.Method == "POST" && input.Bindings != nil {
			return nil, problem(400, "Invalid website bindings")
		}
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if _, e = lockRoster(tx, s, write); e != nil {
		return nil, e
	}
	var version int64
	if write {
		// Lock requested members before the revision row. Member removal uses this order too.
		if r.Method == "PUT" {
			seen := map[string]bool{}
			for _, b := range input.Bindings {
				if b.User == "" || !chatText(b.User, 128) || seen[b.User] {
					return nil, problem(400, "Invalid website bindings")
				}
				seen[b.User] = true
			}
			// Lock omitted members too: their grants may be released below.
			rows, e := tx.Query(`SELECT user_id FROM members WHERE project_id=$1
 AND role='agent' ORDER BY user_id FOR SHARE`, s.Project)
			if e != nil {
				return nil, e
			}
			defer rows.Close()
			for rows.Next() {
				var id string
				if e = rows.Scan(&id); e != nil {
					return nil, e
				}
				delete(seen, id)
			}
			if e = rows.Err(); e != nil {
				return nil, e
			}
			if len(seen) > 0 {
				return nil, problem(400, "Invalid website bindings")
			}
		}
		e = tx.QueryRow("SELECT version FROM website_binding_settings WHERE project_id=$1 FOR UPDATE", s.Project).Scan(&version)
		if e != nil {
			return nil, e
		}
		if version != *input.Version {
			return nil, problem(409, "Website bindings changed")
		}
		if r.Method == "PUT" {
			if e = replaceBindings(tx, s, input.Bindings); e != nil {
				return nil, e
			}
		} else {
			count, e := distributeWebsite(tx, s)
			if e != nil {
				return nil, e
			}
			if e = tx.Commit(); e == nil && count > 0 {
				a.changed(s.Project)
			}
			return result{"assigned": count}, e
		}
	}
	var out json.RawMessage
	e = tx.QueryRow(`SELECT json_build_object('version',cfg.version,'widget_enabled',p.widget_enabled,
 'queued',(SELECT count(*) FROM chat_conversations c JOIN chat_contacts d ON d.project_id=c.project_id AND d.id=c.contact_id
 WHERE c.project_id=p.id AND c.status='unassigned' AND NOT c.archived AND d.visitor_id IS NOT NULL),
 'members',coalesce((SELECT json_agg(json_build_object(
 'id',m.user_id,'name',u.name,'email',u.email,'bound',b.user_id IS NOT NULL,
 'receiving',coalesce(b.receiving,false),'available',website_agent_ready(p.id,m.user_id),
 'open',(SELECT count(*) FROM chat_conversations c JOIN chat_contacts d ON d.project_id=c.project_id AND d.id=c.contact_id
 WHERE c.project_id=p.id AND c.assignee_id=m.user_id AND c.status='open' AND d.visitor_id IS NOT NULL))
 ORDER BY u.name,u.email) FROM members m JOIN users u ON u.id=m.user_id
 LEFT JOIN website_bindings b ON b.project_id=m.project_id AND b.user_id=m.user_id
 WHERE m.project_id=p.id AND m.role='agent'),'[]'))
 FROM projects p JOIN website_binding_settings cfg ON cfg.project_id=p.id WHERE p.id=$1`, s.Project).Scan(&out)
	if e != nil {
		return nil, e
	}
	if e = tx.Commit(); e == nil && write {
		a.changed(s.Project)
	}
	return out, e
}

func replaceBindings(tx *sql.Tx, s Scope, bindings []websiteBinding) error {
	raw, _ := json.Marshal(bindings)
	_, e := tx.Exec(`DELETE FROM website_bindings b WHERE project_id=$1
 AND NOT EXISTS(SELECT 1 FROM jsonb_to_recordset($2::jsonb) AS i(user_id text) WHERE i.user_id=b.user_id)`, s.Project, raw)
	if e != nil {
		return e
	}
	_, e = tx.Exec(`INSERT INTO website_bindings(project_id,user_id,receiving)
 SELECT $1,user_id,receiving FROM jsonb_to_recordset($2::jsonb) AS i(user_id text,receiving boolean)
 ON CONFLICT(project_id,user_id) DO UPDATE SET receiving=excluded.receiving
 WHERE website_bindings.receiving<>excluded.receiving`, s.Project, raw)
	if e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE website_binding_settings SET version=version+1 WHERE project_id=$1", s.Project); e != nil {
		return e
	}
	return record(tx, s, "website.bindings", string(raw))
}

// The project share lock is held by visitor authentication. Only projects
// with an unassigned website chat contend on their own round-robin cursor.
func (c *chatThread) routeWebsite() (bool, error) {
	if c.status != "unassigned" {
		return false, nil
	}
	var last, id, name string
	p := c.scope.Project
	e := c.tx.QueryRow("SELECT last_user_id FROM website_routing WHERE project_id=$1 FOR UPDATE", p).Scan(&last)
	if e != nil {
		return false, e
	}
	// A concurrent membership removal may already hold that member lock
	// while waiting on this conversation. Skip it instead of assigning to it.
	e = c.tx.QueryRow(`SELECT b.user_id,u.name FROM website_bindings b
 JOIN members m ON m.project_id=b.project_id AND m.user_id=b.user_id AND m.role='agent'
 JOIN users u ON u.id=b.user_id
 WHERE b.project_id=$1 AND b.receiving AND website_agent_ready(b.project_id,b.user_id)
 ORDER BY (b.user_id>$2) DESC,b.user_id LIMIT 1 FOR SHARE OF m,b SKIP LOCKED`, p, last).Scan(&id, &name)
	if e == sql.ErrNoRows {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if e = c.setAssignee(id); e != nil {
		return false, e
	}
	if _, e = c.tx.Exec("UPDATE website_routing SET last_user_id=$2 WHERE project_id=$1", p, id); e != nil {
		return false, e
	}
	action := *c
	action.author = "System"
	action.scope.User = ""
	if e = action.activity("assign", name); e != nil {
		return false, e
	}
	_, e = c.tx.Exec("INSERT INTO audit(project_id,action,detail) VALUES($1,'website.assigned',$2)", p, strings.Join([]string{c.id, c.session, id}, " "))
	return e == nil, e
}

func distributeWebsite(tx *sql.Tx, s Scope) (int, error) {
	rows, e := tx.Query(`SELECT c.id FROM chat_conversations c JOIN chat_contacts d ON d.project_id=c.project_id AND d.id=c.contact_id
 WHERE c.project_id=$1 AND c.status='unassigned' AND NOT c.archived AND d.visitor_id IS NOT NULL
 ORDER BY coalesce(c.waiting_since,c.updated_at),c.id LIMIT 100 FOR UPDATE OF c SKIP LOCKED`, s.Project)
	if e != nil {
		return 0, e
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			return 0, e
		}
		ids = append(ids, id)
	}
	if e = rows.Err(); e != nil {
		return 0, e
	}
	count := 0
	for _, id := range ids {
		c := chatThread{tx: tx, scope: s, id: id}
		if e = c.lock(); e != nil {
			return 0, e
		}
		assigned, e := c.routeWebsite()
		if e != nil {
			return 0, e
		}
		if !assigned {
			break
		}
		if e = c.save("assign"); e != nil {
			return 0, e
		}
		count++
	}
	if count > 0 {
		if e = record(tx, s, "website.distribute", strings.Join(ids[:count], " ")); e != nil {
			return 0, e
		}
	}
	return count, nil
}
