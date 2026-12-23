package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

func (a *App) hostingReportRoutes(m *http.ServeMux) {
	const base = "/api/projects/{project}/reports/hosting"
	a.project(m, "GET "+base, a.hostingReport)
	a.project(m, "POST "+base+"/export", a.hostingReport)
}

func (a *App) hostingReport(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	q := r.URL.Query()
	account, status, basis := q.Get("account"), q.Get("status"), q.Get("basis")
	if basis == "" {
		basis = "settlement"
	}
	if !chatText(account, 128) || (basis != "settlement" && basis != "start") {
		return nil, problem(400, "Invalid hosting filter")
	}
	switch status {
	case "", "pending", "unknown", "running", "paused", "stopped", "rejected":
	default:
		return nil, problem(400, "Invalid hosting status")
	}
	page := 1
	if q.Has("page") {
		n, err := strconv.Atoi(q.Get("page"))
		if err != nil || n < 1 || n > 1000000 {
			return nil, problem(400, "Invalid page")
		}
		page = n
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
	today := at.In(loc).Format(time.DateOnly)
	from, to := q.Get("from"), q.Get("to")
	if !q.Has("from") && !q.Has("to") {
		days := 7
		if q.Has("days") {
			days, err = strconv.Atoi(q.Get("days"))
			if err != nil || days < 1 || days > 366 {
				return nil, problem(400, "Invalid window")
			}
		}
		last, _ := time.Parse(time.DateOnly, today)
		from, to = last.AddDate(0, 0, 1-days).Format(time.DateOnly), today
	} else {
		start, e1 := time.Parse(time.DateOnly, from)
		end, e2 := time.Parse(time.DateOnly, to)
		if q.Has("days") || e1 != nil || e2 != nil || start.Year() < 1 || end.Before(start) || end.After(start.AddDate(0, 0, 365)) || to > today {
			return nil, problem(400, "Invalid date range")
		}
	}

	export := r.Method == http.MethodPost
	kind := q.Get("kind")
	if kind == "" {
		kind = "tasks"
	}
	if kind != "tasks" && kind != "events" {
		return nil, problem(400, "Invalid export type")
	}
	var data json.RawMessage
	var count int64
	err = tx.QueryRowContext(ctx, hostingReportSQL, s.Project, from, to, loc.String(), account, status, basis, (page-1)*25, export).Scan(&data, &count)
	if err == sql.ErrNoRows {
		return nil, problem(404, "Hosting account not found")
	}
	if err != nil {
		return nil, err
	}
	if export {
		detail, err := json.Marshal(result{"kind": kind, "account": account, "status": status, "from": from, "to": to, "timezone": loc.String(), "basis": basis, "tasks": count})
		if err != nil {
			return nil, err
		}
		if err = record(tx, s, "hosting.export", string(detail)); err != nil {
			return nil, err
		}
	}
	return result{"from": from, "to": to, "today": today, "timezone": loc.String(), "as_of": at, "count": count,
		"account": account, "status": status, "basis": basis, "report": data}, tx.Commit()
}

// One task owns one hold. Aggregate credits before joining the receipt history.
// The optional start basis moves attributed cost only, never the ledger movements.
const hostingReportSQL = `
WITH accounts AS (
 SELECT id,name,channel FROM channel_accounts
 WHERE project_id=$1 AND channel IN ('whatsapp','line')
), periods AS (
 SELECT NULL::date AS day,$2::date AS lo,$3::date AS hi
 UNION ALL SELECT $2::date+i,$2::date+i,$2::date+i FROM generate_series(0,$3::date-$2::date) i
), source AS (
 SELECT t.id,t.account_id,a.name,a.channel,t.status,t.created_at,t.finished_at,t.rate_version,
 t.unit_name,t.unit_price,t.max_units,t.actual_units,h.reserved,h.charged,h.reserved-h.charged AS released,
 coalesce(opened.created_at,h.created_at) AS held_at,coalesce(closed.created_at,h.finished_at) AS settled_at
 FROM hosting_tasks t JOIN accounts a ON a.id=t.account_id
 JOIN credit_holds h ON h.project_id=t.project_id AND h.ref=t.hold_ref AND h.feature='hosting'
 LEFT JOIN credit_ledger opened ON opened.project_id=t.project_id AND opened.hold_ref=t.hold_ref AND opened.kind='hold'
 LEFT JOIN credit_ledger closed ON closed.project_id=t.project_id AND closed.hold_ref=t.hold_ref AND closed.kind IN ('settle','release')
 WHERE t.project_id=$1 AND ($5='' OR t.account_id=$5) AND ($6='' OR t.status=$6)
), dates AS (
 SELECT s.*, (held_at AT TIME ZONE $4)::date AS hold_day, (settled_at AT TIME ZONE $4)::date AS close_day,
 (created_at AT TIME ZONE $4)::date AS start_day, (finished_at AT TIME ZONE $4)::date AS end_day,
 CASE WHEN charged IS NOT NULL THEN ((CASE WHEN $7='start' THEN created_at ELSE settled_at END) AT TIME ZONE $4)::date END AS cost_day
 FROM source s
 WHERE least(held_at,created_at)<(($3::date+1)::timestamp AT TIME ZONE $4)
 AND (finished_at IS NULL OR greatest(settled_at,finished_at)>=($2::date::timestamp AT TIME ZONE $4))
), tasks AS (
 SELECT d.*,confirmed.first_run,(confirmed.first_run AT TIME ZONE $4)::date AS running_day,
 CASE WHEN cost_day BETWEEN $2 AND $3 THEN charged END AS period_cost,
 CASE WHEN hold_day<=$3 AND (close_day IS NULL OR close_day>$3) THEN reserved ELSE 0 END AS closing
 FROM dates d
 CROSS JOIN LATERAL (
   SELECT min(e.created_at) AS first_run FROM hosting_events e
   WHERE e.project_id=$1 AND e.task_id=d.id AND e.status='running' AND e.receipt<>''
 ) confirmed
), totals AS (
 SELECT p.day,t.account_id,count(t.id) AS tasks,count(DISTINCT t.account_id) AS accounts,
 count(*) FILTER(WHERE start_day BETWEEN lo AND hi) AS started,
 count(*) FILTER(WHERE running_day BETWEEN lo AND hi) AS confirmed,
 count(*) FILTER(WHERE end_day BETWEEN lo AND hi AND status='stopped') AS stopped,
 count(*) FILTER(WHERE end_day BETWEEN lo AND hi AND status='rejected') AS rejected,
 count(*) FILTER(WHERE status='unknown') AS unknown,
 coalesce(sum(reserved) FILTER(WHERE hold_day<lo AND (close_day IS NULL OR close_day>=lo)),0)::text AS opening,
 coalesce(sum(reserved) FILTER(WHERE hold_day BETWEEN lo AND hi),0)::text AS held,
 coalesce(sum(charged) FILTER(WHERE close_day BETWEEN lo AND hi),0)::text AS settled,
 coalesce(sum(released) FILTER(WHERE close_day BETWEEN lo AND hi),0)::text AS released,
 coalesce(sum(reserved) FILTER(WHERE hold_day<=hi AND (close_day IS NULL OR close_day>hi)),0)::text AS closing,
 coalesce(sum(charged) FILTER(WHERE cost_day BETWEEN lo AND hi),0)::text AS cost
 FROM periods p LEFT JOIN tasks t ON least(hold_day,start_day)<=hi AND (end_day IS NULL OR greatest(close_day,end_day)>=lo)
 GROUP BY GROUPING SETS ((p.day),(p.day,t.account_id))
 HAVING grouping(t.account_id)=1 OR (p.day IS NULL AND t.account_id IS NOT NULL)
), listed AS (
 SELECT * FROM tasks ORDER BY created_at DESC,id
 LIMIT (CASE WHEN $9 THEN NULL ELSE 25 END) OFFSET (CASE WHEN $9 THEN 0 ELSE $8::int END)
), details AS (
 SELECT l.*,coalesce((
 SELECT jsonb_agg(jsonb_build_object('action',e.action,'status',e.status,'actor',u.name,'at',e.created_at,
 'receipt',e.receipt,'charged',e.charged) ORDER BY e.id)
 FROM hosting_events e JOIN users u ON u.id=e.user_id WHERE e.project_id=$1 AND e.task_id=l.id
 ),'[]') AS events FROM listed l
)
SELECT jsonb_build_object(
 'accounts',coalesce((SELECT jsonb_agg(a ORDER BY name,id) FROM accounts a),'[]'),
 'summary',(SELECT to_jsonb(t) FROM totals t WHERE day IS NULL AND account_id IS NULL),
 'by_account',coalesce((SELECT jsonb_agg(t ORDER BY account_id) FROM totals t WHERE account_id IS NOT NULL),'[]'),
 'trend',(SELECT jsonb_agg(t ORDER BY day) FROM totals t WHERE day IS NOT NULL),
 'items',coalesce((SELECT jsonb_agg(d ORDER BY created_at DESC,id) FROM details d),'[]')
),(SELECT count(*) FROM tasks)
WHERE $5='' OR EXISTS(SELECT FROM accounts WHERE id=$5)`
