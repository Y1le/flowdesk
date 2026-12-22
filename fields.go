package main

import (
	"database/sql"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (a *App) fieldRoutes(m *http.ServeMux) {
	const p = "/api/projects/{project}"
	for _, route := range []string{"GET " + p + "/customer-fields", "POST " + p + "/customer-fields", "PATCH " + p + "/customer-fields/{field}", "DELETE " + p + "/customer-fields/{field}"} {
		a.project(m, route, a.customerFields)
	}
	for _, method := range []string{"GET", "PATCH"} {
		a.project(m, method+" "+p+"/contacts/{contact}/fields", a.contactFields)
	}
	a.public(m, "PATCH /api/widget/{key}/fields", func(r *http.Request) (any, error) { return a.contactFields(r, Scope{}) })
}

type customerField struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Options []string `json:"options"`
	Visible bool     `json:"visible"`
	Agent   bool     `json:"agent_edit"`
	SDK     bool     `json:"sdk_write"`
	Sort    int32    `json:"sort"`
	Version int      `json:"version"`
}

var fieldKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

func (f *customerField) valid() bool {
	f.Name = strings.TrimSpace(f.Name)
	if !fieldKey.MatchString(f.Key) || f.Key == "constructor" || f.Key == "prototype" || !validTitle(f.Name) || strings.ContainsAny(f.Name, "\n\r\x00") {
		return false
	}
	if f.Options == nil {
		f.Options = []string{}
	}
	switch f.Kind {
	case "text", "number", "date", "boolean":
		return len(f.Options) == 0
	case "select", "multi":
		if len(f.Options) == 0 || len(f.Options) > 100 {
			return false
		}
		for i, opt := range f.Options {
			opt = strings.TrimSpace(opt)
			if !validTitle(opt) || strings.ContainsAny(opt, "\n\r\x00") || slices.Contains(f.Options[:i], opt) {
				return false
			}
			f.Options[i] = opt
		}
		return true
	}
	return false
}

func (f customerField) accepts(raw json.RawMessage) bool {
	var x any
	if json.Unmarshal(raw, &x) != nil {
		return false
	}
	if x == nil {
		return true
	}
	str, isString := x.(string)
	switch f.Kind {
	case "boolean":
		_, ok := x.(bool)
		return ok
	case "number":
		v, ok := x.(float64)
		return ok && math.Abs(v) <= 9007199254740991
	case "text":
		return isString && chatText(str, 2000)
	case "date":
		d, e := time.Parse(time.DateOnly, str)
		return isString && e == nil && d.Year() > 0
	case "select":
		return isString && slices.Contains(f.Options, str)
	case "multi":
		list, ok := x.([]any)
		if !ok || len(list) > len(f.Options) {
			return false
		}
		seen := map[string]bool{}
		for _, v := range list {
			opt, ok := v.(string)
			if !ok || seen[opt] || !slices.Contains(f.Options, opt) {
				return false
			}
			seen[opt] = true
		}
		return true
	}
	return false
}

