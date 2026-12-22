package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

func (a *App) lifecycleRoutes(m *http.ServeMux) {
	const p = "/api/projects/{project}/lifecycle"
	for _, route := range []string{"GET " + p, "POST " + p, "PATCH " + p, "PATCH " + p + "/{stage}", "DELETE " + p + "/{stage}", "PUT " + p + "/assign"} {
		a.project(m, route, a.lifecycle)
	}
}

type lifecycleStage struct {
	Name    string `json:"name"`
	English string `json:"name_en"`
	Color   string `json:"color"`
	Sort    int32  `json:"sort"`
	Enabled *bool  `json:"enabled"`
	Version int    `json:"version"`
}
type stageTarget struct {
	ID      string `json:"id"`
	Version *int64 `json:"version"`
}
type stageAssignment struct {
	Stage        *string       `json:"stage_id"`
	StageVersion int           `json:"stage_version"`
	Contacts     []stageTarget `json:"contacts"`
}

func (a *App) lifecycle(r *http.Request, s Scope) (any, error) {
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	lock := " FOR SHARE OF p,m"
	if r.Method != "GET" {
		lock = " FOR UPDATE OF p FOR SHARE OF m"
	}
	var role string
	var enabled bool
	var version int
	e = tx.QueryRow("SELECT role,lifecycle_enabled,lifecycle_version FROM projects p JOIN members m ON m.project_id=p.id WHERE p.id=$1 AND m.user_id=$2"+lock, s.Project, s.User).Scan(&role, &enabled, &version)
	if e == sql.ErrNoRows || e == nil && role != s.Role {
		return nil, problem(403, "Project access denied")
	}
	if e != nil {
		return nil, e
	}
	var out any
	switch r.Method {
	case "GET":
		var data result
		data, e = readLifecycle(r, tx, s)
		if e == nil {
			data["enabled"] = enabled
			data["version"] = version
			out = data
		}
	case "PUT":
		if !enabled {
			return nil, problem(409, "Lifecycle disabled")
		}
		var batch stageAssignment
		if e = decode(r, &batch); e == nil {
			e = assignLifecycle(tx, s, batch)
		}
	default:
		if role != "owner" {
			return nil, problem(403, "Owner access required")
		}
		if r.Method == "PATCH" && r.PathValue("stage") == "" {
			var cfg struct {
				Enabled *bool `json:"enabled"`
				Version int   `json:"version"`
			}
			if e = decode(r, &cfg); e != nil || cfg.Enabled == nil {
				return nil, problem(400, "Invalid lifecycle option")
			}
			if cfg.Version != version {
				return nil, problem(409, "Lifecycle changed")
			}
			_, e = tx.Exec("UPDATE projects SET lifecycle_enabled=$2,lifecycle_version=lifecycle_version+1 WHERE id=$1", s.Project, *cfg.Enabled)
			if e == nil {
				e = record(tx, s, "lifecycle.enabled", strconv.FormatBool(*cfg.Enabled))
			}
		} else {
			out, e = editLifecycle(r, tx, s)
		}
	}
	if e != nil {
		return nil, e
	}
	return out, tx.Commit()
}

var stageColor = regexp.MustCompile(`^#[a-fA-F0-9]{6}$`)

