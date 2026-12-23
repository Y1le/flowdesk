package main

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (a *App) bigTableRoutes(m *http.ServeMux) {
	const path = "/api/projects/{project}/reports/big-table"
	a.project(m, "GET "+path, a.bigTable)
	m.HandleFunc("POST "+path+"/daily.xlsx", a.exportBigTable)
}

func (a *App) bigTable(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	tx, e := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	loc, e := campaignZone(r, tx, s)
	if e != nil {
		return nil, e
	}
	var now time.Time
	var shifts json.RawMessage
	e = tx.QueryRow(`SELECT transaction_timestamp(),coalesce(json_agg(json_build_object('id',id,'name',name,'start',starts,'end',ends) ORDER BY starts,name),'[]') FROM shift_definitions WHERE project_id=$1`, s.Project).Scan(&now, &shifts)
	if e != nil {
		return nil, e
	}
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	if !q.Has("from") && !q.Has("to") {
		to = now.In(loc).Format(time.DateOnly)
		d, _ := time.Parse(time.DateOnly, to)
		from = d.AddDate(0, 0, -6).Format(time.DateOnly)
	}
	first, e1 := time.Parse(time.DateOnly, from)
	last, e2 := time.Parse(time.DateOnly, to)
	if e1 != nil || e2 != nil || first.Year() < 1 || last.Before(first) || last.After(first.AddDate(0, 0, 365)) {
		return nil, problem(400, "Invalid report dates")
	}
	dates := []string{}
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		dates = append(dates, d.Format(time.DateOnly))
	}
	seconds := [2]int{30, 60}
	for i, name := range []string{"quick", "timely"} {
		if q.Has(name) {
			n, err := strconv.Atoi(q.Get(name))
			if err != nil || n < 1 || n > 86400 {
				return nil, problem(400, "Invalid threshold")
			}
			seconds[i] = n
		}
	}
	if seconds[0] >= seconds[1] {
		return nil, problem(400, "Invalid threshold")
	}
	id, locked := q.Get("shift"), q.Get("locked")
	open, close := q.Get("shift_start"), q.Get("shift_end")
	if id != "" {
		if open != "" || close != "" {
			return nil, problem(400, "Invalid shift")
		}
		e = tx.QueryRow("SELECT starts,ends FROM shift_definitions WHERE project_id=$1 AND id=$2", s.Project, id).Scan(&open, &close)
		if e == sql.ErrNoRows {
			return nil, problem(404, "Shift not found")
		}
		if e != nil {
			return nil, e
		}
	} else if open != "" || close != "" {
		_, e1 := time.Parse("15:04", open)
		_, e2 := time.Parse("15:04", close)
		if len(open) != 5 || len(close) != 5 || e1 != nil || e2 != nil || open == close {
			return nil, problem(400, "Invalid shift")
		}
	} else {
		open, close = "00:00", "00:00"
	}
	if locked != "" && (locked != "1" || id == "") {
		return nil, problem(400, "Choose a shift before locking")
	}
	if !chatText(q.Get("member"), 128) {
		return nil, problem(400, "Invalid member")
	}
	rows, e := tx.QueryContext(ctx, bigTableSQL, s.Project, from, to, loc.String(), open, close, q.Get("member"), seconds[0], seconds[1], id, locked == "1")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	data := []result{}
	for rows.Next() {
		var raw []byte
		if e = rows.Scan(&raw); e != nil {
			return nil, e
		}
		var row result
		if e = json.Unmarshal(raw, &row); e != nil {
			return nil, e
		}
		data = append(data, row)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	return result{"rows": data, "timezone": loc.String(), "as_of": now, "dates": dates, "shifts": shifts, "quick": seconds[0], "timely": seconds[1]}, tx.Commit()
}

