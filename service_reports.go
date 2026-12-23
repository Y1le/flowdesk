package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

func (a *App) serviceReportRoutes(m *http.ServeMux) {
	a.project(m, "GET /api/projects/{project}/reports/service", a.serviceReport)
}

func (a *App) serviceReport(r *http.Request, s Scope) (any, error) {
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
	var asOf time.Time
	if err = tx.QueryRowContext(ctx, "SELECT transaction_timestamp()").Scan(&asOf); err != nil {
		return nil, err
	}
	q := r.URL.Query()
	mode := q.Get("mode")
	if mode != "" && mode != "service" && mode != "workload" && mode != "overview" {
		return nil, problem(400, "Invalid report mode")
	}
	if q.Get("channel") != "" && q.Get("channel") != "widget" {
		return nil, problem(400, "Unsupported channel")
	}
	now := asOf.In(loc)
	// Iterate calendar labels independently of offset jumps at local midnight.
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, 0, -6)
	if q.Has("from") || q.Has("to") {
		var err1, err2 error
		start, err1 = time.Parse(time.DateOnly, q.Get("from"))
		end, err2 = time.Parse(time.DateOnly, q.Get("to"))
		if err1 != nil || err2 != nil || start.Year() < 1 || end.Before(start) || end.After(start.AddDate(0, 0, 365)) || q.Has("days") {
			return nil, problem(400, "Invalid date range")
		}
	} else if q.Has("days") {
		days, e := strconv.Atoi(q.Get("days"))
		if e != nil || days < 1 || days > 366 {
			return nil, problem(400, "Invalid number of days")
		}
		start = end.AddDate(0, 0, 1-days)
	}
	open, close := "00:00", "00:00"
	if q.Has("shift_start") || q.Has("shift_end") {
		open, close = q.Get("shift_start"), q.Get("shift_end")
		a, e1 := time.Parse("15:04", open)
		b, e2 := time.Parse("15:04", close)
		if e1 != nil || e2 != nil || a.Format("15:04") != open || b.Format("15:04") != close || open == close {
			return nil, problem(400, "Invalid shift times")
		}
	}
	days := []string{}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		days = append(days, d.Format(time.DateOnly))
	}
	// Include the following morning in the last overnight shift.
	until := end.AddDate(0, 0, 1)
	if open > close {
		until = until.AddDate(0, 0, 1)
	}
	report := result{"timezone": loc.String(), "as_of": asOf, "dates": days}
	if mode == "overview" {
		var today json.RawMessage
		if err := tx.QueryRowContext(ctx, serviceTodaySQL, s.Project, loc.String()).Scan(&today); err != nil {
			return nil, err
		}
		report["today"] = today
	}
	rows, err := tx.QueryContext(ctx, serviceReportSQL, s.Project, start, until, loc.String(), mode == "workload", open, close, days[len(days)-1], q.Get("member"), q.Get("channel"), mode == "" || mode == "service")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	data := []json.RawMessage{}
	for rows.Next() {
		var row json.RawMessage
		if err = rows.Scan(&row); err != nil {
			return nil, err
		}
		data = append(data, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	report["rows"] = data
	return report, tx.Commit()
}

// The live overview always covers the project, independently of history filters.
const serviceTodaySQL = `
WITH today AS (
 SELECT (transaction_timestamp() AT TIME ZONE $2)::date AS day
), starts AS (
 SELECT extract(hour FROM started_at AT TIME ZONE $2)::int AS hour, count(*) AS n
 FROM chat_sessions CROSS JOIN today
 WHERE project_id=$1 AND started_at>=(day::timestamp AT TIME ZONE $2)
   AND started_at<=transaction_timestamp()
 GROUP BY 1
)
SELECT json_build_object('day',day,
 'new_sessions',coalesce((SELECT sum(n) FROM starts),0),
 'in_progress',(SELECT count(*) FROM chat_conversations WHERE project_id=$1 AND status='open'),
 'online_members',(SELECT count(*) FROM roster_presence WHERE project_id=$1 AND expires_at>transaction_timestamp()),
 'hours',(SELECT json_agg(coalesce(n,0) ORDER BY hour) FROM generate_series(0,23) h(hour) LEFT JOIN starts USING(hour)))
FROM today`

// Service cohorts follow the session start. Workload follows each event's local
// time. The two transfer directions credit different people, with only one
// outbound event per transfer in the project total.
const serviceReportSQL = `
WITH sessions AS (
 SELECT s.id,s.conversation_id,s.assignee_id,s.started_at,s.closed_at,s.rating,
   EXISTS (SELECT 1 FROM chat_messages m WHERE m.project_id=s.project_id AND m.session_id=s.id
      AND m.kind='activity' AND m.activity='reopen' AND m.user_id IS NULL) AS visitor_return,
   NOT EXISTS (SELECT 1 FROM chat_sessions p WHERE p.project_id=s.project_id
      AND p.conversation_id=s.conversation_id AND (p.started_at,p.id)<(s.started_at,s.id)) AS is_new
 FROM chat_sessions s JOIN chat_conversations c ON (s.project_id,s.conversation_id)=(c.project_id,c.id)
 JOIN chat_contacts d ON (c.project_id,c.contact_id)=(d.project_id,d.id)
 WHERE s.project_id=$1 AND ($10='' OR d.visitor_id IS NOT NULL)
   AND s.started_at<($3::date::timestamp AT TIME ZONE $4)
   AND (s.started_at>=($2::date::timestamp AT TIME ZONE $4) OR ($5 AND (s.closed_at IS NULL OR s.closed_at>=($2::date::timestamp AT TIME ZONE $4))))
), messages AS (
 SELECT m.session_id,m.user_id,m.created_at,m.seq,
 CASE WHEN m.kind='incoming' THEN 'incoming'
      WHEN m.kind='activity' THEN 'claim'
      WHEN m.user_id IS NULL OR EXISTS (SELECT 1 FROM automation_runs r WHERE r.project_id=m.project_id AND r.output_id=m.id) THEN 'auto'
      ELSE 'human' END AS kind
 FROM chat_messages m JOIN sessions s ON s.id=m.session_id
 WHERE m.project_id=$1 AND (m.kind IN ('incoming','outgoing')
        OR (m.kind='activity' AND m.activity IN ('claim','reopen') AND m.user_id IS NOT NULL))
), first_human AS (
 SELECT DISTINCT ON (session_id) session_id,seq FROM messages WHERE kind='human' ORDER BY session_id,seq
), changes AS (
 SELECT t.* FROM session_transfers t JOIN sessions s ON s.id=t.session_id WHERE t.project_id=$1
), events (sid,at_time,member,kind) AS (
 SELECT id,started_at,NULL::text,'start' FROM sessions
 UNION ALL SELECT id,started_at,assignee_id,'assigned' FROM sessions WHERE NOT $5 AND assignee_id IS NOT NULL
 UNION ALL SELECT id,closed_at,assignee_id,'closed' FROM sessions WHERE closed_at IS NOT NULL
 UNION ALL SELECT session_id,created_at,from_id,'transfer_out' FROM changes
 UNION ALL SELECT session_id,created_at,to_id,'transfer_in' FROM changes
 UNION ALL SELECT m.session_id,m.created_at,CASE WHEN m.kind<>'auto' THEN m.user_id END,
     CASE WHEN f.seq IS NOT NULL THEN 'first' ELSE m.kind END
 FROM messages m LEFT JOIN first_human f ON f.session_id=m.session_id AND f.seq=m.seq
), local_events AS (
 SELECT e.*,s.conversation_id,s.is_new,s.visitor_return,s.rating,
   extract(epoch FROM e.at_time-s.started_at) AS elapsed,
   (CASE WHEN $5 THEN e.at_time ELSE s.started_at END) AT TIME ZONE $4 AS local_at
 FROM events e JOIN sessions s ON e.sid=s.id
), shifted AS (
 SELECT *,local_at::date-(local_at::time<$6::time)::int AS day
 FROM local_events WHERE ($6::time=$7::time
    OR ($6::time<$7::time AND local_at::time>=$6 AND local_at::time<$7)
    OR ($6::time>$7::time AND (local_at::time>=$6 OR local_at::time<$7)))
), period AS (
 SELECT * FROM shifted WHERE day BETWEEN $2::date AND $8::date
), stats AS (
 SELECT day,member,count(DISTINCT sid) AS sessions,count(DISTINCT conversation_id) AS contacts,
 count(DISTINCT conversation_id) FILTER(WHERE is_new) AS new_contacts,
 count(DISTINCT sid) FILTER(WHERE NOT is_new) AS repeat_sessions,
 count(DISTINCT sid) FILTER(WHERE visitor_return) AS visitor_returns,
 count(*) FILTER(WHERE kind='incoming') AS incoming,
 count(*) FILTER(WHERE kind='auto') AS automated,
 count(*) FILTER(WHERE kind IN ('first','human')) AS outgoing,
 count(DISTINCT sid) FILTER(WHERE kind IN ('first','human')) AS replied,
 count(*) FILTER(WHERE kind='transfer_out') AS transfer_out,
 count(*) FILTER(WHERE kind='transfer_in') AS transfer_in,
 count(*) FILTER(WHERE kind='closed') AS closed,
 count(*) FILTER(WHERE kind='first') AS first_samples,
 avg(elapsed) FILTER(WHERE kind='first') AS avg_first,
 percentile_cont(0.5) WITHIN GROUP (ORDER BY elapsed) FILTER(WHERE kind='first') AS median_first,
 percentile_cont(0.9) WITHIN GROUP (ORDER BY elapsed) FILTER(WHERE kind='first') AS p90_first,
 max(elapsed) FILTER(WHERE kind='first') AS max_first,
 avg(elapsed) FILTER(WHERE kind='closed') AS avg_duration,
 percentile_cont(0.5) WITHIN GROUP (ORDER BY elapsed) FILTER(WHERE kind='closed') AS median_duration,
 percentile_cont(0.9) WITHIN GROUP (ORDER BY elapsed) FILTER(WHERE kind='closed') AS p90_duration,
 max(elapsed) FILTER(WHERE kind='closed') AS max_duration,
 count(rating) FILTER(WHERE kind='closed') AS ratings,avg(rating) FILTER(WHERE kind='closed') AS rating
 FROM period
 GROUP BY CUBE(member,day) HAVING grouping(member)=1 OR member IS NOT NULL
), rates AS (
 SELECT s.*,100.0*visitor_returns/nullif(sessions,0) AS return_rate,
   100.0*closed/nullif(sessions,0) AS closure
 FROM stats s
), ranked AS (
 SELECT member,day,count(*) OVER team AS team_size,count(avg_first) OVER team AS speed_size,
   rank() OVER (team ORDER BY sessions DESC) AS volume_rank,
   rank() OVER (team ORDER BY return_rate DESC) AS return_rank,
   rank() OVER (team ORDER BY closure DESC) AS closure_rank,
   CASE WHEN avg_first IS NOT NULL THEN rank() OVER (team ORDER BY avg_first ASC NULLS LAST) END AS speed_rank
 FROM rates WHERE $11 AND member IS NOT NULL AND sessions>0
 WINDOW team AS (PARTITION BY day)
), points AS (
 SELECT r.*,
   100-100.0*(volume_rank-1)/greatest(team_size-1,1) AS volume_score,
   100-100.0*(return_rank-1)/greatest(team_size-1,1) AS return_score,
   100-100.0*(closure_rank-1)/greatest(team_size-1,1) AS closure_score,
   coalesce(100-100.0*(speed_rank-1)/greatest(speed_size-1,1),0) AS speed_score
 FROM ranked r
), weighted AS (
 SELECT p.*,round(.30*volume_score+.25*return_score+.25*closure_score+.20*speed_score,2) AS score
 FROM points p
), scores AS (
 SELECT w.*,rank() OVER (PARTITION BY day ORDER BY score DESC) AS score_rank FROM weighted w
), hours AS (
 SELECT member,extract(hour FROM local_at)::int AS hour,
   count(DISTINCT (local_at::date,sid)) AS sessions,count(*) FILTER(WHERE kind IN ('first','human')) AS outgoing
 FROM period WHERE $5 AND member IS NOT NULL AND ($9='' OR member=$9)
 GROUP BY 1,2
), hourly AS (
 SELECT member,jsonb_agg(to_jsonb(h)-'member' ORDER BY hour) AS hours FROM hours h GROUP BY member
), report AS (
 SELECT member,day,sessions,to_jsonb(r) AS metrics FROM rates r
 UNION ALL
 SELECT user_id,NULL,0,jsonb_build_object('member',user_id,'day',NULL,'sessions',0,'score',NULL)
 FROM members m WHERE $11 AND m.project_id=$1 AND NOT EXISTS (
   SELECT 1 FROM rates r WHERE r.member=m.user_id AND r.day IS NULL)
), selected AS (
 SELECT * FROM report WHERE $9='' OR member=$9
 UNION ALL
 SELECT NULL,day,sessions,metrics||'{"member":null}'::jsonb FROM report WHERE member=$9
)
SELECT s.metrics||jsonb_build_object('name',u.name)||coalesce(to_jsonb(sc),'{}')||
 CASE WHEN h.member IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('hours',h.hours) END
FROM selected s LEFT JOIN users u ON u.id=s.member
LEFT JOIN scores sc ON sc.member=s.member AND sc.day IS NOT DISTINCT FROM s.day
LEFT JOIN hourly h ON h.member=s.member AND s.day IS NULL
ORDER BY s.day NULLS FIRST,sc.score DESC NULLS LAST,s.sessions DESC,u.name,s.member`
