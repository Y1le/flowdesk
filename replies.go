package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

type replyContent struct {
	Title    string `json:"title"`
	Category string `json:"category"`
	Body     string `json:"body"`
	Version  int64  `json:"version"`
}

type cannedReply struct {
	replyContent
	ID        string    `json:"id"`
	Editor    string    `json:"editor"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (a *App) replyRoutes(m *http.ServeMux) {
	const path = "/api/projects/{project}/replies"
	a.project(m, "GET "+path, a.listReplies)
	a.project(m, "POST "+path, a.writeReply)
	a.project(m, "PUT "+path+"/{reply}", a.writeReply)
	a.project(m, "DELETE "+path+"/{reply}", a.writeReply)
}

func (a *App) listReplies(r *http.Request, s Scope) (any, error) {
	rows, err := a.db.QueryContext(r.Context(), `
        SELECT c.id,c.title,c.category,c.body,c.version,c.updated_at,u.name
        FROM canned_replies c
        JOIN users u ON c.edited_by=u.id
        JOIN members m ON c.project_id=m.project_id
        WHERE c.project_id=$1 AND m.user_id=$2 ORDER BY c.updated_at DESC,c.id`, s.Project, s.User)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cannedReply{}
	for rows.Next() {
		var c cannedReply
		if err := rows.Scan(&c.ID, &c.Title, &c.Category, &c.Body, &c.Version, &c.UpdatedAt, &c.Editor); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (p *replyContent) valid() bool {
	p.Title = strings.TrimSpace(p.Title)
	p.Category = strings.TrimSpace(p.Category)
	p.Body = strings.TrimSpace(p.Body)
	return p.Title != "" && utf8.RuneCountInString(p.Title) <= 100 &&
		utf8.RuneCountInString(p.Category) <= 64 && p.Body != "" && utf8.RuneCountInString(p.Body) <= 5000 &&
		!strings.ContainsAny(p.Title+p.Category, "\n\r\x00") && !strings.ContainsRune(p.Body, 0)
}

func (a *App) writeReply(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var p replyContent
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if r.Method != "DELETE" && !p.valid() {
		return nil, problem(400, "Invalid reply")
	}
	if r.Method != "POST" && p.Version < 1 {
		return nil, problem(400, "Reply version required")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Owner removal and a write must be ordered, including concurrent requests.
	var authorized bool
	err = tx.QueryRowContext(ctx, `SELECT true FROM members WHERE project_id=$1 AND user_id=$2 AND role='owner' FOR SHARE`, s.Project, s.User).Scan(&authorized)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(403, "Owner access required")
	}
	if err != nil {
		return nil, err
	}
	id := r.PathValue("reply")
	var action string
	var version int64
	switch r.Method {
	case "POST":
		action = "reply.create"
		id = newID()
		err = tx.QueryRowContext(ctx, `INSERT INTO canned_replies(project_id,id,title,category,body,edited_by)
             VALUES($1,$2,$3,$4,$5,$6) RETURNING version`, s.Project, id, p.Title, p.Category, p.Body, s.User).Scan(&version)
	case "PUT":
		action = "reply.update"
		err = tx.QueryRowContext(ctx, `UPDATE canned_replies SET title=$3,category=$4,body=$5,
             edited_by=$6,version=version+1,updated_at=now()
             WHERE project_id=$1 AND id=$2 AND version=$7 RETURNING version`,
			s.Project, id, p.Title, p.Category, p.Body, s.User, p.Version).Scan(&version)
	case "DELETE":
		action = "reply.delete"
		err = tx.QueryRowContext(ctx, `DELETE FROM canned_replies WHERE project_id=$1 AND id=$2 AND version=$3
             RETURNING version`, s.Project, id, p.Version).Scan(&version)
	default:
		return nil, problem(405, "Method not allowed")
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return nil, problem(409, "Duplicate reply title")
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(409, "Reply changed or removed")
	}
	if err != nil {
		return nil, err
	}
	if err = record(tx, s, action, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return result{"id": id, "version": version}, nil
}
