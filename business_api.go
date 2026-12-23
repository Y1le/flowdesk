package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type businessAPIService struct {
	*App
	targets map[string]businessTarget
}

type businessTarget struct {
	access  string
	adapter BusinessAPIAdapter
}

func newBusinessAPI(a *App) *businessAPIService {
	https := businessHTTPS{client: publicClient()}
	return &businessAPIService{a, map[string]businessTarget{
		"mock.lookup": {"read", businessMock{}},
		"mock.write":  {"write", businessMock{}},
		"https.read":  {"read", https},
		"https.write": {"write", https},
	}}
}

func (a *App) businessAPIRoutes(m *http.ServeMux) {
	newBusinessAPI(a).register(m)
}

func (svc *businessAPIService) register(m *http.ServeMux) {
	const root = "/api/projects/{project}/business-api"
	owner := func(pattern string, fn func(*http.Request, Scope) (any, error)) {
		svc.project(m, pattern, func(r *http.Request, s Scope) (any, error) {
			if s.Role != "owner" {
				return nil, problem(403, "Owner access required")
			}
			return fn(r, s)
		})
	}
	owner("GET "+root, svc.listTools)
	owner("POST "+root, svc.saveTool)
	owner("PUT "+root+"/{tool}", svc.saveTool)
	owner("DELETE "+root+"/{tool}", svc.saveTool)
	owner("GET "+root+"/{tool}/versions", svc.versions)
	owner("POST "+root+"/{tool}/approve", svc.approve)
	owner("POST "+root+"/{tool}/test", svc.testTool)
}

type businessParameter struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
}

type businessChange struct {
	RequestID string `json:"request_id"`
	Version   int    `json:"version"`
}

type businessDefinition struct {
	businessChange
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Destination string              `json:"destination"`
	Endpoint    string              `json:"endpoint"`
	Authorized  bool                `json:"authorized"`
	Access      string              `json:"access"`
	Parameters  []businessParameter `json:"parameters"`
	TimeoutMS   int                 `json:"timeout_ms"`
	Enabled     bool                `json:"enabled"`
}

var businessName = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_]{0,47}$")
var businessReserved = regexp.MustCompile("(?i)^(?:constructor|prototype|password|secret|cookie|token|authorization|headers?|api_?key|access_?token|client_?secret|url|endpoint)$")

func (svc *businessAPIService) validate(d *businessDefinition) error {
	d.Name = strings.TrimSpace(d.Name)
	d.Description = strings.TrimSpace(d.Description)
	if !validTitle(d.Name) || utf8.RuneCountInString(d.Description) > 500 || strings.ContainsRune(d.Name+d.Description, 0) ||
		d.TimeoutMS < 100 || d.TimeoutMS > 10000 || d.Parameters == nil || len(d.Parameters) > 24 {
		return problem(400, "Invalid tool definition")
	}
	target, ok := svc.targets[d.Destination]
	if !ok || target.adapter == nil || d.Access != target.access || (d.Access != "read" && d.Access != "write") {
		return problem(400, "Invalid tool destination or access")
	}
	if strings.HasPrefix(d.Destination, "https.") {
		if !publicEndpoint(d.Endpoint) || d.Enabled != d.Authorized {
			return problem(400, "Invalid HTTPS destination or missing authorization")
		}
	} else if d.Endpoint != "" || d.Authorized {
		return problem(400, "Invalid tool destination or access")
	}
	seen := map[string]bool{}
	for _, p := range d.Parameters {
		key := strings.ToLower(p.Name)
		if !businessName.MatchString(p.Name) || seen[key] || businessReserved.MatchString(p.Name) {
			return problem(400, "Invalid or duplicate parameter name")
		}
		seen[key] = true
		switch p.Type {
		case "string", "integer", "number", "boolean":
		default:
			return problem(400, "Unknown parameter type")
		}
	}
	return nil
}

// Reject duplicate keys before decoding. Otherwise an approval can display a
// different value from the one a JSON decoder chooses to execute.
func decodeBusiness(r *http.Request, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 65537))
	bad := problem(400, "Invalid request")
	if err != nil || len(raw) > 65536 || !utf8.Valid(raw) {
		return bad
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var valid func(int) bool
	valid = func(depth int) bool {
		token, err := d.Token()
		if err != nil || token == nil || depth > 4 {
			return false
		}
		if token != json.Delim('{') && token != json.Delim('[') {
			return true
		}
		seen := map[string]bool{}
		for d.More() {
			if token == json.Delim('{') {
				k, err := d.Token()
				key, ok := k.(string)
				key = strings.ToLower(key)
				if err != nil || !ok || seen[key] {
					return false
				}
				seen[key] = true
			}
			if !valid(depth + 1) {
				return false
			}
		}
		_, err = d.Token()
		return err == nil
	}
	if !valid(0) {
		return bad
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		return bad
	}
	return nil
}

// Recheck membership under the same transaction as the decision to dispatch.
func (svc *businessAPIService) ownerTx(ctx context.Context, s Scope, fn func(*sql.Tx) error) error {
	if s.Role != "owner" {
		return problem(403, "Owner access required")
	}
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ok bool
	err = tx.QueryRow("SELECT role='owner' FROM members WHERE project_id=$1 AND user_id=$2 FOR SHARE", s.Project, s.User).Scan(&ok)
	if err == sql.ErrNoRows || err == nil && !ok {
		return problem(403, "Owner access required")
	}
	if err != nil {
		return err
	}
	if err = fn(tx); err == sql.ErrNoRows {
		return problem(409, "Tool changed or removed")
	}
	if err != nil {
		return uniqueErr(err)
	}
	return tx.Commit()
}