const bigTableSQL = `
WITH base AS (
 SELECT s.id,s.assignee_id,s.started_at,s.closed_at,s.conversation_id,s.started_at AT TIME ZONE $4 AS local_at
 FROM chat_sessions s
 WHERE s.project_id=$1 AND (
   ($11 AND EXISTS (SELECT 1 FROM roster_slots r WHERE r.project_id=$1 AND r.shift_id=$10
       AND r.work_day BETWEEN $2::date AND $3::date AND s.started_at>=r.starts_at AND s.started_at<r.ends_at))
   OR (NOT $11 AND s.started_at>=($2::date::timestamp AT TIME ZONE $4)
       AND s.started_at<(($3::date+2)::timestamp AT TIME ZONE $4))
 )
), sessions AS (
 SELECT b.*,local_at::date-(local_at::time<$5::time)::int AS day FROM base b WHERE $11 OR
 (local_at::date-(local_at::time<$5::time)::int BETWEEN $2::date AND $3::date AND
 ($5::time=$6::time OR ($5::time<$6::time AND local_at::time>=$5 AND local_at::time<$6)
 OR ($5::time>$6::time AND (local_at::time>=$5 OR local_at::time<$6))))
), messages AS (
 SELECT m.session_id AS sid,m.seq,m.created_at AS at,m.user_id,
 CASE WHEN m.kind='incoming' THEN 'incoming'
 WHEN m.kind='activity' THEN 'claim'
 WHEN m.user_id IS NULL OR EXISTS(SELECT 1 FROM automation_runs a WHERE a.project_id=$1 AND a.output_id=m.id) THEN 'auto'
 ELSE 'human' END AS kind
 FROM chat_messages m JOIN sessions s ON s.id=m.session_id WHERE m.project_id=$1 AND
 (m.kind IN ('incoming','outgoing') OR (m.kind='activity' AND m.activity IN ('claim','reopen') AND m.user_id IS NOT NULL))
), numbered AS (
 SELECT *,count(*) FILTER(WHERE kind='human') OVER(PARTITION BY sid ORDER BY seq ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS turn
 FROM messages
), turns AS (
 SELECT sid,turn,count(*) FILTER(WHERE kind='incoming') AS inbound,
 min(at) FILTER(WHERE kind='incoming') AS waiting_since,max(at) FILTER(WHERE kind='incoming') AS latest,
 max(at) FILTER(WHERE kind='human') AS sent,max(user_id) FILTER(WHERE kind='human') AS agent
 FROM numbered WHERE kind IN ('incoming','human') GROUP BY sid,turn
), spans AS (
 SELECT sid,min(waiting_since) AS first_in,max(sent) AS last_out,min(turn) FILTER(WHERE inbound>0) AS first_turn
 FROM turns GROUP BY sid
), transfers AS (
 SELECT x.*,lag(x.created_at) OVER(PARTITION BY x.session_id ORDER BY x.seq) AS received
 FROM session_transfers x JOIN sessions s ON s.id=x.session_id WHERE x.project_id=$1
), events(sid,member,kind,turn,missed) AS (
 SELECT id,assignee_id,'session',NULL::bigint,false FROM sessions
 UNION ALL SELECT sid,CASE WHEN kind='claim' THEN user_id END,kind,NULL,false FROM messages WHERE kind IN ('claim','auto')
 UNION ALL SELECT sid,agent,'reply',turn,false FROM turns WHERE sent IS NOT NULL
 UNION ALL SELECT t.sid,s.assignee_id,'waiting',t.turn,false FROM turns t JOIN sessions s ON s.id=t.sid WHERE sent IS NULL
 UNION ALL SELECT session_id,to_id,'transfer_in',NULL,false FROM transfers
 UNION ALL SELECT x.session_id,x.from_id,'transfer_out',NULL,
 NOT EXISTS(SELECT 1 FROM messages m WHERE m.sid=x.session_id AND m.kind='human' AND m.user_id=x.from_id
 AND m.at>=coalesce(x.received,'-infinity') AND m.at<x.created_at)
 FROM transfers x
), samples AS (
 SELECT e.*,s.conversation_id,CASE WHEN $11 THEN r.work_day ELSE s.day END AS day,t.sent,t.inbound,
 p.first_in IS NOT NULL AS has_inbound,
 (e.kind='session' AND s.closed_at IS NOT NULL) AS closed,
 CASE WHEN e.turn=0 AND t.sent>=s.started_at THEN extract(epoch FROM t.sent-s.started_at)::float8 END AS first_reply,
 CASE WHEN e.turn=p.first_turn AND t.sent>=t.waiting_since THEN extract(epoch FROM t.sent-t.waiting_since)::float8 END AS first_wait,
 CASE WHEN t.sent>=t.waiting_since THEN extract(epoch FROM t.sent-t.waiting_since)::float8 END AS waiting,
 CASE WHEN t.sent>=t.latest THEN extract(epoch FROM t.sent-t.latest)::float8 END AS response,
 CASE WHEN e.kind='session' AND s.closed_at>=p.last_out THEN extract(epoch FROM s.closed_at-p.last_out)::float8 END AS reply_close,
 CASE WHEN e.kind='session' AND s.closed_at>=p.first_in THEN extract(epoch FROM s.closed_at-p.first_in)::float8 END AS inbound_close
 FROM events e JOIN sessions s ON e.sid=s.id LEFT JOIN turns t ON t.sid=e.sid AND t.turn=e.turn
 LEFT JOIN spans p ON p.sid=e.sid
 LEFT JOIN roster_slots r ON $11 AND r.project_id=$1 AND r.member_id=e.member AND r.shift_id=$10
 AND r.work_day BETWEEN $2::date AND $3::date AND s.started_at>=r.starts_at AND s.started_at<r.ends_at
 WHERE ($7='' OR e.member=$7) AND (NOT $11 OR r.work_day IS NOT NULL)
), stats AS (
 SELECT day,member,count(DISTINCT sid) AS sessions,count(DISTINCT conversation_id) AS contacts,
 count(DISTINCT sid) FILTER(WHERE member IS NOT NULL AND kind IN ('session','claim','transfer_in','transfer_out','reply')) AS assigned,
 count(DISTINCT sid) FILTER(WHERE has_inbound) AS received,count(*) FILTER(WHERE closed) AS closed,
 coalesce(sum(inbound),0) AS incoming,count(*) FILTER(WHERE kind='reply') AS outgoing,
 count(*) FILTER(WHERE kind='auto') AS automated,
 min(sent) AS earliest,max(sent) AS latest,
 count(*) FILTER(WHERE kind='transfer_in') AS transfer_in,count(*) FILTER(WHERE kind='transfer_out') AS transfer_out,
 count(*) FILTER(WHERE missed) AS missed_transfers,
 count(first_wait)::float8/nullif(count(DISTINCT sid) FILTER(WHERE has_inbound),0) AS first_rate,
 (coalesce(sum(inbound),0)+count(sent))::float8/nullif(count(DISTINCT sid),0) AS messages_per_session,
 count(*) FILTER(WHERE response<=$8) AS quick_count,count(*) FILTER(WHERE response<=$9) AS timely_count,
 count(*) FILTER(WHERE response<=$8)::float8/nullif(count(response),0) AS quick_rate,
 count(*) FILTER(WHERE response<=$9)::float8/nullif(count(response),0) AS timely_rate,
 count(first_reply) AS first_reply_n, avg(first_reply) AS first_reply_mean,max(first_reply) AS first_reply_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY first_reply) AS first_reply_median,
 percentile_cont(0.9) WITHIN GROUP(ORDER BY first_reply) AS first_reply_p90,
 count(first_wait) AS first_wait_n, avg(first_wait) AS first_wait_mean,max(first_wait) AS first_wait_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY first_wait) AS first_wait_median,
 percentile_cont(0.9) WITHIN GROUP(ORDER BY first_wait) AS first_wait_p90,
 count(waiting) AS waiting_n, avg(waiting) AS waiting_mean,max(waiting) AS waiting_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY waiting) AS waiting_median,
 percentile_cont(0.9) WITHIN GROUP(ORDER BY waiting) AS waiting_p90,
 count(response) AS response_n, avg(response) AS response_mean,max(response) AS response_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY response) AS response_median,
 percentile_cont(0.9) WITHIN GROUP(ORDER BY response) AS response_p90,
 count(reply_close) AS reply_close_n, avg(reply_close) AS reply_close_mean,max(reply_close) AS reply_close_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY reply_close) AS reply_close_median,
 percentile_cont(0.9) WITHIN GROUP(ORDER BY reply_close) AS reply_close_p90,
 count(inbound_close) AS inbound_close_n, avg(inbound_close) AS inbound_close_mean,max(inbound_close) AS inbound_close_max,
 percentile_cont(0.5) WITHIN GROUP(ORDER BY inbound_close) AS inbound_close_median,
 percentile_cont(0.9) WITHIN GROUP(ORDER BY inbound_close) AS inbound_close_p90
 FROM samples GROUP BY CUBE(day,member) HAVING grouping(member)=1 OR member IS NOT NULL
)
SELECT to_jsonb(stats)||jsonb_build_object('name',u.name)
 FROM stats LEFT JOIN users u ON u.id=stats.member ORDER BY day NULLS FIRST,member NULLS FIRST`

