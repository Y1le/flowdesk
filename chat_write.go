package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

type chatPost struct {
	ClientID string `json:"client_id"`
	Body     string `json:"body"`
	Kind     string `json:"kind"`
}

func (p *chatPost) normalize(visitor bool) error {
	p.Body = strings.TrimSpace(p.Body)
	p.ClientID = strings.TrimSpace(p.ClientID)
	if visitor && p.Kind == "" {
		p.Kind = "incoming"
	}
	if p.ClientID == "" || strings.HasPrefix(p.ClientID, "auto:") || !chatText(p.ClientID, 128) || p.Body == "" || !chatText(p.Body, 5000) ||
		(visitor && p.Kind != "incoming") || (!visitor && p.Kind != "note" && p.Kind != "outgoing") {
		return problem(400, "Invalid message")
	}
	return nil
}

// All mutating commands lock this row before reading state or appending to
// history. A visitor making a first contact first locks their visitor row.
type chatThread struct {
	tx                                    *sql.Tx
	scope                                 Scope
	id, session, status, assignee, author string
	targetName                            string
	version                               int64
	archived                              bool
}

func (c *chatThread) lock() error {
	err := c.tx.QueryRow(`SELECT status,coalesce(assignee_id,''),version,archived
        FROM chat_conversations WHERE project_id=$1 AND id=$2 FOR UPDATE`, c.scope.Project, c.id).
		Scan(&c.status, &c.assignee, &c.version, &c.archived)
	if errors.Is(err, sql.ErrNoRows) {
		return problem(404, "Conversation not found")
	}
	if err != nil {
		return err
	}
	return c.tx.QueryRow(`SELECT id FROM chat_sessions WHERE project_id=$1 AND conversation_id=$2
        ORDER BY closed_at DESC NULLS FIRST,started_at DESC,id DESC LIMIT 1`, c.scope.Project, c.id).Scan(&c.session)
}

