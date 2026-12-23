package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (a *App) onlineRoutes(m *http.ServeMux) {
	a.project(m, "GET /api/projects/{project}/online-log", a.onlineLog)
	m.HandleFunc("GET /api/projects/{project}/online-log/export", func(w http.ResponseWriter, r *http.Request) {
		a.exportLog(w, r, a.onlineQuery)
	})
}

func (a *App) onlineLog(r *http.Request, s Scope) (any, error) {
	return a.onlineQuery(r, s, nil)
}

func (a *App) onlineQuery(r *http.Request, s Scope, w http.ResponseWriter) (any, error) {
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
	page, size := 1, 25
	if q.Has("page") {
		page, _ = strconv.Atoi(q.Get("page"))
	}
	if q.Has("size") {
		size, _ = strconv.Atoi(q.Get("size"))
	}
	if page < 1 || page > 1_000_000 || size < 1 || size > 100 || len(member) > 128 || strings.ContainsRune(member, 0) {
		return nil, problem(400, "Invalid online filters")
	}
	tx, e := a.db.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	zone, e := logOwnerZone(r, tx, s)
	if e != nil {
		return nil, e
	}
	loc, e := time.LoadLocation(zone)
	if e != nil {
		return nil, e
	}
	from, to := q.Get("from"), q.Get("to")
	if from == "" && to == "" {
		today := time.Now().In(loc)
		from = today.Format("2006-01") + "-01"
		to = today.Format(time.DateOnly)
	}
	// Compare wall times in the zone captured at sign-in, even after a project moves zones.
	start, e1 := loginBoundary(from, time.UTC, false)
	end, e2 := loginBoundary(to, time.UTC, true)
	if e1 != nil || e2 != nil || start == nil || end == nil || !start.Before(*end) || end.After(start.Truncate(24*time.Hour).AddDate(0, 0, 366)) {
		return nil, problem(400, "Invalid online date range")
	}
	const periods = `WITH periods AS (
 SELECT id,member_id,member_name,zone,start_day,started_at,partial_start,
   CASE WHEN ends_at<=statement_timestamp() THEN ends_at END AS ended_at,
   CASE WHEN ends_at>statement_timestamp() THEN 'online' ELSE reason END AS status,
   CASE WHEN ends_at>statement_timestamp() THEN 'online' ELSE 'offline' END AS event,
   CASE WHEN ends_at<=statement_timestamp() THEN reason WHEN NOT partial_start THEN 'manual' END AS update_method,
   CASE WHEN ends_at<=statement_timestamp() THEN ends_at WHEN NOT partial_start THEN started_at END AS updated_at,
   floor(extract(epoch FROM (least(ends_at,statement_timestamp())-started_at)))::bigint AS seconds
 FROM online_intervals WHERE project_id=$1 AND start_day BETWEEN $2::timestamp::date AND ($3::timestamp - interval '1 microsecond')::date
 AND started_at AT TIME ZONE zone >= $2::timestamp AND started_at AT TIME ZONE zone < $3::timestamp
 ), filtered AS (
 SELECT * FROM periods WHERE ($4='' OR member_id=$4)
 AND ($5='' OR status=$5 OR event=$5)
 )`
	args := []any{s.Project, *start, *end, member, status}
	if w != nil {
		rows, err := tx.QueryContext(r.Context(), periods+`
 SELECT member_name,event,COALESCE(update_method,''),updated_at,seconds,zone,started_at,partial_start
 FROM filtered ORDER BY started_at DESC,id DESC`, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return nil, exportOnlineRows(w, rows, q.Get("lang"))
	}
	var count, active, seconds int64
	var entries, summary, people json.RawMessage
	var asOf time.Time
	e = tx.QueryRowContext(r.Context(), periods+`, people AS (
 SELECT DISTINCT ON (member_id) member_id,member_name AS name
 FROM periods ORDER BY member_id,started_at DESC,id DESC
 ), grouped AS (
 SELECT member_id,p.name,
   count(*) AS sessions,sum(seconds) AS seconds,count(*) FILTER(WHERE status='online') AS active
 FROM filtered JOIN people p USING(member_id) GROUP BY member_id,p.name
 ), detail AS (
 SELECT * FROM filtered ORDER BY started_at DESC,id DESC LIMIT $6 OFFSET $7
 )
 SELECT statement_timestamp(),count(*),count(*) FILTER(WHERE status='online'),COALESCE(sum(seconds),0),
   COALESCE((SELECT json_agg(g ORDER BY seconds DESC,name,member_id) FROM grouped g),'[]'),
   COALESCE((SELECT json_agg(d ORDER BY started_at DESC,id DESC) FROM detail d),'[]'),
   COALESCE((SELECT json_agg(p ORDER BY name,member_id) FROM people p),'[]')
 FROM filtered`, append(args, size, (page-1)*size)...).Scan(&asOf, &count, &active, &seconds, &summary, &entries, &people)
	if e != nil {
		return nil, e
	}
	return result{"zone": zone, "from": from, "to": to, "as_of": asOf.UTC(), "page": page, "page_size": size, "total": count, "active": active, "seconds": seconds, "summary": summary, "members": people, "items": entries}, tx.Commit()
}

func exportOnlineRows(w http.ResponseWriter, rows *sql.Rows, language string) error {
	lang := 0
	if language == "en" {
		lang = 1
	}
	writer, err := logCSV(w, "online-log.csv", [][]string{
		{"成员", "事件", "更新方式", "更新时间", "状态持续时长（在线秒数）", "时区", "计时开始", "仅统计迁移后"},
		{"Member", "Event", "Update method", "Updated at", "Online duration (seconds)", "Time zone", "Tracked since", "Partial start"},
	}[lang])
	if err != nil {
		return err
	}
	labels := map[string][2]string{
		"online": {"在线中", "Online"}, "offline": {"已下线", "Offline"},
		"manual": {"手动", "Manual"}, "expiry": {"自动到期", "Expired"},
		"shift_changed": {"排班调整", "Roster changed"}, "removed": {"成员移除", "Member removed"},
		"": {"未记录", "Not recorded"},
	}
	const layout = "2006-01-02 15:04:05 -07:00"
	zones := map[string]*time.Location{}
	for rows.Next() {
		var name, event, method, zone string
		var updated sql.NullTime
		var started time.Time
		var seconds int64
		var partial bool
		if err = rows.Scan(&name, &event, &method, &updated, &seconds, &zone, &started, &partial); err != nil {
			return err
		}
		if zones[zone] == nil {
			if zones[zone], err = time.LoadLocation(zone); err != nil {
				return err
			}
		}
		at := labels[""][lang]
		if updated.Valid {
			at = updated.Time.In(zones[zone]).Format(layout)
		}
		if err = writer.Write([]string{auditCell(name), labels[event][lang], labels[method][lang], at, strconv.FormatInt(seconds, 10),
			auditCell(zone), started.In(zones[zone]).Format(layout), strconv.FormatBool(partial)}); err != nil {
			return err
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	writer.Flush()
	return writer.Error()
}