func (svc *businessAPIService) listTools(r *http.Request, s Scope) (any, error) {
	page := 1
	if r.URL.Query().Has("page") {
		page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	}
	if page < 1 || page > 1000000 {
		return nil, problem(400, "Invalid page")
	}
	targets := map[string]string{}
	for name, t := range svc.targets {
		if t.adapter != nil {
			targets[name] = t.access
		}
	}
	var items, runs json.RawMessage
	var total int
	err := svc.ownerTx(r.Context(), s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT
            (SELECT COALESCE(json_agg(t),'[]') FROM (
                SELECT id,name,description,access,destination,endpoint,authorized,parameters,timeout_ms,enabled,version,updated_at
                FROM business_api_tools WHERE project_id=$1 AND NOT deleted ORDER BY updated_at DESC,id
            ) t),
            (SELECT COALESCE(json_agg(h),'[]') FROM (
                SELECT r.request_id,r.tool_id,r.version,r.created_at,r.approved_at,r.started_at,r.finished_at,
                       r.status,r.reason,u.name AS actor,v.snapshot->>'name' AS name,v.snapshot->>'access' AS access,
                       v.snapshot->>'destination' AS destination
                FROM business_api_history r JOIN business_api_versions v USING(project_id,tool_id,version)
                JOIN users u ON u.id=r.actor WHERE r.project_id=$1
                ORDER BY r.created_at DESC,r.request_id DESC LIMIT 20 OFFSET $2
            ) h),
            (SELECT count(*) FROM business_api_runs WHERE project_id=$1)`, s.Project, (page-1)*20).Scan(&items, &runs, &total)
	})
	return result{"items": items, "runs": runs, "total": total, "targets": targets}, err
}

func (svc *businessAPIService) versions(r *http.Request, s Scope) (any, error) {
	var out json.RawMessage
	err := svc.ownerTx(r.Context(), s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COALESCE(json_agg(v.snapshot || jsonb_build_object('editor',u.name) ORDER BY v.version DESC),'[]')
            FROM business_api_versions v JOIN users u ON u.id=v.editor
            WHERE v.project_id=$1 AND v.tool_id=$2`, s.Project, r.PathValue("tool")).Scan(&out)
	})
	return out, err
}

func (svc *businessAPIService) saveTool(r *http.Request, s Scope) (any, error) {
	var d businessDefinition
	id := r.PathValue("tool")
	action := "business_api.update"
	if r.Method == "DELETE" {
		action = "business_api.delete"
		if err := decodeBusiness(r, &d.businessChange); err != nil {
			return nil, err
		}
	} else {
		if err := decodeBusiness(r, &d); err != nil {
			return nil, err
		}
		if err := svc.validate(&d); err != nil {
			return nil, err
		}
		if r.Method == "POST" {
			action = "business_api.create"
		}
	}
	if !aiRequestID.MatchString(d.RequestID) || (id == "" && d.Version != 0) || (id != "" && d.Version < 1) {
		return nil, problem(400, "Invalid request or version")
	}
	encoded, _ := json.Marshal([]any{s.User, action, id, d})
	fingerprint := sum(string(encoded))
	var version int
	var replay bool
	err := svc.ownerTx(r.Context(), s, func(tx *sql.Tx) error {
		if _, err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,47))", s.Project+":"+d.RequestID); err != nil {
			return err
		}
		var previous string
		err := tx.QueryRow(`SELECT tool_id,version,fingerprint FROM business_api_versions WHERE project_id=$1 AND request_id=$2`,
			s.Project, d.RequestID).Scan(&id, &version, &previous)
		if err == nil {
			if previous != fingerprint {
				return problem(409, "Request ID reused")
			}
			replay = true
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		params, _ := json.Marshal(d.Parameters)
		switch r.Method {
		case "POST":
			id = newID()
			err = tx.QueryRow(`INSERT INTO business_api_tools(project_id,id,name,description,destination,access,parameters,timeout_ms,enabled,endpoint,authorized)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING version`, s.Project, id, d.Name, d.Description, d.Destination, d.Access, params, d.TimeoutMS, d.Enabled, d.Endpoint, d.Authorized).Scan(&version)
		case "PUT":
			err = tx.QueryRow(`UPDATE business_api_tools SET name=$3,description=$4,destination=$5,access=$6,parameters=$7,
                timeout_ms=$8,enabled=$9,updated_at=now(),version=version+1,endpoint=$11,authorized=$12
                WHERE project_id=$1 AND id=$2 AND version=$10 AND NOT deleted RETURNING version`,
				s.Project, id, d.Name, d.Description, d.Destination, d.Access, params, d.TimeoutMS, d.Enabled, d.Version, d.Endpoint, d.Authorized).Scan(&version)
		case "DELETE":
			err = tx.QueryRow(`UPDATE business_api_tools SET enabled=false,authorized=false,deleted=true,updated_at=now(),version=version+1
                WHERE project_id=$1 AND id=$2 AND version=$3 AND NOT deleted RETURNING version`, s.Project, id, d.Version).Scan(&version)
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO business_api_versions(project_id,tool_id,version,snapshot,editor,request_id,fingerprint)
            SELECT project_id,id,version,to_jsonb(t)-'project_id',$3,$4,$5 FROM business_api_tools t
            WHERE project_id=$1 AND id=$2`, s.Project, id, s.User, d.RequestID, fingerprint)
		if err != nil {
			return err
		}
		return record(tx, s, action, id)
	})
	if err == nil && !replay {
		svc.changed(s.Project)
	}
	return result{"id": id, "version": version, "replay": replay}, err
}