func editLifecycle(r *http.Request, tx *sql.Tx, s Scope) (any, error) {
	var v lifecycleStage
	id := r.PathValue("stage")
	if r.Method == "DELETE" {
		v.Version, _ = strconv.Atoi(r.URL.Query().Get("version"))
	} else {
		if e := decode(r, &v); e != nil {
			return nil, e
		}
		v.Name = strings.TrimSpace(v.Name)
		v.English = strings.TrimSpace(v.English)
		if !validTitle(v.Name) || !chatText(v.English, 64) || strings.ContainsAny(v.Name+v.English, "\x00\r\n") || !stageColor.MatchString(v.Color) || v.Enabled == nil {
			return nil, problem(400, "Invalid lifecycle stage")
		}
	}
	var version int
	if id != "" {
		var inUse bool
		e := tx.QueryRow(`SELECT version,EXISTS(SELECT 1 FROM chat_contacts WHERE project_id=$1 AND stage_id=$2)
 FROM lifecycle_stages WHERE project_id=$1 AND id=$2`, s.Project, id).Scan(&version, &inUse)
		if e == sql.ErrNoRows {
			return nil, problem(404, "Stage not found")
		}
		if e != nil {
			return nil, e
		}
		if version != v.Version {
			return nil, problem(409, "Stage changed")
		}
		if r.Method == "DELETE" && inUse {
			return nil, problem(409, "Stage in use")
		}
	}
	var e error
	var action string
	switch r.Method {
	case "POST":
		id = newID()
		action = "stage.created"
		_, e = tx.Exec("INSERT INTO lifecycle_stages(project_id,id,name,name_en,color,sort,enabled) VALUES($1,$2,$3,$4,$5,$6,$7)", s.Project, id, v.Name, v.English, v.Color, v.Sort, *v.Enabled)
	case "PATCH":
		action = "stage.updated"
		_, e = tx.Exec("UPDATE lifecycle_stages SET name=$3,name_en=$4,color=$5,sort=$6,enabled=$7,version=version+1 WHERE project_id=$1 AND id=$2", s.Project, id, v.Name, v.English, v.Color, v.Sort, *v.Enabled)
	case "DELETE":
		action = "stage.deleted"
		_, e = tx.Exec("DELETE FROM lifecycle_stages WHERE project_id=$1 AND id=$2", s.Project, id)
	}
	if e != nil {
		return nil, uniqueErr(e)
	}
	if e = record(tx, s, action, id); e != nil {
		return nil, e
	}
	return result{"id": id}, nil
}

func readLifecycle(r *http.Request, tx *sql.Tx, s Scope) (result, error) {
	q := r.URL.Query()
	page := 1
	if q.Has("page") {
		n, e := strconv.Atoi(q.Get("page"))
		if e != nil || n < 1 || n > 1000000 {
			return nil, problem(400, "Invalid page")
		}
		page = n
	}
	term := strings.TrimSpace(q.Get("q"))
	stage, id := q.Get("stage"), q.Get("contact")
	if !chatText(term+stage+id, 300) {
		return nil, problem(400, "Invalid lifecycle query")
	}
	var stages json.RawMessage
	e := tx.QueryRow(`SELECT COALESCE(json_agg(l ORDER BY sort,name,id),'[]') FROM (
 SELECT t.id,t.name,t.name_en,t.color,t.sort,t.enabled,t.version,count(c.id) AS assigned
 FROM lifecycle_stages t LEFT JOIN chat_contacts c ON c.project_id=t.project_id AND c.stage_id=t.id
 WHERE t.project_id=$1 GROUP BY t.project_id,t.id) l`, s.Project).Scan(&stages)
	if e != nil {
		return nil, e
	}
	out := result{"stages": stages}
	if q.Get("compact") == "1" {
		if stage != "" {
			var ids json.RawMessage
			e = tx.QueryRow("SELECT COALESCE(json_agg(id),'[]') FROM chat_contacts WHERE project_id=$1 AND coalesce(stage_id,'none')=$2", s.Project, stage).Scan(&ids)
			if e != nil {
				return nil, e
			}
			out["contact_ids"] = ids
		}
		return out, nil
	}
	const pageSize = 25
	var total int
	var contacts json.RawMessage
	offset := (page - 1) * pageSize
	if id != "" {
		offset = 0
	}
	e = tx.QueryRow(`WITH matches AS (
 SELECT id,name,email,coalesce(stage_id,'') AS stage_id,stage_version AS version FROM chat_contacts
 WHERE project_id=$1 AND ($2='' OR coalesce(stage_id,'none')=$2) AND ($3='' OR id=$3)
 AND ($4='' OR strpos(lower(name||' '||email||' '||id),lower($4))>0)
 ), rows AS (SELECT * FROM matches ORDER BY name,id LIMIT $5 OFFSET $6)
 SELECT count(*),COALESCE((SELECT json_agg(r ORDER BY name,id) FROM rows r),'[]') FROM matches`, s.Project, stage, id, term, pageSize, offset).Scan(&total, &contacts)
	if e != nil {
		return nil, e
	}
	out["contacts"], out["total"], out["page"], out["page_size"] = contacts, total, page, pageSize
	if id != "" {
		if total == 0 {
			return nil, problem(404, "Contact not found")
		}
		var history json.RawMessage
		var count int
		e = tx.QueryRow(`WITH changes AS (
 SELECT version,previous_stage,next_stage,source,actor_name,model,credits,created_at FROM lifecycle_history WHERE project_id=$1 AND contact_id=$2
 ), rows AS (SELECT * FROM changes ORDER BY version DESC LIMIT $3 OFFSET $4)
 SELECT count(*),COALESCE((SELECT json_agg(r ORDER BY version DESC) FROM rows r),'[]') FROM changes`, s.Project, id, pageSize, (page-1)*pageSize).Scan(&count, &history)
		if e != nil {
			return nil, e
		}
		out["history"], out["history_total"] = history, count
	}
	return out, nil
}

