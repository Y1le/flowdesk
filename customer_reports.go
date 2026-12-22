package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

func (a *App) customerReportRoutes(m *http.ServeMux) {
	a.project(m, "GET /api/projects/{project}/reports/customers", a.customerReport)
}

func (a *App) customerReport(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	loc, err := campaignZone(r, tx, s)
	if err != nil {
		return nil, err
	}
	var at time.Time
	if err = tx.QueryRowContext(ctx, "SELECT transaction_timestamp()").Scan(&at); err != nil {
		return nil, err
	}
	q := r.URL.Query()
	today := at.In(loc)
	to := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	from := to.AddDate(0, 0, -6)
	if q.Has("from") || q.Has("to") {
		var e1, e2 error
		from, e1 = time.Parse(time.DateOnly, q.Get("from"))
		to, e2 = time.Parse(time.DateOnly, q.Get("to"))
		if e1 != nil || e2 != nil || from.Year() < 1 || to.Before(from) || to.After(from.AddDate(0, 0, 365)) || q.Has("days") {
			return nil, problem(400, "Invalid date range")
		}
	} else if q.Has("days") {
		d, e := strconv.Atoi(q.Get("days"))
		if e != nil || d < 1 || d > 366 {
			return nil, problem(400, "Invalid window")
		}
		from = to.AddDate(0, 0, 1-d)
	}
	page := 1
	if q.Has("page") {
		n, e := strconv.Atoi(q.Get("page"))
		if e != nil || n < 1 || n > 1000000 {
			return nil, problem(400, "Invalid page")
		}
		page = n
	}
	if !chatText(q.Get("member"), 64) || !chatText(q.Get("q"), 120) || !chatText(q.Get("bucket"), 80) ||
		(q.Get("channel") != "" && q.Get("channel") != "widget") {
		return nil, problem(400, "Invalid filter")
	}
	switch q.Get("segment") {
	case "", "new", "returning", "repeat":
	default:
		return nil, problem(400, "Invalid customer segment")
	}
	var report json.RawMessage
	err = tx.QueryRowContext(ctx, customerReportSQL, s.Project, from, to, loc.String(), q.Get("channel"), q.Get("member"), q.Get("bucket"), q.Get("segment"), q.Get("q"), (page-1)*25, q.Get("export") == "1").Scan(&report)
	if err != nil {
		return nil, err
	}
	return result{"timezone": loc.String(), "from": from.Format(time.DateOnly), "to": to.Format(time.DateOnly), "as_of": at, "report": report}, tx.Commit()
}

// Classify against the customer's first session in the whole project before
// applying the staff filter. One row per contact and bucket keeps two tags
// from the same group from inflating its count.
const customerReportSQL = `
WITH visits AS (
 SELECT c.contact_id,c.id AS conversation_id,s.assignee_id,s.started_at,s.closed_at,s.first_reply_at
 FROM chat_sessions s
 JOIN chat_conversations c ON (c.project_id,c.id)=(s.project_id,s.conversation_id)
 JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
 WHERE s.project_id=$1 AND ($5='' OR d.visitor_id IS NOT NULL)
 AND s.started_at>=($2::date::timestamp AT TIME ZONE $4)
 AND s.started_at<(($3::date+1)::timestamp AT TIME ZONE $4)
), per_contact AS (
 SELECT contact_id,conversation_id,count(*) AS sessions,count(closed_at) AS closed,
   count(first_reply_at) AS answered,max(started_at) AS last_at
 FROM visits WHERE $6='' OR assignee_id=$6 GROUP BY contact_id,conversation_id
), customers AS (
 SELECT p.*,d.name,d.tags,h.first_at,h.first_at>=($2::date::timestamp AT TIME ZONE $4) AS is_new
 FROM per_contact p JOIN chat_contacts d ON d.project_id=$1 AND d.id=p.contact_id
 CROSS JOIN LATERAL (
 SELECT min(s.started_at) AS first_at FROM chat_sessions s
 WHERE s.project_id=$1 AND s.conversation_id=p.conversation_id
 ) h
), catalog AS (
 SELECT 'tag:'||t.id AS key,t.name,coalesce(g.name,'') AS group_name,t.kind,t.sort
 FROM customer_tags t LEFT JOIN tag_groups g ON (g.project_id,g.id)=(t.project_id,t.group_id)
 WHERE t.project_id=$1
 UNION ALL SELECT 'group:'||id,name,'','group',sort FROM tag_groups WHERE project_id=$1
 UNION ALL VALUES ('','','','all',0),('untagged','','','untagged',0),('ungrouped','','','ungrouped',0)
), labels AS (
 SELECT DISTINCT c.contact_id,t.id,t.group_id
 FROM customers c JOIN customer_tags t ON t.project_id=$1 AND t.name=ANY(c.tags)
), membership AS (
 SELECT contact_id,'' AS key FROM customers
 UNION ALL SELECT contact_id,'untagged' FROM customers WHERE cardinality(tags)=0
 UNION ALL SELECT contact_id,'tag:'||id FROM labels
 UNION ALL SELECT DISTINCT contact_id,coalesce('group:'||group_id,'ungrouped') FROM labels
), totals AS (
 SELECT b.key,b.name,b.group_name,b.kind,b.sort,count(c.contact_id) AS customers,
 count(*) FILTER(WHERE c.is_new) AS fresh,count(*) FILTER(WHERE NOT c.is_new) AS returning,
 count(*) FILTER(WHERE c.sessions>1) AS repeated,
 coalesce(sum(c.sessions),0) AS sessions,coalesce(sum(c.closed),0) AS closed,coalesce(sum(c.answered),0) AS answered
 FROM catalog b LEFT JOIN membership m ON b.key=m.key LEFT JOIN customers c ON c.contact_id=m.contact_id
 GROUP BY b.key,b.name,b.group_name,b.kind,b.sort
), details AS (
 SELECT c.* FROM customers c JOIN membership m ON m.contact_id=c.contact_id AND m.key=$7
 WHERE ($8='' OR ($8='new' AND c.is_new) OR ($8='returning' AND NOT c.is_new) OR ($8='repeat' AND c.sessions>1))
 AND ($9='' OR strpos(lower(c.name),lower($9))>0 OR strpos(c.contact_id,$9)>0)
), listed AS (
 SELECT * FROM details ORDER BY last_at DESC,contact_id
 LIMIT (CASE WHEN $11 THEN NULL ELSE 25 END) OFFSET (CASE WHEN $11 THEN 0 ELSE $10::int END)
), staff AS (
 SELECT DISTINCT u.id,u.name FROM visits v JOIN users u ON u.id=v.assignee_id
)
SELECT jsonb_build_object(
 'buckets',(SELECT jsonb_agg(totals ORDER BY sort,name,key) FROM totals),
 'members',coalesce((SELECT jsonb_agg(staff ORDER BY name,id) FROM staff),'[]'),
 'count',(SELECT count(*) FROM details),
 'items',coalesce((SELECT jsonb_agg(listed ORDER BY last_at DESC,contact_id) FROM listed),'[]')
)`
