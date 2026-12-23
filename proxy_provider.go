package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// Verify is read-only and checks the endpoint, project and account grant.
// Apply enforces the grant again and deduplicates by RequestID. Lookup is
// read-only and must return the final outcome of that exact request.
type ProxyProvider interface {
	Provider() string
	Authorization() string
	Verify(context.Context, ProxyRequest, string) (ProxyVerification, error)
	Apply(context.Context, ProxyRequest, string) (ProxyReceipt, error)
	Lookup(context.Context, ProxyRequest) (ProxyReceipt, error)
}

type ProxyTarget struct {
	Channel   string `json:"channel"`
	AccountID string `json:"account_id"`
}

type ProxyRequest struct {
	ProxyAddress
	ProxyTarget
	Provider, ProjectID, ProxyID, BindingID, RequestID, Action string
	AccountProvider, ExternalID                                string
}

type ProxyVerification struct {
	Request           ProxyRequest
	Verified          bool
	Country, Protocol string
	ExpiresAt         time.Time
}

type ProxyReceipt struct {
	Request  ProxyRequest
	Verified bool
	Status   string
}

var validProxyProvider = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
var proxyCountry = regexp.MustCompile(`^[A-Z]{2}$`)

func (t ProxyTarget) valid() bool {
	switch t.Channel {
	case "whatsapp", "line", "telegram", "tiktok":
		return t.AccountID != "" && strings.TrimSpace(t.AccountID) == t.AccountID && chatText(t.AccountID, 256) && strings.IndexFunc(t.AccountID, unicode.IsControl) < 0
	}
	return false
}

func (v ProxyVerification) valid(q ProxyRequest) bool {
	if !v.Verified || v.Request != q || !v.ExpiresAt.After(time.Now()) || !proxyCountry.MatchString(v.Country) {
		return false
	}
	switch v.Protocol {
	case "http", "https", "socks4", "socks5":
		return true
	}
	return false
}

func (p *proxyService) detectProxy(r *http.Request, s Scope) (any, error) {
	var in proxyVersion
	if decode(r, &in) != nil || in.Version < 1 {
		return nil, problem(400, "Invalid proxy version")
	}
	return p.verifyProxy(r, s, in.Version, ProxyTarget{}, nil)
}

func (p *proxyService) bindProxy(r *http.Request, s Scope) (any, error) {
	var in struct {
		proxyVersion
		ProxyTarget
	}
	if decode(r, &in) != nil || in.Version < 1 || !in.valid() {
		return nil, problem(400, "Invalid proxy assignment")
	}
	return p.verifyProxy(r, s, in.Version, in.ProxyTarget, nil)
}

func (p *proxyService) matchProxy(r *http.Request, s Scope) (any, error) {
	var in struct {
		proxyForm
		ProxyTarget
	}
	if decode(r, &in) != nil || !in.valid() {
		return nil, problem(400, "Invalid proxy assignment")
	}
	if err := in.normalize(); err != nil {
		return nil, err
	}
	return p.verifyProxy(r, s, 0, in.ProxyTarget, &in.proxyForm)
}

func proxyAccount(tx *sql.Tx, q ProxyRequest) (string, string, int, error) {
	if q.Channel == "telegram" || q.Channel == "tiktok" {
		// This identifier is only a lookup key. Verify must prove project ownership.
		return q.Provider, q.AccountID, 0, nil
	}
	var name, external string
	var version int
	err := tx.QueryRow(`SELECT provider,external_id,version FROM channel_accounts WHERE project_id=$1 AND id=$2 AND channel=$3
 AND status='active' AND secret_ref<>'' AND external_id<>'' AND provider<>'' AND (expires_at IS NULL OR expires_at>clock_timestamp()) FOR SHARE`, q.ProjectID, q.AccountID, q.Channel).Scan(&name, &external, &version)
	if err == sql.ErrNoRows {
		err = problem(409, "Active account authorization required")
	}
	return name, external, version, err
}