func assignLifecycle(tx *sql.Tx, s Scope, b stageAssignment) error {
	if b.Stage == nil || len(b.Contacts) < 1 || len(b.Contacts) > 100 {
		return problem(400, "Invalid lifecycle assignment")
	}
	if *b.Stage != "" {
		var version int
		var enabled bool
		e := tx.QueryRow("SELECT enabled,version FROM lifecycle_stages WHERE project_id=$1 AND id=$2", s.Project, *b.Stage).Scan(&enabled, &version)
		if e == sql.ErrNoRows {
			return problem(404, "Stage not found")
		}
		if e != nil {
			return e
		}
		if !enabled {
			return problem(409, "Stage disabled")
		}
		if version != b.StageVersion {
			return problem(409, "Stage changed")
		}
	}
	seen := map[string]bool{}
	for _, x := range b.Contacts {
		if x.ID == "" || x.Version == nil || seen[x.ID] {
			return problem(400, "Invalid lifecycle assignment")
		}
		seen[x.ID] = true
		var prior string
		var version int64
		e := tx.QueryRow("SELECT coalesce(stage_id,''),stage_version FROM chat_contacts WHERE project_id=$1 AND id=$2 FOR UPDATE", s.Project, x.ID).Scan(&prior, &version)
		if e == sql.ErrNoRows {
			return problem(404, "Contact not found")
		}
		if e != nil {
			return e
		}
		if *x.Version != version {
			return problem(409, "Contact stage changed")
		}
		if prior == *b.Stage {
			continue
		}
		_, e = tx.Exec(`WITH moved AS (
 UPDATE chat_contacts SET stage_id=NULLIF($3,''),stage_version=stage_version+1
 WHERE project_id=$1 AND id=$2 AND stage_version=$4 RETURNING stage_version
 ) INSERT INTO lifecycle_history(project_id,contact_id,version,previous_stage,next_stage,source,actor_id,actor_name)
 SELECT $1,$2,stage_version,
 (SELECT jsonb_build_object('id',id,'name',name,'name_en',name_en) FROM lifecycle_stages WHERE project_id=$1 AND id=$5),
 (SELECT jsonb_build_object('id',id,'name',name,'name_en',name_en) FROM lifecycle_stages WHERE project_id=$1 AND id=$3),
 'manual',u.id,u.name FROM moved CROSS JOIN users u WHERE u.id=$6`, s.Project, x.ID, *b.Stage, version, prior, s.User)
		if e != nil {
			return e
		}
		if e = record(tx, s, "stage.assigned", x.ID+" "+prior+" -> "+*b.Stage); e != nil {
			return e
		}
	}
	return nil
}
