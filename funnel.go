package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

func (a *App) funnelRoutes(m *http.ServeMux) {
	a.project(m, "GET /api/projects/{project}/reports/funnel", a.funnel)
}
func (a *App) funnel(r *http.Request, s Scope) (any, error) {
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
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	if !q.Has("from") && !q.Has("to") {
		today := time.Now().In(loc)
		from, to = today.AddDate(0, 0, -6).Format(time.DateOnly), today.Format(time.DateOnly)
	}
	start, e1 := time.Parse(time.DateOnly, from)
	end, e2 := time.Parse(time.DateOnly, to)
	if e1 != nil || e2 != nil || start.Year() < 1 || end.Before(start) || end.After(start.AddDate(0, 0, 365)) {
		return nil, problem(400, "Invalid date range")
	}
	stage, page := 1, 1
	if q.Has("stage") {
		stage, e1 = strconv.Atoi(q.Get("stage"))
	}
	if q.Has("page") {
		page, e2 = strconv.Atoi(q.Get("page"))
	}
	lost := q.Get("lost")
	first := q.Get("first") == "1"
	if (q.Has("first") && !first && q.Get("first") != "0") || (first && (stage != 1 || lost == "1")) || (q.Has("export") && (!first || q.Get("export") != "1")) {
		return nil, problem(400, "Invalid first sale filter")
	}
	if e1 != nil || e2 != nil || stage < 1 || stage > 5 || page < 1 || page > 1000000 || (lost != "" && lost != "0" && lost != "1") || (stage == 5 && lost == "1") {
		return nil, problem(400, "Invalid funnel filter")
	}
	var data json.RawMessage
	err = tx.QueryRowContext(ctx, funnelSQL, s.Project, from, to, loc.String(), stage, lost == "1", (page-1)*25, first, q.Get("export") == "1").Scan(&data)
	if err != nil {
		return nil, err
	}
	return data, tx.Commit()
}

