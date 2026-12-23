package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

type siteThread struct {
	tx                                   *sql.Tx
	scope                                Scope
	plugin, id, author, status, assignee string
	version                              int64
}

// Use the registered key to choose storage. Each inbox authenticates the token
// against the same key again inside the transaction that reads or writes it.
func (a *App) widgetInbox(original func(*http.Request) (any, error)) func(*http.Request) (any, error) {
	return func(r *http.Request) (any, error) {
		var project string
		err := a.db.QueryRowContext(r.Context(), `SELECT project_id FROM site_plugins WHERE widget_key=$1 AND id<>'default'`, r.PathValue("key")).Scan(&project)
		if err == sql.ErrNoRows {
			return original(r)
		}
		if err != nil {
			return nil, err
		}
		return a.pluginVisitor(r, project)
	}
}

func (a *App) pluginVisitor(r *http.Request, project string) (any, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return nil, problem(401, "Visitor session expired")
	}
	hash := sha256.Sum256([]byte(token))
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	c := siteThread{tx: tx}
	lock := " FOR SHARE"
	if r.Method == "POST" {
		// Acquire the changes outbox's project FK lock before the plugin.
		// Configuration changes lock these rows in the same order.
		if err = tx.QueryRow("SELECT id FROM projects WHERE id=$1 FOR KEY SHARE", project).Scan(&c.scope.Project); err != nil {
			return nil, err
		}
		lock = " FOR UPDATE"
	}
	err = tx.QueryRow(`SELECT project_id,id FROM site_plugins WHERE widget_key=$1 AND id<>'default' AND enabled AND project_id=$2`+lock, r.PathValue("key"), project).Scan(&c.scope.Project, &c.plugin)
	if err == nil {
		err = tx.QueryRow(`SELECT id,name,coalesce(status,''),coalesce(assignee_id,''),version FROM site_plugin_threads
   WHERE project_id=$1 AND plugin_id=$2 AND token_hash=$3 AND expires_at>now()`+lock, c.scope.Project, c.plugin, hash[:]).Scan(&c.id, &c.author, &c.status, &c.assignee, &c.version)
	}
	if err == sql.ErrNoRows {
		return nil, problem(401, "Visitor session expired")
	}
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(r.URL.Path, "/rating") {
		return c.rating(r)
	}
	if strings.HasSuffix(r.URL.Path, "/bot") {
		return a.siteBotThread(r, &c)
	}
	if r.Method != "POST" {
		return c.history()
	}
	return a.postSiteMessage(r, &c)
}

func (c *siteThread) rating(r *http.Request) (any, error) {
	var id, feedback string
	var rating *int
	err := c.tx.QueryRow(`SELECT id,rating,feedback FROM site_plugin_closures
  WHERE project_id=$1 AND plugin_id=$2 AND conversation_id=$3 ORDER BY version DESC LIMIT 1`, c.scope.Project, c.plugin, c.id).Scan(&id, &rating, &feedback)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if c.status != "closed" || err == sql.ErrNoRows {
		if r.Method != "POST" {
			return result{"id": ""}, nil
		}
		return nil, problem(404, "Session not found")
	}
	if r.Method != "POST" {
		return result{"id": id, "rating": rating}, nil
	}
	var p struct {
		ID       string
		Rating   int
		Feedback string
	}
	if err = decode(r, &p); err != nil {
		return nil, err
	}
	p.Feedback = strings.TrimSpace(p.Feedback)
	if p.ID != id {
		return nil, problem(404, "Session not found")
	}
	if p.Rating < 1 || p.Rating > 5 || !chatText(p.Feedback, 1000) {
		return nil, problem(400, "Invalid rating")
	}
	if rating != nil {
		if *rating != p.Rating || p.Feedback != feedback {
			return nil, problem(409, "Session already rated")
		}
		return result{"ok": true}, nil
	}
	if _, err = c.tx.Exec(`UPDATE site_plugin_closures SET rating=$5,feedback=$6 WHERE project_id=$1 AND plugin_id=$2 AND conversation_id=$3 AND id=$4`,
		c.scope.Project, c.plugin, c.id, id, p.Rating, p.Feedback); err != nil {
		return nil, err
	}
	if err = signal(c.tx, c.scope.Project); err != nil {
		return nil, err
	}
	return result{"ok": true}, c.tx.Commit()
}

func (c *siteThread) member(user string) (string, string, error) {
	var name, role string
	err := c.tx.QueryRow(`SELECT u.name,m.role FROM members m JOIN users u ON u.id=m.user_id
  WHERE m.project_id=$1 AND m.user_id=$2 AND site_plugin_access($1,$3,$2) FOR SHARE OF m SKIP LOCKED`, c.scope.Project, user, c.plugin).Scan(&name, &role)
	return name, role, err
}

