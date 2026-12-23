package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"
)

// Each adapter represents one approved service, environment and channel.
// Authorization and State are verified, read-only lookups. Disconnect and
// Cancel return nil only for a confirmed revocation or cancellation.
type HostedAuthorizationProvider interface {
	Provider() string
	Channel() string
	Begin(context.Context, HostedLinkRequest, string) (string, error)
	Authorization(context.Context, HostedLinkRequest) (HostedGrant, error)
	Cancel(context.Context, HostedLinkRequest) error
	State(context.Context, HostedAccount, string) (HostedState, error)
	Disconnect(context.Context, HostedAccount, string) error
}

type HostedLinkRequest struct {
	ID, ProjectID, UserID, Channel, ExternalID string
	ExpiresAt                                  time.Time
}

type HostedState struct {
	Verified                                                    bool
	Provider, RequestID, ProjectID, Channel, ExternalID, Status string
	ExpiresAt                                                   *time.Time
}

type HostedGrant struct {
	HostedState
	State, Name, SecretRef string
}

type hostedAccounts struct {
	*App
	providers map[string]HostedAuthorizationProvider
}

func (a *App) hostedAccountRoutes(m *http.ServeMux, providers ...HostedAuthorizationProvider) {
	h := hostedAccounts{a, make(map[string]HostedAuthorizationProvider)}
	for _, p := range providers {
		if (p.Channel() != "whatsapp" && p.Channel() != "line") || p.Provider() == "" || h.providers[p.Channel()] != nil {
			panic("invalid hosted authorization configuration")
		}
		h.providers[p.Channel()] = p
	}
	const root = "/api/projects/{project}/hosted-accounts"
	for path, fn := range map[string]func(*http.Request, Scope) (any, error){
		"GET " + root:                            h.list,
		"POST " + root + "/begin":                h.begin,
		"POST " + root + "/{handshake}/link":     h.resolve,
		"POST " + root + "/{handshake}/query":    h.resolve,
		"POST " + root + "/{handshake}/cancel":   h.cancel,
		"POST " + root + "/{account}/disconnect": h.disconnect,
		"POST " + root + "/{account}/status":     h.status,
		"PUT " + root + "/{account}/members":     h.members,
	} {
		a.project(m, path, func(r *http.Request, s Scope) (any, error) {
			if s.Role != "owner" {
				return nil, problem(403, "Owner access required")
			}
			return fn(r, s)
		})
	}
}

func (h hostedAccounts) list(r *http.Request, s Scope) (any, error) {
	providers := map[string]string{}
	for channel, p := range h.providers {
		providers[channel] = p.Provider()
	}
	var accounts, members, pending json.RawMessage
	err := h.db.QueryRowContext(r.Context(), `SELECT
 COALESCE((SELECT json_agg(json_build_object(
 'id',a.id,'name',a.name,'channel',a.channel,'provider',a.provider,'version',a.version,
 'status',CASE WHEN a.status IN ('active','offline') AND a.expires_at<=now() THEN 'expired' ELSE a.status END,
 'expires_at',a.expires_at,'updated_at',a.updated_at,
 'eligible',a.status='active' AND a.secret_ref<>'' AND (a.expires_at IS NULL OR a.expires_at>now()) AND t.id IS NULL,
 'task',t.status,'members',ARRAY(SELECT user_id FROM channel_agents b WHERE b.project_id=a.project_id AND b.account_id=a.id ORDER BY user_id)
 ) ORDER BY a.updated_at DESC,a.id)
 FROM channel_accounts a LEFT JOIN hosting_tasks t ON (t.project_id,t.account_id)=(a.project_id,a.id) AND t.finished_at IS NULL
 WHERE a.project_id=$1 AND a.channel IN ('whatsapp','line')),'[]'),
 COALESCE((SELECT json_agg(json_build_object('id',m.user_id,'name',u.name,'email',u.email) ORDER BY u.name,u.email)
 FROM members m JOIN users u ON u.id=m.user_id WHERE m.project_id=$1 AND m.role='agent'),'[]'),
 COALESCE((SELECT json_agg(json_build_object('id',id,'account_id',account_id,'channel',channel,'provider',provider,'status',status,'expires_at',expires_at)
 ORDER BY created_at) FROM hosted_authorizations WHERE project_id=$1 AND user_id=$2 AND status IN ('waiting','unknown','cancelling') AND expires_at>now()),'[]')`, s.Project, s.User).Scan(&accounts, &members, &pending)
	return result{"providers": providers, "accounts": accounts, "members": members, "pending": pending}, err
}

