package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"
)

func (a *App) efficiencyRoutes(m *http.ServeMux) {
	const path = "/api/projects/{project}/reports/ai-efficiency"
	a.project(m, "GET "+path, a.efficiency)
	a.project(m, "PUT "+path+"/parameters", a.efficiency)
}

type efficiencyParameters struct {
	Hourly  *int `json:"hourly_cents"`
	Seconds *int `json:"classification_seconds"`
	Day     *int `json:"day_minutes"`
	Version *int `json:"version"`
}

func (p efficiencyParameters) estimate(row result) {
	row["saved_hours"], row["saved_days"], row["saved_usd"] = nil, nil, nil
	if p.Seconds == nil {
		return
	}
	applied := row["applied"].(float64)
	seconds := applied * float64(*p.Seconds)
	row["saved_hours"] = seconds / 3600
	row["saved_days"] = seconds / (60 * float64(*p.Day))
	row["saved_usd"] = seconds * float64(*p.Hourly) / 360000
}

// A person-day belongs to a cohort only when a member handled a session
// in that cohort. Unassigned AI work is still included in the session count.
func efficiencyComparison(row result) {
	for _, group := range []string{"ai_", "manual_"} {
		row[group+"per_agent_day"] = nil
		if days := row[group+"agent_days"].(float64); days > 0 {
			row[group+"per_agent_day"] = row[group+"assigned"].(float64) / days
		}
	}
	change := func(metric string, direction float64) any {
		ai, ok := row["ai_"+metric].(float64)
		base, _ := row["manual_"+metric].(float64)
		if !ok || base == 0 {
			return nil
		}
		return direction * (ai - base) / base
	}
	row["capacity_lift"] = change("per_agent_day", 1)
	row["response_reduction"] = change("avg_first", -1)
	row["duration_reduction"] = change("avg_duration", -1)
}