func (p *proxyService) verifyProxy(r *http.Request, s Scope, version int, target ProxyTarget, manual *proxyForm) (any, error) {
	if p.provider == nil {
		return nil, problem(503, "Proxy provider unavailable")
	}
	q := ProxyRequest{ProjectID: s.Project, ProxyID: r.PathValue("proxy"), RequestID: newID(), Provider: p.name, Action: "detect", ProxyTarget: target}
	var password string
	var accountVersion int
	create := manual != nil
	err := p.write(r.Context(), s, func(tx *sql.Tx) error {
		if manual != nil {
			if manual.Password != nil {
				password = *manual.Password
			}
			if password != "" && p.key == nil {
				return problem(503, "Proxy encryption unavailable")
			}
			err := tx.QueryRow(`SELECT id,version FROM proxies
 WHERE project_id=$1 AND host=$2 AND port=$3 AND username=$4`, s.Project, manual.Host, manual.Port, manual.Username).Scan(&q.ProxyID, &version)
			switch err {
			case sql.ErrNoRows:
				q.ProxyID, q.ProxyAddress = newID(), manual.ProxyAddress
			case nil:
				create = false
			default:
				return err
			}
		}
		if !create {
			row, err := lockProxy(tx, s.Project, q.ProxyID, version)
			if err != nil {
				return err
			}
			q.ProxyAddress = row.ProxyAddress
			var raw []byte
			if row.sealed != nil {
				if p.key == nil {
					return problem(503, "Proxy credentials unavailable")
				}
				raw, err = p.key.Open(nil, nil, row.sealed, q.keyScope(s.Project, q.ProxyID))
				if err != nil {
					return problem(503, "Proxy credentials unavailable")
				}
			}
			if manual != nil && subtle.ConstantTimeCompare([]byte(password), raw) != 1 {
				return problem(409, "Proxy credentials do not match")
			}
			password = string(raw)
		}
		if target.Channel == "" {
			return nil
		}
		q.Action, q.BindingID = "bind", newID()
		var err error
		q.AccountProvider, q.ExternalID, accountVersion, err = proxyAccount(tx, q)
		if err != nil {
			return err
		}
		var busy bool
		err = tx.QueryRow(`SELECT EXISTS(SELECT FROM proxy_bindings WHERE project_id=$1 AND channel=$2 AND account_id=$3)`, s.Project, q.Channel, q.AccountID).Scan(&busy)
		if busy {
			return problem(409, "Account already assigned")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	verified, err := p.provider.Verify(ctx, q, password)
	cancel()
	if err != nil || !verified.valid(q) {
		return nil, problem(502, "Proxy verification failed")
	}

	err = p.write(r.Context(), s, func(tx *sql.Tx) error {
		if create {
			if err := p.insertProxy(tx, s, q.ProxyID, *manual); err != nil {
				return err
			}
		} else if _, err := lockProxy(tx, s.Project, q.ProxyID, version); err != nil {
			return err
		}
		if q.Action == "bind" {
			name, ext, revision, err := proxyAccount(tx, q)
			if err != nil {
				return err
			}
			if name != q.AccountProvider || ext != q.ExternalID || revision != accountVersion {
				return problem(409, "Account changed")
			}
			_, err = tx.Exec(`INSERT INTO proxy_bindings(project_id,id,proxy_id,provider,channel,account_id,account_provider,external_id,status,request_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'binding',$9)`, s.Project, q.BindingID, q.ProxyID, p.name, q.Channel, q.AccountID, q.AccountProvider, q.ExternalID, q.RequestID)
			if err != nil {
				return uniqueErr(err)
			}
			if err = record(tx, s, "proxy.bind", q.BindingID+" binding"); err != nil {
				return err
			}
		}
		if !verified.ExpiresAt.After(time.Now()) {
			return problem(409, "Proxy verification expired")
		}
		_, err := tx.Exec(`UPDATE proxies SET protocol=$3,country=$4,detected_at=clock_timestamp(),version=version+1
 WHERE project_id=$1 AND id=$2`, s.Project, q.ProxyID, verified.Protocol, verified.Country)
		if err != nil {
			return err
		}
		return record(tx, s, "proxy.detect", q.ProxyID)
	})
	if err != nil {
		return nil, err
	}
	if q.Action == "detect" {
		return result{"country": verified.Country, "protocol": verified.Protocol, "version": version + 1}, nil
	}
	return p.runAssignment(r.Context(), s, q, password, false)
}

func (p *proxyService) manageBinding(r *http.Request, s Scope) (any, error) {
	var in proxyVersion
	if decode(r, &in) != nil || in.Version < 1 {
		return nil, problem(400, "Invalid proxy version")
	}
	if p.provider == nil {
		return nil, problem(503, "Proxy provider unavailable")
	}
	query := strings.HasSuffix(r.Pattern, "/query")
	q := ProxyRequest{ProjectID: s.Project, BindingID: r.PathValue("binding")}
	err := p.write(r.Context(), s, func(tx *sql.Tx) error {
		var status string
		err := tx.QueryRow(`SELECT proxy_id FROM proxy_bindings WHERE project_id=$1 AND id=$2`, s.Project, q.BindingID).Scan(&q.ProxyID)
		if err == sql.ErrNoRows {
			return problem(404, "Binding not found")
		}
		if err != nil {
			return err
		}
		row, err := lockProxy(tx, s.Project, q.ProxyID, in.Version)
		if err != nil {
			return err
		}
		q.ProxyAddress = row.ProxyAddress
		err = tx.QueryRow(`SELECT provider,channel,account_id,account_provider,external_id,request_id,status FROM proxy_bindings
 WHERE project_id=$1 AND id=$2 FOR UPDATE`, s.Project, q.BindingID).Scan(&q.Provider, &q.Channel, &q.AccountID, &q.AccountProvider, &q.ExternalID, &q.RequestID, &status)
		if err == sql.ErrNoRows {
			return problem(409, "Binding changed")
		}
		if err != nil {
			return err
		}
		if q.Provider != p.name {
			return problem(503, "Original proxy provider unavailable")
		}
		if query {
			switch status {
			case "binding":
				q.Action = "bind"
			case "unbinding":
				q.Action = "unbind"
			default:
				return problem(409, "No pending assignment")
			}
			return nil
		}
		if status != "bound" {
			return problem(409, "Resolve pending assignment first")
		}
		q.Action, q.RequestID = "unbind", newID()
		_, err = tx.Exec(`UPDATE proxy_bindings SET status='unbinding',request_id=$3 WHERE project_id=$1 AND id=$2`, s.Project, q.BindingID, q.RequestID)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE proxies SET version=version+1 WHERE project_id=$1 AND id=$2`, s.Project, q.ProxyID); err != nil {
			return err
		}
		return record(tx, s, "proxy.unbind", q.BindingID+" unbinding")
	})
	if err != nil {
		return nil, err
	}
	return p.runAssignment(r.Context(), s, q, "", query)
}

func (p *proxyService) runAssignment(ctx context.Context, s Scope, q ProxyRequest, password string, query bool) (any, error) {
	call, cancel := context.WithTimeout(ctx, 8*time.Second)
	var receipt ProxyReceipt
	var err error
	action := "proxy." + q.Action
	if query {
		action = "proxy.query"
		receipt, err = p.provider.Lookup(call, q)
	} else {
		receipt, err = p.provider.Apply(call, q, password)
	}
	cancel()
	pending := "binding"
	if q.Action == "unbind" {
		pending = "unbinding"
	}
	out := result{"id": q.BindingID, "proxy_id": q.ProxyID, "status": pending}
	if err != nil || !receipt.Verified || receipt.Request != q {
		return out, nil
	}
	status := receipt.Status
	if status != "rejected" && !(q.Action == "bind" && status == "bound") && !(q.Action == "unbind" && status == "unbound") {
		return out, nil
	}

	err = p.write(ctx, s, func(tx *sql.Tx) error {
		// An old receipt can only finish its own pending request. Other bindings
		// and remarks may have moved the proxy revision while this call ran.
		_, err := tx.Exec(`UPDATE proxies SET version=version+1 WHERE project_id=$1 AND id=$2`, s.Project, q.ProxyID)
		if err != nil {
			return err
		}
		if status == "bound" {
			name, ext, _, err := proxyAccount(tx, q)
			if err != nil {
				return err
			}
			if name != q.AccountProvider || ext != q.ExternalID {
				return problem(409, "Account changed")
			}
		}
		keep := status == "bound" || (status == "rejected" && q.Action == "unbind")
		stmt := `DELETE FROM proxy_bindings`
		if keep {
			stmt = `UPDATE proxy_bindings SET status='bound'`
		}
		res, err := tx.Exec(stmt+` WHERE project_id=$1 AND id=$2 AND request_id=$3 AND status=$4`, s.Project, q.BindingID, q.RequestID, pending)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return problem(409, "Binding changed")
		}
		return record(tx, s, action, q.BindingID+" "+status)
	})
	out["status"] = status
	return out, err
}
