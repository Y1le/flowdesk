package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

func (a *App) chatRoutes(m *http.ServeMux) {
	const collection = "/api/projects/{project}/conversations"
	const item = collection + "/{id}"
	a.project(m, "GET "+collection, a.listChats)
	a.project(m, "GET "+item+"/messages", a.staffHistory)
	a.project(m, "POST "+item+"/messages", a.staffPost)
	a.project(m, "POST "+item+"/action", a.chatAction)
	a.project(m, "PATCH "+item+"/contact", a.chatContact)
	const widget = "/api/widget/{key}"
	a.public(m, "GET "+widget, a.widgetInfo)
	a.public(m, "POST "+widget+"/session", a.widgetStart)
	a.public(m, "GET "+widget+"/messages", a.widgetInbox(a.widgetHistory))
	a.public(m, "POST "+widget+"/messages", a.widgetInbox(a.widgetPost))
}

type chatSummary struct {
	ID          string    `json:"id"`
	ContactID   string    `json:"contact_id"`
	Name        string    `json:"name"`
	Email       string    `json:"email"`
	Tags        []string  `json:"tags"`
	Note        string    `json:"note"`
	Status      string    `json:"status"`
	Assignee    string    `json:"assignee_id"`
	Version     int64     `json:"version"`
	Unread      int64     `json:"unread"`
	Waiting     bool      `json:"waiting"`
	Archived    bool      `json:"archived"`
	Muted       bool      `json:"muted"`
	LastMessage string    `json:"last_message"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (a *App) listChats(r *http.Request, s Scope) (any, error) {
	rows, err := a.db.QueryContext(r.Context(), `
        SELECT c.id,d.id,d.name,d.email,to_json(d.tags),d.note,c.status,
            coalesce(c.assignee_id,''),c.version,
            (SELECT count(*) FROM chat_messages m
             WHERE m.project_id=c.project_id AND m.conversation_id=c.id
             AND m.kind='incoming' AND m.seq>coalesce(p.seen_seq,0)),
            c.waiting_since IS NOT NULL,c.archived,coalesce(p.muted,false),
            coalesce((SELECT m.body FROM chat_messages m
             WHERE m.project_id=c.project_id AND m.conversation_id=c.id
             AND m.kind IN ('incoming','outgoing')
             ORDER BY m.seq DESC LIMIT 1),''),c.updated_at
        FROM chat_conversations c
        JOIN members member ON (member.project_id,member.user_id)=(c.project_id,$2)
        JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
        LEFT JOIN chat_reads p ON (p.project_id,p.conversation_id,p.user_id)=(c.project_id,c.id,$2)
        WHERE c.project_id=$1 AND website_access($1,$2) ORDER BY c.updated_at DESC,c.id`, s.Project, s.User)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []chatSummary{}
	for rows.Next() {
		var v chatSummary
		var tags []byte
		if err := rows.Scan(&v.ID, &v.ContactID, &v.Name, &v.Email, &tags, &v.Note, &v.Status, &v.Assignee, &v.Version, &v.Unread, &v.Waiting, &v.Archived, &v.Muted, &v.LastMessage, &v.UpdatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(tags, &v.Tags); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

type chatMessage struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Body      string    `json:"body"`
	Author    string    `json:"author"`
	Activity  string    `json:"activity,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	Seq       int64     `json:"seq,omitempty"`
}

const chatMessageFields = "id,kind,body,author,activity,created_at,seq"

func (m *chatMessage) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&m.ID, &m.Kind, &m.Body, &m.Author, &m.Activity, &m.CreatedAt, &m.Seq)
}