func (a *App) efficiency(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	write := r.Method == "PUT"
	var in efficiencyParameters
	if write {
		if e := decode(r, &in); e != nil || in.Hourly == nil || in.Seconds == nil || in.Day == nil || in.Version == nil || *in.Hourly < 0 || *in.Hourly > 100000000 || *in.Seconds < 0 || *in.Seconds > 86400 || *in.Day < 1 || *in.Day > 1440 {
			return nil, problem(400, "Invalid efficiency parameters")
		}
	}
	ctx := r.Context()
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	st, e := lockRoster(tx, s, write)
	if e != nil {
		return nil, e
	}
	hourly, minutes, version := 6000, 480, 0
	var seconds *int
	e = tx.QueryRowContext(ctx, "SELECT hourly_cents,classification_seconds,day_minutes,version FROM efficiency_parameters WHERE project_id=$1", s.Project).Scan(&hourly, &seconds, &minutes, &version)
	if e != nil && e != sql.ErrNoRows {
		return nil, e
	}
	if write {
		if *in.Version != version {
			return nil, problem(409, "Efficiency parameters changed")
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO efficiency_parameters(project_id,hourly_cents,classification_seconds,day_minutes,updated_by)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(project_id) DO UPDATE SET
 hourly_cents=excluded.hourly_cents,classification_seconds=excluded.classification_seconds,day_minutes=excluded.day_minutes,
 updated_by=excluded.updated_by,updated_at=clock_timestamp(),version=efficiency_parameters.version+1`,
			s.Project, *in.Hourly, *in.Seconds, *in.Day, s.User)
		if e != nil {
			return nil, e
		}
		if e = record(tx, s, "efficiency.parameters", fmt.Sprintf("version=%d hourly_cents=%d classification_seconds=%d day_minutes=%d", version+1, *in.Hourly, *in.Seconds, *in.Day)); e != nil {
			return nil, e
		}
		return result{"version": version + 1}, tx.Commit()
	}
	params := efficiencyParameters{Hourly: &hourly, Seconds: seconds, Day: &minutes, Version: &version}
	loc, e := time.LoadLocation(st.Zone)
	if e != nil {
		return nil, e
	}
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	if !q.Has("from") && !q.Has("to") {
		to = time.Now().In(loc).Format(time.DateOnly)
		d, _ := time.Parse(time.DateOnly, to)
		from = d.AddDate(0, 0, -6).Format(time.DateOnly)
	}
	start, e1 := time.Parse(time.DateOnly, from)
	end, e2 := time.Parse(time.DateOnly, to)
	if e1 != nil || e2 != nil || start.Year() < 1 || end.Before(start) || end.After(start.AddDate(0, 0, 365)) {
		return nil, problem(400, "Invalid report dates")
	}
	member, channel := q.Get("member"), q.Get("channel")
	if !chatText(member, 128) || !slices.Contains([]string{"", "widget", "unknown", "whatsapp", "line", "whatsapp_api"}, channel) {
		return nil, problem(400, "Invalid report filter")
	}
	dates := []string{}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		dates = append(dates, d.Format(time.DateOnly))
	}
	rows, e := tx.QueryContext(ctx, efficiencySQL, s.Project, from, to, st.Zone, member, channel)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	members, channels, channelEvents := []result{}, []result{}, []result{}
	daily := map[string]result{}
	var total result
	var asOf time.Time
	for rows.Next() {
		var raw []byte
		var x result
		if e = rows.Scan(&raw, &asOf); e != nil {
			return nil, e
		}
		if e = json.Unmarshal(raw, &x); e != nil {
			return nil, e
		}
		if x["dimension"] == "channel_events" {
			channelEvents = append(channelEvents, x)
			continue
		}
		params.estimate(x)
		efficiencyComparison(x)
		switch x["dimension"] {
		case "member":
			members = append(members, x)
		case "channel":
			channels = append(channels, x)
		case "day":
			daily[x["day"].(string)] = x
		default:
			total = x
		}
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	unavailable := result{"ai_resolution_rate": nil, "ai_quality": nil}
	return result{"zone": st.Zone, "from": from, "to": to, "dates": dates, "as_of": asOf, "parameters": params, "total": total,
		"member": member, "channel": channel, "channel_events": channelEvents,
		"members": members, "channels": channels, "daily": daily, "unavailable": unavailable}, tx.Commit()
}

const efficiencySQL = `
WITH bounds AS (
 SELECT $2::date::timestamp AT TIME ZONE $4 AS lower_at,($3::date+1)::timestamp AT TIME ZONE $4 AS upper_at
), sessions AS (
 SELECT s.id,s.conversation_id,s.started_at,s.closed_at,s.assignee_id,
 CASE WHEN d.visitor_id IS NULL THEN 'unknown' ELSE 'widget' END AS channel
 FROM chat_sessions s JOIN chat_conversations c ON c.project_id=s.project_id AND c.id=s.conversation_id
 JOIN chat_contacts d ON d.project_id=c.project_id AND d.id=c.contact_id CROSS JOIN bounds b
 WHERE s.project_id=$1 AND s.started_at>=b.lower_at AND s.started_at<b.upper_at
), evidence AS (
 SELECT j.session_id,j.status AS kind,j.updated_at AS event_at,m.created_at AS reply_at,NULL::text AS operator_id
 FROM bot_jobs j JOIN sessions s ON s.id=j.session_id AND s.conversation_id=j.conversation_id
 LEFT JOIN chat_messages m ON j.status='sent' AND m.project_id=j.project_id AND m.id=j.output_id
  AND m.session_id=s.id AND m.kind='outgoing' AND m.user_id IS NULL
 WHERE j.project_id=$1 AND (j.status='candidate' OR m.id IS NOT NULL)
  AND coalesce(m.created_at,j.updated_at)>=s.started_at
  AND (s.closed_at IS NULL OR coalesce(m.created_at,j.updated_at)<=s.closed_at)
 UNION ALL
 SELECT t.session_id,t.tool,t.created_at,NULL,t.user_id
 FROM ai_tool_runs t JOIN sessions s ON s.id=t.session_id AND s.conversation_id=t.conversation_id
 WHERE t.project_id=$1 AND t.status='success' AND t.tool IN ('candidates','translate','rewrite','correct')
  AND t.created_at>=s.started_at AND (s.closed_at IS NULL OR t.created_at<=s.closed_at)
), assisted AS (
 SELECT session_id,min(reply_at) AS sent_at,
 (array_agg(operator_id ORDER BY event_at,operator_id) FILTER(WHERE operator_id IS NOT NULL))[1] AS tool_user,
 bool_or(kind IN ('candidate','candidates')) AS candidate,bool_or(kind='translate') AS translated,
 bool_or(kind IN ('rewrite','correct')) AS polished
 FROM evidence GROUP BY session_id
), samples AS (
 SELECT s.conversation_id,s.assignee_id AS member,(j.updated_at AT TIME ZONE $4)::date AS day,
 CASE WHEN d.visitor_id IS NULL THEN 'unknown' ELSE 'widget' END AS channel,
 j.status,j.credits,NULL::float8 AS first_seconds,NULL::float8 AS response_seconds,NULL::float8 AS duration,
 false AS candidate,false AS translated,false AS polished,false AS auto_replied
 FROM stage_ai_jobs j JOIN chat_sessions s ON s.project_id=j.project_id AND s.id=j.session_id
 JOIN chat_conversations c ON c.project_id=s.project_id AND c.id=s.conversation_id AND c.contact_id=j.contact_id
 JOIN chat_contacts d ON d.project_id=c.project_id AND d.id=c.contact_id CROSS JOIN bounds b
 WHERE j.project_id=$1 AND j.updated_at>=b.lower_at AND j.updated_at<b.upper_at
 AND j.status IN ('applied','unchanged','superseded','running','unknown')
 UNION ALL
 SELECT s.conversation_id,coalesce(h.user_id,s.assignee_id,a.tool_user),(s.started_at AT TIME ZONE $4)::date,s.channel,
 CASE WHEN a.session_id IS NULL THEN 'manual' ELSE 'ai' END,0,extract(epoch FROM h.created_at-s.started_at)::float8,
 extract(epoch FROM least(h.created_at,a.sent_at)-s.started_at)::float8,
 CASE WHEN s.closed_at>=s.started_at THEN extract(epoch FROM s.closed_at-s.started_at)::float8 END,
 a.candidate,a.translated,a.polished,a.sent_at IS NOT NULL
 FROM sessions s LEFT JOIN assisted a ON a.session_id=s.id
 LEFT JOIN LATERAL (
  SELECT m.user_id,m.created_at FROM chat_messages m
  WHERE m.project_id=$1 AND m.session_id=s.id AND m.kind='outgoing' AND m.user_id IS NOT NULL
   AND m.created_at>=s.started_at AND (s.closed_at IS NULL OR m.created_at<=s.closed_at)
   AND NOT EXISTS(SELECT 1 FROM automation_runs r WHERE r.project_id=m.project_id AND r.output_id=m.id)
  ORDER BY m.seq LIMIT 1
 ) h ON true
 WHERE h.user_id IS NOT NULL OR a.session_id IS NOT NULL
), stats AS (
 SELECT CASE WHEN grouping(member)=0 THEN 'member' WHEN grouping(channel)=0 THEN 'channel'
 WHEN grouping(day)=0 THEN 'day' ELSE 'total' END AS dimension,member,channel,day,
 count(*) FILTER(WHERE status='applied') AS applied,
 count(*) FILTER(WHERE status='unchanged') AS unchanged,
 count(*) FILTER(WHERE status='superseded') AS superseded,
 count(*) FILTER(WHERE status IN ('applied','unchanged')) AS classifications,
 count(DISTINCT conversation_id) FILTER(WHERE status IN ('applied','unchanged')) AS classified_conversations,
 coalesce(sum(credits) FILTER(WHERE status IN ('applied','unchanged','superseded')),0) AS settled,
 coalesce(sum(credits) FILTER(WHERE status IN ('running','unknown')),0) AS held,
 count(*) FILTER(WHERE status='unknown') AS uncertain,
 count(first_seconds) AS human_sessions,
 count(DISTINCT conversation_id) FILTER(WHERE first_seconds IS NOT NULL) AS human_conversations,
 avg(first_seconds) AS avg_first,
 count(*) FILTER(WHERE candidate) AS candidate_sessions,
 count(*) FILTER(WHERE translated) AS translated_sessions,
 count(*) FILTER(WHERE polished) AS polished_sessions,
 count(*) FILTER(WHERE auto_replied) AS auto_sessions,
 count(DISTINCT conversation_id) FILTER(WHERE status='ai') AS ai_service_conversations,
 count(*) FILTER(WHERE status='ai') AS ai_sessions,
 count(member) FILTER(WHERE status='ai') AS ai_assigned,
 count(DISTINCT (member,day)) FILTER(WHERE status='ai' AND member IS NOT NULL) AS ai_agent_days,
 count(response_seconds) FILTER(WHERE status='ai') AS ai_first_samples,
 avg(response_seconds) FILTER(WHERE status='ai') AS ai_avg_first,
 count(duration) FILTER(WHERE status='ai') AS ai_closed,
 avg(duration) FILTER(WHERE status='ai') AS ai_avg_duration,
 count(DISTINCT conversation_id) FILTER(WHERE status='manual') AS manual_conversations,
 count(*) FILTER(WHERE status='manual') AS manual_sessions,
 count(member) FILTER(WHERE status='manual') AS manual_assigned,
 count(DISTINCT (member,day)) FILTER(WHERE status='manual') AS manual_agent_days,
 count(response_seconds) FILTER(WHERE status='manual') AS manual_first_samples,
 avg(response_seconds) FILTER(WHERE status='manual') AS manual_avg_first,
 count(duration) FILTER(WHERE status='manual') AS manual_closed,
 avg(duration) FILTER(WHERE status='manual') AS manual_avg_duration
 FROM samples WHERE ($5='' OR member=$5) AND ($6='' OR channel=$6)
 GROUP BY GROUPING SETS((),(day),(member),(channel))
), channel_events AS (
 SELECT 'channel_events' AS dimension,a.channel,
 count(*) FILTER(WHERE j.status='candidate') AS candidate_jobs,count(m.id) AS auto_replies
 FROM channel_bot_jobs j JOIN channel_accounts a ON a.project_id=j.project_id AND a.id=j.account_id
 LEFT JOIN wa_messages m ON j.mode='auto' AND m.project_id=j.project_id AND m.account_id=j.account_id
  AND m.contact_id=j.contact_id AND m.id=j.output_id AND m.direction='out' AND m.actor IS NULL
  AND m.state IN ('accepted','delivered')
 CROSS JOIN bounds b
 WHERE j.project_id=$1 AND $5='' AND ($6='' OR a.channel=$6)
  AND j.updated_at>=b.lower_at AND j.updated_at<b.upper_at AND (j.status='candidate' OR m.id IS NOT NULL)
 GROUP BY a.channel
), records AS (
 SELECT to_jsonb(stats)||jsonb_build_object('name',u.name) AS data,dimension,applied,member,channel,day
 FROM stats LEFT JOIN users u ON u.id=stats.member
 UNION ALL
 SELECT to_jsonb(e),dimension,NULL,NULL,channel,NULL FROM channel_events e
)
SELECT data,statement_timestamp() FROM records
ORDER BY dimension,applied DESC,member,channel,day`
