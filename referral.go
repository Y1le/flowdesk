package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
)

func (a *App) referralRoutes(m *http.ServeMux) {
	const path = "/api/projects/{project}/referrals"
	a.project(m, "GET "+path, a.referralReport)
	a.project(m, "PUT "+path, a.referralUpdate)
}

func attributeReferral(tx *sql.Tx, scope Scope, code string) error {
	var sponsor string
	var version int
	err := tx.QueryRow(`SELECT l.project_id,l.version FROM referral_links l
 JOIN projects p ON p.id=l.project_id JOIN projects n ON n.id=$2
 WHERE l.enabled AND l.code=$1 AND p.tenant_id<>n.tenant_id AND
 NOT EXISTS (SELECT 1 FROM members WHERE project_id=p.id AND user_id=$3)
 FOR SHARE OF l`, code, scope.Project, scope.User).Scan(&sponsor, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return problem(409, "Invitation no longer available")
	}
	if err != nil {
		return err
	}
	alias := newID()
	if _, err = tx.Exec("INSERT INTO referral_attributions(project_id,sponsor_id,alias,consent_by,link_version) VALUES ($1,$2,$3,$4,$5)", scope.Project, sponsor, alias, scope.User, version); err != nil {
		return err
	}
	if err = record(tx, scope, "referral.accepted", alias); err != nil {
		return err
	}
	return signal(tx, sponsor)
}

func (a *App) referralUpdate(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var body struct {
		Version int
		Enabled *bool
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.Version < 0 || body.Enabled == nil {
		return nil, problem(400, "Invalid invitation settings")
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var version int
	if body.Version == 0 {
		err = tx.QueryRow("INSERT INTO referral_links(project_id,code,enabled) VALUES($1,$2,$3) ON CONFLICT(project_id) DO NOTHING RETURNING version", s.Project, newID(), *body.Enabled).Scan(&version)
	} else {
		err = tx.QueryRow("UPDATE referral_links SET code=$1,enabled=$2,version=version+1 WHERE project_id=$3 AND version=$4 RETURNING version", newID(), *body.Enabled, s.Project, body.Version).Scan(&version)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(409, "Invitation changed")
	}
	if err != nil {
		return nil, err
	}
	if err = record(tx, s, "referral.changed", strconv.FormatBool(*body.Enabled)); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return result{"version": version}, nil
}

func (a *App) referralReport(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	page := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 || n > 1000000 {
			return nil, problem(400, "Invalid page")
		}
		page = n
	}
	var cfg struct {
		Code    string `json:"code"`
		Enabled bool   `json:"enabled"`
		Version int    `json:"version"`
		Total   int    `json:"total"`
		Entries []struct {
			Alias     string `json:"alias"`
			Reference string `json:"reference"`
			Kind      string `json:"kind"`
			Amount    string `json:"amount"`
			Currency  string `json:"currency"`
			Recorded  string `json:"recorded"`
		} `json:"entries"`
		Count      int             `json:"count"`
		Currencies json.RawMessage `json:"currencies"`
		Recent     json.RawMessage `json:"recent"`
	}
	var raw []byte
	err := a.db.QueryRowContext(r.Context(), `WITH invited AS (
    SELECT project_id,alias,consent_at FROM referral_attributions WHERE sponsor_id=$1
 ), lines AS (
    SELECT i.alias,o.id AS reference,l.seq,l.kind,o.currency,l.created_at AS recorded,
        CASE WHEN l.kind='refund' THEN -o.amount_minor ELSE o.amount_minor END AS amount
    FROM invited i JOIN credit_ledger l ON l.project_id=i.project_id
    JOIN credit_orders o ON o.id=l.order_id AND o.project_id=l.project_id
    WHERE l.kind IN ('purchase','refund') AND l.created_at>=i.consent_at
 )
 SELECT json_build_object(
  'code',coalesce((SELECT code FROM referral_links WHERE project_id=$1 AND enabled),''),
  'enabled',coalesce((SELECT enabled FROM referral_links WHERE project_id=$1),false),
  'version',coalesce((SELECT version FROM referral_links WHERE project_id=$1),0),
  'total',(SELECT count(*) FROM invited),
  'recent',coalesce((SELECT json_agg(i) FROM (SELECT alias,consent_at FROM invited ORDER BY consent_at DESC,alias LIMIT 20) i),'[]'),
  'count',(SELECT count(*) FROM lines),
  'entries',coalesce((SELECT json_agg(e) FROM (SELECT alias,reference,kind,currency,amount::text,recorded FROM lines ORDER BY seq DESC LIMIT 50 OFFSET $2) e),'[]'),
  'currencies',coalesce((SELECT json_agg(c) FROM (
    SELECT currency, sum(greatest(amount,0))::text paid, sum(greatest(-amount,0))::text refunded, sum(amount)::text net
    FROM lines GROUP BY currency ORDER BY currency) c),'[]')
 )`, s.Project, (page-1)*50).Scan(&raw)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	for i := range cfg.Entries {
		row := &cfg.Entries[i]
		row.Reference = sum(row.Alias + ":" + row.Reference)[:20]
	}
	return cfg, nil
}