func (a *App) staffHistory(r *http.Request, s Scope) (any, error) {
	id := r.PathValue("id")
	var exists bool
	if err := a.db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT FROM chat_conversations WHERE project_id=$1 AND id=$2)`, s.Project, id).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, problem(404, "Conversation not found")
	}
	return a.history(r.Context(), s.Project, id, s.User, false)
}

// Only public chat rows cross the widget boundary. Do not expose internal
// sequence gaps caused by notes, activity or other customers' messages.
func (a *App) history(ctx context.Context, project, id, actor string, visitor bool) (any, error) {
	query := `SELECT ` + chatMessageFields + ` FROM chat_messages WHERE project_id=$1 AND conversation_id=$2`
	if visitor {
		query += ` AND kind IN ('incoming','outgoing') AND EXISTS (
            SELECT FROM chat_conversations c
            JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
            JOIN chat_visitors v ON (v.project_id,v.id)=(d.project_id,d.visitor_id)
            JOIN projects p ON p.id=v.project_id
            WHERE p.widget_enabled AND c.project_id=$1 AND c.id=$2 AND v.id=$3 AND v.expires_at>now())`
	} else {
		query += " AND website_access($1,$3)"
	}
	rows, err := a.db.QueryContext(ctx, query+" ORDER BY seq", project, id, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []chatMessage{}
	for rows.Next() {
		var m chatMessage
		if err := m.scan(rows); err != nil {
			return nil, err
		}
		if visitor {
			m.Seq = 0
		}
		result = append(result, m)
	}
	return result, rows.Err()
}

type chatProfile struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func chatText(s string, limit int) bool {
	return utf8.RuneCountInString(s) <= limit && !strings.ContainsRune(s, 0)
}

func (p *chatProfile) normalize() error {
	p.Name = strings.TrimSpace(p.Name)
	p.Email = strings.TrimSpace(p.Email)
	if p.Name == "" || !chatText(p.Name, 100) || strings.ContainsAny(p.Name, "\r\n") || len(p.Email) > 254 {
		return problem(400, "Invalid contact details")
	}
	if p.Email != "" {
		addr, err := mail.ParseAddress(p.Email)
		if err != nil || addr.Address != p.Email {
			return problem(400, "Invalid contact details")
		}
	}
	return nil
}

func (a *App) widgetInfo(r *http.Request) (any, error) {
	var name, tz string
	err := a.db.QueryRowContext(r.Context(), `SELECT coalesce(nullif(w.title,''),nullif(w.name,''),p.name),p.timezone
	 FROM site_plugins w JOIN projects p ON p.id=w.project_id WHERE w.enabled AND w.widget_key=$1`, r.PathValue("key")).Scan(&name, &tz)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(404, "Widget unavailable")
	}
	if err != nil {
		return nil, err
	}
	return map[string]string{"name": name, "timezone": tz}, nil
}

func (a *App) widgetStart(r *http.Request) (any, error) {
	var p chatProfile
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	id := newID()
	if strings.TrimSpace(p.Name) == "" {
		p.Name = "Visitor " + id[:6]
	}
	if err := p.normalize(); err != nil {
		return nil, err
	}
	token := newID() + newID()
	digest := sha256.Sum256([]byte(token))
	var created bool
	err := a.db.QueryRowContext(r.Context(), `WITH plugin AS (
	 SELECT w.project_id,w.id FROM projects p JOIN site_plugins w ON w.project_id=p.id
	 WHERE w.widget_key=$1 AND w.enabled FOR KEY SHARE OF p FOR SHARE OF w
	), original AS (
	 INSERT INTO chat_visitors(project_id,id,token_hash,name,email)
	 SELECT project_id,$2,$3,$4,$5 FROM plugin WHERE id='default'
	), extra AS (
	 INSERT INTO site_plugin_threads(project_id,plugin_id,id,token_hash,name,email)
	 SELECT project_id,id,$2,$3,$4,$5 FROM plugin WHERE id<>'default'
	) SELECT EXISTS(SELECT FROM plugin)`, r.PathValue("key"), id, digest[:], p.Name, p.Email).Scan(&created)
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, problem(404, "Widget unavailable")
	}
	return map[string]string{"token": token}, nil
}

type chatVisitor struct {
	project, id, name, email string
}

type chatQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func identifyVisitor(r *http.Request, q chatQuery, lock bool) (chatVisitor, error) {
	var visitor chatVisitor
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return visitor, problem(401, "Visitor session expired")
	}
	digest := sha256.Sum256([]byte(token))
	query := `SELECT v.project_id,v.id,v.name,v.email FROM chat_visitors v
        JOIN projects p ON p.id=v.project_id
        WHERE p.widget_key=$1 AND p.widget_enabled AND v.token_hash=$2 AND v.expires_at>now()`
	if lock {
		query += " FOR UPDATE OF v FOR SHARE OF p"
	}
	err := q.QueryRowContext(r.Context(), query, r.PathValue("key"), digest[:]).Scan(&visitor.project, &visitor.id, &visitor.name, &visitor.email)
	if errors.Is(err, sql.ErrNoRows) {
		return visitor, problem(401, "Visitor session expired")
	}
	return visitor, err
}

func (a *App) widgetHistory(r *http.Request) (any, error) {
	v, err := identifyVisitor(r, a.db, false)
	if err != nil {
		return nil, err
	}
	var id string
	err = a.db.QueryRowContext(r.Context(), `SELECT c.id FROM chat_contacts d
        JOIN chat_conversations c ON (c.project_id,c.contact_id)=(d.project_id,d.id)
        WHERE d.project_id=$1 AND d.visitor_id=$2`, v.project, v.id).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return []chatMessage{}, nil
	}
	if err != nil {
		return nil, err
	}
	return a.history(r.Context(), v.project, id, v.id, true)
}
