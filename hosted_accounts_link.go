package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type hostedAttempt struct {
	HostedLinkRequest
	provider, hash, account, status string
	version                         int
}

func (h hostedAccounts) begin(r *http.Request, s Scope) (any, error) {
	var in struct {
		Channel string `json:"channel"`
		Account string `json:"account_id"`
		Version int    `json:"version"`
	}
	if decode(r, &in) != nil || (in.Channel != "whatsapp" && in.Channel != "line") || (in.Account == "") != (in.Version == 0) || in.Version < 0 || !chatText(in.Account, 128) {
		return nil, problem(400, "Invalid authorization request")
	}
	p := h.providers[in.Channel]
	if p == nil {
		return nil, problem(503, "Authorization provider unavailable")
	}
	q := HostedLinkRequest{ID: newID(), ProjectID: s.Project, UserID: s.User, Channel: in.Channel}
	state := newID() + newID()
	err := h.write(r.Context(), s, func(tx *sql.Tx) error {
		if in.Account != "" {
			a, err := lockManagedAccount(tx, s, in.Account, in.Version)
			if err != nil {
				return err
			}
			if err = a.canRelink(in.Channel, p.Provider()); err != nil {
				return err
			}
			q.ExternalID = a.ExternalID
		}
		if _, err := tx.Exec(`UPDATE hosted_authorizations SET status='expired' WHERE project_id=$1 AND user_id=$2 AND channel=$3
 AND status IN ('waiting','unknown','cancelling') AND expires_at<=clock_timestamp()`, s.Project, s.User, in.Channel); err != nil {
			return err
		}
		err := tx.QueryRow(`INSERT INTO hosted_authorizations(project_id,id,user_id,channel,provider,state_hash,account_id,account_version)
 VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),NULLIF($8,0)) ON CONFLICT DO NOTHING RETURNING expires_at`, s.Project, q.ID, s.User, q.Channel, p.Provider(), sum(state), in.Account, in.Version).Scan(&q.ExpiresAt)
		if err == sql.ErrNoRows {
			return problem(409, "Authorization already pending")
		}
		if err != nil {
			return err
		}
		return record(tx, s, "hosted.begin", q.ID+" "+q.Channel)
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	raw, err := p.Begin(ctx, q, state)
	u, parseErr := url.Parse(raw)
	if err != nil || parseErr != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "\\") {
		_, err = h.db.ExecContext(r.Context(), `UPDATE hosted_authorizations SET status='unknown' WHERE project_id=$1 AND id=$2 AND status='waiting'`, s.Project, q.ID)
		return result{"id": q.ID, "status": "unknown"}, err
	}
	return result{"id": q.ID, "status": "waiting", "url": raw, "expires_at": q.ExpiresAt}, nil
}

func (a managedAccount) canRelink(channel, provider string) error {
	if a.busy {
		return problem(409, "Stop hosting first")
	}
	if a.Channel != channel || a.provider != provider || a.status == "unknown" || a.status == "disconnecting" || a.disconnect != "" {
		return problem(409, "Check account status first")
	}
	return nil
}

func pendingHosted(tx *sql.Tx, s Scope, id string) (hostedAttempt, error) {
	var q hostedAttempt
	q.ID, q.ProjectID, q.UserID = id, s.Project, s.User
	err := tx.QueryRow(`SELECT g.channel,g.provider,g.status,g.state_hash,g.expires_at,
 coalesce(g.account_id,''),coalesce(g.account_version,0),coalesce(a.external_id,'')
 FROM hosted_authorizations g LEFT JOIN channel_accounts a ON (a.project_id,a.id)=(g.project_id,g.account_id)
 WHERE g.project_id=$1 AND g.user_id=$2 AND g.id=$3 AND g.status IN ('waiting','unknown','cancelling')
 AND g.expires_at>clock_timestamp() FOR UPDATE OF g`, s.Project, s.User, id).Scan(
		&q.Channel, &q.provider, &q.status, &q.hash, &q.ExpiresAt, &q.account, &q.version, &q.ExternalID)
	if err == sql.ErrNoRows {
		return q, problem(409, "Authorization unavailable")
	}
	return q, err
}

func (h hostedAccounts) cancel(r *http.Request, s Scope) (any, error) {
	return h.authorization(r, s, true)
}

func (h hostedAccounts) resolve(r *http.Request, s Scope) (any, error) {
	return h.authorization(r, s, false)
}

func (h hostedAccounts) authorization(r *http.Request, s Scope, cancelling bool) (any, error) {
	if decode(r, &struct{}{}) != nil || !chatText(r.PathValue("handshake"), 128) {
		return nil, problem(400, "Invalid authorization request")
	}
	var q hostedAttempt
	err := h.write(r.Context(), s, func(tx *sql.Tx) error {
		var err error
		q, err = pendingHosted(tx, s, r.PathValue("handshake"))
		if err != nil {
			return err
		}
		if !cancelling {
			return nil
		}
		if q.status == "cancelling" {
			return problem(409, "Cancellation pending")
		}
		if _, err = tx.Exec(`UPDATE hosted_authorizations SET status='cancelling' WHERE project_id=$1 AND id=$2`, s.Project, q.ID); err != nil {
			return err
		}
		q.status = "cancelling"
		return record(tx, s, "hosted.cancel", q.ID+" cancelling")
	})
	if err != nil {
		return nil, err
	}
	p := h.providers[q.Channel]
	if p == nil || p.Provider() != q.provider {
		return nil, problem(503, "Authorization provider unavailable")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	status := "unknown"
	var grant HostedGrant
	if cancelling {
		if err = p.Cancel(ctx, q.HostedLinkRequest); err == nil {
			status = "cancelled"
		}
	} else {
		grant, err = p.Authorization(ctx, q.HostedLinkRequest)
		if err == nil {
			status = q.verify(grant)
		}
	}
	var id string
	err = h.write(r.Context(), s, func(tx *sql.Tx) error {
		live, err := pendingHosted(tx, s, q.ID)
		if err != nil {
			return err
		}
		action := "hosted.link"
		if live.status == "cancelling" {
			action = "hosted.cancel"
			if status != "cancelled" && status != "denied" {
				status = "cancelling"
			}
		}
		if status == "linked" {
			id, err = q.attach(tx, s, grant)
			if err != nil {
				return err
			}
			if id == "" {
				status = "denied"
			}
		}
		res, err := tx.Exec(`UPDATE hosted_authorizations SET status=$3,account_id=coalesce(NULLIF($4,''),account_id)
 WHERE project_id=$1 AND id=$2 AND expires_at>clock_timestamp()`, s.Project, q.ID, status, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return problem(409, "Authorization unavailable")
		}
		if status == "linked" {
			return hostedRecord(r.Context(), tx, s, action, id, "active", true)
		}
		return record(tx, s, action, q.ID+" "+status)
	})
	return result{"status": status, "account_id": id}, err
}

func (q hostedAttempt) verify(g HostedGrant) string {
	if !g.Verified || g.Provider != q.provider || g.RequestID != q.ID || g.ProjectID != q.ProjectID || g.Channel != q.Channel || sum(g.State) != q.hash {
		return "unknown"
	}
	switch g.Status {
	case "waiting", "cancelled", "denied":
		return g.Status
	case "active":
		if q.ExternalID != "" && g.ExternalID != q.ExternalID {
			return "denied"
		}
		for _, v := range []string{g.ExternalID, g.Name, g.SecretRef} {
			if strings.TrimSpace(v) == "" || !chatText(v, 256) || strings.ContainsAny(v, "\n\r") {
				return "unknown"
			}
		}
		if g.ExpiresAt != nil && !g.ExpiresAt.After(time.Now()) {
			return "denied"
		}
		return "linked"
	}
	return "unknown"
}

// Never redirect a new handshake to an existing row, even in this project.
// Reauthorization must explicitly name the original account and revision.
func (q hostedAttempt) attach(tx *sql.Tx, s Scope, g HostedGrant) (string, error) {
	id := q.account
	if id == "" {
		id = newID()
		res, err := tx.Exec(`INSERT INTO channel_accounts(project_id,id,channel,provider,external_id,name,secret_ref,status,expires_at)
 SELECT $1,$2,$3,$4,$5,$6,$7,'active',$8::timestamptz WHERE $8::timestamptz IS NULL OR $8>clock_timestamp()
 ON CONFLICT DO NOTHING`, s.Project, id, g.Channel, g.Provider, g.ExternalID, g.Name, g.SecretRef, g.ExpiresAt)
		if err != nil {
			return "", err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return "", nil
		}
		return id, nil
	}
	a, err := lockManagedAccount(tx, s, id, q.version)
	if err != nil {
		return "", err
	}
	if err = a.canRelink(g.Channel, g.Provider); err != nil {
		return "", err
	}
	if a.ExternalID != g.ExternalID {
		return "", nil
	}
	res, err := tx.Exec(`UPDATE channel_accounts SET status='active',secret_ref=$3,name=$4,expires_at=$5,version=version+1,updated_at=clock_timestamp()
 WHERE project_id=$1 AND id=$2 AND ($5::timestamptz IS NULL OR $5>clock_timestamp())`, s.Project, id, g.SecretRef, g.Name, g.ExpiresAt)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", nil
	}
	return id, nil
}
