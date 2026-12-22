package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type messageTemplateProvider interface {
	Submit(ctx context.Context, account HostedAccount, requestID string, draft messageDraft) (remoteID string, err error)
	Review(ctx context.Context, account HostedAccount, remoteID string) (status string, err error)
}

type messageButton struct {
	Kind  string `json:"kind"`
	Text  string `json:"text"`
	Value string `json:"value"`
}
type messageDraft struct {
	Name       string          `json:"name"`
	Provider   string          `json:"provider"`
	Space      string          `json:"space_id"`
	Account    string          `json:"account"`
	Phone      string          `json:"phone"`
	Category   string          `json:"category"`
	Language   string          `json:"language"`
	Tags       []string        `json:"tags"`
	HeaderType string          `json:"header_type"`
	Header     string          `json:"header"`
	Body       string          `json:"body"`
	Examples   []string        `json:"examples"`
	Footer     string          `json:"footer"`
	ButtonType string          `json:"button_type"`
	Buttons    []messageButton `json:"buttons"`
}

var (
	messageName        = regexp.MustCompile("^[a-z0-9_]{1,128}$")
	messagePhone       = regexp.MustCompile(`^\+?[1-9][0-9]{5,14}$`)
	messageCode        = regexp.MustCompile("^[a-z]{2,3}([_-]([A-Z]{2}|[A-Z][a-z]{3}))?$")
	messagePlaceholder = regexp.MustCompile(`\{\{([1-9][0-9]?)\}\}`)
	messageRequest     = regexp.MustCompile("^[a-zA-Z0-9_-]{8,128}$")
)

func messageLine(text string, max int) bool {
	return utf8.RuneCountInString(text) <= max && strings.IndexFunc(text, unicode.IsControl) == -1 && !strings.ContainsAny(text, "{}")
}

func (d *messageDraft) validate() error {
	bad := problem(400, "Invalid message template")
	d.Name = strings.TrimSpace(d.Name)
	d.Provider = strings.TrimSpace(d.Provider)
	d.Account = strings.TrimSpace(d.Account)
	d.Phone = strings.TrimSpace(d.Phone)
	d.Space = strings.TrimSpace(d.Space)
	if !messageName.MatchString(d.Name) || !messageCode.MatchString(d.Language) || d.Category != "marketing" && d.Category != "utility" ||
		!messageLine(d.Provider, 80) || !messageLine(d.Account, 100) || !messageLine(d.Space, 80) || d.Phone != "" && !messagePhone.MatchString(d.Phone) {
		return bad
	}
	if len(d.Tags) > 20 {
		return bad
	}
	for i, v := range d.Tags {
		tag := strings.TrimSpace(v)
		if tag == "" || !messageLine(tag, 40) || strings.ContainsAny(tag, ",，") || slices.Contains(d.Tags[:i], tag) {
			return bad
		}
		d.Tags[i] = tag
	}
	switch d.HeaderType {
	case "text":
		if strings.TrimSpace(d.Header) == "" || !messageLine(d.Header, 60) {
			return bad
		}
	case "none", "image", "video", "document":
		if d.Header != "" {
			return bad
		}
	default:
		return bad
	}
	if !messageLine(d.Footer, 60) || strings.TrimSpace(d.Body) == "" || utf8.RuneCountInString(d.Body) > 1024 || strings.ContainsRune(d.Body, 0) {
		return bad
	}
	count := 0
	for _, line := range strings.Split(d.Body, "\n") {
		rest := messagePlaceholder.ReplaceAllString(line, "")
		if strings.ContainsAny(rest, "{}") || strings.TrimSpace(line) != "" && strings.TrimSpace(rest) == "" {
			return bad
		}
		for _, match := range messagePlaceholder.FindAllStringSubmatch(line, -1) {
			n, _ := strconv.Atoi(match[1])
			if n > count+1 {
				return bad
			}
			count = max(count, n)
		}
	}
	if len(d.Examples) != count {
		return bad
	}
	for _, v := range d.Examples {
		if strings.TrimSpace(v) == "" || !messageLine(v, 160) {
			return bad
		}
	}
	switch d.ButtonType {
	case "none":
		if len(d.Buttons) > 0 {
			return bad
		}
	case "cta":
		if len(d.Buttons) < 1 || len(d.Buttons) > 2 {
			return bad
		}
	case "quick_reply":
		if len(d.Buttons) < 1 || len(d.Buttons) > 3 {
			return bad
		}
	default:
		return bad
	}
	seen := map[string]bool{}
	for _, b := range d.Buttons {
		if !messageLine(b.Text, 25) || strings.TrimSpace(b.Text) == "" || !messageLine(b.Value, 1024) {
			return bad
		}
		if d.ButtonType == "quick_reply" {
			key := strings.ToLower(strings.TrimSpace(b.Text))
			if b.Kind != "reply" || b.Value != "" || seen[key] {
				return bad
			}
			seen[key] = true
			continue
		}
		if seen[b.Kind] {
			return bad
		}
		seen[b.Kind] = true
		switch b.Kind {
		case "url":
			u, err := url.Parse(b.Value)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
				return bad
			}
		case "phone":
			if !messagePhone.MatchString(b.Value) {
				return bad
			}
		default:
			return bad
		}
	}
	return nil
}

func (a *App) messageTemplateRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/message-templates"
	a.project(m, "GET "+root, a.listMessageTemplates)
	a.project(m, "POST "+root, a.writeMessageTemplate)
	a.project(m, "PATCH "+root+"/{id}", a.writeMessageTemplate)
	a.project(m, "DELETE "+root, a.writeMessageTemplate)
}

