package main

import (
	"context"
	"database/sql"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Sales and support are project records only. No payment is captured here.
var crmTransitions = map[string]map[string][]string{
	"orders":  {"pending": {"paid", "cancelled"}, "paid": {"fulfilled", "refunded"}, "fulfilled": {"refunded"}},
	"tickets": {"pending": {"processing", "closed"}, "processing": {"completed", "closed"}, "completed": {"closed", "processing"}, "closed": {"processing"}},
}

func (a *App) serviceRoutes(m *http.ServeMux) {
	for kind := range crmTransitions {
		path := "/api/projects/{project}/" + kind
		a.project(m, "GET "+path, func(r *http.Request, s Scope) (any, error) { return a.listService(r.Context(), s, kind) })
		a.project(m, "POST "+path, func(r *http.Request, s Scope) (any, error) { return a.writeService(r, s, kind, "") })
		a.project(m, "PATCH "+path+"/{id}", func(r *http.Request, s Scope) (any, error) { return a.writeService(r, s, kind, r.PathValue("id")) })
		a.project(m, "GET "+path+"/{id}/history", func(r *http.Request, s Scope) (any, error) {
			return a.historyService(r.Context(), s, kind, r.PathValue("id"))
		})
	}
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
}
type crmUpdate struct {
	Version int    `json:"version"`
	Status  string `json:"status"`
	Detail  string `json:"detail"`
}
type crmDTO struct {
	crmInput
	ID       string    `json:"id"`
	Status   string    `json:"status"`
	Version  int       `json:"version"`
	Customer string    `json:"customer"`
	Creator  string    `json:"creator"`
	Progress string    `json:"progress"`
	Created  time.Time `json:"created_at"`
	Updated  time.Time `json:"updated_at"`
}

var isoCurrency = regexp.MustCompile("^[A-Z]{3}$")

func (d *crmInput) validate(kind string) error {
	d.Request = strings.TrimSpace(d.Request)
	d.Title = strings.TrimSpace(d.Title)
	d.Note = strings.TrimSpace(d.Note)
	d.External = strings.TrimSpace(d.External)
	d.Platform = strings.TrimSpace(d.Platform)
	d.Currency = strings.ToUpper(strings.TrimSpace(d.Currency))
	if d.Request == "" || len(d.Request) > 128 || d.Conversation == "" || d.Title == "" || utf8.RuneCountInString(d.Title) > 180 ||
		utf8.RuneCountInString(d.Note) > 2000 || utf8.RuneCountInString(d.External) > 120 || utf8.RuneCountInString(d.Platform) > 80 {
		return problem(400, "Invalid record")
	}
	if kind == "orders" {
		if !isoCurrency.MatchString(d.Currency) || d.Amount <= 0 || d.Amount > 9007199254740991 {
			return problem(400, "Invalid amount")
		}
	} else if d.Currency != "" || d.Amount != 0 || d.External != "" || d.Platform != "" {
		return problem(400, "Invalid ticket")
	}
	return nil
}

func (a *App) listService(ctx context.Context, s Scope, kind string) (any, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT i.id,i.conversation_id,i.title,i.note,i.platform,i.external_ref,i.currency,i.amount_minor,
       i.status,i.version,c.name,u.name,i.created_at,i.updated_at,h.detail
    FROM crm_items i JOIN chat_conversations q ON q.project_id=i.project_id AND q.id=i.conversation_id
    JOIN chat_contacts c ON c.project_id=q.project_id AND c.id=q.contact_id
    JOIN users u ON u.id=i.created_by
    JOIN crm_updates h ON h.project_id=i.project_id AND h.item_id=i.id AND h.kind=i.kind AND h.version=i.version
    JOIN members m ON m.project_id=i.project_id AND m.user_id=$3
    WHERE i.project_id=$1 AND i.kind=$2 ORDER BY i.updated_at DESC,i.id`, s.Project, kind, s.User)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []crmDTO{}
	for rows.Next() {
		var v crmDTO
		if err = rows.Scan(&v.ID, &v.Conversation, &v.Title, &v.Note, &v.Platform, &v.External, &v.Currency, &v.Amount, &v.Status, &v.Version,
			&v.Customer, &v.Creator, &v.Created, &v.Updated, &v.Progress); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

type crmHistory struct {
	crmUpdate
	Author  string    `json:"author"`
	Created time.Time `json:"created_at"`
}

func (a *App) historyService(ctx context.Context, s Scope, kind, id string) (any, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT h.version,h.status,h.detail,u.name,h.created_at FROM crm_updates h
  JOIN users u ON u.id=h.actor JOIN members m ON m.project_id=h.project_id AND m.user_id=$4
  WHERE h.project_id=$1 AND h.kind=$2 AND h.item_id=$3 ORDER BY h.version DESC`, s.Project, kind, id, s.User)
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
	err = tx.QueryRowContext(ctx, `INSERT INTO crm_items(project_id,kind,id,request_id,conversation_id,created_by,title,note,platform,external_ref,currency,amount_minor)
    VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT(project_id,kind,created_by,request_id) DO NOTHING RETURNING id`,
		s.Project, kind, id, d.Request, d.Conversation, s.User, d.Title, d.Note, d.Platform, d.External, d.Currency, d.Amount).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		var old crmInput
		err = tx.QueryRowContext(ctx, `SELECT id,request_id,conversation_id,title,note,platform,external_ref,currency,amount_minor
         FROM crm_items WHERE project_id=$1 AND kind=$2 AND created_by=$3 AND request_id=$4`, s.Project, kind, s.User, d.Request).
			Scan(&id, &old.Request, &old.Conversation, &old.Title, &old.Note, &old.Platform, &old.External, &old.Currency, &old.Amount)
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
		u = crmUpdate{1, "pending", d.Note}
	} else {
		if err := decode(r, &u); err != nil {
			return nil, err
		}
		u.Detail = strings.TrimSpace(u.Detail)
		if u.Version <= 0 || utf8.RuneCountInString(u.Detail) > 2000 {
			return nil, problem(400, "Invalid update")
		}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var member string
	err = tx.QueryRowContext(ctx, `SELECT role FROM members WHERE project_id=$1 AND user_id=$2 FOR SHARE`, s.Project, s.User).Scan(&member)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(403, "Project access denied")
	}
	if err != nil {
		return nil, err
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
		err = tx.QueryRowContext(ctx, `SELECT status,version FROM crm_items WHERE project_id=$1 AND kind=$2 AND id=$3 FOR UPDATE`, s.Project, kind, id).Scan(&current, &version)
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
		u.Version++
		_, err = tx.ExecContext(ctx, `UPDATE crm_items SET version=$4,status=$5,updated_at=clock_timestamp() WHERE project_id=$1 AND kind=$2 AND id=$3`, s.Project, kind, id, u.Version, u.Status)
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