func (c *chatThread) startSession() error {
	c.session = newID()
	_, err := c.tx.Exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,assignee_id)
        VALUES($1,$2,$3,nullif($4,''))`, c.scope.Project, c.id, c.session, c.assignee)
	return err
}

func (c *chatThread) insert(p chatPost, activity string) (chatMessage, error) {
	var m chatMessage
	row := c.tx.QueryRow(`INSERT INTO chat_messages
        (project_id,conversation_id,session_id,id,kind,body,user_id,author,client_id,activity)
        VALUES ($1,$2,$3,$4,$5,$6,nullif($7,''),$8,nullif($9,''),$10)
        RETURNING `+chatMessageFields, c.scope.Project, c.id, c.session, newID(), p.Kind, p.Body, c.scope.User, c.author, p.ClientID, activity)
	err := m.scan(row)
	return m, err
}

func (c *chatThread) activity(code, subject string) error {
	_, err := c.insert(chatPost{Kind: "activity", Body: subject}, code)
	return err
}

func (c *chatThread) setAssignee(id string) error {
	c.assignee = id
	c.status = "open"
	if id == "" {
		c.status = "unassigned"
	}
	_, err := c.tx.Exec(`UPDATE chat_sessions SET assignee_id=nullif($4,'')
        WHERE project_id=$1 AND conversation_id=$2 AND id=$3 AND closed_at IS NULL`,
		c.scope.Project, c.id, c.session, id)
	return err
}

// Notes and administrative actions must not clear a customer's wait timer.
func (c *chatThread) save(effect string) error {
	takeover := c.scope.User != "" && (effect == "claim" || effect == "assign" || effect == "outgoing" || effect == "reopen")
	return c.tx.QueryRow(`UPDATE chat_conversations SET status=$3,assignee_id=nullif($4,''),archived=$5,
        version=version+1,updated_at=clock_timestamp(),
        bot_paused=bot_paused OR ($7 AND EXISTS(SELECT FROM bot_settings WHERE project_id=$1 AND mode='auto')),
        bot_revision=bot_revision+CASE WHEN $6='archive' THEN 1 ELSE 0 END,
        waiting_since=CASE WHEN $6='incoming' THEN coalesce(waiting_since,clock_timestamp())
                           WHEN $6 IN ('outgoing','close') THEN NULL ELSE waiting_since END
        WHERE project_id=$1 AND id=$2 RETURNING version`,
		c.scope.Project, c.id, c.status, c.assignee, c.archived, effect, takeover).Scan(&c.version)
}

func (a *App) commitChat(c *chatThread, event string) error {
	var err error
	if c.scope.User == "" || event == "read" {
		err = signal(c.tx, c.scope.Project)
	} else {
		err = record(c.tx, c.scope, "chat."+event, c.id)
	}
	if err != nil {
		return err
	}
	if err = c.tx.Commit(); err == nil {
		a.changed(c.scope.Project)
	}
	return err
}

func (c *chatThread) post(p chatPost) (chatMessage, bool, error) {
	// Retry detection must precede transition logic. A delayed duplicate must
	// never reopen a conversation, claim it or schedule a second event.
	var old chatMessage
	err := old.scan(c.tx.QueryRow(`SELECT `+chatMessageFields+` FROM chat_messages
        WHERE project_id=$1 AND conversation_id=$2 AND coalesce(user_id,'')=$3 AND client_id=$4`,
		c.scope.Project, c.id, c.scope.User, p.ClientID))
	if err == nil {
		if p.Body != old.Body || p.Kind != old.Kind {
			return old, false, problem(409, "Request ID already used")
		}
		return old, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return old, false, err
	}
	switch p.Kind {
	case "incoming":
		c.archived = false
		if c.status == "closed" {
			c.assignee = ""
			c.status = "unassigned"
			if err = c.startSession(); err != nil {
				return old, false, err
			}
			if err = c.activity("reopen", ""); err != nil {
				return old, false, err
			}
		}
	case "outgoing":
		if c.status == "closed" {
			return old, false, problem(409, "Reopen this conversation first")
		}
		if c.assignee != "" && c.assignee != c.scope.User {
			return old, false, problem(409, "Assigned to another agent")
		}
		if c.status != "open" {
			if err = c.setAssignee(c.scope.User); err != nil {
				return old, false, err
			}
			if err = c.activity("claim", ""); err != nil {
				return old, false, err
			}
		}
	}
	m, err := c.insert(p, "")
	if err != nil {
		return old, false, err
	}
	if p.Kind == "incoming" && c.status == "unassigned" {
		if _, err = c.routeWebsite(); err != nil {
			return old, false, err
		}
	}
	if p.Kind == "outgoing" {
		if _, err = c.tx.Exec(`UPDATE chat_sessions SET first_reply_at=$4
            WHERE project_id=$1 AND conversation_id=$2 AND id=$3 AND first_reply_at IS NULL`,
			c.scope.Project, c.id, c.session, m.CreatedAt); err != nil {
			return old, false, err
		}
		if _, err = c.markRead(m.Seq); err != nil {
			return old, false, err
		}
	}
	if err = c.save(p.Kind); err != nil {
		return old, false, err
	}
	return m, true, nil
}

func (c *chatThread) lockMember(id string, name, role *string, status int) error {
	err := c.tx.QueryRow(`SELECT u.name,m.role FROM members m JOIN users u ON m.user_id=u.id
            WHERE m.project_id=$1 AND m.user_id=$2 AND website_access($1,$2) FOR SHARE OF m`, c.scope.Project, id).Scan(name, role)
	if errors.Is(err, sql.ErrNoRows) {
		return problem(status, "Member not found")
	}
	return err
}

func (a *App) staffCommand(r *http.Request, s Scope, target string, fn func(*chatThread) (any, string, error)) (any, error) {
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	c := chatThread{tx: tx, scope: s, id: r.PathValue("id")}
	// A binding change takes the project write lock before releasing active chats.
	var project string
	if err = tx.QueryRowContext(r.Context(), "SELECT id FROM projects WHERE id=$1 FOR SHARE", s.Project).Scan(&project); err != nil {
		return nil, err
	}
	// Removal clears assignments after deletion, so use the same lock order:
	// membership first, conversation second. Keep both actor and target valid.
	if err = c.lockMember(s.User, &c.author, &c.scope.Role, 403); err != nil {
		return nil, err
	}
	if target != "" {
		var role string
		if err = c.lockMember(target, &c.targetName, &role, 404); err != nil {
			return nil, err
		}
	}
	if err = c.lock(); err != nil {
		return nil, err
	}
	result, event, err := fn(&c)
	if err != nil || event == "" {
		return result, err
	}
	return result, a.commitChat(&c, event)
}

func (a *App) staffPost(r *http.Request, s Scope) (any, error) {
	var p chatPost
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if err := p.normalize(false); err != nil {
		return nil, err
	}
	return a.staffCommand(r, s, "", func(c *chatThread) (any, string, error) {
		m, created, err := c.post(p)
		if !created {
			return m, "", err
		}
		return m, p.Kind, nil
	})
}

func (c *chatThread) findOrCreate(ctx context.Context, v chatVisitor) error {
	c.author = v.name
	c.scope.Project = v.project
	err := c.tx.QueryRowContext(ctx, `SELECT c.id FROM chat_contacts d
        JOIN chat_conversations c ON (c.project_id,c.contact_id)=(d.project_id,d.id)
        WHERE d.project_id=$1 AND d.visitor_id=$2`, v.project, v.id).Scan(&c.id)
	if err == nil {
		return c.lock()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	contactID := newID()
	if _, err = c.tx.Exec(`INSERT INTO chat_contacts(project_id,id,visitor_id,name,email)
        VALUES ($1,$2,$3,$4,$5)`, v.project, contactID, v.id, v.name, v.email); err != nil {
		return err
	}
	c.id = newID()
	c.status = "unassigned"
	if _, err = c.tx.Exec(`INSERT INTO chat_conversations(project_id,id,contact_id)
        VALUES ($1,$2,$3)`, v.project, c.id, contactID); err != nil {
		return err
	}
	return c.startSession()
}

func (a *App) widgetPost(r *http.Request) (any, error) {
	var p chatPost
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if err := p.normalize(true); err != nil {
		return nil, err
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	v, err := identifyVisitor(r, tx, true)
	if err != nil {
		return nil, err
	}
	c := chatThread{tx: tx}
	if err = c.findOrCreate(r.Context(), v); err != nil {
		return nil, err
	}
	m, created, err := c.post(p)
	if err != nil {
		return nil, err
	}
	if created {
		if err = c.runWebsiteRules(m); err != nil {
			return nil, err
		}
		if err = c.queueBot(m); err != nil {
			return nil, err
		}
		if err = a.commitChat(&c, p.Kind); err != nil {
			return nil, err
		}
	}
	m.Seq = 0
	return m, nil
}
