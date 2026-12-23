package main

import (
	"context"
	"database/sql"
	"net/http"
	"time"
)

type hostingInput struct {
	hostingMeter
	Request string    `json:"request_id"`
	Confirm bool      `json:"confirm_hosting"`
	Limit   int64     `json:"limit"`
	Expires time.Time `json:"expires_at"`
}

type hostingTask struct {
	hostingCommand
	accountID, creator, status, previous, outcome string
	version, revision                             int
	charged, actualUnits                          *int64
}

func (t *hostingTask) response() result {
	return result{"id": t.TaskID, "status": t.status, "action": t.Action, "charged": t.charged, "actual_units": t.actualUnits, "reserved": t.Quote.Limit, "outcome": t.outcome}
}

func (t *hostingTask) read(ctx context.Context, c *creditTx) error {
	q := &t.Quote
	err := c.QueryRowContext(ctx, `SELECT q.account_id,q.account_version,q.user_id,q.provider,q.quote_ref,q.rate_version,q.reserved,q.valid_until,q.expires_at,coalesce(q.unit_name,''),coalesce(q.max_units,0),coalesce(q.unit_price,0),t.actual_units,
 coalesce(t.status,''),coalesce(t.action,''),coalesce(t.request_id,''),coalesce(t.previous_status,''),coalesce(t.revision,0),t.charged
 FROM hosting_quotes q LEFT JOIN hosting_tasks t ON t.project_id=q.project_id AND t.id=q.id
 WHERE q.project_id=$1 AND q.id=$2`, c.project, t.TaskID).Scan(&t.accountID, &t.version, &t.creator, &t.Provider, &q.Ref, &q.Rate, &q.Limit, &q.ValidUntil, &q.Expires, &q.Unit, &q.MaxUnits, &q.UnitPrice, &t.actualUnits, &t.status, &t.Action, &t.RequestID, &t.previous, &t.revision, &t.charged)
	if err == sql.ErrNoRows {
		return problem(404, "Hosting task not found")
	}
	return err
}

func (t *hostingTask) event(ctx context.Context, c *creditTx, s Scope, action, receipt string) error {
	status := t.status
	if t.outcome != "" {
		status = t.outcome
	}
	_, err := c.ExecContext(ctx, `INSERT INTO hosting_events(project_id,task_id,user_id,action,status,request_id,receipt,charged)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, s.Project, t.TaskID, s.User, action, status, t.RequestID, receipt, t.charged)
	if err != nil {
		return err
	}
	c.changed = true
	if t.status == "pending" || action == "reconcile" {
		_, err = c.ExecContext(ctx, `INSERT INTO audit(project_id,actor_id,action,detail) VALUES($1,$2,$3,$4)`, s.Project, s.User, "hosting."+action, t.TaskID)
	}
	return err
}

func (t *hostingTask) reserve(ctx context.Context, c *creditTx, s Scope) error {
	q := t.Quote
	if !time.Now().Before(q.ValidUntil) {
		return problem(409, "Hosting quote expired")
	}
	var busy bool
	if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM hosting_tasks WHERE project_id=$1 AND account_id=$2 AND finished_at IS NULL)`, c.project, t.accountID).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return problem(409, "Hosting task in progress")
	}
	ref := "hosting:" + t.TaskID
	if _, err := c.ExecContext(ctx, `INSERT INTO credit_holds(project_id,ref,user_id,feature,rate_version,reserved)
 VALUES($1,$2,$3,'hosting',$4,$5)`, s.Project, ref, s.User, q.Rate, q.Limit); err != nil {
		return err
	}
	if err := c.record(ctx, "hold", "", ref, -q.Limit, q.Limit); err != nil {
		return err
	}
	t.revision = 1
	_, err := c.ExecContext(ctx, `INSERT INTO hosting_tasks(project_id,id,account_id,user_id,provider,rate_version,reserved,hold_ref,status,action,request_id,expires_at,unit_name,max_units,unit_price)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'pending','start',$9,$10,$11,$12,$13)`, s.Project, t.TaskID, t.accountID, s.User, t.Provider, q.Rate, q.Limit, ref, t.RequestID, q.Expires, q.Unit, q.MaxUnits, q.UnitPrice)
	return err
}

