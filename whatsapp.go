package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// A WhatsApp grant is scoped to an account, independently of website access.
type waService struct {
	*App
	provider WhatsAppProvider
}

func (a *App) whatsAppRoutes(m *http.ServeMux) {
	(&waService{App: a, provider: a.adapters.messaging}).register(m)
}
func (w *waService) register(m *http.ServeMux) {
	const path = "/api/projects/{project}/whatsapp"
	w.project(m, "GET "+path, w.people)
	w.project(m, "POST "+path+"/export", w.people)
	w.project(m, "POST "+path+"/batch", w.batch)
	w.project(m, "GET "+path+"/{contact}/messages", w.history)
	w.project(m, "POST "+path+"/{contact}/messages", w.reply)
	w.public(m, "POST /api/providers/whatsapp/events", w.receive)
}

func (w *waService) begin(r *http.Request, s Scope) (*sql.Tx, error) {
	tx, e := w.db.BeginTx(r.Context(), nil)
	if e == nil {
		if e = lockRoleScope(tx, s, false); e != nil {
			tx.Rollback()
		}
	}
	return tx, e
}

const waReadable = ` FROM wa_people c JOIN channel_accounts a ON a.project_id=c.project_id AND a.id=c.account_id
 JOIN projects p ON p.id=c.project_id
 WHERE c.project_id=$1 AND channel_allowed(c.project_id,c.account_id,$2)
 AND a.channel IN ('whatsapp','whatsapp_api') `

const waFilter = ` AND ($3='' OR c.account_id=$3)
 AND ($4='' OR EXISTS (SELECT FROM channel_agents b WHERE b.project_id=c.project_id AND b.account_id=c.account_id AND b.user_id=$4))
 AND ($5='' OR a.channel=$5)
 AND ($6='' OR $6=ANY(c.tags)) AND ($7='' OR c.source_group=$7)
 AND ($8='' OR c.stage_id=$8)
 AND ($9='' OR strpos(lower(concat_ws(' ',c.name,c.note,c.phone,c.id,c.one_id,c.external_id)),lower($9))>0)
 AND ($10='' OR c.country=$10) AND ($11='' OR c.source=$11)
 AND ($12='' OR (CASE WHEN $14='last' THEN c.last_at ELSE c.created_at END)>=nullif($12,'')::date::timestamp AT TIME ZONE p.timezone)
 AND ($13='' OR (CASE WHEN $14='last' THEN c.last_at ELSE c.created_at END)<(nullif($13,'')::date+1)::timestamp AT TIME ZONE p.timezone)
 AND ($15='' OR c.language=$15) AND ($16::text[] IS NULL OR c.id=ANY($16))
 AND ($17='' OR strpos(regexp_replace(c.phone,'[^0-9]','','g'),$17)>0) `

const waLatestMessages = `,
 (SELECT json_build_object('body',m.body,'created_at',m.created_at) FROM wa_messages m
  WHERE m.project_id=c.project_id AND m.account_id=c.account_id AND m.contact_id=c.id
   AND m.direction='in' AND m.state='received' ORDER BY m.created_at DESC,m.id DESC LIMIT 1) AS last_customer,
 (SELECT json_build_object('body',m.body,'created_at',m.created_at) FROM wa_messages m
  WHERE m.project_id=c.project_id AND m.account_id=c.account_id AND m.contact_id=c.id
   AND m.direction='out' AND m.state IN ('accepted','delivered') ORDER BY m.created_at DESC,m.id DESC LIMIT 1) AS last_agent `

