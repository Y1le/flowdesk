package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"
)

// Only a hosting adapter can authenticate a quote or receipt. Chat access
// never implements this contract. Apply must enforce the cutoff and limit.
type hostingAdapter interface {
	Authorization() string
	Quote(context.Context, HostedAccount) (hostingQuote, error)
	Apply(context.Context, hostingCommand) (hostingReceipt, error)
	Lookup(context.Context, hostingCommand) (hostingReceipt, error)
}
type hostingMeter struct {
	Unit      string `json:"unit_name"`
	MaxUnits  int64  `json:"max_units"`
	UnitPrice int64  `json:"unit_price"`
}

func (m hostingMeter) valid(limit int64) bool {
	return m.Unit == "quota" && m.UnitPrice == 1 && m.MaxUnits > 0 && m.MaxUnits <= maxCreditValue && limit == m.MaxUnits
}

type hostingQuote struct {
	hostingMeter
	Ref        string    `json:"-"`
	Rate       string    `json:"rate_version"`
	Limit      int64     `json:"limit"`
	ValidUntil time.Time `json:"valid_until"`
	Expires    time.Time `json:"expires_at"`
}
type hostingCommand struct {
	Account                             HostedAccount
	TaskID, RequestID, Provider, Action string
	Quote                               hostingQuote
}
type hostingReceipt struct {
	Verified                                                 bool
	Project, ExternalID, TaskID, RequestID, Provider, Action string
	ID, Status                                               string
	Actual, ActualUnits                                      *int64
}
type hostingService struct {
	*App
	adapters map[string]hostingAdapter
}

func (svc *hostingService) adapter(provider string) hostingAdapter {
	p := svc.adapters[provider]
	if p != nil {
		switch p.Authorization() {
		case "authorized_third_party", "customer_owned":
			return p
		}
	}
	return nil
}

func (a *App) hostingRoutes(m *http.ServeMux) {
	(&hostingService{App: a, adapters: a.adapters.hosting}).registerHosting(m)
}
func (svc *hostingService) registerHosting(m *http.ServeMux) {
	const base = "/api/projects/{project}/hosting"
	svc.project(m, "GET "+base, svc.hostingList)
	svc.project(m, "GET "+base+"/{id}/events", svc.hostingEvents)
	svc.project(m, "POST "+base+"/quote", svc.hostingCheck)
	svc.project(m, "POST "+base+"/{id}/{action}", svc.hostingSubmit)
}

