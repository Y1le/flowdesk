package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (a *App) sessionRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/sessions"
	a.project(m, "GET "+root, a.receptions)
	a.project(m, "GET "+root+"/{id}/messages", a.receptionMessages)
	a.project(m, "PATCH "+root+"/{id}", a.receptionLabels)
	a.project(m, "POST "+root+"/export", a.exportReceptions)
	a.public(m, "GET /api/widget/{key}/rating", a.visitorEvaluation)
	a.public(m, "POST /api/widget/{key}/rating", a.visitorEvaluation)
}

type reception struct {
	ID             string     `json:"id"`
	ConversationID string     `json:"conversation_id"`
	ContactID      string     `json:"contact_id"`
	Name           string     `json:"name"`
	Email          string     `json:"email"`
	Status         string     `json:"status"`
	AssigneeID     string     `json:"assignee_id"`
	Assignee       string     `json:"assignee"`
	Started        time.Time  `json:"started_at"`
	First          *time.Time `json:"first_reply_at"`
	Closed         *time.Time `json:"closed_at"`
	Last           *time.Time `json:"last_message_at"`
	Transfers      int        `json:"transfers"`
	Incoming       int        `json:"incoming"`
	Outgoing       int        `json:"outgoing"`
	Received       *time.Time `json:"received_at"`
	Note           string     `json:"note"`
	ContactTags    []string   `json:"contact_tags"`
	Tags           []string   `json:"tags"`
	Version        int64      `json:"version"`
	Rating         *int       `json:"rating"`
	Feedback       string     `json:"feedback"`
}

func (a *App) receptions(r *http.Request, s Scope) (any, error) {
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "", "open", "active", "history", "closed", "unassigned", "bot":
	default:
		return nil, problem(400, "Invalid session status")
	}
	start, end := q.Get("start"), q.Get("end")
	receivedStart, receivedEnd := q.Get("received_start"), q.Get("received_end")
	for _, day := range []string{start, end, receivedStart, receivedEnd} {
		if day != "" {
			if _, err := time.Parse(time.DateOnly, day); err != nil || strings.HasPrefix(day, "0000") {
				return nil, problem(400, "Invalid date")
			}
		}
	}
	if start != "" && end != "" && start > end || receivedStart != "" && receivedEnd != "" && receivedStart > receivedEnd {
		return nil, problem(400, "Invalid date range")
	}
	number := func(name string, fallback int) int {
		if q.Get(name) == "" {
			return fallback
		}
		v, err := strconv.Atoi(q.Get(name))
		if err != nil {
			return -1
		}
		return v
	}
	page, size, rating := number("page", 1), number("size", 20), number("rating", 0)
	search, tag, assignee := strings.TrimSpace(q.Get("q")), q.Get("tag"), q.Get("assignee")
	if page < 1 || page > 1000000 || size < 1 || size > 100 || rating < 0 || rating > 5 || !chatText(search, 200) || !chatText(tag, 32) || !chatText(assignee, 64) {
		return nil, problem(400, "Invalid session filter")
	}
	var items, counts []byte
	var total int
	err := a.db.QueryRowContext(r.Context(), `
 WITH matching AS (
    SELECT ss.id,ss.project_id,ss.conversation_id,c.contact_id,d.name,d.email,
      coalesce(ss.assignee_id,'') AS assignee_id,coalesce(u.name,'') AS assignee,
      ss.started_at,ss.closed_at,ss.first_reply_at,ss.session_tags AS tags,
      ss.labels_version AS version,ss.rating,ss.feedback,ss.session_note AS note,
      d.tags AS contact_tags, receipt.received_at,
      CASE WHEN ss.closed_at IS NOT NULL THEN 'closed'
           WHEN c.archived THEN 'history'
           ELSE 'active' END AS status,
      CASE WHEN ss.closed_at IS NULL THEN c.status END AS assignment
    FROM chat_sessions ss
    JOIN members mem ON mem.project_id=ss.project_id AND mem.user_id=$2
    JOIN projects p ON p.id=ss.project_id
    JOIN chat_conversations c ON (c.project_id,c.id)=(ss.project_id,ss.conversation_id)
    JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
    LEFT JOIN users u ON u.id=ss.assignee_id
    CROSS JOIN LATERAL (
      SELECT min(created_at) AS received_at FROM chat_messages
      WHERE project_id=ss.project_id AND session_id=ss.id AND kind='activity'
        AND user_id IS NOT NULL AND activity IN ('claim','assign','reopen')
    ) receipt
    WHERE ss.project_id=$1
      AND ($3='' OR ss.started_at >= (nullif($3,'')::date::timestamp AT TIME ZONE p.timezone))
      AND ($4='' OR ss.started_at < ((nullif($4,'')::date+1)::timestamp AT TIME ZONE p.timezone))
      AND ($5='' OR $5=ANY(ss.session_tags))
      AND ($6='' OR ss.assignee_id=$6)
      AND ($7::int=0 OR ss.rating=$7)
      AND ($8='' OR strpos(lower(concat_ws(' ',d.name,d.email,d.id,ss.id,ss.conversation_id,u.name,
          ss.session_note,d.tags,ss.session_tags)),lower($8))>0
        OR EXISTS(SELECT FROM chat_messages m WHERE m.project_id=ss.project_id AND m.session_id=ss.id
             AND m.kind IN ('incoming','outgoing') AND strpos(lower(m.body),lower($8))>0))
      AND ($12='' OR receipt.received_at >= (nullif($12,'')::date::timestamp AT TIME ZONE p.timezone))
      AND ($13='' OR receipt.received_at < ((nullif($13,'')::date+1)::timestamp AT TIME ZONE p.timezone))
 ), selected AS (
    SELECT * FROM matching WHERE $9='' OR status=$9 OR $9 IN ('unassigned','bot') AND assignment=$9 OR $9='open' AND status<>'closed'
 ), paged AS (
    SELECT * FROM selected ORDER BY started_at DESC,id DESC LIMIT $10 OFFSET $11
 ), details AS (
    SELECT ss.*, msg.*, (SELECT count(*) FROM session_transfers tr
        WHERE tr.project_id=ss.project_id AND tr.session_id=ss.id) AS transfers FROM paged ss
    CROSS JOIN LATERAL (
        SELECT max(m.created_at) AS last_message_at,count(*) FILTER (WHERE kind='incoming') AS incoming,
               count(*) FILTER (WHERE kind='outgoing') AS outgoing
        FROM chat_messages m WHERE m.project_id=ss.project_id AND m.session_id=ss.id
          AND m.kind IN ('incoming','outgoing')
    ) msg
 )
 SELECT coalesce((SELECT json_agg(details ORDER BY started_at DESC,id DESC) FROM details),'[]'),
        (SELECT count(*) FROM selected),
        (SELECT json_build_object(
           'active',count(*) FILTER (WHERE status='active'),
           'history',count(*) FILTER (WHERE status='history'),
           'closed',count(*) FILTER (WHERE status='closed'),
           'unassigned',count(*) FILTER (WHERE assignment='unassigned'),
           'bot',count(*) FILTER (WHERE assignment='bot')) FROM matching)`,
		s.Project, s.User, start, end, tag, assignee, rating, search, status, size, (page-1)*size, receivedStart, receivedEnd).Scan(&items, &total, &counts)
	if err != nil {
		return nil, err
	}
	var sessions []reception
	if err = json.Unmarshal(items, &sessions); err != nil {
		return nil, err
	}
	return result{"items": sessions, "total": total, "counts": json.RawMessage(counts)}, nil
}

