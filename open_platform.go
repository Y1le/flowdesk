package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

var openEvents = []string{"message.received", "message.sent", "message.result", "comment.received", "comment.replied", "call.updated", "conversation.assigned", "conversation.closed", "contact.updated", "stage.changed", "channel.status", "channel.offline"}

type openPlatform struct {
	*App
	key       []byte
	approved  []string
	transport http.RoundTripper
}
type openHook struct {
	Label       string   `json:"label"`
	Destination string   `json:"destination"`
	Events      []string `json:"events"`
	Enabled     bool     `json:"enabled"`
}
type openConfig struct {
	Name    string     `json:"name"`
	Enabled bool       `json:"enabled"`
	Scopes  []string   `json:"scopes"`
	Hooks   []openHook `json:"hooks"`
	Version int        `json:"version"`
}

func newOpenPlatform(a *App) *openPlatform {
	p := &openPlatform{App: a}
	raw, e := hex.DecodeString(os.Getenv("FLOWDESK_OPENAPI_KEY"))
	if e == nil && len(raw) == 32 {
		p.key = raw
	}
	for _, dest := range strings.Split(os.Getenv("FLOWDESK_CALLBACK_URLS"), ",") {
		dest = strings.TrimSpace(dest)
		u, e := url.Parse(dest)
		if e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" && u.RawQuery == "" && len(dest) <= 500 && !slices.Contains(p.approved, dest) {
			p.approved = append(p.approved, dest)
		}
	}
	return p
}

func (a *App) openPlatformRoutes(m *http.ServeMux) { newOpenPlatform(a).routes(m) }
func (p *openPlatform) routes(m *http.ServeMux) {
	const base = "/api/projects/{project}/open-platform"
	p.project(m, "GET "+base, p.list)
	p.project(m, "POST "+base, p.save)
	p.project(m, "PUT "+base+"/{client}", p.save)
	p.project(m, "POST "+base+"/{client}/{action}", p.change)
	p.public(m, "GET /api/open/v1/{resource}", p.read)
}
func openMAC(key []byte, data string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return hex.EncodeToString(mac.Sum(nil))
}
func (p *openPlatform) secret(id, generation, kind string) string {
	return openMAC(p.key, kind+"\n"+id+"\n"+generation)
}
func (p *openPlatform) issued(id, gen string) result {
	return result{"id": id, "secret": p.secret(id, gen, "read"), "webhook_secret": p.secret(id, gen, "notify")}
}
func (p *openPlatform) list(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var clients, logs json.RawMessage
	err := p.db.QueryRowContext(r.Context(), `SELECT
 coalesce((SELECT json_agg(t) FROM (SELECT id,name,version,enabled,scopes,updated_at,
 coalesce((SELECT json_agg(json_build_object('label',label,'destination',destination,'enabled',enabled,'events',events) ORDER BY label) FROM open_hooks WHERE client_id=c.id),'[]') hooks,
 (SELECT count(*) FROM open_requests WHERE client_id=c.id AND received_at>now()-interval '1 minute') usage
 FROM open_clients c WHERE project_id=$1 ORDER BY updated_at DESC) t),'[]'),
 coalesce((SELECT json_agg(h) FROM (SELECT id::text,client_id,label,event,state,attempts,status,created_at,due FROM open_deliveries
 WHERE project_id=$1 ORDER BY created_at DESC,id DESC LIMIT 100) h),'[]')`, s.Project).Scan(&clients, &logs)
	if err != nil {
		return nil, err
	}
	return result{"items": clients, "events": openEvents, "logs": logs, "ready": len(p.key) == 32, "destinations": append([]string{}, p.approved...)}, nil
}