// Keep network requests outside transactions. A second owner check and the
// committed revision protect each write after an external lookup.
func (h hostedAccounts) write(ctx context.Context, s Scope, fn func(*sql.Tx) error) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var owner string
	err = tx.QueryRow(`SELECT user_id FROM members WHERE project_id=$1 AND user_id=$2 AND role='owner' FOR SHARE`, s.Project, s.User).Scan(&owner)
	if err == sql.ErrNoRows {
		return problem(403, "Owner access required")
	}
	if err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		h.changed(s.Project)
	}
	return err
}

type managedAccount struct {
	HostedAccount
	provider, status, disconnect string
	version                      int
	busy                         bool
	expires                      *time.Time
}

func lockManagedAccount(tx *sql.Tx, s Scope, id string, version int) (managedAccount, error) {
	a := managedAccount{HostedAccount: HostedAccount{ProjectID: s.Project}}
	err := tx.QueryRow(`SELECT channel,provider,external_id,secret_ref,version,disconnect_ref,expires_at,
 CASE WHEN status IN ('active','offline') AND expires_at<=clock_timestamp() THEN 'expired' ELSE status END
 FROM channel_accounts WHERE project_id=$1 AND id=$2 AND channel IN ('whatsapp','line') FOR UPDATE`, s.Project, id).
		Scan(&a.Channel, &a.provider, &a.ExternalID, &a.SecretRef, &a.version, &a.disconnect, &a.expires, &a.status)
	if err == sql.ErrNoRows {
		return a, problem(404, "Account not found")
	}
	if err != nil {
		return a, err
	}
	if a.version != version {
		return a, problem(409, "Account changed")
	}
	// A task may have committed while we waited for its account share lock.
	err = tx.QueryRow(`SELECT EXISTS(SELECT FROM hosting_tasks WHERE project_id=$1 AND account_id=$2 AND finished_at IS NULL)`, s.Project, id).Scan(&a.busy)
	return a, err
}

func (h hostedAccounts) members(r *http.Request, s Scope) (any, error) {
	var in struct {
		Version int      `json:"version"`
		Members []string `json:"members"`
	}
	if decode(r, &in) != nil || in.Version < 1 || in.Members == nil {
		return nil, problem(400, "Invalid account members")
	}
	id := r.PathValue("account")
	if !chatText(id, 128) {
		return nil, problem(400, "Invalid account")
	}
	err := h.write(r.Context(), s, func(tx *sql.Tx) error {
		for _, uid := range in.Members {
			if uid == "" || !chatText(uid, 128) {
				return problem(400, "Invalid account members")
			}
		}
		var count int
		err := tx.QueryRow(`SELECT count(*) FROM (SELECT user_id FROM members WHERE project_id=$1 AND role='agent' AND user_id=ANY($2::text[]) ORDER BY user_id FOR SHARE) u`, s.Project, in.Members).Scan(&count)
		if err != nil {
			return err
		}
		if count != len(in.Members) {
			return problem(400, "Invalid account members")
		}
		a, err := lockManagedAccount(tx, s, id, in.Version)
		if err != nil {
			return err
		}
		if a.status != "active" && a.status != "offline" {
			// An owner can still remove access while a grant is suspended.
			if err = tx.QueryRow(`SELECT count(*) FROM channel_agents WHERE project_id=$1 AND account_id=$2 AND user_id=ANY($3::text[])`, s.Project, id, in.Members).Scan(&count); err != nil {
				return err
			}
			if count != len(in.Members) {
				return problem(409, "Authorization required")
			}
		}
		if _, err = tx.Exec(`DELETE FROM channel_agents WHERE project_id=$1 AND account_id=$2 AND NOT user_id=ANY($3::text[])`, s.Project, id, in.Members); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO channel_agents SELECT $1,$2,unnest($3::text[]) ON CONFLICT DO NOTHING`, s.Project, id, in.Members); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE channel_accounts SET version=version+1,updated_at=clock_timestamp() WHERE project_id=$1 AND id=$2`, s.Project, id); err != nil {
			return err
		}
		return record(tx, s, "hosted.members", id)
	})
	return result{"version": in.Version + 1}, err
}

