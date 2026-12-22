package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func (a *App) busyRoutes(m *http.ServeMux) {
	const p = "/api/projects/{project}"
	a.project(m, "GET "+p+"/busy", a.busyStatus)
	a.project(m, "PUT "+p+"/busy", a.busyStatus)
	a.project(m, "GET "+p+"/reports/busy-stats", a.busyReport)
}

type busyCommand struct {
	Request string `json:"request_id"`
	Online  string `json:"online_id"`
	Active  *bool  `json:"busy"`
	ID      string `json:"busy_id"`
	Reason  string `json:"reason"`
	Note    string `json:"note"`
}

var busyKey = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (a *App) busyStatus(r *http.Request, s Scope) (any, error) {
	write := r.Method == "PUT"
	var cmd busyCommand
	if write {
		if e := decode(r, &cmd); e != nil || cmd.Active == nil || !busyKey.MatchString(cmd.Request) {
			return nil, problem(400, "Invalid busy command")
		}
		cmd.Reason = strings.TrimSpace(cmd.Reason)
		cmd.Note = strings.TrimSpace(cmd.Note)
		if *cmd.Active {
			if cmd.ID != "" || !validTitle(cmd.Reason) || strings.ContainsAny(cmd.Reason, "\x00\r\n") || !chatText(cmd.Note, 500) {
				return nil, problem(400, "Invalid busy reason")
			}
		} else if !busyKey.MatchString(cmd.ID) || cmd.Reason != "" || cmd.Note != "" {
			return nil, problem(400, "Invalid busy command")
		}
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	st, e := lockRoster(tx, s, write)
	if e != nil {
		return nil, e
	}
	if write {
		if e = cmd.apply(tx, s, st.Zone); e != nil {
			return nil, e
		}
	}
	var out json.RawMessage
	e = tx.QueryRow(`SELECT json_build_object('online_id',o.id::text,'busy_id',b.id,'started_at',b.started_at,
 'busy',b.id IS NOT NULL,'online',o.id IS NOT NULL,'reason',b.reason,'note',b.note,'can_go_online',
 NOT $3 OR EXISTS(SELECT 1 FROM roster_slots WHERE project_id=$1 AND member_id=$2 AND starts_at<=statement_timestamp() AND ends_at>statement_timestamp()))
 FROM (SELECT 1) seed LEFT JOIN online_intervals o ON o.project_id=$1 AND o.member_id=$2 AND o.ends_at>statement_timestamp()
 LEFT JOIN busy_intervals b ON b.online_id=o.id AND b.project_id=o.project_id AND b.member_id=o.member_id AND b.ended_at IS NULL`, s.Project, s.User, st.Enforced).Scan(&out)
	if e != nil {
		return nil, e
	}
	return out, tx.Commit()
}

func (cmd busyCommand) apply(tx *sql.Tx, s Scope, zone string) error {
	online, e := strconv.ParseInt(cmd.Online, 10, 64)
	if e != nil || online < 1 {
		return problem(400, "Invalid online interval")
	}
	var match bool
	e = tx.QueryRow(`SELECT online_id=$4 AND
 CASE WHEN $5 THEN start_request=$3 AND reason=$6 AND note=$7 ELSE coalesce(end_request=$3,false) AND id=$8 END
 FROM busy_intervals WHERE project_id=$1 AND member_id=$2 AND (start_request=$3 OR end_request=$3)`,
		s.Project, s.User, cmd.Request, online, *cmd.Active, cmd.Reason, cmd.Note, cmd.ID).Scan(&match)
	if e == nil {
		if match {
			return nil
		}
		return problem(409, "Busy request changed")
	}
	if e != sql.ErrNoRows {
		return e
	}
	action := "busy.start"
	id := cmd.ID
	var res sql.Result
	if *cmd.Active {
		id = newID()
		res, e = tx.Exec(`INSERT INTO busy_intervals(project_id,member_id,online_id,id,start_request,zone,start_day,started_at,reason,note)
 SELECT project_id,member_id,id,$4,$5,$6,(statement_timestamp() AT TIME ZONE $6)::date,statement_timestamp(),$7,$8
 FROM online_intervals WHERE project_id=$1 AND member_id=$2 AND id=$3 AND ends_at>statement_timestamp()
 ON CONFLICT DO NOTHING`, s.Project, s.User, online, id, cmd.Request, zone, cmd.Reason, cmd.Note)
	} else {
		action = "busy.end"
		res, e = tx.Exec(`UPDATE busy_intervals b SET end_request=$5,ended_at=statement_timestamp() FROM online_intervals o
 WHERE b.project_id=$1 AND b.member_id=$2 AND b.online_id=$3 AND b.id=$4 AND b.ended_at IS NULL
 AND o.id=b.online_id AND o.project_id=b.project_id AND o.member_id=b.member_id AND o.ends_at>statement_timestamp()`, s.Project, s.User, online, id, cmd.Request)
	}
	if e != nil {
		return e
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return problem(409, "Busy status changed")
	}
	return record(tx, s, action, id)
}

func (a *App) busyReport(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	q := r.URL.Query()
	page := 1
	if q.Has("page") {
		n, err := strconv.Atoi(q.Get("page"))
		if err != nil || n < 1 || n > 1000000 {
			return nil, problem(400, "Invalid page")
		}
		page = n
	}
	member := q.Get("member")
	if !chatText(member, 128) || q.Get("export") != "" && q.Get("export") != "1" {
		return nil, problem(400, "Invalid report filter")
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
	if !q.Has("from") && !q.Has("to") {
		to = time.Now().In(loc).Format(time.DateOnly)
		end, _ := time.Parse(time.DateOnly, to)
		from = end.AddDate(0, 0, -6).Format(time.DateOnly)
	}
	first, e1 := time.Parse(time.DateOnly, from)
	last, e2 := time.Parse(time.DateOnly, to)
	if e1 != nil || e2 != nil || first.Year() < 1 || last.Before(first) || last.After(first.AddDate(0, 0, 365)) {
		return nil, problem(400, "Invalid date range")
	}
	const size = 25
	var limit any = size
	offset := (page - 1) * size
	if q.Get("export") == "1" {
		limit = nil
		offset = 0
		page = 1
	}
	var data json.RawMessage
	e = tx.QueryRowContext(r.Context(), busyReportSQL, s.Project, from, to, member, limit, offset).Scan(&data)
	if e != nil {
		return nil, e
	}
	return result{"from": from, "to": to, "zone": st.Zone, "page": page, "page_size": size, "data": data}, tx.Commit()
}

const busyReportSQL = `
WITH periods AS (
 SELECT b.id,b.member_id,o.member_name AS name,o.member_email AS email,b.reason,b.note,b.start_day,b.zone,b.started_at,
 extract(hour FROM b.started_at AT TIME ZONE b.zone)::int AS hour,
 greatest(0,floor(extract(epoch FROM least(b.ended_at,o.ends_at,statement_timestamp())-b.started_at)))::bigint AS seconds,
 CASE WHEN least(b.ended_at,o.ends_at)<=statement_timestamp() THEN least(b.ended_at,o.ends_at) END AS ended_at,
 CASE WHEN least(b.ended_at,o.ends_at)>statement_timestamp() THEN 'active'
 WHEN b.ended_at<=o.ends_at THEN 'manual'
 WHEN o.reason='manual' THEN 'offline' ELSE o.reason END AS ending
 FROM busy_intervals b JOIN online_intervals o ON b.project_id=o.project_id AND b.member_id=o.member_id AND b.online_id=o.id
 WHERE b.project_id=$1 AND b.start_day BETWEEN $2::date AND $3::date AND ($4='' OR b.member_id=$4)
), people AS (
 SELECT DISTINCT ON (member_id) member_id,name,email FROM (
  SELECT m.user_id AS member_id,u.name,u.email,'infinity'::timestamptz AS stamp
  FROM members m JOIN users u ON m.user_id=u.id WHERE m.project_id=$1
  UNION ALL
  SELECT member_id,member_name,member_email,started_at FROM online_intervals o WHERE project_id=$1
  AND (start_day BETWEEN $2::date AND $3::date OR EXISTS(SELECT 1 FROM periods b WHERE b.member_id=o.member_id))
 ) names ORDER BY member_id,stamp DESC
), detail AS (
 SELECT * FROM periods ORDER BY started_at DESC,id DESC LIMIT $5 OFFSET $6
), reasons AS (
 SELECT reason,count(*) AS count,sum(seconds) AS seconds FROM periods GROUP BY reason
), by_day AS (
 SELECT start_day,count(*) AS count,sum(seconds) AS seconds FROM periods GROUP BY start_day
), days AS (
 SELECT $2::date+n AS day,coalesce(d.count,0) AS count,coalesce(d.seconds,0) AS seconds
 FROM generate_series(0,$3::date-$2::date)n LEFT JOIN by_day d ON d.start_day=$2::date+n
), hours AS (
 SELECT h AS hour,count(b.id) AS count,coalesce(sum(b.seconds),0) AS seconds
 FROM generate_series(0,23) h LEFT JOIN periods b ON b.hour=h GROUP BY h
), ranked AS (
 SELECT b.member_id,p.name,p.email,count(*) AS count,sum(b.seconds) AS seconds
 FROM periods b JOIN people p USING(member_id) GROUP BY b.member_id,p.name,p.email
), activity AS (
 SELECT work_day AS day,member_id,extract(epoch FROM ends_at-starts_at)::bigint AS scheduled,0::bigint AS online,0::bigint AS busy
 FROM roster_slots WHERE project_id=$1 AND work_day BETWEEN $2::date AND $3::date AND ($4='' OR member_id=$4)
 UNION ALL
 SELECT start_day,member_id,0,floor(extract(epoch FROM least(ends_at,statement_timestamp())-started_at))::bigint,0
 FROM online_intervals WHERE project_id=$1 AND start_day BETWEEN $2::date AND $3::date AND ($4='' OR member_id=$4)
 UNION ALL SELECT start_day,member_id,0,0,seconds FROM periods
), performance AS (
 SELECT x.day,x.member_id,p.name,p.email,sum(x.scheduled) AS scheduled,sum(x.online) AS online,sum(x.busy) AS busy,
 sum(x.online)::float8/nullif(sum(x.scheduled),0) AS online_rate
 FROM activity x JOIN people p USING(member_id)
 GROUP BY x.day,x.member_id,p.name,p.email
)
SELECT json_build_object('as_of',statement_timestamp(),'count',count(*),'seconds',coalesce(sum(seconds),0),'average',avg(seconds),
 'members',coalesce((SELECT json_agg(p ORDER BY name,member_id) FROM people p),'[]'),
 'items',coalesce((SELECT json_agg(d ORDER BY started_at DESC,id DESC) FROM detail d),'[]'),
 'reasons',coalesce((SELECT json_agg(r ORDER BY count DESC,reason) FROM reasons r),'[]'),
 'days',(SELECT json_agg(d ORDER BY day) FROM days d),
 'hours',(SELECT json_agg(h ORDER BY hour) FROM hours h),
 'ranking',coalesce((SELECT json_agg(r ORDER BY seconds DESC,member_id) FROM ranked r),'[]'),
 'execution',coalesce((SELECT json_agg(p ORDER BY day DESC,name,member_id) FROM performance p),'[]'))
 FROM periods`
