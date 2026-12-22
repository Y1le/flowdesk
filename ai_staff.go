package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

func (a *App) aiStaffRoutes(m *http.ServeMux) { newAIService(a).staffRoutes(m) }
func (svc *aiService) staffRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/ai/staff"
	svc.project(m, "GET "+root, svc.listStaff)
	svc.project(m, "GET "+root+"/check", svc.checkStaff)
	svc.project(m, "POST "+root, svc.writeStaff)
	svc.project(m, "PUT "+root+"/{staff}", svc.writeStaff)
	svc.project(m, "DELETE "+root+"/{staff}", svc.writeStaff)
	svc.project(m, "POST "+root+"/{staff}/preview", svc.previewStaff)
	svc.project(m, "POST "+root+"/{staff}/debug", svc.debugStaff)
}

type staffProfile struct {
	Name         string   `json:"name"`
	Language     string   `json:"language"`
	Instructions string   `json:"instructions"`
	Handoff      string   `json:"handoff"`
	Libraries    []string `json:"libraries"`
	Enabled      bool     `json:"enabled"`
	Version      int      `json:"version"`
}

func (p *staffProfile) validate() error {
	p.Name = strings.TrimSpace(p.Name)
	p.Language = strings.TrimSpace(p.Language)
	p.Instructions = strings.TrimSpace(p.Instructions)
	p.Handoff = strings.TrimSpace(p.Handoff)
	if !validTitle(p.Name) || !validTitle(p.Language) || p.Instructions == "" || utf8.RuneCountInString(p.Instructions) > 3000 || utf8.RuneCountInString(p.Handoff) > 480 || strings.ContainsRune(p.Name+p.Language+p.Instructions+p.Handoff, 0) || p.Libraries == nil || len(p.Libraries) > 64 {
		return problem(400, "Invalid staff profile")
	}
	for i, name := range p.Libraries {
		if !validTitle(name) || strings.ContainsRune(name, 0) || slices.Contains(p.Libraries[:i], name) {
			return problem(400, "Invalid knowledge library")
		}
	}
	return nil
}

func (svc *aiService) staffTx(r *http.Request, s Scope, fn func(*sql.Tx) (any, error)) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var ok bool
	err = tx.QueryRowContext(ctx, "SELECT true FROM members WHERE project_id=$1 AND user_id=$2 AND role='owner' FOR SHARE", s.Project, s.User).Scan(&ok)
	if err == sql.ErrNoRows {
		return nil, problem(403, "Owner access required")
	}
	if err != nil {
		return nil, err
	}
	out, err := fn(tx)
	if err == sql.ErrNoRows {
		return nil, problem(409, "AI staff changed or disabled")
	}
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

func (svc *aiService) listStaff(r *http.Request, s Scope) (any, error) {
	return svc.staffTx(r, s, func(tx *sql.Tx) (any, error) {
		var data json.RawMessage
		err := tx.QueryRowContext(r.Context(), `SELECT json_build_object(
   'items',COALESCE((SELECT json_agg(p) FROM (
    SELECT id,name,language,instructions,handoff,libraries,enabled,version FROM ai_staff WHERE project_id=$1 ORDER BY updated_at DESC,id
   ) p),'[]'),
   'libraries',COALESCE((SELECT json_agg(DISTINCT library ORDER BY library) FROM knowledge_entries WHERE project_id=$1 AND enabled),'[]'),
   'runs',COALESCE((SELECT json_agg(d) FROM (
    SELECT request_id,staff_id,staff_version,provider,model,mode,credits,rate,sources,status,created_at FROM ai_staff_runs
    WHERE project_id=$1 ORDER BY created_at DESC LIMIT 20
   ) d),'[]'))`, s.Project).Scan(&data)
		return data, err
	})
}

func (svc *aiService) writeStaff(r *http.Request, s Scope) (any, error) {
	out, err := svc.staffTx(r, s, func(tx *sql.Tx) (any, error) {
		var p staffProfile
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		id, action := r.PathValue("staff"), "ai.staff.delete"
		if r.Method == "DELETE" {
			if err := tx.QueryRow("DELETE FROM ai_staff WHERE project_id=$1 AND id=$2 AND version=$3 RETURNING id", s.Project, id, p.Version).Scan(&id); err != nil {
				return nil, err
			}
		} else {
			if err := p.validate(); err != nil {
				return nil, err
			}
			var count int
			if err := tx.QueryRow("SELECT count(DISTINCT library) FROM knowledge_entries WHERE project_id=$1 AND enabled AND library=ANY($2::text[])", s.Project, p.Libraries).Scan(&count); err != nil {
				return nil, err
			}
			if count != len(p.Libraries) {
				return nil, problem(400, "Unavailable knowledge library")
			}
			if id == "" {
				if p.Version != 0 {
					return nil, problem(400, "Invalid version")
				}
				id, action = newID(), "ai.staff.create"
				if _, err := tx.Exec(`INSERT INTO ai_staff(project_id,id,name,language,instructions,handoff,libraries,enabled)
     VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, s.Project, id, p.Name, p.Language, p.Instructions, p.Handoff, p.Libraries, p.Enabled); err != nil {
					return nil, err
				}
			} else {
				action = "ai.staff.update"
				if err := tx.QueryRow(`UPDATE ai_staff SET name=$3,language=$4,instructions=$5,handoff=$6,libraries=$7,enabled=$8,
     version=version+1,updated_at=clock_timestamp() WHERE project_id=$1 AND id=$2 AND version=$9 RETURNING id`,
					s.Project, id, p.Name, p.Language, p.Instructions, p.Handoff, p.Libraries, p.Enabled, p.Version).Scan(&id); err != nil {
					return nil, err
				}
			}
		}
		return result{"id": id}, record(tx, s, action, id)
	})
	if err == nil {
		svc.changed(s.Project)
	}
	return out, err
}
