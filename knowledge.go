package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

func (a *App) knowledgeRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/knowledge"
	a.project(m, "GET "+root, a.searchKnowledge)
	a.project(m, "POST "+root, a.writeKnowledge)
	a.project(m, "PUT "+root+"/{entry}", a.writeKnowledge)
	a.project(m, "DELETE "+root+"/{entry}", a.writeKnowledge)
	a.project(m, "GET "+root+"/{entry}/versions", a.knowledgeVersions)
	a.project(m, "GET "+root+"/questions", a.listKnowledgeQuestions)
	a.project(m, "POST "+root+"/questions", a.submitKnowledge)
	a.project(m, "POST "+root+"/questions/{question}", a.reviewKnowledge)
	a.project(m, "POST "+root+"/questions/review", a.reviewKnowledgeBatch)
	m.HandleFunc("GET "+root+"/questions/export", func(w http.ResponseWriter, r *http.Request) {
		a.exportLog(w, r, a.questionExport)
	})
}

type knowledgeInput struct {
	Library string `json:"library"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Kind    string `json:"kind"`
	Enabled *bool  `json:"enabled"`
	Version int    `json:"version"`
}

func (k *knowledgeInput) normalize() bool {
	k.Title = strings.TrimSpace(k.Title)
	k.Library = strings.TrimSpace(k.Library)
	k.Body = strings.TrimSpace(k.Body)
	return validTitle(k.Library) && k.Title != "" && utf8.RuneCountInString(k.Title) <= 240 && utf8.RuneCountInString(k.Body) <= 16000 && !strings.ContainsRune(k.Title+k.Library+k.Body, 0)
}

func (a *App) knowledgeTx(r *http.Request, s Scope, owner bool, fn func(*sql.Tx) (any, error)) (any, error) {
	if owner && s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var role string
	err = tx.QueryRowContext(ctx, `SELECT role FROM members WHERE project_id=$1 AND user_id=$2 FOR SHARE`, s.Project, s.User).Scan(&role)
	if err == sql.ErrNoRows || err == nil && role != s.Role {
		return nil, problem(403, "Project access denied")
	}
	if err != nil {
		return nil, err
	}
	out, err := fn(tx)
	if err == sql.ErrNoRows {
		return nil, problem(409, "Knowledge item changed or removed")
	}
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		a.changed(s.Project)
	}
	return out, nil
}

func (a *App) searchKnowledge(r *http.Request, s Scope) (any, error) {
	q := r.URL.Query()
	query, library := strings.TrimSpace(q.Get("q")), strings.TrimSpace(q.Get("library"))
	page := 1
	if q.Has("page") {
		page, _ = strconv.Atoi(q.Get("page"))
	}
	if page < 1 || page > 1000000 || utf8.RuneCountInString(query) > 240 || utf8.RuneCountInString(library) > 64 || strings.ContainsRune(query+library, 0) {
		return nil, problem(400, "Invalid knowledge filters")
	}
	status, kind := q.Get("status"), q.Get("kind")
	if status == "" {
		status = "enabled"
	}
	if status != "enabled" && status != "disabled" || kind != "" && kind != "faq" && kind != "document" {
		return nil, problem(400, "Invalid knowledge filters")
	}
	owner := status == "disabled"
	source := `SELECT k.id,k.library,k.title,k.body,k.version,k.updated_at,k.kind,k.enabled,u.name AS editor
  FROM knowledge_entries k JOIN users u ON u.id=k.editor WHERE k.project_id=$1 AND k.enabled=$2 AND ($3::text='' OR k.kind=$3) AND ($4::text='' OR k.library=$4)`
	filters := []any{s.Project, !owner, kind, library}
	return a.knowledgeTx(r, s, owner, func(tx *sql.Tx) (any, error) {
		var payload json.RawMessage
		err := tx.QueryRowContext(r.Context(), `WITH matched AS (`+source+`
   AND NOT EXISTS(SELECT 1 FROM unnest($5::text[]) t WHERE strpos(lower(k.title),lower(t))=0 AND strpos(lower(k.body),lower(t))=0)
  ), results AS (SELECT * FROM matched ORDER BY lower(title)=lower($6) DESC,updated_at DESC,id LIMIT 20 OFFSET $7)
  SELECT json_build_object('items',COALESCE((SELECT json_agg(results) FROM results),'[]'),'total',(SELECT count(*) FROM matched))`,
			append(filters, strings.Fields(query), query, (page-1)*20)...).Scan(&payload)
		return payload, err
	})
}

func (a *App) knowledgeVersions(r *http.Request, s Scope) (any, error) {
	return a.knowledgeTx(r, s, true, func(tx *sql.Tx) (any, error) {
		var payload json.RawMessage
		err := tx.QueryRowContext(r.Context(), `SELECT COALESCE(json_agg(v),'[]') FROM (
  SELECT k.version,k.title,k.body,k.library,k.enabled,k.kind,k.updated_at,u.name AS editor FROM knowledge_versions k JOIN users u ON k.editor=u.id
  WHERE k.project_id=$1 AND k.id=$2 ORDER BY k.version DESC) v`, s.Project, r.PathValue("entry")).Scan(&payload)
		return payload, err
	})
}

func saveKnowledge(tx *sql.Tx, s Scope, id string, k knowledgeInput) (string, error) {
	var err error
	action := "knowledge.create"
	if id == "" {
		id = newID()
		_, err = tx.Exec(`INSERT INTO knowledge_entries(project_id,id,library,kind,title,body,enabled,editor)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, s.Project, id, k.Library, k.Kind, k.Title, k.Body, *k.Enabled, s.User)
	} else {
		action = "knowledge.update"
		err = tx.QueryRow(`UPDATE knowledge_entries SET library=$3,kind=$4,title=$5,body=$6,enabled=$7,editor=$8,version=version+1,updated_at=clock_timestamp()
   WHERE project_id=$1 AND id=$2 AND version=$9 RETURNING id`, s.Project, id, k.Library, k.Kind, k.Title, k.Body, *k.Enabled, s.User, k.Version).Scan(&id)
	}
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(`INSERT INTO knowledge_versions(project_id,id,version,library,kind,title,body,enabled,editor,updated_at)
 SELECT project_id,id,version,library,kind,title,body,enabled,editor,updated_at FROM knowledge_entries WHERE project_id=$1 AND id=$2`, s.Project, id)
	if err != nil {
		return "", err
	}
	return id, record(tx, s, action, id)
}

func (a *App) writeKnowledge(r *http.Request, s Scope) (any, error) {
	return a.knowledgeTx(r, s, true, func(tx *sql.Tx) (any, error) {
		var k knowledgeInput
		if err := decode(r, &k); err != nil {
			return nil, err
		}
		id := r.PathValue("entry")
		if r.Method == "DELETE" {
			if err := tx.QueryRow("DELETE FROM knowledge_entries WHERE project_id=$1 AND id=$2 AND version=$3 RETURNING id", s.Project, id, k.Version).Scan(&id); err != nil {
				return nil, err
			}
			return nil, record(tx, s, "knowledge.delete", id)
		}
		if !k.normalize() || k.Body == "" || k.Enabled == nil || k.Kind != "faq" && k.Kind != "document" || id == "" && k.Version != 0 || id != "" && k.Version < 1 {
			return nil, problem(400, "Invalid knowledge entry")
		}
		id, err := saveKnowledge(tx, s, id, k)
		return result{"id": id}, err
	})
}