func openSubset(input, allowed []string) bool {
	for i, item := range input {
		if !slices.Contains(allowed, item) || slices.Contains(input[:i], item) {
			return false
		}
	}
	return true
}
func (p *openPlatform) save(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	if len(p.key) != 32 {
		return nil, problem(503, "Open API key unavailable")
	}
	var c openConfig
	if err := decode(r, &c); err != nil {
		return nil, err
	}
	c.Name = strings.TrimSpace(c.Name)
	id := r.PathValue("client")
	if !validTitle(c.Name) || c.Scopes == nil || !openSubset(c.Scopes, []string{"contacts", "conversations", "messages", "events"}) || len(c.Hooks) > 12 || c.Hooks == nil || id == "" && c.Version != 0 {
		return nil, problem(400, "Invalid app settings")
	}
	labels, urls := map[string]bool{}, map[string]bool{}
	for i := range c.Hooks {
		h := &c.Hooks[i]
		h.Label = strings.TrimSpace(h.Label)
		if !validTitle(h.Label) || urls[h.Destination] || labels[h.Label] || !slices.Contains(p.approved, h.Destination) || h.Events == nil || !openSubset(h.Events, openEvents) {
			return nil, problem(400, "Invalid callback group")
		}
		labels[h.Label] = true
		urls[h.Destination] = true
	}
	tx, err := p.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	out := result{}
	if id == "" {
		id = newID()
		gen := newID()
		_, err = tx.Exec("INSERT INTO open_clients(id,project_id,name,enabled,scopes,generation) VALUES($1,$2,$3,$4,$5,$6)", id, s.Project, c.Name, c.Enabled, c.Scopes, gen)
		out = p.issued(id, gen)
	} else {
		var v int
		err = tx.QueryRow("UPDATE open_clients SET name=$1,enabled=$2,scopes=$3,version=version+1,updated_at=now() WHERE project_id=$4 AND id=$5 AND version=$6 RETURNING version", c.Name, c.Enabled, c.Scopes, s.Project, id, c.Version).Scan(&v)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(409, "App changed")
		}
		if err == nil {
			_, err = tx.Exec("DELETE FROM open_hooks WHERE client_id=$1", id)
		}
		out = result{"id": id, "version": v}
	}
	if err != nil {
		return nil, uniqueErr(err)
	}
	for _, h := range c.Hooks {
		if _, err = tx.Exec("INSERT INTO open_hooks(client_id,label,destination,enabled,events) VALUES($1,$2,$3,$4,$5)", id, h.Label, h.Destination, h.Enabled, h.Events); err != nil {
			return nil, err
		}
	}
	return p.commit(tx, s, id, "saved", out)
}
func (p *openPlatform) change(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var body struct{ Version int }
	if e := decode(r, &body); e != nil {
		return nil, e
	}
	id, action := r.PathValue("client"), r.PathValue("action")
	tx, e := p.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var gen string
	out := result{"id": id}
	switch action {
	case "disable":
		e = tx.QueryRow("UPDATE open_clients SET enabled=false,version=version+1,updated_at=now() WHERE project_id=$1 AND id=$2 AND version=$3 RETURNING generation", s.Project, id, body.Version).Scan(&gen)
	case "rotate":
		if len(p.key) != 32 {
			return nil, problem(503, "Open API key unavailable")
		}
		e = tx.QueryRow("UPDATE open_clients SET generation=$4,version=version+1,updated_at=now() WHERE project_id=$1 AND id=$2 AND version=$3 RETURNING generation", s.Project, id, body.Version, newID()).Scan(&gen)
		out = p.issued(id, gen)
	default:
		return nil, problem(404, "Unknown action")
	}
	if errors.Is(e, sql.ErrNoRows) {
		return nil, problem(409, "App changed")
	}
	if e != nil {
		return nil, e
	}
	return p.commit(tx, s, id, action, out)
}
func (p *openPlatform) commit(tx *sql.Tx, s Scope, id, action string, out result) (any, error) {
	if _, err := tx.Exec("UPDATE open_deliveries SET state='cancelled' WHERE client_id=$1 AND state IN ('queued','retry','sending')", id); err != nil {
		return nil, err
	}
	if err := record(tx, s, "open."+action, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	p.changed(s.Project)
	return out, nil
}

func (p *openPlatform) read(r *http.Request) (any, error) {
	scope := r.PathValue("resource")
	queries := map[string]string{
		"contacts":      "SELECT id,name,email,tags,stage_id,created_at FROM chat_contacts WHERE project_id=$1 AND id>$2 ORDER BY id LIMIT 100",
		"conversations": "SELECT id,contact_id,status,archived,updated_at FROM chat_conversations WHERE project_id=$1 AND id>$2 ORDER BY id LIMIT 100",
		"messages":      "SELECT id,conversation_id,kind,body,created_at FROM chat_messages WHERE project_id=$1 AND id>$2 AND kind IN ('incoming','outgoing') ORDER BY id LIMIT 100",
	}
	q, ok := queries[scope]
	if !ok {
		return nil, problem(404, "Unknown resource")
	}
	now := time.Now().Unix()
	id, stamp, nonce, sign := r.Header.Get("X-App-ID"), r.Header.Get("X-Timestamp"), r.Header.Get("X-Nonce"), r.Header.Get("X-Signature")
	ts, err := strconv.ParseInt(stamp, 10, 64)
	deny := problem(401, "Invalid signature")
	if err != nil || len(p.key) != 32 || ts < now-300 || ts > now+300 || len(id) != 32 || len(nonce) < 16 || len(nonce) > 80 || len(sign) != 64 || r.Method != "GET" {
		return nil, deny
	}
	tx, err := p.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var project, gen string
	var granted bool
	err = tx.QueryRow("SELECT project_id,generation,$2=ANY(scopes) FROM open_clients WHERE id=$1 AND enabled FOR UPDATE", id, scope).Scan(&project, &gen, &granted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, deny
	}
	if err != nil {
		return nil, err
	}
	data := "GET\n" + r.URL.RequestURI() + "\n" + stamp + "\n" + nonce
	if !hmac.Equal([]byte(sign), []byte(openMAC([]byte(p.secret(id, gen, "read")), data))) {
		return nil, deny
	}
	if !granted {
		return nil, problem(403, "Missing application scope")
	}
	var n int
	if err = tx.QueryRow("SELECT count(*) FROM open_requests WHERE client_id=$1 AND received_at>now()-interval '1 minute'", id).Scan(&n); err != nil {
		return nil, err
	}
	if n >= 120 {
		return nil, problem(429, "Rate limited")
	}
	res, err := tx.Exec("INSERT INTO open_requests(client_id,nonce) VALUES($1,$2) ON CONFLICT DO NOTHING", id, nonce)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, problem(409, "Request replay")
	}
	var rows json.RawMessage
	err = tx.QueryRow("SELECT coalesce(json_agg(x),'[]') FROM ("+q+") x", project, r.URL.Query().Get("after")).Scan(&rows)
	if err != nil {
		return nil, err
	}
	return rows, tx.Commit()
}

func openProviderEvent(ctx context.Context, tx *sql.Tx, project, event, subject, eventID string) error {
	if !slices.Contains(openEvents, event) || !chatText(eventID, 128) || !chatText(subject, 128) {
		return problem(400, "Invalid provider event")
	}
	_, err := tx.ExecContext(ctx, "SELECT open_emit($1,$2,$3,$4)", project, event, subject, "ext:"+eventID)
	return err
}
