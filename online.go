package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

func (a *App) onlineRoutes(m *http.ServeMux) {
	a.project(m, "GET /api/projects/{project}/online-log", a.onlineLog)
}

func (a *App) onlineLog(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	q := r.URL.Query()
	status, member := q.Get("status"), q.Get("member_id")
	switch status {
	case "", "online", "offline", "manual", "removed", "shift_changed", "expiry":
	default:
		return nil, problem(400, "Invalid online status")
	}
	page := 1
	if q.Has("page") {
		v, e := strconv.Atoi(q.Get("page"))
		if e != nil || v < 1 || v > 1000000 {
			return nil, problem(400, "Invalid page")
		}
		page = v
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	st, e := lockRoster(tx, s, false)
	if e != nil {
		return nil, e
	}
	loc, e := time.LoadLocation(st.Zone)
	if e != nil {
		return nil, e
	}
	from, to := q.Get("from"), q.Get("to")
	if from == "" && to == "" {
		today := time.Now().In(loc)
		from = today.Format("2006-01") + "-01"
		to = today.Format(time.DateOnly)
	}
	start, e1 := time.Parse(time.DateOnly, from)
	end, e2 := time.Parse(time.DateOnly, to)
	if e1 != nil || e2 != nil || start.Year() < 1 || end.Before(start) || end.After(start.AddDate(0, 0, 365)) {
		return nil, problem(400, "Invalid online date range")
	}
	const pageSize = 25
	var count, active, seconds int64
	var entries, summary, people json.RawMessage
	var asOf time.Time
	e = tx.QueryRow(`WITH periods AS (
 SELECT id,member_id,member_name,member_email,zone,start_day,started_at,partial_start,
   CASE WHEN ends_at<=statement_timestamp() THEN ends_at END AS ended_at,
   CASE WHEN ends_at>statement_timestamp() THEN 'online' ELSE reason END AS status,
   floor(extract(epoch FROM (least(ends_at,statement_timestamp())-started_at)))::bigint AS seconds
 FROM online_intervals WHERE project_id=$1 AND start_day BETWEEN $2 AND $3
 ), people AS (
 SELECT DISTINCT ON (member_id) member_id,member_name AS name,member_email AS email
 FROM periods ORDER BY member_id,started_at DESC,id DESC
 ), filtered AS (
 SELECT * FROM periods WHERE ($4='' OR member_id=$4)
 AND ($5='' OR status=$5 OR ($5='offline' AND status<>'online'))
 ), grouped AS (
 SELECT member_id,p.name,p.email,
   count(*) AS sessions,sum(seconds) AS seconds,count(*) FILTER(WHERE status='online') AS active
 FROM filtered JOIN people p USING(member_id) GROUP BY member_id,p.name,p.email
 ), detail AS (
 SELECT * FROM filtered ORDER BY started_at DESC,id DESC LIMIT $6 OFFSET $7
 )
 SELECT statement_timestamp(),count(*),count(*) FILTER(WHERE status='online'),COALESCE(sum(seconds),0),
   COALESCE((SELECT json_agg(g ORDER BY seconds DESC,name,member_id) FROM grouped g),'[]'),
   COALESCE((SELECT json_agg(d ORDER BY started_at DESC,id DESC) FROM detail d),'[]'),
   COALESCE((SELECT json_agg(p ORDER BY name,member_id) FROM people p),'[]')
 FROM filtered`, s.Project, from, to, member, status, pageSize, (page-1)*pageSize).Scan(&asOf, &count, &active, &seconds, &summary, &entries, &people)
	if e != nil {
		return nil, e
	}
	return result{"zone": st.Zone, "from": from, "to": to, "as_of": asOf.UTC(), "page": page, "page_size": pageSize, "total": count, "active": active, "seconds": seconds, "summary": summary, "members": people, "items": entries}, tx.Commit()
}
