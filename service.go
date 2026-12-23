package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Sales and support are project records only. No payment is captured here.
var crmTransitions = map[string]map[string][]string{
	"orders":  {"pending": {"paid", "cancelled"}, "paid": {"fulfilled", "refunded"}, "fulfilled": {"refunded"}, "cancelled": nil, "refunded": nil},
	"tickets": {"pending": {"processing", "closed"}, "processing": {"completed", "closed"}, "completed": {"closed", "processing"}, "closed": {"processing"}},
}

func (a *App) serviceRoutes(m *http.ServeMux) {
	for kind := range crmTransitions {
		path := "/api/projects/{project}/" + kind
		a.project(m, "GET "+path, func(r *http.Request, s Scope) (any, error) { return a.readService(r, s, kind, false) })
		a.project(m, "GET "+path+"/search", func(r *http.Request, s Scope) (any, error) { return a.readService(r, s, kind, true) })
		a.project(m, "POST "+path, func(r *http.Request, s Scope) (any, error) { return a.writeService(r, s, kind, "") })
		a.project(m, "PATCH "+path+"/{id}", func(r *http.Request, s Scope) (any, error) { return a.writeService(r, s, kind, r.PathValue("id")) })
		a.project(m, "GET "+path+"/{id}/history", func(r *http.Request, s Scope) (any, error) {
			return a.historyService(r.Context(), s, kind, r.PathValue("id"))
		})
	}
	const orders = "/api/projects/{project}/orders"
	a.project(m, "POST "+orders+"/export", a.exportOrders)
	a.project(m, "GET "+orders+"/conversions", a.conversionSettings)
	a.project(m, "PUT "+orders+"/conversions", a.conversionSettings)
}

type crmInput struct {
	Request      string `json:"request_id"`
	Conversation string `json:"conversation_id"`
	Title        string `json:"title"`
	Note         string `json:"note"`
	Platform     string `json:"platform"`
	External     string `json:"external_ref"`
	Currency     string `json:"currency"`
	Amount       int64  `json:"amount_minor"`
	Image        string `json:"image_id"`
}
type crmUpdate struct {
	Version int    `json:"version"`
	Status  string `json:"status"`
	Detail  string `json:"detail"`
	Paid    *int64 `json:"paid_minor,omitempty"`
}
type crmDTO struct {
	crmInput
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	Version   int       `json:"version"`
	Customer  string    `json:"customer"`
	Creator   string    `json:"creator"`
	Progress  string    `json:"progress"`
	Paid      int64     `json:"paid_minor"`
	ImageName string    `json:"image_name"`
	Created   time.Time `json:"created_at"`
	Updated   time.Time `json:"updated_at"`
}

var isoCurrency = regexp.MustCompile("^[A-Z]{3}$")

func (d *crmInput) validate(kind string) error {
	d.Request = strings.TrimSpace(d.Request)
	d.Title = strings.TrimSpace(d.Title)
	d.Note = strings.TrimSpace(d.Note)
	d.External = strings.TrimSpace(d.External)
	d.Platform = strings.TrimSpace(d.Platform)
	d.Currency = strings.ToUpper(strings.TrimSpace(d.Currency))
	if d.Request == "" || len(d.Request) > 128 || strings.ContainsRune(d.Request, 0) || d.Conversation == "" || !chatText(d.Conversation, 128) || d.Title == "" || !chatText(d.Title, 180) ||
		!chatText(d.Note, 2000) || !chatText(d.External, 120) || !chatText(d.Platform, 80) {
		return problem(400, "Invalid record")
	}
	if kind == "orders" {
		if !isoCurrency.MatchString(d.Currency) || d.Amount <= 0 || d.Amount > 9007199254740991 {
			return problem(400, "Invalid amount")
		}
		if !chatText(d.Image, 32) {
			return problem(400, "Invalid image")
		}
	} else if d.Currency != "" || d.Amount != 0 || d.External != "" || d.Platform != "" || d.Image != "" {
		return problem(400, "Invalid ticket")
	}
	return nil
}

type crmHistory struct {
	crmUpdate
	Author  string    `json:"author"`
	Created time.Time `json:"created_at"`
}

