package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

func (a *App) riskRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/risk"
	a.project(m, "GET "+root, a.risk)
	a.project(m, "POST "+root+"/{action}", a.risk)
}

type riskInput struct {
	One      int    `json:"one"`
	Five     int    `json:"five"`
	Thirty   int    `json:"thirty"`
	Repeated int    `json:"repeated"`
	ID       string `json:"id"`
	Keyword  string `json:"keyword"`
	Text     string `json:"text"`
	Reason   string `json:"reason"`
	Level    string `json:"level"`
	Status   string `json:"status"`
	Enabled  *bool  `json:"enabled"`
	Version  int    `json:"version"`
}

func (a *App) risk(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	var v riskInput
	if r.Method == http.MethodPost {
		if err := decode(r, &v); err != nil {
			return nil, err
		}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = campaignZone(r, tx, s); err != nil {
		return nil, err
	}
	action := r.PathValue("action")
	var data json.RawMessage
	if r.Method == http.MethodGet {
		q := r.URL.Query()
		page := 1
		if q.Has("page") {
			page, err = strconv.Atoi(q.Get("page"))
		}
		if err != nil || page < 1 || page > 1000000 || !chatText(q.Get("q"), 120) {
			return nil, problem(400, "Invalid search")
		}
		err = tx.QueryRowContext(ctx, riskListSQL, s.Project, strings.TrimSpace(q.Get("q")), (page-1)*25).Scan(&data)
		if err != nil {
			return nil, err
		}
		return data, tx.Commit()
	}
	if !chatText(v.ID, 64) || v.Version < 0 {
		return nil, problem(400, "Invalid request")
	}
	if action == "test" {
		if strings.TrimSpace(v.Text) == "" || !chatText(v.Text, 5000) {
			return nil, problem(400, "Invalid sample")
		}
		err = tx.QueryRowContext(ctx, `SELECT risk_match($1,$2,$3) WHERE $2='' OR EXISTS(SELECT 1 FROM chat_contacts WHERE project_id=$1 AND id=$2)`, s.Project, v.ID, v.Text).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(404, "Contact not found")
		}
		if err != nil {
			return nil, err
		}
		return data, tx.Commit()
	}
	v.Reason = strings.TrimSpace(v.Reason)
	if action != "rule" && action != "settings" && (v.ID == "" || v.Reason == "" || !chatText(v.Reason, 1000)) {
		return nil, problem(400, "Reason required")
	}
	if (action == "flag" || action == "rule") && v.Level != "high" && v.Level != "medium" && v.Level != "low" {
		return nil, problem(400, "Invalid severity")
	}
	var version int
	switch action {
	case "settings":
		if v.Enabled == nil {
			return nil, problem(400, "Missing master switch")
		}
		for _, n := range []int{v.One, v.Five, v.Thirty, v.Repeated} {
			if n < 0 || n > 10000 {
				return nil, problem(400, "Invalid threshold")
			}
		}
		if v.Version == 0 {
			err = tx.QueryRowContext(ctx, `INSERT INTO risk_settings(project_id,enabled,one,five,thirty,repeated) VALUES($1,$2,$3,$4,$5,$6) RETURNING version`, s.Project, *v.Enabled, v.One, v.Five, v.Thirty, v.Repeated).Scan(&version)
		} else {
			err = tx.QueryRowContext(ctx, `UPDATE risk_settings SET enabled=$2,one=$3,five=$4,thirty=$5,repeated=$6,version=version+1
 WHERE project_id=$1 AND version=$7 RETURNING version`, s.Project, *v.Enabled, v.One, v.Five, v.Thirty, v.Repeated, v.Version).Scan(&version)
		}
		v.ID = s.Project
	case "rule":
		v.Keyword = strings.TrimSpace(v.Keyword)
		if v.Keyword == "" || !chatText(v.Keyword, 120) || v.Enabled == nil {
			return nil, problem(400, "Invalid rule")
		}
		if v.ID == "" && v.Version == 0 {
			v.ID = newID()
			err = tx.QueryRowContext(ctx, `INSERT INTO risk_rules(project_id,id,keyword,level,enabled) VALUES($1,$2,$3,$4,$5) RETURNING version`, s.Project, v.ID, v.Keyword, v.Level, *v.Enabled).Scan(&version)
		} else {
			err = tx.QueryRowContext(ctx, `UPDATE risk_rules SET keyword=$3,level=$4,enabled=$5,version=version+1
 WHERE project_id=$1 AND id=$2 AND version=$6 RETURNING version`, s.Project, v.ID, v.Keyword, v.Level, *v.Enabled, v.Version).Scan(&version)
		}
	case "flag", "decision", "contact":
		if action == "flag" {
			v.Status = "pending"
		}
		var history []byte
		err = tx.QueryRowContext(ctx, `SELECT jsonb_build_array(jsonb_build_object('actor',name,'actor_id',id,'at',clock_timestamp(),'status',$2::text,'reason',$3::text)) FROM users WHERE id=$1`, s.User, v.Status, v.Reason).Scan(&history)
		if err != nil {
			return nil, err
		}
		switch action {
		case "flag":
			err = tx.QueryRowContext(ctx, `INSERT INTO risk_events(project_id,message_id,origin,level,status,history)
 SELECT m.project_id,m.id,'manual',$3,'pending',$4::jsonb FROM chat_messages m
 JOIN chat_conversations c ON (c.project_id,c.id)=(m.project_id,m.conversation_id)
 JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
 WHERE m.project_id=$1 AND m.id=$2 AND m.kind='incoming' AND d.visitor_id IS NOT NULL RETURNING version`, s.Project, v.ID, v.Level, string(history)).Scan(&version)
		case "decision":
			if v.Status != "pending" && v.Status != "confirmed" && v.Status != "dismissed" {
				return nil, problem(400, "Invalid status")
			}
			err = tx.QueryRowContext(ctx, `UPDATE risk_events SET status=$3,history=history||$4::jsonb,version=version+1
 WHERE project_id=$1 AND message_id=$2 AND version=$5 AND (status='pending')<>($3='pending') RETURNING version`, s.Project, v.ID, v.Status, string(history), v.Version).Scan(&version)
		case "contact":
			if v.Status != "normal" && v.Status != "allow" && v.Status != "block" {
				return nil, problem(400, "Invalid list")
			}
			if v.Version == 0 {
				err = tx.QueryRowContext(ctx, `INSERT INTO risk_contacts(project_id,contact_id,mode,history)
 SELECT project_id,id,$3,$4::jsonb FROM chat_contacts WHERE project_id=$1 AND id=$2 AND visitor_id IS NOT NULL RETURNING version`, s.Project, v.ID, v.Status, string(history)).Scan(&version)
			} else {
				err = tx.QueryRowContext(ctx, `UPDATE risk_contacts SET mode=$3,history=history||$4::jsonb,version=version+1
 WHERE project_id=$1 AND contact_id=$2 AND version=$5 AND mode<>$3 RETURNING version`, s.Project, v.ID, v.Status, string(history), v.Version).Scan(&version)
			}
		}
	default:
		return nil, problem(404, "Unknown action")
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(409, "Risk record changed")
	}
	if err != nil {
		return nil, uniqueErr(err)
	}
	if err = record(tx, s, "risk."+action, v.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return result{"id": v.ID, "version": version}, nil
}

const riskListSQL = `WITH contacts AS (
 SELECT d.id AS contact_id,d.name,coalesce(l.mode,'normal') AS mode,coalesce(l.version,0) AS list_version,coalesce(l.history,'[]') AS list_history
 FROM chat_contacts d LEFT JOIN risk_contacts l ON (d.project_id,d.id)=(l.project_id,l.contact_id)
 WHERE d.project_id=$1 AND d.visitor_id IS NOT NULL
), incoming AS (
 SELECT d.*,m.id,m.session_id,m.conversation_id,m.body,m.created_at,m.seq
 FROM chat_messages m JOIN chat_conversations c ON (c.project_id,c.id)=(m.project_id,m.conversation_id)
 JOIN contacts d ON d.contact_id=c.contact_id WHERE m.project_id=$1 AND m.kind='incoming'
 AND ($2='' OR strpos(lower(d.name),lower($2))>0 OR strpos(lower(m.body),lower($2))>0 OR m.id=$2 OR m.session_id=$2 OR c.contact_id=$2)
), events AS (
 SELECT i.*,e.origin,e.level,e.status,e.history,e.version,e.matches,e.created_at AS flagged_at
 FROM risk_events e JOIN incoming i ON i.id=e.message_id WHERE e.project_id=$1
), recent AS (
 SELECT i.* FROM incoming i WHERE NOT EXISTS(SELECT 1 FROM risk_events e WHERE e.project_id=$1 AND e.message_id=i.id)
 ORDER BY seq DESC LIMIT 25 OFFSET $3::int
), rules AS (SELECT id,keyword,enabled,level,version FROM risk_rules WHERE project_id=$1)
SELECT jsonb_build_object(
 'settings',(SELECT to_jsonb(s)-'project_id' FROM risk_settings s WHERE project_id=$1),
 'today',(SELECT jsonb_build_object('total',count(*),'pending',count(*) FILTER(WHERE e.status='pending'),
    'high',count(DISTINCT c.contact_id) FILTER(WHERE e.level='high' AND e.status<>'dismissed'),
    'manual',count(*) FILTER(WHERE e.origin='manual'),'auto',count(*) FILTER(WHERE e.origin<>'manual'))
    FROM risk_events e JOIN chat_messages m ON (m.project_id,m.id)=(e.project_id,e.message_id)
    JOIN chat_conversations c ON (c.project_id,c.id)=(m.project_id,m.conversation_id)
    JOIN projects p ON p.id=e.project_id WHERE e.project_id=$1
    AND (e.created_at AT TIME ZONE p.timezone)::date=(statement_timestamp() AT TIME ZONE p.timezone)::date),
 'events',coalesce((SELECT jsonb_agg(e ORDER BY flagged_at DESC,id) FROM events e),'[]'),
 'recent',coalesce((SELECT jsonb_agg(r ORDER BY seq DESC) FROM recent r),'[]'),
 'remaining',(SELECT count(*) FROM incoming)-(SELECT count(*) FROM events),
 'lists',coalesce((SELECT jsonb_agg(d ORDER BY name,contact_id) FROM contacts d WHERE list_version>0),'[]'),
 'rules',coalesce((SELECT jsonb_agg(r ORDER BY keyword) FROM rules r),'[]'))`