func (a *App) receptionMessages(r *http.Request, s Scope) (any, error) {
	id := r.PathValue("id")
	var exists bool
	err := a.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT FROM chat_sessions WHERE project_id=$1 AND id=$2)", s.Project, id).Scan(&exists)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, problem(404, "Session not found")
	}
	rows, err := a.db.QueryContext(r.Context(), "SELECT "+chatMessageFields+` FROM chat_messages
  WHERE project_id=$1 AND session_id=$2 AND EXISTS(SELECT FROM members WHERE project_id=$1 AND user_id=$3) ORDER BY seq`, s.Project, id, s.User)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := []chatMessage{}
	for rows.Next() {
		var msg chatMessage
		if err = msg.scan(rows); err != nil {
			return nil, err
		}
		messages = append(messages, msg)
	}
	return messages, rows.Err()
}

func (a *App) receptionLabels(r *http.Request, s Scope) (any, error) {
	var p struct {
		Tags    []string
		Note    *string
		Version int64
	}
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if p.Tags == nil || p.Version < 1 || p.Note != nil && !chatText(*p.Note, 2000) {
		return nil, problem(400, "Missing labels or version")
	}
	tags := []string{}
	seen := map[string]bool{}
	for _, tag := range p.Tags {
		tag = strings.TrimSpace(tag)
		if seen[tag] || tag == "" {
			continue
		}
		if len(tags) >= 20 || !chatText(tag, 32) || strings.ContainsAny(tag, ",，\r\n") {
			return nil, problem(400, "Invalid session label")
		}
		tags = append(tags, tag)
		seen[tag] = true
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	raw, err := json.Marshal(tags)
	if err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	var version int64
	err = tx.QueryRow(`UPDATE chat_sessions SET session_tags=ARRAY(SELECT jsonb_array_elements_text($3::jsonb)),session_note=coalesce($6,session_note),labels_version=labels_version+1
  WHERE project_id=$1 AND id=$2 AND labels_version=$4
    AND EXISTS(SELECT FROM members WHERE project_id=$1 AND user_id=$5 FOR SHARE)
  RETURNING labels_version`, s.Project, id, string(raw), p.Version, s.User, p.Note).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(409, "Session labels changed")
	}
	if err != nil {
		return nil, err
	}
	if err = record(tx, s, "session.labels", id); err != nil {
		return nil, err
	}
	return result{"version": version}, tx.Commit()
}