func (a *App) historyService(ctx context.Context, s Scope, kind, id string) (any, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT h.version,h.status,h.detail,u.name,h.created_at FROM crm_updates h
  JOIN users u ON u.id=h.actor
  WHERE h.project_id=$1 AND h.kind=$2 AND h.item_id=$3 AND website_access($1,$4) ORDER BY h.version DESC`, s.Project, kind, id, s.User)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	history := []crmHistory{}
	for rows.Next() {
		var v crmHistory
		if err = rows.Scan(&v.Version, &v.Status, &v.Detail, &v.Author, &v.Created); err != nil {
			return nil, err
		}
		history = append(history, v)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(history) == 0 {
		return nil, problem(404, "Record not found")
	}
	return history, nil
}

func createCRMItem(ctx context.Context, tx *sql.Tx, s Scope, kind string, d crmInput) (string, bool, error) {
	var permitted bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM chat_conversations WHERE project_id=$1 AND id=$2)`, s.Project, d.Conversation).Scan(&permitted)
	if err != nil {
		return "", false, err
	}
	if !permitted {
		return "", false, problem(404, "Conversation not found")
	}
	id := newID()
	err = tx.QueryRowContext(ctx, `INSERT INTO crm_items(project_id,kind,id,request_id,conversation_id,created_by,title,note,platform,external_ref,currency,amount_minor,image_id)
    VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT(project_id,kind,created_by,request_id) DO NOTHING RETURNING id`,
		s.Project, kind, id, d.Request, d.Conversation, s.User, d.Title, d.Note, d.Platform, d.External, d.Currency, d.Amount, d.Image).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		var old crmInput
		err = tx.QueryRowContext(ctx, `SELECT id,request_id,conversation_id,title,note,platform,external_ref,currency,amount_minor,image_id
         FROM crm_items WHERE project_id=$1 AND kind=$2 AND created_by=$3 AND request_id=$4`, s.Project, kind, s.User, d.Request).
			Scan(&id, &old.Request, &old.Conversation, &old.Title, &old.Note, &old.Platform, &old.External, &old.Currency, &old.Amount, &old.Image)
		if err != nil {
			return "", false, err
		}
		if old != d {
			return "", false, problem(409, "Create request already used")
		}
		return id, false, nil
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "crm_external_order" {
		return "", false, problem(409, "Duplicate order number")
	}
	if err == nil && d.Image != "" {
		err = tx.QueryRowContext(ctx, `SELECT id FROM materials WHERE project_id=$1 AND id=$2 AND kind='image' AND version>0 FOR SHARE`, s.Project, d.Image).Scan(&d.Image)
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, problem(404, "Image not found")
		}
	}
	return id, true, err
}

func (a *App) writeService(r *http.Request, s Scope, kind, id string) (any, error) {
	ctx := r.Context()
	var d crmInput
	var u crmUpdate
	if id == "" {
		if err := decode(r, &d); err != nil {
			return nil, err
		}
		if err := d.validate(kind); err != nil {
			return nil, err
		}
		u = crmUpdate{Version: 1, Status: "pending", Detail: d.Note}
	} else {
		if err := decode(r, &u); err != nil {
			return nil, err
		}
		u.Detail = strings.TrimSpace(u.Detail)
		if u.Version <= 0 || !chatText(u.Detail, 2000) {
			return nil, problem(400, "Invalid update")
		}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rights, err := exportRights(tx, s)
	if err != nil {
		return nil, err
	}
	if !rights.Website {
		return nil, problem(403, "Website access required")
	}
	if id == "" {
		var created bool
		id, created, err = createCRMItem(ctx, tx, s, kind, d)
		if err != nil {
			return nil, err
		}
		if !created {
			return result{"id": id}, nil
		}
	} else {
		var current string
		var version int
		var amount, paid int64
		err = tx.QueryRowContext(ctx, `SELECT status,version,amount_minor,paid_minor FROM crm_items WHERE project_id=$1 AND kind=$2 AND id=$3 FOR UPDATE`, s.Project, kind, id).Scan(&current, &version, &amount, &paid)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(404, "Record not found")
		}
		if err != nil {
			return nil, err
		}
		if version != u.Version {
			return nil, problem(409, "Record changed")
		}
		allowed := u.Status == current && u.Detail != ""
		for _, next := range crmTransitions[kind][current] {
			if u.Status == next {
				allowed = true
			}
		}
		if !allowed {
			return nil, problem(400, "Invalid transition")
		}
		if current == "pending" && u.Status == "paid" {
			paid = amount
			if u.Paid != nil {
				paid = *u.Paid
			}
			if paid <= 0 || paid > amount {
				return nil, problem(400, "Invalid payment amount")
			}
		} else if u.Paid != nil {
			return nil, problem(400, "Unexpected payment amount")
		}
		u.Version++
		_, err = tx.ExecContext(ctx, `UPDATE crm_items SET version=$4,status=$5,paid_minor=$6,updated_at=clock_timestamp() WHERE project_id=$1 AND kind=$2 AND id=$3`, s.Project, kind, id, u.Version, u.Status, paid)
		if err != nil {
			return nil, err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO crm_updates(project_id,kind,item_id,version,actor,status,detail) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		s.Project, kind, id, u.Version, s.User, u.Status, u.Detail)
	if err != nil {
		return nil, err
	}
	if err = record(tx, s, "crm."+kind+"."+u.Status, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return result{"id": id}, nil
}