func (svc *hostingService) hostingList(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	var balance int64
	if err := svc.db.QueryRowContext(ctx, "SELECT COALESCE((SELECT balance FROM credit_accounts WHERE project_id=$1),0)", s.Project).Scan(&balance); err != nil {
		return nil, err
	}
	rows, err := svc.db.QueryContext(ctx, `SELECT a.id,a.channel,a.name,a.provider,a.status,a.expires_at,
 a.status='active' AND a.secret_ref<>'' AND (a.expires_at IS NULL OR a.expires_at>now()),coalesce(to_jsonb(t),'null'::jsonb)
 FROM channel_accounts a LEFT JOIN LATERAL (
 SELECT id,status,action,created_at,updated_at,expires_at,finished_at,reserved,charged,rate_version,unit_name,max_units,unit_price,actual_units
 FROM hosting_tasks WHERE project_id=a.project_id AND account_id=a.id
 ORDER BY (finished_at IS NULL) DESC,created_at DESC LIMIT 1
 ) t ON true WHERE a.project_id=$1 AND a.channel IN ('whatsapp','line') ORDER BY a.channel,a.name,a.id`, s.Project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []result{}
	for rows.Next() {
		var id, channel, name, provider, status string
		var expires *time.Time
		var eligible bool
		var task json.RawMessage
		if err = rows.Scan(&id, &channel, &name, &provider, &status, &expires, &eligible, &task); err != nil {
			return nil, err
		}
		items = append(items, result{"id": id, "channel": channel, "name": name, "provider": provider, "status": status, "expires_at": expires, "eligible": eligible, "available": svc.adapter(provider) != nil, "task": task})
	}
	return result{"items": items, "balance": balance}, rows.Err()
}

func (svc *hostingService) hostingEvents(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	rows, err := svc.db.QueryContext(r.Context(), `SELECT e.action,e.status,e.created_at,e.charged,e.receipt,u.name
 FROM hosting_events e JOIN users u ON u.id=e.user_id
 WHERE e.project_id=$1 AND e.task_id=$2 ORDER BY e.id DESC LIMIT 100`, s.Project, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []result{}
	for rows.Next() {
		var action, status, receipt, user string
		var at time.Time
		var charged *int64
		if err = rows.Scan(&action, &status, &at, &charged, &receipt, &user); err != nil {
			return nil, err
		}
		items = append(items, result{"action": action, "status": status, "created_at": at, "charged": charged, "receipt": receipt, "user": user})
	}
	return result{"items": items}, rows.Err()
}

type hostingAccount struct {
	HostedAccount
	provider string
	version  int
	active   bool
	expires  *time.Time
}
type hostingReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readHostingAccount(ctx context.Context, db hostingReader, project, id string) (hostingAccount, error) {
	a := hostingAccount{HostedAccount: HostedAccount{ProjectID: project}}
	err := db.QueryRowContext(ctx, `SELECT channel,provider,external_id,secret_ref,version,status='active' AND secret_ref<>'' AND
 (expires_at IS NULL OR expires_at>clock_timestamp()),expires_at FROM channel_accounts
 WHERE project_id=$1 AND id=$2 AND channel IN ('whatsapp','line') FOR SHARE`, project, id).Scan(&a.Channel, &a.provider, &a.ExternalID, &a.SecretRef, &a.version, &a.active, &a.expires)
	if err == sql.ErrNoRows {
		return a, problem(404, "Hosting account not found")
	}
	return a, err
}
func (a hostingAccount) permits(end time.Time) bool {
	return a.active && time.Now().Before(end) && (a.expires == nil || !end.After(*a.expires))
}
func (svc *hostingService) hostingCheck(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var body struct {
		Account string `json:"account_id"`
	}
	if decode(r, &body) != nil || !creditKey(body.Account) {
		return nil, problem(400, "Invalid account")
	}
	ctx := r.Context()
	a, err := readHostingAccount(ctx, svc.db, s.Project, body.Account)
	if err != nil {
		return nil, err
	}
	if !a.active {
		return nil, problem(409, "Account authorization unavailable")
	}
	adapter := svc.adapter(a.provider)
	if adapter == nil {
		return nil, problem(503, "Hosting unavailable")
	}
	var busy bool
	if err = svc.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM hosting_tasks WHERE project_id=$1 AND account_id=$2 AND finished_at IS NULL)`, s.Project, body.Account).Scan(&busy); err != nil {
		return nil, err
	}
	if busy {
		return nil, problem(409, "Hosting task in progress")
	}
	call, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	q, err := adapter.Quote(call, a.HostedAccount)
	if err != nil {
		return nil, problem(502, "Hosting eligibility not confirmed")
	}
	q.ValidUntil = q.ValidUntil.UTC().Truncate(time.Microsecond)
	q.Expires = q.Expires.UTC().Truncate(time.Microsecond)
	if !creditKey(q.Ref) || !creditKey(q.Rate) || !q.valid(q.Limit) || !time.Now().Before(q.ValidUntil) || !a.permits(q.Expires) {
		return nil, problem(409, "Hosting quote unavailable")
	}
	id := newID()
	err = svc.withCreditLock(ctx, s.Project, func(c *creditTx) error {
		if err := c.member(ctx, s.User, true); err != nil {
			return err
		}
		current, err := readHostingAccount(ctx, c, s.Project, body.Account)
		if err != nil {
			return err
		}
		if current.version != a.version || current.provider != a.provider || !current.permits(q.Expires) {
			return problem(409, "Account authorization unavailable")
		}
		_, err = c.ExecContext(ctx, `INSERT INTO hosting_quotes(project_id,id,account_id,account_version,user_id,provider,quote_ref,rate_version,reserved,valid_until,expires_at,unit_name,max_units,unit_price)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, s.Project, id, body.Account, a.version, s.User, a.provider, q.Ref, q.Rate, q.Limit, q.ValidUntil, q.Expires, q.Unit, q.MaxUnits, q.UnitPrice)
		return err
	})
	return result{"id": id, "quote": q}, err
}