func (a *App) listMessageTemplates(r *http.Request, s Scope) (any, error) {
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = campaignZone(r, tx, s); err != nil {
		return nil, err
	}
	q := r.URL.Query()
	page := 1
	if q.Has("page") {
		page, _ = strconv.Atoi(q.Get("page"))
	}
	status := q.Get("status")
	if page < 1 || page > 1000000 || !slices.Contains([]string{"", "draft", "pending", "approved", "rejected", "paused", "disabled"}, status) {
		return nil, problem(400, "Invalid filters")
	}
	args := []any{s.Project, status}
	for _, key := range []string{"provider", "space_id", "account", "q"} {
		value := strings.TrimSpace(q.Get(key))
		if utf8.RuneCountInString(value) > 160 || strings.ContainsRune(value, 0) {
			return nil, problem(400, "Invalid filters")
		}
		args = append(args, value)
	}
	var data json.RawMessage
	err = tx.QueryRowContext(r.Context(), `WITH matched AS (
  SELECT m.id,m.template,m.version,m.status,m.created_at,m.updated_at,u.name AS author
  FROM message_templates m JOIN users u ON u.id=m.created_by
  WHERE m.project_id=$1 AND m.deleted_at IS NULL AND ($2::text='' OR m.status=$2)
  AND ($3::text='' OR strpos(lower(m.template->>'provider'),lower($3))>0)
  AND ($4::text='' OR m.template->>'space_id'=$4)
  AND ($5::text='' OR strpos(lower(m.template->>'account'),lower($5))>0 OR strpos(m.template->>'phone',$5)>0)
  AND ($6::text='' OR strpos(lower(concat_ws(' ',m.template->>'name',m.template->>'body',m.template->>'tags')),lower($6))>0)
 ), page AS (SELECT * FROM matched ORDER BY updated_at DESC,id LIMIT 20 OFFSET $7)
 SELECT json_build_object('items',COALESCE((SELECT json_agg(page) FROM page),'[]'),'total',(SELECT count(*) FROM matched),'provider_ready',false)`,
		append(args, (page-1)*20)...).Scan(&data)
	if err != nil {
		return nil, err
	}
	return data, tx.Commit()
}

func (a *App) writeMessageTemplate(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = campaignZone(r, tx, s); err != nil {
		return nil, err
	}
	changed := problem(409, "Message template changed or locked")
	id := r.PathValue("id")
	if r.Method == "DELETE" {
		var p struct {
			Items []struct {
				ID      string
				Version int
			}
		}
		if err = decode(r, &p); err != nil {
			return nil, err
		}
		if len(p.Items) == 0 || len(p.Items) > 100 {
			return nil, problem(400, "Invalid selection")
		}
		slices.SortFunc(p.Items, func(a, b struct {
			ID      string
			Version int
		}) int { return strings.Compare(a.ID, b.ID) })
		for i, v := range p.Items {
			if !messageRequest.MatchString(v.ID) || v.Version < 1 || i > 0 && p.Items[i-1].ID == v.ID {
				return nil, problem(400, "Invalid selection")
			}
			var deleted string
			err = tx.QueryRowContext(ctx, `UPDATE message_templates SET deleted_at=clock_timestamp(),template=NULL,version=version+1
    WHERE project_id=$1 AND id=$2 AND version=$3 AND status='draft' AND deleted_at IS NULL RETURNING id`, s.Project, v.ID, v.Version).Scan(&deleted)
			if err == sql.ErrNoRows {
				return nil, changed
			}
			if err != nil {
				return nil, err
			}
			if err = record(tx, s, "message_template.deleted", deleted); err != nil {
				return nil, err
			}
		}
	} else {
		var p struct {
			Request  string       `json:"request_id"`
			Template messageDraft `json:"template"`
			Version  int          `json:"version"`
		}
		if err = decode(r, &p); err != nil {
			return nil, err
		}
		if err = p.Template.validate(); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(p.Template)
		if err != nil {
			return nil, err
		}
		action := "message_template.created"
		if r.Method == "POST" {
			if p.Version != 0 || !messageRequest.MatchString(p.Request) {
				return nil, problem(400, "Invalid request ID")
			}
			err = tx.QueryRowContext(ctx, `INSERT INTO message_templates(project_id,id,created_by,request_id,template)
    VALUES($1,$2,$3,$4,$5) ON CONFLICT(project_id,created_by,request_id) DO NOTHING RETURNING id`, s.Project, newID(), s.User, p.Request, raw).Scan(&id)
			if err == sql.ErrNoRows {
				err = tx.QueryRowContext(ctx, `SELECT id FROM message_templates WHERE project_id=$1 AND created_by=$2 AND request_id=$3 AND template=$4::jsonb AND deleted_at IS NULL`, s.Project, s.User, p.Request, raw).Scan(&id)
				if err == nil {
					return result{"id": id}, nil
				}
			}
		} else {
			if p.Version < 1 || p.Request != "" {
				return nil, problem(400, "Invalid template version")
			}
			action = "message_template.updated"
			err = tx.QueryRowContext(ctx, `UPDATE message_templates SET template=$4,version=version+1,updated_at=clock_timestamp()
    WHERE project_id=$1 AND id=$2 AND version=$3 AND status='draft' AND deleted_at IS NULL RETURNING id`, s.Project, id, p.Version, raw).Scan(&id)
		}
		if err == sql.ErrNoRows {
			return nil, changed
		}
		if err != nil {
			return nil, err
		}
		if err = record(tx, s, action, id); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return result{"id": id}, nil
}