func (a *App) sitePluginChat(r *http.Request, s Scope) (any, error) {
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	c := siteThread{tx: tx, scope: s, plugin: r.PathValue("plugin"), id: r.PathValue("id")}
	if c.plugin == "default" {
		return nil, problem(404, "Use the website inbox")
	}
	if _, err = lockRoster(tx, s, false); err != nil {
		return nil, err
	}
	c.author, c.scope.Role, err = c.member(s.User)
	if err == sql.ErrNoRows {
		return nil, problem(403, "Plugin access required")
	}
	if err != nil {
		return nil, err
	}
	var deleted bool
	lock := " FOR SHARE"
	if r.Method == "POST" {
		lock = " FOR UPDATE"
	}
	err = tx.QueryRow("SELECT deleted_at IS NOT NULL FROM site_plugins WHERE project_id=$1 AND id=$2"+lock, s.Project, c.plugin).Scan(&deleted)
	if err == sql.ErrNoRows || deleted && (s.Role != "owner" || r.Method == "POST") {
		return nil, problem(404, "Plugin not found")
	}
	if err != nil {
		return nil, err
	}
	if c.id == "" {
		return c.list()
	}
	err = tx.QueryRow(`SELECT status,coalesce(assignee_id,''),version FROM site_plugin_threads
  WHERE project_id=$1 AND plugin_id=$2 AND id=$3 AND status IS NOT NULL`+lock, s.Project, c.plugin, c.id).Scan(&c.status, &c.assignee, &c.version)
	if err == sql.ErrNoRows {
		return nil, problem(404, "Conversation not found")
	}
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(r.URL.Path, "/bot") {
		return a.siteBotThread(r, &c)
	}
	if r.Method != "POST" {
		return c.history()
	}
	if strings.HasSuffix(r.URL.Path, "/action") {
		return a.siteAction(r, &c)
	}
	return a.postSiteMessage(r, &c)
}

func (c *siteThread) list() (any, error) {
	rows, err := c.tx.Query(`SELECT c.id,c.name,c.email,to_json(c.tags),c.status,coalesce(c.assignee_id,''),c.version,c.waiting_since IS NOT NULL,c.updated_at,
  (SELECT count(*) FROM site_plugin_messages m WHERE m.project_id=$1 AND m.plugin_id=$2 AND m.conversation_id=c.id AND m.kind='incoming'
    AND m.seq>coalesce(r.seen_seq,0)),
  coalesce((SELECT m.body FROM site_plugin_messages m WHERE m.project_id=$1 AND m.plugin_id=$2 AND m.conversation_id=c.id
   AND m.kind IN ('incoming','outgoing') ORDER BY seq DESC LIMIT 1),'')
  FROM site_plugin_threads c LEFT JOIN site_plugin_reads r ON r.project_id=c.project_id AND r.plugin_id=c.plugin_id AND r.conversation_id=c.id AND r.user_id=$3
  WHERE c.project_id=$1 AND c.plugin_id=$2 AND c.status IS NOT NULL ORDER BY c.updated_at DESC,c.id`, c.scope.Project, c.plugin, c.scope.User)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []chatSummary{}
	for rows.Next() {
		var v chatSummary
		var tags []byte
		if err = rows.Scan(&v.ID, &v.Name, &v.Email, &tags, &v.Status, &v.Assignee, &v.Version, &v.Waiting, &v.UpdatedAt, &v.Unread, &v.LastMessage); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(tags, &v.Tags); err != nil {
			return nil, err
		}
		v.ContactID = v.ID
		out = append(out, v)
	}
	return out, rows.Err()
}