func fieldAccess(tx *sql.Tx, s Scope, admin bool) error {
	lock := " FOR SHARE OF p,m"
	if admin {
		lock = " FOR UPDATE OF p FOR SHARE OF m"
	}
	var role string
	e := tx.QueryRow("SELECT role FROM projects p JOIN members m ON m.project_id=p.id WHERE p.id=$1 AND m.user_id=$2"+lock, s.Project, s.User).Scan(&role)
	if e == sql.ErrNoRows {
		return problem(403, "Project access denied")
	}
	if e == nil && admin && role != "owner" {
		return problem(403, "Owner access required")
	}
	return e
}
func (a *App) customerFields(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var f customerField
	if r.Method == "POST" || r.Method == "PATCH" {
		if e := decode(r, &f); e != nil || !f.valid() {
			return nil, problem(400, "Invalid customer field")
		}
	} else if r.Method == "DELETE" {
		f.Key = r.PathValue("field")
		f.Version, _ = strconv.Atoi(r.URL.Query().Get("version"))
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = fieldAccess(tx, s, true); e != nil {
		return nil, e
	}
	if r.Method == "GET" {
		var catalog json.RawMessage
		e = tx.QueryRow(`SELECT COALESCE(json_agg(row_to_json(d) ORDER BY sort,key),'[]') FROM (
 SELECT key,name,kind,options,visible,agent_edit,sdk_write,sort,version,
 (SELECT count(*) FROM customer_field_values v WHERE v.project_id=f.project_id AND v.field_key=f.key AND value IS NOT NULL) AS used
 FROM customer_fields f WHERE project_id=$1) d`, s.Project).Scan(&catalog)
		if e != nil {
			return nil, e
		}
		return catalog, tx.Commit()
	}
	if r.Method != "POST" {
		var version int
		var kind string
		var options []byte
		e = tx.QueryRow("SELECT version,kind,options FROM customer_fields WHERE project_id=$1 AND key=$2 FOR UPDATE", s.Project, r.PathValue("field")).Scan(&version, &kind, &options)
		if e == sql.ErrNoRows {
			return nil, problem(404, "Unknown field")
		}
		if e != nil {
			return nil, e
		}
		if version != f.Version || f.Key != r.PathValue("field") {
			return nil, problem(409, "Field changed")
		}
		if r.Method == "PATCH" {
			var old []string
			if e = json.Unmarshal(options, &old); e != nil {
				return nil, e
			}
			if f.Kind != kind {
				return nil, problem(400, "Invalid customer field")
			}
			for _, o := range old {
				if !slices.Contains(f.Options, o) {
					return nil, problem(409, "Keep existing options")
				}
			}
		}
	}
	if f.Visible {
		var count int
		if e = tx.QueryRow("SELECT count(*) FROM customer_fields WHERE project_id=$1 AND visible AND key<>$2", s.Project, f.Key).Scan(&count); e != nil {
			return nil, e
		}
		if count >= 50 {
			return nil, problem(409, "Visible field limit")
		}
	}
	b, _ := json.Marshal(f.Options)
	action := "field.created"
	switch r.Method {
	case "DELETE":
		action = "field.deleted"
		_, e = tx.Exec("DELETE FROM customer_fields WHERE project_id=$1 AND key=$2", s.Project, f.Key)
	case "PATCH":
		action = "field.updated"
		_, e = tx.Exec(`UPDATE customer_fields SET name=$3,options=$4,visible=$5,agent_edit=$6,sdk_write=$7,sort=$8,version=version+1 WHERE project_id=$1 AND key=$2`, s.Project, f.Key, f.Name, b, f.Visible, f.Agent, f.SDK, f.Sort)
	default:
		_, e = tx.Exec(`INSERT INTO customer_fields(project_id,key,name,kind,options,visible,agent_edit,sdk_write,sort) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, s.Project, f.Key, f.Name, f.Kind, b, f.Visible, f.Agent, f.SDK, f.Sort)
	}
	if e != nil {
		return nil, uniqueErr(e)
	}
	if e = record(tx, s, action, f.Key); e != nil {
		return nil, e
	}
	return nil, tx.Commit()
}

func (a *App) contactFields(r *http.Request, s Scope) (any, error) {
	var in struct {
		Key      string          `json:"key"`
		Value    json.RawMessage `json:"value"`
		Revision *int64          `json:"revision"`
		Version  int             `json:"version"`
	}
	if r.Method == "PATCH" {
		if e := decode(r, &in); e != nil || !fieldKey.MatchString(in.Key) || len(in.Value) == 0 {
			return nil, problem(400, "Invalid field value")
		}
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	sdk := s.User == ""
	contact, visitor := r.PathValue("contact"), ""
	if sdk {
		v, err := identifyVisitor(r, tx, true)
		if err != nil {
			return nil, err
		}
		s.Project, visitor = v.project, v.id
	} else {
		if e = fieldAccess(tx, s, false); e != nil {
			return nil, e
		}
		e = tx.QueryRow("SELECT coalesce(visitor_id,'') FROM chat_contacts WHERE project_id=$1 AND id=$2 FOR SHARE", s.Project, contact).Scan(&visitor)
		if e == sql.ErrNoRows {
			return nil, problem(404, "Contact not found")
		}
		if e != nil {
			return nil, e
		}
	}
	subject := "c:" + contact
	if visitor != "" {
		subject = "v:" + visitor
		contact = ""
	}
	if r.Method == "GET" {
		var fields json.RawMessage
		e = tx.QueryRow(`SELECT COALESCE(json_agg(row_to_json(d) ORDER BY sort,key),'[]') FROM (
 SELECT f.key,f.name,f.kind,f.options,f.agent_edit,f.sort,f.version,v.value,v.source,coalesce(v.revision,0) AS revision
 FROM customer_fields f LEFT JOIN customer_field_values v ON v.project_id=f.project_id AND v.field_key=f.key AND v.subject=$2
 WHERE f.project_id=$1 AND f.visible) d`, s.Project, subject).Scan(&fields)
		if e != nil {
			return nil, e
		}
		return fields, tx.Commit()
	}
	var f customerField
	var options []byte
	e = tx.QueryRow(`SELECT kind,options,visible,agent_edit,sdk_write,version FROM customer_fields WHERE project_id=$1 AND key=$2 FOR SHARE`, s.Project, in.Key).Scan(&f.Kind, &options, &f.Visible, &f.Agent, &f.SDK, &f.Version)
	if e == sql.ErrNoRows {
		return nil, problem(403, "Field write denied")
	}
	if e != nil {
		return nil, e
	}
	if (sdk && !f.SDK) || (!sdk && (!f.Visible || !f.Agent)) {
		return nil, problem(403, "Field write denied")
	}
	if !sdk && (in.Revision == nil || in.Version != f.Version) {
		return nil, problem(409, "Field changed")
	}
	if e = json.Unmarshal(options, &f.Options); e != nil {
		return nil, e
	}
	if !f.accepts(in.Value) {
		return nil, problem(400, "Invalid field value")
	}
	source := "agent"
	if sdk {
		source = "sdk"
	}
	var revision int64
	e = tx.QueryRow(`INSERT INTO customer_field_values(project_id,field_key,visitor_id,contact_id,value,source)
 SELECT $1,$2,NULLIF($3,''),NULLIF($4,''),NULLIF($5::jsonb,'null'::jsonb),$6
 WHERE $7::bigint IS NULL OR $7=0 OR EXISTS(SELECT 1 FROM customer_field_values WHERE project_id=$1 AND subject=$8 AND field_key=$2 AND revision=$7)
 ON CONFLICT(project_id,subject,field_key) DO UPDATE SET value=excluded.value,source=excluded.source,updated_at=now(),revision=customer_field_values.revision+1
 WHERE $7 IS NULL OR customer_field_values.revision=$7 RETURNING revision`, s.Project, in.Key, visitor, contact, []byte(in.Value), source, in.Revision, subject).Scan(&revision)
	if e == sql.ErrNoRows {
		return nil, problem(409, "Field changed")
	}
	if e != nil {
		return nil, e
	}
	if sdk {
		_, e = tx.Exec("INSERT INTO audit(project_id,action,detail) VALUES($1,'field.sdk',$2)", s.Project, in.Key+" "+subject)
		if e == nil {
			e = signal(tx, s.Project)
		}
	} else {
		e = record(tx, s, "field.agent", in.Key+" "+subject)
	}
	if e != nil {
		return nil, e
	}
	return result{"revision": revision}, tx.Commit()
}