func (w *waService) people(r *http.Request, s Scope) (any, error) {
	export := r.Method == "POST"
	q := r.URL.Query()
	offset, limit := 0, 20
	var e error
	if q.Get("offset") != "" {
		offset, e = strconv.Atoi(q.Get("offset"))
		if e != nil || offset < 0 || offset > 100000000 {
			return nil, problem(400, "Invalid offset")
		}
	}
	if q.Get("size") != "" {
		limit, e = strconv.Atoi(q.Get("size"))
		if e != nil || limit < 1 || limit > 100 {
			return nil, problem(400, "Invalid size")
		}
	}
	phone := strings.TrimSpace(q.Get("phone"))
	if phone != "" {
		phone = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(strings.TrimPrefix(phone, "+"))
		if phone == "" || len(phone) > 160 || strings.Trim(phone, "0123456789") != "" {
			return nil, problem(400, "Invalid phone")
		}
	}
	if q.Get("from") != "" && q.Get("to") != "" && q.Get("from") > q.Get("to") {
		return nil, problem(400, "Invalid dates")
	}
	args := []any{s.Project, s.User}
	for _, k := range []string{"account", "member", "channel", "tag", "group", "stage", "q", "country", "source", "from", "to", "date", "language"} {
		v := strings.TrimSpace(q.Get(k))
		if !chatText(v, 180) {
			return nil, problem(400, "Invalid filter")
		}
		if v != "" && (k == "from" || k == "to") {
			if _, e := time.Parse(time.DateOnly, v); e != nil || strings.HasPrefix(v, "0000") {
				return nil, problem(400, "Invalid dates")
			}
		}
		args = append(args, v)
	}
	var selection struct {
		IDs []string `json:"ids"`
	}
	if export {
		if decode(r, &selection) != nil || len(selection.IDs) > 1000 {
			return nil, problem(400, "Invalid selection")
		}
	}
	args = append(args, selection.IDs, phone)
	tx, e := w.begin(r, s)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var allowed bool
	e = tx.QueryRow(`SELECT m.role='owner' OR COALESCE(r.export_contacts,false)
 FROM members m LEFT JOIN project_role_assignments x ON x.project_id=m.project_id AND x.user_id=m.user_id
 LEFT JOIN project_roles r ON r.project_id=x.project_id AND r.id=x.role_id
 WHERE m.project_id=$1 AND m.user_id=$2`, s.Project, s.User).Scan(&allowed)
	if e != nil {
		return nil, e
	}
	if export && !allowed {
		return nil, problem(403, "Export denied")
	}
	var total int
	if e = tx.QueryRow("SELECT count(*)"+waReadable+waFilter, args...).Scan(&total); e != nil {
		return nil, e
	}
	messages := waLatestMessages
	if export {
		if total > 10000 {
			return nil, problem(400, "Narrow the selection")
		}
		limit = 10001
		offset = 0
		messages = ""
	}
	var people json.RawMessage
	e = tx.QueryRow(`SELECT coalesce(json_agg(x),'[]') FROM (SELECT c.id,c.name,c.account_id,a.channel,a.name AS account,c.external_id,c.phone,c.one_id,
 c.source,c.source_group,c.language,c.country,c.tags,c.stage_id,c.note,c.created_at,c.updated_at,c.last_at,c.version `+messages+waReadable+waFilter+
		` ORDER BY c.last_at DESC NULLS LAST,c.id LIMIT $18 OFFSET $19)x`, append(args, limit, offset)...).Scan(&people)
	if e != nil {
		return nil, e
	}
	if export {
		if e = record(tx, s, "whatsapp.export", strconv.Itoa(total)); e != nil {
			return nil, e
		}
		return result{"items": people, "total": total}, tx.Commit()
	}
	var accounts, members, stages, facets json.RawMessage
	e = tx.QueryRow(`WITH visible AS (SELECT a.id,a.name,a.channel,
 CASE WHEN a.expires_at<=now() AND a.status IN ('active','offline') THEN 'expired' ELSE a.status END status
 FROM channel_accounts a WHERE a.project_id=$1 AND a.channel IN ('whatsapp','whatsapp_api') AND channel_allowed($1,a.id,$2)),
 accessible AS (SELECT * FROM wa_people WHERE project_id=$1 AND account_id IN (SELECT id FROM visible))
 SELECT coalesce((SELECT json_agg(v ORDER BY v.name) FROM visible v),'[]'),
 coalesce((SELECT json_agg(m ORDER BY m.name) FROM (SELECT DISTINCT u.id,u.name FROM users u JOIN channel_agents b ON b.user_id=u.id JOIN visible v ON v.id=b.account_id WHERE b.project_id=$1)m),'[]'),
 coalesce((SELECT json_agg(st ORDER BY st.sort) FROM (SELECT id,name,name_en,enabled,sort FROM lifecycle_stages WHERE project_id=$1)st),'[]'),
 json_build_object('tags',ARRAY(SELECT DISTINCT unnest(tags) FROM accessible ORDER BY 1),
 'groups',ARRAY(SELECT DISTINCT source_group FROM accessible WHERE source_group<>'' ORDER BY 1),
 'countries',ARRAY(SELECT DISTINCT country FROM accessible WHERE country<>'' ORDER BY 1),
 'sources',ARRAY(SELECT DISTINCT source FROM accessible WHERE source<>'' ORDER BY 1),
 'languages',ARRAY(SELECT DISTINCT language FROM accessible WHERE language<>'' ORDER BY 1))`, s.Project, s.User).Scan(&accounts, &members, &stages, &facets)
	if e != nil {
		return nil, e
	}
	return result{"items": people, "total": total, "accounts": accounts, "members": members, "stages": stages, "facets": facets, "export": allowed, "connected": w.provider != nil}, tx.Commit()
}

