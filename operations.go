package main

import (
	"context"
	"net/http"
	"time"
)

func (a *App) operations(m *http.ServeMux) {
	a.public(m, "GET /api/health", func(r *http.Request) (any, error) {
		if a.db.PingContext(r.Context()) != nil || a.cache == nil || a.cache.Ping(r.Context()).Err() != nil {
			return nil, problem(503, "Storage unavailable")
		}
		return result{"status": "ok"}, nil
	})
	a.project(m, "GET /api/projects/{project}/reports", a.report)
	a.project(m, "GET /api/projects/{project}/audit", a.audit)
	a.project(m, "GET /api/projects/{project}/providers", a.providers)
}

func (a *App) report(r *http.Request, s Scope) (any, error) {
	ctx := r.Context()
	var name string
	if e := a.db.QueryRowContext(ctx, "SELECT timezone FROM projects WHERE id=$1", s.Project).Scan(&name); e != nil {
		return nil, e
	}
	loc, e := time.LoadLocation(name)
	if e != nil {
		return nil, e
	}
	days := r.URL.Query().Get("days")
	n := 7
	if days == "30" {
		n = 30
	} else if days == "1" {
		n = 1
	}
	now := time.Now().In(loc)
	to := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, loc)
	from := to.AddDate(0, 0, -n)
	var sessions, contacts, closed, answers int64
	var first, median *float64
	e = a.db.QueryRowContext(ctx, `SELECT count(*),count(distinct conversation_id),count(closed_at),count(first_reply_at),
 avg(extract(epoch FROM first_reply_at-started_at))::float8,
 percentile_cont(0.5) within group (order by extract(epoch FROM closed_at-started_at)::float8)
 FROM chat_sessions WHERE project_id=$1 AND started_at>=$2 AND started_at<$3`, s.Project, from, to).Scan(&sessions, &contacts, &closed, &answers, &first, &median)
	if e != nil {
		return nil, e
	}
	rows, e := a.db.QueryContext(ctx, `SELECT to_char(created_at AT TIME ZONE $2,'YYYY-MM-DD'),count(*) filter(where kind='incoming'),count(*) filter(where kind='outgoing') FROM chat_messages WHERE project_id=$1 AND created_at>=$3 AND created_at<$4 GROUP BY 1`, s.Project, name, from, to)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	trend := map[string][2]int{}
	var incoming, outgoing int
	for rows.Next() {
		var d string
		var i, o int
		if e = rows.Scan(&d, &i, &o); e != nil {
			return nil, e
		}
		trend[d] = [2]int{i, o}
		incoming += i
		outgoing += o
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	out := []result{}
	for d := from; d.Before(to); d = d.AddDate(0, 0, 1) {
		k := d.Format(time.DateOnly)
		out = append(out, result{"day": k, "incoming": trend[k][0], "outgoing": trend[k][1]})
	}
	return result{"from": from, "to": to, "timezone": name, "sessions": sessions, "contacts": contacts, "closed": closed, "answers": answers, "first": first, "median": median, "incoming": incoming, "outgoing": outgoing, "trend": out}, nil
}
func (a *App) audit(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	rows, e := a.db.QueryContext(r.Context(), `SELECT u.name,a.action,a.detail,a.created_at FROM audit a JOIN users u ON u.id=a.actor_id WHERE project_id=$1 ORDER BY a.id DESC LIMIT 100`, s.Project)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []result{}
	for rows.Next() {
		var name, action, detail string
		var at time.Time
		if e = rows.Scan(&name, &action, &detail, &at); e != nil {
			return nil, e
		}
		out = append(out, result{"name": name, "action": action, "detail": detail, "at": at})
	}
	return out, rows.Err()
}

// No default provider. Each authorized integration must implement a distinct
// account mapping and verification protocol before it can receive traffic.
type HostedProvider interface {
	Begin(context.Context, HostedAccount, string) (authorizationURL string, err error)
	Verify(context.Context, []byte, http.Header) (VerifiedEvent, error)
	Status(context.Context, HostedAccount) (string, error)
	Send(context.Context, HostedAccount, Outbound) (receipt string, err error)
	Lookup(context.Context, HostedAccount, string) (string, error)
	Disconnect(context.Context, HostedAccount) error
}
type HostedAccount struct{ ProjectID, Channel, ExternalID, SecretRef string }
type VerifiedEvent struct {
	ExternalID, EventID, Type, MessageID, SenderID, Body string
	At                                                   time.Time
}
type Outbound struct{ RequestID, Recipient, Body string }

func (a *App) providers(r *http.Request, s Scope) (any, error) {
	return result{"hosted": []string{}, "payment_configured": a.payments != nil}, nil
}