// A customer can enter several sessions. Match each human response to a
// preceding inquiry in the same session before choosing the first response.
const funnelSQL = `
WITH bounds AS (
 SELECT ($2::date::timestamp AT TIME ZONE $4) AS since,
        (($3::date+1)::timestamp AT TIME ZONE $4) AS until
), sessions AS (
 SELECT s.id,s.started_at,s.closed_at,s.conversation_id,c.contact_id,d.name
 FROM chat_sessions s JOIN chat_conversations c ON (c.project_id,c.id)=(s.project_id,s.conversation_id)
 JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
 CROSS JOIN bounds b WHERE s.project_id=$1 AND d.visitor_id IS NOT NULL
 AND s.started_at>=b.since AND s.started_at<b.until
), messages AS (
 SELECT s.contact_id,m.session_id,m.seq,m.kind,m.activity,m.created_at,m.user_id
 FROM chat_messages m JOIN sessions s ON s.id=m.session_id CROSS JOIN bounds b
 WHERE m.project_id=$1 AND m.created_at>=s.started_at AND m.created_at<b.until
 AND (s.closed_at IS NULL OR m.created_at<=s.closed_at)
 AND ((m.kind='incoming' AND m.body ~ '[^[:space:]]')
   OR (m.kind='activity' AND m.activity='reopen' AND m.user_id IS NULL)
   OR (m.kind='outgoing' AND m.user_id IS NOT NULL AND NOT EXISTS(
       SELECT 1 FROM automation_runs a WHERE a.project_id=m.project_id AND a.output_id=m.id)))
), inquiries AS (
 SELECT DISTINCT ON(session_id) session_id,seq,created_at FROM messages
 WHERE kind='incoming' ORDER BY session_id,seq
), cohort AS (
 SELECT s.contact_id,s.name,s.conversation_id,min(s.started_at) AS entered_at,min(i.created_at) AS inquiry_at
 FROM sessions s LEFT JOIN inquiries i ON i.session_id=s.id GROUP BY s.contact_id,s.name,s.conversation_id
), replies AS (
 SELECT DISTINCT ON(m.contact_id) m.contact_id,m.session_id,s.closed_at,m.created_at AS reply_at
 FROM messages m JOIN inquiries i ON i.session_id=m.session_id JOIN sessions s ON s.id=m.session_id
 WHERE m.kind='outgoing' AND m.seq>i.seq AND m.created_at>=i.created_at
 ORDER BY m.contact_id,m.seq
), returns AS (
 SELECT DISTINCT ON(r.contact_id) r.contact_id,m.session_id,i.created_at AS return_at
 FROM replies r JOIN messages m ON m.contact_id=r.contact_id JOIN inquiries i ON i.session_id=m.session_id
 WHERE m.activity='reopen' AND m.user_id IS NULL AND r.closed_at IS NOT NULL
 AND m.session_id<>r.session_id AND m.created_at>=r.closed_at
 AND i.seq>m.seq AND i.created_at>=m.created_at
 ORDER BY r.contact_id,i.seq
), payments AS (
 SELECT o.conversation_id,o.id,min(u.created_at) AS paid_at
 FROM crm_items o JOIN crm_updates u ON (u.project_id,u.kind,u.item_id)=(o.project_id,o.kind,o.id)
 WHERE o.project_id=$1 AND o.kind='orders' AND o.status IN ('paid','fulfilled') AND u.status='paid'
 GROUP BY o.conversation_id,o.id
), deals AS (
 SELECT DISTINCT ON(c.contact_id) c.contact_id,p.id AS order_id,p.paid_at
 FROM returns r JOIN cohort c USING(contact_id) JOIN payments p ON p.conversation_id=c.conversation_id
 CROSS JOIN bounds b WHERE p.paid_at>r.return_at AND p.paid_at<b.until
 ORDER BY c.contact_id,p.paid_at,p.id
), first_deals AS (
 SELECT DISTINCT ON(r.contact_id) r.contact_id,p.id AS first_order_id,p.paid_at AS first_paid_at
 FROM replies r JOIN sessions s ON s.id=r.session_id JOIN payments p ON p.conversation_id=s.conversation_id
 CROSS JOIN bounds b WHERE p.paid_at>r.reply_at AND p.paid_at<b.until
 AND (s.closed_at IS NULL OR p.paid_at<s.closed_at)
 AND NOT EXISTS(SELECT 1 FROM chat_sessions prior WHERE prior.project_id=$1
     AND prior.conversation_id=s.conversation_id AND (prior.started_at,prior.id)<(s.started_at,s.id))
 ORDER BY r.contact_id,p.paid_at,p.id
), customers AS (
 SELECT c.*,r.session_id AS reply_session,r.reply_at,v.session_id AS return_session,v.return_at,d.order_id,d.paid_at,
 f.first_order_id,f.first_paid_at,
 CASE WHEN d.paid_at IS NOT NULL THEN 5 WHEN v.return_at IS NOT NULL THEN 4
      WHEN r.reply_at IS NOT NULL THEN 3 WHEN c.inquiry_at IS NOT NULL THEN 2 ELSE 1 END AS reached
 FROM cohort c LEFT JOIN replies r USING(contact_id)
 LEFT JOIN returns v USING(contact_id) LEFT JOIN deals d USING(contact_id)
 LEFT JOIN first_deals f USING(contact_id)
), counts AS (
 SELECT unnest(ARRAY[count(*),count(inquiry_at),count(reply_at),count(return_at),count(paid_at)]) AS customers,
 generate_series(1,5) AS stage FROM customers
), ratios AS (
 SELECT stage,customers,lag(customers) OVER(ORDER BY stage) AS previous FROM counts
), stages AS (
 SELECT stage,customers,previous,previous-customers AS lost,
 round(100.0*customers/nullif(previous,0),2) AS rate FROM ratios
), matched AS (
 SELECT * FROM customers WHERE reached>=$5::int AND (NOT $6::boolean OR reached=$5)
 AND (NOT $8::boolean OR first_paid_at IS NOT NULL)
), listed AS (
 SELECT * FROM matched ORDER BY entered_at DESC,contact_id
 LIMIT (CASE WHEN $9::boolean THEN NULL ELSE 25 END) OFFSET (CASE WHEN $9 THEN 0 ELSE $7::int END)
)
SELECT jsonb_build_object('from',$2::date,'to',$3::date,'timezone',$4::text,'as_of',transaction_timestamp(),
 'stages',(SELECT jsonb_agg(stages ORDER BY stage) FROM stages),
 'first_customers',(SELECT count(*) FROM first_deals),
 'items',coalesce((SELECT jsonb_agg(listed ORDER BY entered_at DESC,contact_id) FROM listed),'[]'),
 'total',(SELECT count(*) FROM matched))`