func (c *siteThread) history() (any, error) {
	query := "SELECT " + chatMessageFields + " FROM site_plugin_messages WHERE project_id=$1 AND plugin_id=$2 AND conversation_id=$3"
	if c.scope.User == "" {
		query += " AND kind IN ('incoming','outgoing')"
	}
	rows, err := c.tx.Query(query+" ORDER BY seq", c.scope.Project, c.plugin, c.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []chatMessage{}
	for rows.Next() {
		var m chatMessage
		if err = m.scan(rows); err != nil {
			return nil, err
		}
		if c.scope.User == "" {
			m.Seq = 0
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (c *siteThread) insert(p chatPost, activity string) (chatMessage, error) {
	var m chatMessage
	err := m.scan(c.tx.QueryRow(`INSERT INTO site_plugin_messages(project_id,plugin_id,conversation_id,id,kind,body,user_id,author,client_id,activity)
  VALUES($1,$2,$3,$4,$5,$6,nullif($7,''),$8,nullif($9,''),$10) RETURNING `+chatMessageFields,
		c.scope.Project, c.plugin, c.id, newID(), p.Kind, p.Body, c.scope.User, c.author, p.ClientID, activity))
	return m, err
}

func (c *siteThread) save(action string) error {
	takeover := c.scope.User != "" && (action == "claim" || action == "assign" || action == "outgoing" || action == "reopen")
	return c.tx.QueryRow(`UPDATE site_plugin_threads SET status=$4,assignee_id=nullif($5,''),version=version+1,updated_at=clock_timestamp(),
  bot_paused=bot_paused OR ($7 AND EXISTS(SELECT FROM site_bot_settings WHERE project_id=$1 AND plugin_id=$2 AND mode='auto')),
  bot_revision=bot_revision+CASE WHEN $7 OR $6='close' THEN 1 ELSE 0 END,
  waiting_since=CASE WHEN $6='incoming' THEN coalesce(waiting_since,clock_timestamp()) WHEN $6 IN ('outgoing','close') THEN NULL ELSE waiting_since END
  WHERE project_id=$1 AND plugin_id=$2 AND id=$3 RETURNING version`, c.scope.Project, c.plugin, c.id, c.status, c.assignee, action, takeover).Scan(&c.version)
}

func (a *App) commitSiteChat(c *siteThread, event string) error {
	var err error
	if c.scope.User == "" || event == "read" {
		err = signal(c.tx, c.scope.Project)
	} else {
		err = record(c.tx, c.scope, "site_plugin."+event, strings.Join([]string{c.plugin, c.id, c.assignee}, " "))
	}
	if err != nil {
		return err
	}
	if err = c.tx.Commit(); err == nil {
		a.changed(c.scope.Project)
	}
	return err
}

func (c *siteThread) markRead(seq *int64) error {
	if seq != nil && *seq < 0 {
		return problem(400, "Invalid sequence")
	}
	_, err := c.tx.Exec(`INSERT INTO site_plugin_reads(project_id,plugin_id,conversation_id,user_id,seen_seq)
 SELECT $1,$2,$3,$4,coalesce(max(seq),0) FROM site_plugin_messages WHERE project_id=$1 AND plugin_id=$2 AND conversation_id=$3
 AND ($5::bigint IS NULL OR seq<=$5)
 ON CONFLICT(project_id,plugin_id,conversation_id,user_id) DO UPDATE SET seen_seq=greatest(site_plugin_reads.seen_seq,excluded.seen_seq)`, c.scope.Project, c.plugin, c.id, c.scope.User, seq)
	return err
}

func (a *App) postSiteMessage(r *http.Request, c *siteThread) (any, error) {
	visitor := c.scope.User == ""
	var p chatPost
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if err := p.normalize(visitor); err != nil {
		return nil, err
	}
	var prior chatMessage
	err := prior.scan(c.tx.QueryRow(`SELECT `+chatMessageFields+` FROM site_plugin_messages WHERE project_id=$1 AND plugin_id=$2 AND conversation_id=$3
  AND coalesce(user_id,'')=$4 AND client_id=$5`, c.scope.Project, c.plugin, c.id, c.scope.User, p.ClientID))
	if err == nil {
		if prior.Body != p.Body || prior.Kind != p.Kind {
			return nil, problem(409, "Request ID already used")
		}
		if visitor {
			prior.Seq = 0
		}
		return prior, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	switch p.Kind {
	case "incoming":
		if c.status == "" || c.status == "closed" {
			c.status, c.assignee = "unassigned", ""
		}
	case "outgoing":
		if c.status == "closed" {
			return nil, problem(409, "Reopen this conversation first")
		}
		if c.assignee != "" && c.assignee != c.scope.User {
			return nil, problem(409, "Assigned to another agent")
		}
		c.status, c.assignee = "open", c.scope.User
	}
	m, err := c.insert(p, "")
	if err != nil {
		return nil, err
	}
	if visitor {
		m.Seq = 0
		if c.status == "unassigned" {
			if _, err = c.route(); err != nil {
				return nil, err
			}
		}
	} else if p.Kind == "outgoing" {
		if err = c.markRead(&m.Seq); err != nil {
			return nil, err
		}
	}
	if err = c.save(p.Kind); err != nil {
		return nil, err
	}
	if visitor {
		if err = c.runPluginRules(m); err != nil {
			return nil, err
		}
		if err = c.queueSiteBot(m); err != nil {
			return nil, err
		}
	}
	return m, a.commitSiteChat(c, p.Kind)
}

func (a *App) siteAction(r *http.Request, c *siteThread) (any, error) {
	var cmd chatCommand
	if err := decode(r, &cmd); err != nil {
		return nil, err
	}
	if cmd.Action == "read" {
		if err := c.markRead(cmd.Seen); err != nil {
			return nil, err
		}
		return result{"version": c.version, "status": c.status}, a.commitSiteChat(c, "read")
	}
	if c.version != cmd.Version {
		return nil, problem(409, "Conversation changed")
	}
	if c.assignee != "" && c.assignee != c.scope.User && c.scope.Role != "owner" {
		return nil, problem(409, "Assigned to another agent")
	}
	if (c.status == "closed") != (cmd.Action == "reopen") {
		return nil, problem(409, "Conversation changed")
	}
	var subject string
	switch cmd.Action {
	case "claim":
		if c.status != "unassigned" {
			return nil, problem(409, "Conversation changed")
		}
		c.status, c.assignee = "open", c.scope.User
	case "reopen":
		c.status, c.assignee = "open", c.scope.User
	case "assign":
		if cmd.Assignee == "" || !chatText(cmd.Assignee, 128) {
			return nil, problem(400, "Invalid assignee")
		}
		name, _, err := c.member(cmd.Assignee)
		if err == sql.ErrNoRows {
			return nil, problem(404, "Member not found")
		}
		if err != nil {
			return nil, err
		}
		c.status, c.assignee, subject = "open", cmd.Assignee, name
	case "unassign":
		c.status, c.assignee = "unassigned", ""
	case "close":
		c.status = "closed"
		if _, err := c.tx.Exec(`INSERT INTO site_plugin_closures(project_id,plugin_id,conversation_id,id,version)
   VALUES($1,$2,$3,$4,$5)`, c.scope.Project, c.plugin, c.id, newID(), c.version+1); err != nil {
			return nil, err
		}
	default:
		return nil, problem(400, "Invalid action")
	}
	if _, err := c.insert(chatPost{Kind: "activity", Body: subject}, cmd.Action); err != nil {
		return nil, err
	}
	if err := c.save(cmd.Action); err != nil {
		return nil, err
	}
	return result{"version": c.version, "status": c.status}, a.commitSiteChat(c, cmd.Action)
}

// The caller holds this plugin's row lock, so each queue advances its own
// round-robin cursor exactly once for each successful assignment.
func (c *siteThread) route() (bool, error) {
	var id, name string
	err := c.tx.QueryRow(`SELECT b.user_id,u.name FROM site_plugin_bindings b
  JOIN site_plugins p ON p.project_id=b.project_id AND p.id=b.plugin_id
  JOIN members m ON m.project_id=b.project_id AND m.user_id=b.user_id AND m.role='agent'
  JOIN users u ON u.id=m.user_id WHERE b.project_id=$1 AND b.plugin_id=$2 AND b.receiving
  AND website_agent_ready(b.project_id,b.user_id)
  ORDER BY (b.user_id>p.last_user_id) DESC,b.user_id LIMIT 1 FOR SHARE OF m,b SKIP LOCKED`, c.scope.Project, c.plugin).Scan(&id, &name)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	c.status, c.assignee = "open", id
	if _, err = c.tx.Exec("UPDATE site_plugins SET last_user_id=$3 WHERE project_id=$1 AND id=$2", c.scope.Project, c.plugin, id); err != nil {
		return false, err
	}
	activity := *c
	activity.author, activity.scope.User = "System", ""
	_, err = activity.insert(chatPost{Kind: "activity", Body: name}, "assign")
	return err == nil, err
}

func distributeSitePlugin(tx *sql.Tx, s Scope, plugin string) (int, error) {
	var id string
	err := tx.QueryRow("SELECT id FROM site_plugins WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE", s.Project, plugin).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, problem(404, "Plugin not found")
	}
	if err != nil {
		return 0, err
	}
	rows, err := tx.Query(`SELECT id FROM site_plugin_threads WHERE project_id=$1 AND plugin_id=$2 AND status='unassigned'
  ORDER BY coalesce(waiting_since,updated_at),id LIMIT 100 FOR UPDATE SKIP LOCKED`, s.Project, plugin)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		if err = rows.Scan(&id); err != nil {
			return 0, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	for i, id := range ids {
		c := siteThread{tx: tx, scope: s, plugin: plugin, id: id}
		if assigned, err := c.route(); err != nil || !assigned {
			return i, err
		}
		if err = c.save("assign"); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}
