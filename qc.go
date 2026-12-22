package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (a *App) qualityRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/quality"
	a.project(m, "GET "+root, a.quality)
	a.project(m, "GET "+root+"/{id}", a.quality)
	a.project(m, "POST "+root+"/{id}", a.quality)
	a.project(m, "POST "+root+"/labels", a.qualityLabel)
}

func (a *App) qualityLabel(r *http.Request, s Scope) (any, error) {
	var v struct {
		Name    string
		Version int
		Enabled *bool
	}
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	v.Name = strings.TrimSpace(v.Name)
	if v.Name == "" || !chatText(v.Name, 32) || strings.ContainsAny(v.Name, ",，\r\n") || v.Enabled == nil || v.Version < 0 {
		return nil, problem(400, "Invalid label")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = campaignZone(r, tx, s); err != nil {
		return nil, err
	}
	var saved int
	if v.Version == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO quality_labels(project_id,name,enabled) VALUES($1,$2,$3)
    ON CONFLICT DO NOTHING RETURNING version`, s.Project, v.Name, *v.Enabled).Scan(&saved)
	} else {
		err = tx.QueryRowContext(ctx, `UPDATE quality_labels SET enabled=$3,version=version+1
    WHERE project_id=$1 AND name=$2 AND version=$4 RETURNING version`, s.Project, v.Name, *v.Enabled, v.Version).Scan(&saved)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(409, "Label changed")
	}
	if err != nil {
		return nil, err
	}
	if err = record(tx, s, "quality.label", v.Name); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return result{"version": saved}, nil
}

type qualityEvent struct {
	Action   string   `json:"action"`
	Result   string   `json:"result"`
	Version  int      `json:"version"`
	Score    *int     `json:"score"`
	Reason   string   `json:"reason"`
	Evidence string   `json:"evidence_id"`
	Labels   []string `json:"labels"`
}

func (a *App) quality(r *http.Request, s Scope) (any, error) {
	ctx := r.Context()
	var event qualityEvent
	if r.Method == http.MethodPost {
		if err := decode(r, &event); err != nil {
			return nil, err
		}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var timezone string
	err = tx.QueryRowContext(ctx, `SELECT m.role,p.timezone FROM members m JOIN projects p ON p.id=m.project_id
 WHERE m.project_id=$1 AND m.user_id=$2 FOR SHARE OF m,p`, s.Project, s.User).Scan(&s.Role, &timezone)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(403, "Project access denied")
	}
	if err != nil {
		return nil, err
	}
	if r.Method == http.MethodPost {
		if err = writeQuality(r, tx, s, event); err != nil {
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		a.changed(s.Project)
		return result{"version": event.Version + 1}, nil
	}
	var data json.RawMessage
	if id := r.PathValue("id"); id != "" {
		err = tx.QueryRowContext(ctx, qualityDetailSQL, s.Project, s.User, s.Role, id).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(404, "Session not found")
		}
	} else {
		loc, e := time.LoadLocation(timezone)
		if e != nil {
			return nil, e
		}
		now := time.Now().In(loc)
		end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		start := end.AddDate(0, 0, -29)
		q := r.URL.Query()
		if q.Has("from") || q.Has("to") {
			var e1, e2 error
			start, e1 = time.Parse(time.DateOnly, q.Get("from"))
			end, e2 = time.Parse(time.DateOnly, q.Get("to"))
			if e1 != nil || e2 != nil || start.Year() < 1 || end.Before(start) || end.After(start.AddDate(0, 0, 365)) {
				return nil, problem(400, "Invalid date range")
			}
		}
		switch q.Get("status") {
		case "", "pending", "score", "dispute", "review":
		default:
			return nil, problem(400, "Invalid status")
		}
		page := 1
		if q.Has("page") {
			page, e = strconv.Atoi(q.Get("page"))
			if e != nil || page < 1 || page > 1000000 {
				return nil, problem(400, "Invalid page")
			}
		}
		switch q.Get("result") {
		case "", "pass", "fail", "pending":
		default:
			return nil, problem(400, "Invalid result")
		}
		if !chatText(q.Get("q"), 120) || !chatText(q.Get("tag"), 32) || !chatText(q.Get("agent"), 64) || !chatText(q.Get("reviewer"), 64) || !chatText(q.Get("session_tag"), 32) || (q.Get("channel") != "" && q.Get("channel") != "widget") {
			return nil, problem(400, "Invalid filter")
		}
		err = tx.QueryRowContext(ctx, qualityListSQL, s.Project, s.User, s.Role, timezone, start, end, q.Get("status"), q.Get("agent"), strings.TrimSpace(q.Get("q")), q.Get("tag"), (page-1)*25, q.Get("session_tag"), q.Get("reviewer"), q.Get("result"), q.Get("channel"), q.Get("today") == "1").Scan(&data)
	}
	if err != nil {
		return nil, err
	}
	return data, tx.Commit()
}

func writeQuality(r *http.Request, tx *sql.Tx, s Scope, v qualityEvent) error {
	ctx := r.Context()
	id := r.PathValue("id")
	v.Reason = strings.TrimSpace(v.Reason)
	if v.Reason == "" || !chatText(v.Reason, 2000) || v.Evidence == "" || !chatText(v.Evidence, 64) || v.Version < 0 {
		return problem(400, "Reason and evidence required")
	}
	switch v.Action {
	case "score", "review":
		if s.Role != "owner" {
			return problem(403, "Owner access required")
		}
		if v.Score == nil || *v.Score < 0 || *v.Score > 100 || len(v.Labels) > 20 {
			return problem(400, "Invalid score or labels")
		}
	case "dispute":
		if v.Score != nil || v.Labels != nil || v.Result != "" {
			return problem(400, "Dispute cannot change the score")
		}
	default:
		return problem(400, "Invalid action")
	}
	var agent string
	err := tx.QueryRowContext(ctx, `SELECT assignee_id FROM chat_sessions WHERE project_id=$1 AND id=$2
 AND closed_at IS NOT NULL AND assignee_id IS NOT NULL AND ($3='owner' OR assignee_id=$4) FOR UPDATE`, s.Project, id, s.Role, s.User).Scan(&agent)
	if errors.Is(err, sql.ErrNoRows) {
		return problem(404, "Session not found")
	}
	if err != nil {
		return err
	}
	if v.Action == "dispute" && agent != s.User {
		return problem(403, "Only the assigned agent may dispute")
	}
	var version, score int
	var previous, priorResult string
	var labels []byte
	var disputed bool
	err = tx.QueryRowContext(ctx, `SELECT version,action,score,to_json(labels),result,
 EXISTS(SELECT 1 FROM quality_events WHERE project_id=$1 AND session_id=$2 AND action='dispute')
 FROM quality_events WHERE project_id=$1 AND session_id=$2 ORDER BY version DESC LIMIT 1`, s.Project, id).Scan(&version, &previous, &score, &labels, &priorResult, &disputed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if version != v.Version {
		return problem(409, "Review changed")
	}
	if v.Action == "score" && version != 0 || v.Action == "review" && previous != "score" && previous != "dispute" || v.Action == "dispute" && (version == 0 || disputed) {
		return problem(409, "Invalid review transition")
	}
	if v.Action == "dispute" {
		v.Result = priorResult
	} else {
		score = *v.Score
		v.Result = "fail"
		if score >= 80 {
			v.Result = "pass"
		}
		clean := []string{}
		seen := map[string]bool{}
		for _, label := range v.Labels {
			label = strings.TrimSpace(label)
			if label == "" || !chatText(label, 32) || strings.ContainsAny(label, ",，\r\n") {
				return problem(400, "Invalid label")
			}
			if !seen[label] {
				clean = append(clean, label)
				seen[label] = true
			}
		}
		labels, err = json.Marshal(clean)
		if err != nil {
			return err
		}
		if len(clean) > 0 {
			if _, err = tx.ExecContext(ctx, `INSERT INTO quality_labels(project_id,name)
          SELECT $1,value FROM jsonb_array_elements_text($2::jsonb) ORDER BY value ON CONFLICT DO NOTHING`, s.Project, string(labels)); err != nil {
				return err
			}
			var count int
			err = tx.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT name FROM quality_labels WHERE project_id=$1
            AND name IN (SELECT jsonb_array_elements_text($2::jsonb)) AND enabled FOR SHARE) enabled_labels`, s.Project, string(labels)).Scan(&count)
			if err != nil {
				return err
			}
			if count != len(clean) {
				return problem(400, "Label is disabled")
			}
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO quality_events(project_id,session_id,version,action,actor_id,assignee_id,evidence_id,score,labels,reason,result)
 SELECT $1,$2,$3,$4,$5,$6,m.id,$8,ARRAY(SELECT jsonb_array_elements_text($9::jsonb)),$10,$11
 FROM chat_messages m WHERE m.project_id=$1 AND m.session_id=$2 AND m.id=$7 AND m.kind IN ('incoming','outgoing')`,
		s.Project, id, version+1, v.Action, s.User, agent, v.Evidence, score, string(labels), v.Reason, v.Result)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return problem(400, "Evidence must be a public message in this session")
	}
	return record(tx, s, "quality."+v.Action, id)
}

const qualityListSQL = `
WITH samples AS (
 SELECT s.id,s.conversation_id,s.session_tags,s.started_at,s.closed_at,s.assignee_id,u.name AS agent,d.name AS customer,
 e.result,rv.actor_id AS reviewer_id,rv.name AS reviewer,rv.created_at AS reviewed_at,
 s.rating AS visitor_rating,coalesce(e.action,'pending') AS status,e.score,coalesce(e.labels,'{}') AS labels,
 e.created_at AS updated_at
 FROM chat_sessions s
 JOIN users u ON u.id=s.assignee_id
 JOIN chat_conversations c ON (c.project_id,c.id)=(s.project_id,s.conversation_id)
 JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
 LEFT JOIN LATERAL (SELECT * FROM quality_events WHERE project_id=s.project_id AND session_id=s.id ORDER BY version DESC LIMIT 1) e ON true
 LEFT JOIN LATERAL (SELECT q.actor_id,q.created_at,r.name FROM quality_events q JOIN users r ON r.id=q.actor_id
  WHERE q.project_id=s.project_id AND q.session_id=s.id AND q.action='review' ORDER BY q.version DESC LIMIT 1) rv ON true
 WHERE s.project_id=$1 AND ($3='owner' OR s.assignee_id=$2) AND s.closed_at IS NOT NULL
 AND ($15='' OR d.visitor_id IS NOT NULL)
 AND (CASE WHEN $16 THEN (rv.created_at AT TIME ZONE $4)::date=(statement_timestamp() AT TIME ZONE $4)::date
 ELSE s.started_at>=($5::date::timestamp AT TIME ZONE $4) AND s.started_at<(($6::date+1)::timestamp AT TIME ZONE $4) END)
 AND ($9='' OR strpos(lower(d.name),lower($9))>0 OR strpos(s.id,$9)>0 OR strpos(s.conversation_id,$9)>0)
), matched AS (
 SELECT * FROM samples WHERE ($7='' OR status=$7) AND ($8='' OR assignee_id=$8) AND ($10='' OR $10=ANY(labels))
 AND ($12='' OR $12=ANY(session_tags)) AND ($13='' OR reviewer_id=$13) AND ($14='' OR coalesce(result,'pending')=$14)
), stats AS (
 SELECT assignee_id,agent,count(*) AS sessions,count(score) AS scored,avg(score) AS average,
 count(*) FILTER(WHERE result='pass') AS passed,count(*) FILTER(WHERE result='fail') AS failed,
 count(*) FILTER(WHERE status='dispute') AS disputed,count(*) FILTER(WHERE status='review') AS reviewed,
 count(visitor_rating) AS ratings,avg(visitor_rating) AS visitor_average
 FROM matched GROUP BY GROUPING SETS((),(assignee_id,agent))
), visible AS (
 SELECT * FROM matched ORDER BY started_at DESC,id LIMIT 25 OFFSET $11::int
), page AS (
 SELECT v.*,(SELECT count(*) FROM chat_sessions p WHERE p.project_id=$1 AND p.conversation_id=v.conversation_id AND (p.started_at,p.id)<=(v.started_at,v.id)) AS ordinal,
 (SELECT count(*) FROM chat_messages m WHERE m.project_id=$1 AND m.session_id=v.id AND m.kind IN ('incoming','outgoing')) AS messages FROM visible v
), agents AS (SELECT DISTINCT agent,assignee_id FROM samples),
 reviewers AS (SELECT DISTINCT reviewer,reviewer_id FROM samples WHERE reviewer_id IS NOT NULL),
 catalog AS (SELECT name,enabled,version FROM quality_labels WHERE project_id=$1 AND $3='owner'),
 hits AS (SELECT tag,count(*) AS hits FROM matched CROSS JOIN LATERAL unnest(labels) tag GROUP BY tag),
 trend AS (
  SELECT $6::date-i AS day,count(m.id) AS sessions,count(m.score) AS scored,count(*) FILTER(WHERE m.result='pass') AS passed
  FROM generate_series(0,6) i LEFT JOIN matched m ON (m.started_at AT TIME ZONE $4)::date=$6::date-i
  WHERE $6::date-i>=$5::date GROUP BY i
 ),
 session_tags AS (SELECT DISTINCT unnest(session_tags) AS name FROM samples),
 tags AS (SELECT DISTINCT unnest(labels) AS name FROM samples)
SELECT jsonb_build_object('timezone',$4::text,'from',$5::date,'to',$6::date,'as_of',statement_timestamp(),
 'items',coalesce((SELECT jsonb_agg(page ORDER BY started_at DESC,id) FROM page),'[]'),
 'summary',(SELECT to_jsonb(stats) FROM stats WHERE assignee_id IS NULL),
 'agents',coalesce((SELECT jsonb_agg(agents ORDER BY agent,assignee_id) FROM agents),'[]'),
 'reviewers',coalesce((SELECT jsonb_agg(reviewers ORDER BY reviewer,reviewer_id) FROM reviewers),'[]'),
 'session_tags',coalesce((SELECT jsonb_agg(name ORDER BY name) FROM session_tags),'[]'),
 'catalog',coalesce((SELECT jsonb_agg(catalog ORDER BY name) FROM catalog),'[]'),
 'hits',coalesce((SELECT jsonb_agg(h ORDER BY h.hits DESC,tag) FROM hits h),'[]'),
 'trend',(SELECT jsonb_agg(trend ORDER BY day) FROM trend),
 'tags',coalesce((SELECT jsonb_agg(name ORDER BY name) FROM tags),'[]'),
 'report',coalesce((SELECT jsonb_agg(stats ORDER BY sessions DESC,agent,assignee_id) FROM stats WHERE assignee_id IS NOT NULL),'[]'))`

const qualityDetailSQL = `
 SELECT jsonb_build_object('id',s.id,'agent',u.name,'assignee_id',s.assignee_id,'customer',d.name,
 'started_at',s.started_at,'closed_at',s.closed_at,'visitor_rating',s.rating,'feedback',s.feedback,
 'history',coalesce((SELECT jsonb_agg(jsonb_build_object('version',e.version,'actor',a.name,'actor_id',e.actor_id,
 'action',e.action,'result',e.result,'score',e.score,'labels',e.labels,'reason',e.reason,'evidence_id',e.evidence_id,'created_at',e.created_at) ORDER BY e.version)
 FROM quality_events e JOIN users a ON a.id=e.actor_id WHERE e.project_id=s.project_id AND e.session_id=s.id),'[]'),
 'messages',coalesce((SELECT jsonb_agg(jsonb_build_object('id',m.id,'kind',m.kind,'author',m.author,
 'body',m.body,'activity',m.activity,'created_at',m.created_at,'automated',
 EXISTS(SELECT 1 FROM automation_runs r WHERE r.project_id=m.project_id AND r.output_id=m.id)) ORDER BY m.seq)
 FROM chat_messages m WHERE m.project_id=s.project_id AND m.session_id=s.id),'[]'))
 FROM chat_sessions s JOIN users u ON u.id=s.assignee_id
 JOIN chat_conversations c ON (c.project_id,c.id)=(s.project_id,s.conversation_id)
 JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
 WHERE s.project_id=$1 AND s.id=$4 AND ($3='owner' OR s.assignee_id=$2) AND s.closed_at IS NOT NULL`