type publicTranscriptLine struct {
	SessionID string    `json:"session_id"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
}

func (a *App) exportReceptions(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var p struct{ IDs []string }
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if len(p.IDs) == 0 || len(p.IDs) > 100 {
		return nil, problem(400, "Select up to 100 sessions")
	}
	for _, id := range p.IDs {
		if len(id) != 32 || !chatText(id, 32) {
			return nil, problem(400, "Invalid session ID")
		}
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var owner bool
	if err = tx.QueryRow(`SELECT role='owner' FROM members WHERE project_id=$1 AND user_id=$2 FOR SHARE`, s.Project, s.User).Scan(&owner); errors.Is(err, sql.ErrNoRows) || err == nil && !owner {
		return nil, problem(403, "Owner access required")
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(p.IDs)
	if err != nil {
		return nil, err
	}
	const selected = ` project_id=$1 AND id IN (SELECT jsonb_array_elements_text($2::jsonb))`
	var found int
	if err = tx.QueryRow("SELECT count(*) FROM chat_sessions WHERE"+selected, s.Project, string(raw)).Scan(&found); err != nil {
		return nil, err
	}
	if found != len(p.IDs) {
		return nil, problem(404, "Missing or duplicate sessions")
	}
	rows, err := tx.Query(`SELECT session_id,author,body,kind,created_at FROM chat_messages
    WHERE project_id=$1 AND session_id IN (SELECT jsonb_array_elements_text($2::jsonb))
      AND kind IN ('incoming','outgoing') ORDER BY session_id,seq LIMIT 5001`, s.Project, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lines := []publicTranscriptLine{}
	for rows.Next() {
		if len(lines) >= 5000 {
			return nil, problem(413, "Select fewer sessions")
		}
		var line publicTranscriptLine
		if err = rows.Scan(&line.SessionID, &line.Author, &line.Body, &line.Kind, &line.CreatedAt); err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = record(tx, s, "session.export", strings.Join(p.IDs, ",")); err != nil {
		return nil, err
	}
	return lines, tx.Commit()
}

func (a *App) visitorEvaluation(r *http.Request) (any, error) {
	writing := r.Method == http.MethodPost
	var p struct {
		ID       string
		Rating   int
		Feedback string
	}
	if writing {
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		p.Feedback = strings.TrimSpace(p.Feedback)
		if len(p.ID) != 32 || p.Rating < 1 || p.Rating > 5 || !chatText(p.Feedback, 1000) {
			return nil, problem(400, "Invalid rating")
		}
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	v, err := identifyVisitor(r, tx, writing)
	if err != nil {
		return nil, err
	}
	var id, feedback string
	var rating *int
	query := `SELECT ss.id,ss.rating,ss.feedback FROM chat_sessions ss
  JOIN chat_conversations c ON (c.project_id,c.id)=(ss.project_id,ss.conversation_id)
  JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
  WHERE d.project_id=$1 AND d.visitor_id=$2 AND c.status='closed' AND ss.closed_at IS NOT NULL
  ORDER BY ss.closed_at DESC,ss.started_at DESC,ss.id DESC LIMIT 1`
	if writing {
		query += " FOR UPDATE OF c,ss"
	}
	err = tx.QueryRow(query, v.project, v.id).Scan(&id, &rating, &feedback)
	if errors.Is(err, sql.ErrNoRows) {
		if writing {
			return nil, problem(404, "Session not found")
		}
		return result{"id": ""}, nil
	}
	if err != nil {
		return nil, err
	}
	if !writing {
		return result{"id": id, "rating": rating}, nil
	}
	if p.ID != id {
		return nil, problem(404, "Session not found")
	}
	if rating != nil {
		if p.Rating == *rating && p.Feedback == feedback {
			return result{"ok": true}, nil
		}
		return nil, problem(409, "Session already rated")
	}
	if _, err = tx.Exec(`UPDATE chat_sessions SET rating=$3,feedback=$4,rated_at=clock_timestamp()
    WHERE project_id=$1 AND id=$2`, v.project, id, p.Rating, p.Feedback); err != nil {
		return nil, err
	}
	if err = signal(tx, v.project); err != nil {
		return nil, err
	}
	return result{"ok": true}, tx.Commit()
}