type waSelection struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}
type waBatch struct {
	Items  []waSelection `json:"items"`
	Action string        `json:"action"`
	Value  *string       `json:"value"`
}

func (w *waService) batch(r *http.Request, s Scope) (any, error) {
	var in waBatch
	if decode(r, &in) != nil || len(in.Items) < 1 || len(in.Items) > 100 || in.Value == nil {
		return nil, problem(400, "Invalid selection")
	}
	value := strings.TrimSpace(*in.Value)
	if in.Action != "note" && (!validTitle(value) || !chatText(value, 64)) {
		return nil, problem(400, "Invalid value")
	}
	update, event := "", "contact.updated"
	switch in.Action {
	case "note":
		if len(in.Items) != 1 || !chatText(value, 2000) {
			return nil, problem(400, "Invalid note")
		}
		update = `note=$5`
	case "tag":
		update = `tags=array_append(array_remove(tags,$5),$5)`
	case "untag":
		update = `tags=array_remove(tags,$5)`
	case "stage":
		update = `stage_id=$5`
		event = "stage.changed"
	default:
		return nil, problem(400, "Unknown action")
	}
	tx, e := w.begin(r, s)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if in.Action == "stage" {
		var ok bool
		if e = tx.QueryRow("SELECT EXISTS(SELECT FROM lifecycle_stages WHERE project_id=$1 AND id=$2 AND enabled)", s.Project, value).Scan(&ok); e != nil {
			return nil, e
		}
		if !ok {
			return nil, problem(400, "Unknown stage")
		}
	}
	done, skipped := []string{}, []string{}
	seen := map[string]bool{}
	batch := newID()
	for _, v := range in.Items {
		if v.ID == "" || !chatText(v.ID, 64) || seen[v.ID] || v.Version < 1 {
			return nil, problem(400, "Invalid selection")
		}
		seen[v.ID] = true
		res, e := tx.Exec(`UPDATE wa_people SET version=version+1,`+update+` WHERE project_id=$1 AND channel_allowed(project_id,account_id,$2) AND id=$3 AND version=$4 AND EXISTS(SELECT FROM channel_accounts a WHERE a.project_id=wa_people.project_id AND a.id=wa_people.account_id AND a.channel IN ('whatsapp','whatsapp_api'))`, s.Project, s.User, v.ID, v.Version, value)
		if e != nil {
			return nil, e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			skipped = append(skipped, v.ID)
			continue
		}
		if e = openProviderEvent(r.Context(), tx, s.Project, event, v.ID, batch+":"+v.ID); e != nil {
			return nil, e
		}
		done = append(done, v.ID)
	}
	if e = record(tx, s, "whatsapp.batch", batch+" "+in.Action+" "+strconv.Itoa(len(done))+"/"+strconv.Itoa(len(in.Items))); e != nil {
		return nil, e
	}
	return result{"id": batch, "done": done, "skipped": skipped}, tx.Commit()
}