type bigColumn struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

func (a *App) exportBigTable(w http.ResponseWriter, r *http.Request) {
	s, e := a.scope(r)
	if e != nil {
		respond(w, nil, e)
		return
	}
	var in struct {
		Columns []bigColumn `json:"columns"`
		Member  bool        `json:"member"`
	}
	if e = decode(r, &in); e != nil || len(in.Columns) == 0 || len(in.Columns) > 80 {
		respond(w, nil, problem(400, "Invalid columns"))
		return
	}
	for _, col := range in.Columns {
		if !chatText(col.Title, 120) || !chatText(col.Key, 80) {
			respond(w, nil, problem(400, "Invalid columns"))
			return
		}
	}
	out, e := a.bigTable(r, s)
	if e != nil {
		respond(w, nil, e)
		return
	}
	data := out.(result)
	rows := data["rows"].([]result)
	if !in.Member {
		rows = bigDailyRows(data["dates"].([]string), rows)
	}
	buf, e := bigWorkbook(in.Columns, rows, in.Member)
	if e != nil {
		respond(w, nil, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", "attachment; filename=daily.xlsx")
	_, _ = w.Write(buf)
}

func bigDailyRows(dates []string, rows []result) []result {
	byDay := map[string]result{}
	for _, r := range rows {
		if r["day"] != nil && r["member"] == nil {
			byDay[r["day"].(string)] = r
		}
	}
	out := []result{}
	for _, d := range dates {
		if byDay[d] != nil {
			out = append(out, byDay[d])
			continue
		}
		empty := result{"day": d}
		for k := range rows[0] {
			if strings.HasSuffix(k, "_n") || strings.Contains(" sessions contacts assigned received closed incoming outgoing automated transfer_in transfer_out missed_transfers timely_count quick_count ", " "+k+" ") {
				empty[k] = 0
			}
		}
		out = append(out, empty)
	}
	return out
}

func bigWorkbook(columns []bigColumn, rows []result, member bool) ([]byte, error) {
	var buffer bytes.Buffer
	book := zip.NewWriter(&buffer)
	files := map[string]string{
		"[Content_Types].xml":        `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`,
		"_rels/.rels":                `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Daily" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
	}
	for path, content := range files {
		f, e := book.Create(path)
		if e != nil {
			return nil, e
		}
		if _, e = f.Write([]byte(content)); e != nil {
			return nil, e
		}
	}
	f, e := book.Create("xl/worksheets/sheet1.xml")
	if e != nil {
		return nil, e
	}
	fmt.Fprint(f, `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	cell := func(value any) {
		switch x := value.(type) {
		case nil:
			fmt.Fprint(f, "<c/>")
		case string:
			fmt.Fprint(f, `<c t="inlineStr"><is><t>`)
			_ = xml.EscapeText(f, []byte(x))
			fmt.Fprint(f, "</t></is></c>")
		default:
			fmt.Fprintf(f, "<c><v>%v</v></c>", x)
		}
	}
	fmt.Fprint(f, "<row>")
	for _, col := range columns {
		cell(col.Title)
	}
	fmt.Fprint(f, "</row>")
	for _, row := range rows {
		if row["day"] == nil || (row["member"] != nil) != member {
			continue
		}
		fmt.Fprint(f, "<row>")
		for _, col := range columns {
			cell(row[col.Key])
		}
		fmt.Fprint(f, "</row>")
	}
	fmt.Fprint(f, "</sheetData></worksheet>")
	if e = book.Close(); e != nil {
		return nil, e
	}
	return buffer.Bytes(), nil
}
