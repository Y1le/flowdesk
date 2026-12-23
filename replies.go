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
	LibraryID string `json:"library_id"`
	Title     string `json:"title"`
	Category  string `json:"category"`
	Body      string `json:"body"`
	Version   int64  `json:"version"`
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
	a.project(m, "GET "+path+"/libraries", a.listReplyLibraries)
	a.project(m, "POST "+path+"/libraries", a.replyOwner(createReplyLibrary))
	const libraryPath = path + "/libraries/{library}"
	a.project(m, "POST "+libraryPath+"/import", a.replyLibraryOwner(importReplies))
	a.project(m, "POST "+libraryPath+"/export", a.replyLibraryOwner(exportReplies))
	a.project(m, "POST "+libraryPath+"/sync", a.replyLibraryOwner(syncReplies))
	a.project(m, "POST "+libraryPath+"/ai-import", a.previewReplies)
	a.project(m, "POST "+libraryPath+"/reviewed", a.replyLibraryOwner(saveReviewedReplies))
	a.project(m, "POST "+path, a.replyOwner(writeReply))
	a.project(m, "PUT "+path+"/{reply}", a.replyOwner(writeReply))
	a.project(m, "DELETE "+path+"/{reply}", a.replyOwner(writeReply))
}

func (a *App) listReplies(r *http.Request, s Scope) (any, error) {
	libraryID := r.URL.Query().Get("library_id")
	if len(libraryID) > 64 || strings.ContainsRune(libraryID, 0) {
		return nil, problem(400, "Invalid reply")
	}
	rows, err := a.db.QueryContext(r.Context(), `
        SELECT c.id,c.library_id,c.title,c.category,c.body,c.version,c.updated_at,u.name
        FROM canned_replies c
        JOIN users u ON c.edited_by=u.id
        JOIN members m ON c.project_id=m.project_id
        WHERE c.project_id=$1 AND m.user_id=$2 AND ($3::text='' OR c.library_id=$3)
        ORDER BY c.updated_at DESC,c.id`, s.Project, s.User, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cannedReply{}
	for rows.Next() {
		var c cannedReply
		if err := rows.Scan(&c.ID, &c.LibraryID, &c.Title, &c.Category, &c.Body, &c.Version, &c.UpdatedAt, &c.Editor); err != nil {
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
	return !strings.ContainsRune(p.LibraryID, 0) && len(p.LibraryID) <= 64 &&
		p.Title != "" && utf8.RuneCountInString(p.Title) <= 100 &&
		utf8.RuneCountInString(p.Category) <= 64 && p.Body != "" && utf8.RuneCountInString(p.Body) <= 5000 &&
		!strings.ContainsAny(p.Title+p.Category, "\n\r\x00") && !strings.ContainsRune(p.Body, 0)
}

func (a *App) replyOwner(fn func(*sql.Tx, *http.Request, Scope) (any, error)) func(*http.Request, Scope) (any, error) {
	return func(r *http.Request, s Scope) (any, error) {
		if s.Role != "owner" {
			return nil, problem(403, "Owner access required")
		}
		tx, err := a.db.BeginTx(r.Context(), nil)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		if err = lockRoleScope(tx, s, false); err != nil {
			return nil, err
		}
		out, err := fn(tx, r, s)
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			switch pg.ConstraintName {
			case "reply_library_names":
				return nil, problem(409, "Duplicate library name")
			case "canned_replies_name":
				return nil, problem(409, "Duplicate reply title")
			case "canned_reply_library_fk":
				return nil, problem(404, "Reply library not found")
			}
		}
		if err != nil {
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		a.changed(s.Project)
		return out, nil
	}
}

func insertReply(tx *sql.Tx, s Scope, p replyContent) (string, error) {
	id := newID()
	_, err := tx.Exec(`INSERT INTO canned_replies(project_id,id,title,category,body,edited_by,library_id)
		VALUES($1,$2,$3,$4,$5,$6,COALESCE(NULLIF($7,''),'default'))`,
		s.Project, id, p.Title, p.Category, p.Body, s.User, p.LibraryID)
	return id, err
}

func writeReply(tx *sql.Tx, r *http.Request, s Scope) (any, error) {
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
	id := r.PathValue("reply")
	var action string
	var err error
	var version int64
	switch r.Method {
	case "POST":
		action = "reply.create"
		id, err = insertReply(tx, s, p)
		version = 1
	case "PUT":
		action = "reply.update"
		err = tx.QueryRow(`UPDATE canned_replies SET title=$3,category=$4,body=$5,
             edited_by=$6,version=version+1,updated_at=now(),library_id=COALESCE(NULLIF($8,''),library_id)
             WHERE project_id=$1 AND id=$2 AND version=$7 RETURNING version`,
			s.Project, id, p.Title, p.Category, p.Body, s.User, p.Version, p.LibraryID).Scan(&version)
	case "DELETE":
		action = "reply.delete"
		err = tx.QueryRow(`DELETE FROM canned_replies WHERE project_id=$1 AND id=$2 AND version=$3
             RETURNING version`, s.Project, id, p.Version).Scan(&version)
	default:
		return nil, problem(405, "Method not allowed")
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(409, "Reply changed or removed")
	}
	if err != nil {
		return nil, err
	}
	return result{"id": id, "version": version}, recordRequest(tx, r, s, action, id)
}
