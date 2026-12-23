package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"time"
)

func (a *App) dashboardRoutes(m *http.ServeMux) {
	a.project(m, "GET /api/projects/{project}/reports/dashboard", a.dashboardReport)
}

func (a *App) dashboardReport(r *http.Request, s Scope) (any, error) {
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	zone, err := campaignZone(r, tx, s)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	if !q.Has("from") && !q.Has("to") {
		day := time.Now().In(zone)
		from, to = day.AddDate(0, 0, -6).Format(time.DateOnly), day.Format(time.DateOnly)
	}
	start, e1 := time.Parse(time.DateOnly, from)
	end, e2 := time.Parse(time.DateOnly, to)
	if e1 != nil || e2 != nil || start.Year() < 1 || end.Before(start) || end.After(start.AddDate(0, 0, 365)) {
		return nil, problem(400, "Invalid date range")
	}
	var data json.RawMessage
	if q.Get("mode") == "channel" {
		account := q.Get("account")
		if !chatText(account, 128) {
			return nil, problem(400, "Invalid account")
		}
		err = tx.QueryRowContext(ctx, channelDashboardSQL, s.Project, from, to, zone.String(), account).Scan(&data)
	} else {
		err = tx.QueryRowContext(ctx, dashboardSQL, s.Project, from, to, zone.String()).Scan(&data)
	}
	if err != nil {
		return nil, err
	}
	return data, tx.Commit()
}

const dashboardSQL = `
WITH sessions AS (
 SELECT ss.id, ss.session_tags, ss.assignee_id, coalesce(u.name,'') agent,
 c.contact_id, d.visitor_id, ss.started_at, ss.closed_at, ss.rating,
 (ss.started_at AT TIME ZONE $4)::date AS day,
 extract(epoch FROM ss.first_reply_at-ss.started_at) AS first_seconds,
 NOT EXISTS (SELECT FROM chat_sessions p WHERE p.project_id=ss.project_id AND p.conversation_id=ss.conversation_id
  AND (p.started_at,p.id)<(ss.started_at,ss.id)) AS is_new
 FROM chat_sessions ss JOIN chat_conversations c ON (c.project_id,c.id)=(ss.project_id,ss.conversation_id)
 JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
 LEFT JOIN users u ON u.id=ss.assignee_id
 WHERE ss.project_id=$1 AND ss.started_at>=($2::date::timestamp AT TIME ZONE $4)
 AND ss.started_at<(($3::date+1)::timestamp AT TIME ZONE $4)
), events AS (
 SELECT m.session_id,m.kind,m.activity,m.user_id,m.created_at,
 count(*) FILTER(WHERE m.kind='outgoing') OVER(PARTITION BY m.session_id ORDER BY m.seq
 ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS turn
 FROM chat_messages m JOIN sessions s ON s.id=m.session_id
 WHERE m.project_id=$1 AND (m.kind='incoming' OR m.activity='reopen'
 OR (m.kind='outgoing' AND m.user_id IS NOT NULL AND NOT EXISTS(SELECT FROM automation_runs ar WHERE ar.project_id=m.project_id AND ar.output_id=m.id)))
), responses AS (
 SELECT session_id,turn,extract(epoch FROM min(created_at) FILTER(WHERE kind='outgoing')-min(created_at) FILTER(WHERE kind='incoming')) AS seconds,
 bool_or(activity='reopen' AND user_id IS NULL) visitor_return,
 bool_or(activity='reopen' AND user_id IS NOT NULL) staff_return FROM events GROUP BY session_id,turn
), facts AS (
 SELECT s.*,m.visitor_return,m.staff_return,m.elapsed,m.samples FROM sessions s
 LEFT JOIN (SELECT session_id,bool_or(visitor_return) visitor_return,bool_or(staff_return) staff_return,
 sum(seconds) elapsed,count(seconds) samples FROM responses GROUP BY session_id) m ON s.id=m.session_id
), totals AS (
 SELECT grouping(day) gd,grouping(assignee_id) ga,day,assignee_id,CASE WHEN grouping(assignee_id)=0 THEN max(agent) END agent,
 count(*) sessions,count(DISTINCT contact_id) customers,count(DISTINCT contact_id) FILTER(WHERE is_new) new_customers,
 count(DISTINCT contact_id) FILTER(WHERE visitor_return) visitor_returns,count(DISTINCT contact_id) FILTER(WHERE staff_return) staff_returns,
 count(closed_at) AS closed,round(avg(first_seconds),1) first_seconds,round(sum(elapsed)/nullif(sum(samples),0),1) response_seconds,
 round(avg(rating),2) rating,count(rating) rated
 FROM facts GROUP BY GROUPING SETS ((),(day),(assignee_id))
), topics AS (
 SELECT label,count(*) n FROM sessions CROSS JOIN LATERAL unnest(session_tags) t(label) GROUP BY label
), locations AS (
 SELECT v.field_key, v.value#>>'{}' AS label, count(*) n FROM sessions s
 JOIN customer_field_values v ON v.project_id=$1 AND v.subject=CASE WHEN s.visitor_id IS NULL THEN 'c:'||s.contact_id ELSE 'v:'||s.visitor_id END
 JOIN customer_fields f ON f.project_id=v.project_id AND f.key=v.field_key AND f.visible
 WHERE v.field_key IN ('country','language') AND jsonb_typeof(v.value)='string' GROUP BY 1,2
)
SELECT json_build_object('from',$2::date,'to',$3::date,'timezone',$4::text,
 'total',(SELECT row_to_json(t) FROM totals t WHERE gd=1 AND ga=1),
 'days',(SELECT json_agg(json_build_object('day',$2::date+i,'customers',coalesce(t.customers,0),'new_customers',coalesce(t.new_customers,0),
 'visitor_returns',coalesce(t.visitor_returns,0),'staff_returns',coalesce(t.staff_returns,0)) ORDER BY i)
 FROM generate_series(0,$3::date-$2::date) i LEFT JOIN totals t ON t.gd=0 AND t.day=($2::date+i)),
 'agents',coalesce((SELECT json_agg(t ORDER BY t.sessions DESC,t.assignee_id) FROM totals t WHERE ga=0),'[]'),
 'topics',coalesce((SELECT json_agg(t ORDER BY n DESC,label) FROM topics t),'[]'),
 'locations',coalesce((SELECT json_agg(l ORDER BY n DESC,label) FROM locations l),'[]'))`