func (h hostedAccounts) status(r *http.Request, s Scope) (any, error) {
	return h.check(r, s, false)
}

func (h hostedAccounts) disconnect(r *http.Request, s Scope) (any, error) {
	return h.check(r, s, true)
}

func (h hostedAccounts) check(r *http.Request, s Scope, revoke bool) (any, error) {
	var in struct {
		Version int `json:"version"`
	}
	if decode(r, &in) != nil || in.Version < 1 {
		return nil, problem(400, "Invalid account version")
	}
	id := r.PathValue("account")
	if !chatText(id, 128) {
		return nil, problem(400, "Invalid account")
	}

	var a managedAccount
	var p HostedAuthorizationProvider
	err := h.write(r.Context(), s, func(tx *sql.Tx) error {
		var err error
		a, err = lockManagedAccount(tx, s, id, in.Version)
		if err != nil {
			return err
		}
		p = h.providers[a.Channel]
		if p == nil || p.Provider() != a.provider {
			return problem(503, "Authorization provider unavailable")
		}
		if a.status == "revoked" {
			return problem(409, "Authorization required")
		}
		if !revoke {
			return nil
		}
		if a.busy {
			return problem(409, "Stop hosting first")
		}
		if a.disconnect != "" || a.status == "disconnecting" || a.status == "unknown" {
			return problem(409, "Check account status first")
		}
		a.disconnect = newID()
		a.version++
		if _, err = tx.Exec(`UPDATE channel_accounts SET status='disconnecting',disconnect_ref=$3,version=version+1,updated_at=clock_timestamp() WHERE project_id=$1 AND id=$2`, s.Project, id, a.disconnect); err != nil {
			return err
		}
		return record(tx, s, "hosted.disconnect", id+" disconnecting")
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	status := "unknown"
	expires := a.expires
	if revoke {
		if err = p.Disconnect(ctx, a.HostedAccount, a.disconnect); err == nil {
			status = "revoked"
		}
	} else {
		x, err := p.State(ctx, a.HostedAccount, a.disconnect)
		if err == nil && x.Verified && x.ProjectID == s.Project && x.Channel == a.Channel && x.Provider == a.provider && x.ExternalID == a.ExternalID && x.RequestID == a.disconnect {
			switch x.Status {
			case "revoked", "expired":
				status = x.Status
			case "active", "offline":
				status = x.Status
				if x.ExpiresAt != nil && (expires == nil || x.ExpiresAt.Before(*expires)) {
					expires = x.ExpiresAt
				}
			}
		}
		if status != "revoked" && a.status == "expired" && a.disconnect == "" {
			status = "expired"
		}
	}
	err = h.write(r.Context(), s, func(tx *sql.Tx) error {
		if status != "unknown" {
			a.disconnect = ""
		}
		err := tx.QueryRow(`UPDATE channel_accounts SET
 status=CASE WHEN $4 IN ('active','offline') AND $5::timestamptz<=clock_timestamp() THEN 'expired' ELSE $4 END,
 expires_at=CASE WHEN $4='expired' THEN least($5,clock_timestamp()) ELSE $5 END,disconnect_ref=$6,secret_ref=CASE WHEN $4='revoked' THEN '' ELSE secret_ref END,
 version=version+1,updated_at=clock_timestamp()
 WHERE project_id=$1 AND id=$2 AND version=$3 RETURNING status`, s.Project, id, a.version, status, expires, a.disconnect).Scan(&status)
		if err == sql.ErrNoRows {
			return problem(409, "Account changed")
		}
		if err != nil {
			return err
		}
		return hostedRecord(r.Context(), tx, s, "hosted.status", id, status, a.status != status || revoke)
	})
	return result{"status": status, "version": a.version + 1}, err
}

func hostedRecord(ctx context.Context, tx *sql.Tx, s Scope, action, id, status string, notify bool) error {
	if notify {
		event := "channel.status"
		if status == "offline" {
			event = "channel.offline"
		}
		if err := openProviderEvent(ctx, tx, s.Project, event, id, newID()); err != nil {
			return err
		}
	}
	return record(tx, s, action, id+" "+status)
}