// A committed pending event owns dispatch. Replays and crash recovery can
// only read that operation. The HTTP client cannot supply a receipt.
func (svc *hostingService) hostingSubmit(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	action := r.PathValue("action")
	switch action {
	case "start", "pause", "resume", "stop", "reconcile":
	default:
		return nil, problem(404, "Unknown hosting action")
	}
	var in hostingInput
	lookup := action == "reconcile"
	if decode(r, &in) != nil || (!lookup && !creditKey(in.Request)) || (lookup && in.Request != "") ||
		(action != "start" && (in.Confirm || in.hostingMeter != (hostingMeter{}) || in.Limit != 0 || !in.Expires.IsZero())) {
		return nil, problem(400, "Invalid hosting command")
	}
	var t hostingTask
	t.TaskID = r.PathValue("id")
	var dispatch hostingAdapter
	err := svc.withCreditLock(ctx, s.Project, func(c *creditTx) error {
		if err := c.member(ctx, s.User, true); err != nil {
			return err
		}
		if err := t.read(ctx, c); err != nil {
			return err
		}
		if action == "start" && (s.User != t.creator || !in.Confirm || !t.Quote.valid(t.Quote.Limit) || in.hostingMeter != t.Quote.hostingMeter || in.Limit != t.Quote.Limit || !in.Expires.Equal(t.Quote.Expires)) {
			return problem(409, "Confirm hosting limit and expiry")
		}
		if !lookup {
			var matches bool
			err := c.QueryRowContext(ctx, `SELECT task_id=$3 AND user_id=$4 AND action=$5 FROM hosting_events
 WHERE project_id=$1 AND request_id=$2 AND status='pending'`, s.Project, in.Request, t.TaskID, s.User, action).Scan(&matches)
			if err == nil {
				if !matches {
					return problem(409, "Hosting request key in use")
				}
				return nil
			}
			if err != sql.ErrNoRows {
				return err
			}
		}
		if lookup && t.charged != nil {
			return nil
		}
		if (lookup && t.status == "") || (action == "start" && t.status != "") || (action == "pause" && t.status != "running") ||
			(action == "resume" && t.status != "paused") || (action == "stop" && t.status != "paused" && t.status != "running") {
			return problem(409, "Hosting status changed")
		}
		account, err := readHostingAccount(ctx, c, s.Project, t.accountID)
		if err != nil {
			return err
		}
		if account.provider != t.Provider {
			return problem(409, "Hosting provider changed")
		}
		if (action == "start" || action == "resume") && (!account.permits(t.Quote.Expires) || (action == "start" && account.version != t.version)) {
			return problem(409, "Account authorization unavailable")
		}
		t.Account = account.HostedAccount
		dispatch = svc.adapter(t.Provider)
		if dispatch == nil {
			return problem(503, "Hosting unavailable")
		}
		if lookup {
			return nil
		}
		t.RequestID, t.Action, t.previous, t.status = in.Request, action, t.status, "pending"
		if action == "start" {
			if err = t.reserve(ctx, c, s); err != nil {
				return err
			}
		} else {
			t.revision++
			if _, err = c.ExecContext(ctx, `UPDATE hosting_tasks SET previous_status=status,status='pending',action=$3,request_id=$4,
 revision=revision+1,updated_at=clock_timestamp() WHERE project_id=$1 AND id=$2`, s.Project, t.TaskID, action, in.Request); err != nil {
				return err
			}
		}
		return t.event(ctx, c, s, action, "")
	})
	if err != nil || dispatch == nil {
		return t.response(), err
	}
	call, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var receipt hostingReceipt
	if lookup {
		receipt, err = dispatch.Lookup(call, t.hostingCommand)
	} else {
		receipt, err = dispatch.Apply(call, t.hostingCommand)
	}
	if err != nil {
		receipt = hostingReceipt{}
	}
	finish, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	err = svc.withCreditLock(finish, s.Project, func(c *creditTx) error {
		original, key := t.revision, t.RequestID
		if e := t.read(finish, c); e != nil {
			return e
		}
		if t.charged != nil || key != t.RequestID || (original != t.revision && t.status != "unknown") {
			return nil
		}
		id := t.accept(receipt)
		t.outcome = receipt.Status
		if id == "" {
			t.outcome = "unknown"
		}
		if t.charged != nil {
			if e := c.settle(finish, "hosting:"+t.TaskID, *t.charged); e != nil {
				return e
			}
		}
		_, e := c.ExecContext(finish, `UPDATE hosting_tasks SET status=$3,charged=$4,actual_units=$5,revision=revision+1,
 updated_at=clock_timestamp(),finished_at=CASE WHEN $4::bigint IS NULL THEN NULL ELSE clock_timestamp() END
 WHERE project_id=$1 AND id=$2`, s.Project, t.TaskID, t.status, t.charged, t.actualUnits)
		if e != nil {
			return e
		}
		return t.event(finish, c, s, action, id)
	})
	return t.response(), err
}

func (t *hostingTask) accept(r hostingReceipt) string {
	if t.status == "pending" {
		t.status = "unknown"
	}
	if !r.Verified || !creditKey(r.ID) || r.TaskID != t.TaskID || r.RequestID != t.RequestID || r.Action != t.Action ||
		r.Provider != t.Provider || r.Project != t.Account.ProjectID || r.ExternalID != t.Account.ExternalID {
		return ""
	}
	switch r.Status {
	case "stopped":
		if !t.Quote.valid(t.Quote.Limit) || r.Actual == nil || r.ActualUnits == nil || *r.ActualUnits < 0 || *r.ActualUnits > t.Quote.MaxUnits || *r.ActualUnits != *r.Actual {
			return ""
		}
		t.status, t.charged, t.actualUnits = "stopped", r.Actual, r.ActualUnits
	case "rejected":
		if t.status != "unknown" || r.Actual == nil || *r.Actual != 0 || r.ActualUnits == nil || *r.ActualUnits != 0 {
			return ""
		}
		if t.Action == "start" {
			t.status, t.charged, t.actualUnits = "rejected", r.Actual, r.ActualUnits
		} else {
			t.status = t.previous
		}
	case "running", "paused":
		if r.Actual != nil || r.ActualUnits != nil {
			return ""
		}
		if t.status == "unknown" {
			expected := map[string]string{"start": "running", "pause": "paused", "resume": "running"}
			if expected[t.Action] != r.Status {
				return ""
			}
		} else if r.Status != t.status {
			return ""
		}
		t.status = r.Status
	default:
		return ""
	}
	return r.ID
}
