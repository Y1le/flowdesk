package main

import (
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func (a *App) broadcastTemplateRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/broadcast-templates"
	a.project(m, "GET "+root, a.listBroadcastTemplates)
	a.project(m, "POST "+root, a.writeBroadcastTemplate)
	a.project(m, "PATCH "+root+"/{id}", a.writeBroadcastTemplate)
	a.project(m, "DELETE "+root+"/{id}", a.writeBroadcastTemplate)
}

type broadcastTemplateInput struct {
	Category string `json:"category"`
	Language string `json:"language"`
	Disabled bool   `json:"disabled"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Request  string `json:"request_id,omitempty"`
	Version  int    `json:"version"`
}

type broadcastTemplate struct {
	broadcastTemplateInput
	ID         string    `json:"id"`
	References int       `json:"references"`
	Author     string    `json:"author"`
	Created    time.Time `json:"created_at"`
	Updated    time.Time `json:"updated_at"`
}

func (a *App) listBroadcastTemplates(r *http.Request, s Scope) (any, error) {
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = campaignZone(r, tx, s); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT b.id,b.title,b.body,b.version,u.name,b.created_at,b.updated_at,b.category,b.language,b.disabled,
    (SELECT count(*) FROM campaign_drafts d WHERE d.project_id=b.project_id AND d.variants @> jsonb_build_array(jsonb_build_object('id',b.id)))
  FROM broadcast_templates b JOIN users u ON u.id=b.created_by
  WHERE b.project_id=$1 AND b.deleted_at IS NULL
  AND ($2='' OR strpos(lower(b.title),lower($2))>0 OR strpos(lower(b.body),lower($2))>0 OR strpos(lower(u.name),lower($2))>0)
  ORDER BY b.updated_at DESC,b.id`, s.Project, strings.TrimSpace(r.URL.Query().Get("q")))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []broadcastTemplate{}
	for rows.Next() {
		var row broadcastTemplate
		if err = rows.Scan(&row.ID, &row.Title, &row.Body, &row.Version, &row.Author, &row.Created, &row.Updated, &row.Category, &row.Language, &row.Disabled, &row.References); err != nil {
			return nil, err
		}
		list = append(list, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return list, tx.Commit()
}

func (a *App) writeBroadcastTemplate(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	id := r.PathValue("id")
	var v broadcastTemplateInput
	if r.Method == http.MethodDelete {
		n, err := strconv.Atoi(r.URL.Query().Get("version"))
		if err != nil || n <= 0 {
			return nil, problem(400, "Version required")
		}
		v.Version = n
	} else {
		if err := decode(r, &v); err != nil {
			return nil, err
		}
		v.Title = strings.TrimSpace(v.Title)
		v.Body = strings.TrimSpace(v.Body)
		v.Request = strings.TrimSpace(v.Request)
		if v.Category == "" {
			v.Category = "marketing"
		}
		if v.Language == "" {
			v.Language = "zh-Hans"
		}
		switch v.Category {
		case "marketing", "promotion", "return", "notice":
		default:
			return nil, problem(400, "Invalid category")
		}
		if !templateLanguage.MatchString(v.Language) || !validBroadcastBody(v.Body) {
			return nil, problem(400, "Invalid template variable or language")
		}
		if v.Title == "" || v.Body == "" || utf8.RuneCountInString(v.Title) > 128 || utf8.RuneCountInString(v.Body) > 4096 ||
			strings.ContainsRune(v.Title+v.Body+v.Request, 0) ||
			(id == "" && (v.Request == "" || len(v.Request) > 128 || v.Version != 0)) || (id != "" && v.Version <= 0) {
			return nil, problem(400, "Invalid template")
		}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = campaignZone(r, tx, s); err != nil {
		return nil, err
	}
	var action string
	switch r.Method {
	case http.MethodPost:
		action = "broadcast_template.created"
		err = tx.QueryRowContext(ctx, `INSERT INTO broadcast_templates(project_id,id,created_by,request_id,title,body,category,language,disabled)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(project_id,created_by,request_id) DO NOTHING RETURNING id`,
			s.Project, newID(), s.User, v.Request, v.Title, v.Body, v.Category, v.Language, v.Disabled).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			err = tx.QueryRowContext(ctx, `SELECT id FROM broadcast_templates WHERE project_id=$1 AND created_by=$2 AND request_id=$3 AND title=$4 AND body=$5 AND category=$6 AND language=$7 AND disabled=$8 AND deleted_at IS NULL`,
				s.Project, s.User, v.Request, v.Title, v.Body, v.Category, v.Language, v.Disabled).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, problem(409, "Template changed")
			}
			return result{"id": id}, err
		}
	case http.MethodPatch:
		action = "broadcast_template.updated"
		err = tx.QueryRowContext(ctx, `UPDATE broadcast_templates SET title=$4,body=$5,category=$6,language=$7,disabled=$8,updated_at=clock_timestamp(),version=version+1
 WHERE project_id=$1 AND id=$2 AND version=$3 AND deleted_at IS NULL RETURNING id`, s.Project, id, v.Version, v.Title, v.Body, v.Category, v.Language, v.Disabled).Scan(&id)
	case http.MethodDelete:
		action = "broadcast_template.deleted"
		// Keep the request key so a late create retry cannot resurrect a deleted template.
		err = tx.QueryRowContext(ctx, `UPDATE broadcast_templates SET deleted_at=clock_timestamp(),title=NULL,body=NULL,version=version+1
 WHERE project_id=$1 AND id=$2 AND version=$3 AND deleted_at IS NULL RETURNING id`, s.Project, id, v.Version).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(409, "Template changed")
	}
	if err != nil {
		return nil, uniqueErr(err)
	}
	if err = record(tx, s, action, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return result{"id": id}, nil
}

var templateLanguage = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z]{2}|-[A-Z][a-z]{3})?$`)
var templateVariable = regexp.MustCompile(`\{\{\s*(nickname|remarkName)\s*\|\|\s*"([^"{}\r\n]+)"\s*\}\}`)

func validBroadcastBody(body string) bool {
	for _, v := range templateVariable.FindAllStringSubmatch(body, -1) {
		if strings.TrimSpace(v[2]) == "" {
			return false
		}
	}
	rest := templateVariable.ReplaceAllString(body, "")
	return !strings.Contains(rest, "{{") && !strings.Contains(rest, "}}")
}
