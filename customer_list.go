package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (a *App) customerListRoutes(m *http.ServeMux) {
	const path = "/api/projects/{project}/customers"
	a.project(m, "GET "+path, a.customerList)
	a.project(m, "POST "+path+"/export", a.customerList)
	a.project(m, "POST "+path+"/batch", a.customerBatch)
	a.project(m, "POST "+path+"/groups", a.customerGroups)
}

// Keep the website grant separate. A member may manage a channel without any website access.
const customerAccounts = `WITH accounts AS (
 SELECT CASE WHEN w.id='default' THEN 'website' ELSE 'site:'||w.id END AS id,
 'website'::text AS channel,coalesce(nullif(w.name,''),p.name) AS name
 FROM site_plugins w JOIN projects p ON p.id=w.project_id
 WHERE w.project_id=$1 AND site_plugin_access(w.project_id,w.id,$2)
 AND (w.deleted_at IS NULL OR EXISTS(SELECT FROM members m WHERE m.project_id=w.project_id AND m.user_id=$2 AND m.role='owner'))
 UNION ALL
 SELECT a.id,a.channel,a.name FROM channel_accounts a
 WHERE a.project_id=$1 AND a.channel IN ('whatsapp','whatsapp_api','line') AND channel_allowed(a.project_id,a.id,$2)
)`

// Only visible profile fields are searchable. Public messages set the communication dates.
// Internal notes, assignment changes and private customer fields never enter the result.
const customerRows = customerAccounts + `,
 people AS (
 SELECT 'website:'||d.id AS key,d.id,d.name,d.email,d.note,d.tags,d.stage_id,d.created_at,
 d.customer_deleted_at AS deleted_at,a.id AS account_id,a.channel,a.name AS account,
 c.id AS conversation_id,c.status,c.assignee_id AS member_id,
 f.fields->>'phone' AS phone,f.fields->>'one_id' AS one_id,f.fields->>'social_id' AS external_id,
 f.fields->>'country' AS country,f.fields->>'city' AS city,f.fields->>'language' AS language,
 f.fields->>'tg_username' AS tg_username,'' AS source_group,
 last_message.created_at AS last_at,last_message.body AS last_body,
 (SELECT created_at FROM chat_messages m WHERE m.project_id=d.project_id AND m.conversation_id=c.id
  AND m.kind='incoming' ORDER BY m.seq DESC LIMIT 1) AS reply_at
 FROM chat_contacts d
 JOIN chat_conversations c ON c.project_id=d.project_id AND c.contact_id=d.id
 JOIN accounts a ON a.id='website'
 LEFT JOIN LATERAL (
  SELECT jsonb_object_agg(v.field_key,v.value) AS fields FROM customer_field_values v
  JOIN customer_fields def ON def.project_id=v.project_id AND def.key=v.field_key AND def.visible
  WHERE v.project_id=d.project_id AND v.subject=coalesce('v:'||d.visitor_id,'c:'||d.id)
   AND v.field_key IN ('phone','one_id','social_id','country','city','language','tg_username')
 ) f ON true
 LEFT JOIN LATERAL (
  SELECT m.created_at,m.body FROM chat_messages m WHERE m.project_id=d.project_id AND m.conversation_id=c.id
   AND m.kind IN ('incoming','outgoing') ORDER BY m.seq DESC LIMIT 1
 ) last_message ON true
 WHERE d.project_id=$1 AND (d.customer_deleted_at IS NOT NULL)=$4
 UNION ALL
 SELECT a.id||':'||d.id,d.id,d.name,d.email,'',ARRAY[]::text[],NULL,first_in.created_at,d.customer_deleted_at,
 a.id,a.channel,a.name,d.id,d.status,d.assignee_id,
 '','','','','','','','',last_public.created_at,last_public.body,last_in.created_at
 FROM site_plugin_threads d JOIN accounts a ON a.id='site:'||d.plugin_id
 JOIN LATERAL (
  SELECT m.created_at FROM site_plugin_messages m
  WHERE (m.project_id,m.plugin_id,m.conversation_id)=(d.project_id,d.plugin_id,d.id)
  AND m.kind='incoming' ORDER BY m.seq LIMIT 1
 ) first_in ON true
 JOIN LATERAL (
  SELECT m.created_at FROM site_plugin_messages m
  WHERE (m.project_id,m.plugin_id,m.conversation_id)=(d.project_id,d.plugin_id,d.id)
  AND m.kind='incoming' ORDER BY m.seq DESC LIMIT 1
 ) last_in ON true
 JOIN LATERAL (
  SELECT m.created_at,m.body FROM site_plugin_messages m
  WHERE (m.project_id,m.plugin_id,m.conversation_id)=(d.project_id,d.plugin_id,d.id)
  AND m.kind IN ('incoming','outgoing') ORDER BY m.seq DESC LIMIT 1
 ) last_public ON true
 WHERE d.project_id=$1 AND d.status IS NOT NULL AND (d.customer_deleted_at IS NOT NULL)=$4
 UNION ALL
 SELECT 'channel:'||d.id,d.id,d.name,'',d.note,d.tags,d.stage_id,d.created_at,d.customer_deleted_at,
 d.account_id,a.channel,a.name,NULL,last_message.state,
 (SELECT m.actor FROM wa_messages m WHERE m.project_id=d.project_id AND m.account_id=d.account_id AND m.contact_id=d.id
  AND m.direction='out' AND m.actor IS NOT NULL AND m.state IN ('accepted','delivered') ORDER BY m.created_at DESC,m.id DESC LIMIT 1),
 d.phone,d.one_id,d.external_id,d.country,'',d.language,'',d.source_group,
 d.last_at,last_message.body,
 (SELECT m.created_at FROM wa_messages m WHERE m.project_id=d.project_id AND m.account_id=d.account_id AND m.contact_id=d.id
  AND m.direction='in' AND m.state='received' ORDER BY m.created_at DESC LIMIT 1)
 FROM wa_people d JOIN accounts a ON a.id=d.account_id AND a.channel<>'website'
 LEFT JOIN LATERAL (
  SELECT m.state,m.body FROM wa_messages m WHERE m.project_id=d.project_id AND m.account_id=d.account_id AND m.contact_id=d.id
  AND m.state IN ('received','accepted','delivered')
  ORDER BY m.created_at DESC,m.id DESC LIMIT 1
 ) last_message ON true
 WHERE d.project_id=$1 AND (d.customer_deleted_at IS NOT NULL)=$4
 ),
 visible AS (
 SELECT d.*,w.deleted_at IS NOT NULL AS plugin_deleted,u.name AS member,st.name AS stage,st.name_en AS stage_en,g.id AS group_id,g.name AS group_name
 FROM people d LEFT JOIN users u ON u.id=d.member_id
 LEFT JOIN site_plugins w ON w.project_id=$1 AND 'site:'||w.id=d.account_id
 LEFT JOIN lifecycle_stages st ON st.project_id=$1 AND st.id=d.stage_id
 LEFT JOIN customer_group_links link ON link.project_id=$1 AND link.account_id=d.account_id AND link.source_group=d.source_group
 LEFT JOIN customer_groups g ON g.project_id=$1 AND g.id=link.group_id
 ),
 filters AS (SELECT $3::jsonb AS f,p.timezone FROM projects p WHERE p.id=$1),
 matched AS (
 SELECT v.* FROM visible v CROSS JOIN filters
 CROSS JOIN LATERAL (SELECT CASE f->>'date' WHEN 'last' THEN last_at WHEN 'reply' THEN reply_at ELSE created_at END AS dt) stamp
 WHERE ($5::text[] IS NULL OR v.key=ANY($5))
 AND (f->>'from' IS NULL OR dt >= (f->>'from')::date::timestamp AT TIME ZONE timezone)
 AND (f->>'to' IS NULL OR dt < ((f->>'to')::date+1)::timestamp AT TIME ZONE timezone)
 AND (f->>'account' IS NULL OR account_id=f->>'account')
 AND (f->>'channel' IS NULL OR channel=f->>'channel')
 AND (f->>'member' IS NULL OR member_id=f->>'member')
 AND (f->>'stage' IS NULL OR coalesce(stage_id,'none')=f->>'stage')
 AND (f->>'tag' IS NULL OR f->>'tag'=ANY(tags))
 AND (f->>'group' IS NULL OR source_group<>'' AND coalesce(group_id,'none')=f->>'group')
 AND (f->>'chat' IS NULL OR (source_group<>'')=(f->>'chat'='group'))
 AND (f->>'status' IS NULL OR status=f->>'status')
 AND (f->>'country' IS NULL OR lower(country)=lower(f->>'country'))
 AND (f->>'city' IS NULL OR lower(city)=lower(f->>'city'))
 AND (f->>'language' IS NULL OR lower(language)=lower(f->>'language'))
 AND (f->>'q' IS NULL OR strpos(lower(concat_ws(' ',id,name,note,email,phone,channel,account,
  CASE WHEN channel='website' THEN '网站客服' WHEN channel='whatsapp_api' THEN 'WhatsApp API' END,
  array_to_string(tags,' '),one_id,external_id,tg_username,source_group,group_name,last_body)),lower(f->>'q'))>0)
 ),
 page AS (SELECT * FROM matched ORDER BY created_at DESC,key LIMIT $6 OFFSET $7)
 SELECT (SELECT count(*) FROM matched),
 (SELECT coalesce(jsonb_agg(to_jsonb(p)-'last_body' ORDER BY p.created_at DESC,p.key),'[]') FROM page p)`

const customerOptions = `,
 json_build_object(
 'accounts',(SELECT coalesce(json_agg(a ORDER BY a.channel,a.name,a.id),'[]') FROM accounts a),
 'stages',(SELECT coalesce(json_agg(s ORDER BY s.sort),'[]') FROM
  (SELECT id,name,name_en,sort FROM lifecycle_stages WHERE project_id=$1) s),
 'members',(SELECT coalesce(json_agg(m ORDER BY m.name,m.id),'[]') FROM
  (SELECT DISTINCT member_id AS id,member AS name FROM visible WHERE member_id IS NOT NULL) m),
 'groups',(SELECT coalesce(json_agg(g ORDER BY g.name),'[]') FROM
  (SELECT id,name,version FROM customer_groups WHERE project_id=$1 AND ($8 OR id IN (SELECT group_id FROM visible))) g),
 'sources',(SELECT coalesce(json_agg(src ORDER BY src.account,src.source_group),'[]') FROM
  (SELECT DISTINCT account_id,account,source_group,group_id FROM visible WHERE $8 AND source_group<>'') src),
 'tags',ARRAY(SELECT DISTINCT unnest(tags) FROM visible ORDER BY 1),
 'statuses',ARRAY(SELECT DISTINCT status FROM visible WHERE status IS NOT NULL ORDER BY 1))`

func customerFilters(r *http.Request) (map[string]string, error) {
	filters := make(map[string]string)
	for k, values := range r.URL.Query() {
		v := strings.TrimSpace(values[0])
		if len(values) != 1 || !chatText(v, 256) {
			return nil, problem(400, "Invalid filter")
		}
		if v == "" {
			continue
		}
		switch k {
		case "from", "to":
			if d, err := time.Parse(time.DateOnly, v); err != nil || d.Year() < 1 {
				return nil, problem(400, "Invalid dates")
			}
		case "date":
			if v != "created" && v != "last" && v != "reply" {
				return nil, problem(400, "Invalid date field")
			}
		case "chat":
			if v != "group" && v != "direct" {
				return nil, problem(400, "Invalid chat filter")
			}
		case "deleted":
			if v != "1" && v != "0" {
				return nil, problem(400, "Invalid list")
			}
		case "page", "size":
			continue
		case "q", "account", "channel", "member", "stage", "group", "tag", "status", "country", "city", "language":
		default:
			return nil, problem(400, "Unknown filter")
		}
		filters[k] = v
	}
	if filters["to"] != "" && filters["from"] > filters["to"] {
		return nil, problem(400, "Invalid dates")
	}
	return filters, nil
}

func (a *App) customerList(r *http.Request, s Scope) (any, error) {
	filters, err := customerFilters(r)
	if err != nil {
		return nil, err
	}
	deleted, owner, export := filters["deleted"] == "1", s.Role == "owner", r.Method == "POST"
	if deleted && !owner {
		return nil, problem(403, "Owner access required")
	}
	q := r.URL.Query()
	page, size := 1, 20
	if q.Get("page") != "" {
		page, err = strconv.Atoi(q.Get("page"))
		if err != nil || page < 1 || page > 10000000 {
			return nil, problem(400, "Invalid page")
		}
	}
	if q.Get("size") != "" {
		size, err = strconv.Atoi(q.Get("size"))
		if err != nil || size < 1 || size > 100 {
			return nil, problem(400, "Invalid size")
		}
	}
	var selection struct {
		Keys []string `json:"keys"`
	}
	if export {
		if decode(r, &selection) != nil || len(selection.Keys) > 5000 || (selection.Keys != nil && len(selection.Keys) == 0) {
			return nil, problem(400, "Invalid selection")
		}
		for _, key := range selection.Keys {
			if key == "" || !chatText(key, 90) {
				return nil, problem(400, "Invalid selection")
			}
		}
		size, page = 5001, 1
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockRoleScope(tx, s, false); err != nil {
		return nil, err
	}
	var allowed, canExport bool
	err = tx.QueryRow(customerAccounts+`
 SELECT EXISTS(SELECT FROM accounts),m.role='owner' OR coalesce(r.export_contacts,false)
 FROM members m LEFT JOIN project_role_assignments x ON x.project_id=m.project_id AND x.user_id=m.user_id
 LEFT JOIN project_roles r ON r.project_id=m.project_id AND r.id=x.role_id
 WHERE m.project_id=$1 AND m.user_id=$2`, s.Project, s.User).Scan(&allowed, &canExport)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, problem(403, "Channel access required")
	}
	if export && !canExport {
		return nil, problem(403, "Contact export denied")
	}
	params, err := json.Marshal(filters)
	if err != nil {
		return nil, err
	}
	var items, options json.RawMessage
	var total int
	query := customerRows
	args := []any{s.Project, s.User, params, deleted, selection.Keys, size, (page - 1) * size}
	dest := []any{&total, &items}
	if !export {
		query += customerOptions
		args = append(args, owner)
		dest = append(dest, &options)
	}
	if err = tx.QueryRowContext(r.Context(), query, args...).Scan(dest...); err != nil {
		return nil, err
	}
	out := result{"items": items, "total": total}
	if !export {
		out["options"], out["export"] = options, canExport
		return out, nil
	}
	if total > 5000 {
		return nil, problem(400, "Narrow the selection")
	}
	if selection.Keys != nil && len(selection.Keys) != total {
		return nil, problem(409, "Customer selection changed")
	}
	if err = record(tx, s, "customer.export", strconv.Itoa(total)); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

func (a *App) customerEdit(r *http.Request, s Scope, change func(*sql.Tx) (any, error)) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockRoleScope(tx, s, true); err != nil {
		return nil, err
	}
	out, err := change(tx)
	if err == sql.ErrNoRows {
		return nil, problem(409, "Customer selection changed")
	}
	if err != nil {
		return nil, uniqueErr(err)
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return out, nil
}

func (a *App) customerBatch(r *http.Request, s Scope) (any, error) {
	return a.customerEdit(r, s, func(tx *sql.Tx) (any, error) {
		var in struct {
			Action string   `json:"action"`
			Keys   []string `json:"keys"`
		}
		if decode(r, &in) != nil || len(in.Keys) == 0 || len(in.Keys) > 100 || (in.Action != "delete" && in.Action != "restore") {
			return nil, problem(400, "Invalid selection")
		}
		var site, social, plugins []string
		for _, key := range in.Keys {
			kind, id, ok := strings.Cut(key, ":")
			if !ok || id == "" || !chatText(id, 80) {
				return nil, problem(400, "Invalid selection")
			}
			switch kind {
			case "site":
				plugin, thread, valid := strings.Cut(id, ":")
				if !valid || plugin == "" || thread == "" || strings.Contains(thread, ":") {
					return nil, problem(400, "Invalid plugin customer")
				}
				plugins = append(plugins, id)
			case "website":
				site = append(site, id)
			case "channel":
				social = append(social, id)
			default:
				return nil, problem(400, "Invalid selection")
			}
		}
		var changed int
		err := tx.QueryRow(`WITH sites AS (
   UPDATE chat_contacts d SET customer_deleted_at=CASE WHEN $3 THEN NULL ELSE now() END
   WHERE d.project_id=$1 AND d.id=ANY($4::text[]) AND website_access($1,$2)
   AND EXISTS(SELECT FROM chat_conversations c WHERE c.project_id=d.project_id AND c.contact_id=d.id)
   AND (customer_deleted_at IS NOT NULL)=$3 RETURNING id
  ), social AS (
   UPDATE wa_people d SET customer_deleted_at=CASE WHEN $3 THEN NULL ELSE now() END
   WHERE d.project_id=$1 AND d.id=ANY($5::text[]) AND channel_allowed($1,d.account_id,$2)
   AND (customer_deleted_at IS NOT NULL)=$3 RETURNING id
  ), plugins AS (
   UPDATE site_plugin_threads d SET customer_deleted_at=CASE WHEN $3 THEN NULL ELSE now() END
   WHERE d.project_id=$1 AND d.status IS NOT NULL AND d.plugin_id||':'||d.id=ANY($6::text[])
   AND site_plugin_access($1,d.plugin_id,$2) AND (customer_deleted_at IS NOT NULL)=$3 RETURNING id
  ) SELECT (SELECT count(*) FROM sites)+(SELECT count(*) FROM social)+(SELECT count(*) FROM plugins)`,
			s.Project, s.User, in.Action == "restore", site, social, plugins).Scan(&changed)
		if err != nil {
			return nil, err
		}
		if changed != len(in.Keys) {
			return nil, problem(409, "Customer selection changed")
		}
		return result{"count": changed}, record(tx, s, "customer."+in.Action, strings.Join(in.Keys, ","))
	})
}

func (a *App) customerGroups(r *http.Request, s Scope) (any, error) {
	return a.customerEdit(r, s, func(tx *sql.Tx) (any, error) {
		var in struct {
			Action   string `json:"action"`
			ID       string `json:"id"`
			Name     string `json:"name"`
			Version  int    `json:"version"`
			Account  string `json:"account_id"`
			Source   string `json:"source_group"`
			Previous string `json:"previous"`
		}
		if decode(r, &in) != nil || !chatText(in.ID, 64) {
			return nil, problem(400, "Invalid group")
		}
		in.Name = strings.TrimSpace(in.Name)
		if (in.Action == "create" || in.Action == "rename") && (!validTitle(in.Name) || strings.ContainsAny(in.Name, "\x00\r\n")) {
			return nil, problem(400, "Invalid group name")
		}
		var err error
		switch in.Action {
		case "create":
			in.ID = newID()
			_, err = tx.Exec("INSERT INTO customer_groups(project_id,id,name) VALUES($1,$2,$3)", s.Project, in.ID, in.Name)
		case "rename":
			err = tx.QueryRow("UPDATE customer_groups SET name=$4,version=version+1 WHERE project_id=$1 AND id=$2 AND version=$3 RETURNING id", s.Project, in.ID, in.Version, in.Name).Scan(&in.ID)
		case "delete":
			err = tx.QueryRow("DELETE FROM customer_groups WHERE project_id=$1 AND id=$2 AND version=$3 RETURNING id", s.Project, in.ID, in.Version).Scan(&in.ID)
		case "assign":
			if in.Source == "" || !chatText(in.Source, 256) || in.Account == "" || !chatText(in.Account, 64) {
				return nil, problem(400, "Invalid source group")
			}
			var previous string
			err = tx.QueryRow(`SELECT coalesce(l.group_id,'') FROM wa_people p
    LEFT JOIN customer_group_links l ON l.project_id=p.project_id AND l.account_id=p.account_id AND l.source_group=p.source_group
    WHERE p.project_id=$1 AND p.account_id=$2 AND p.source_group=$3 AND p.customer_deleted_at IS NULL
    AND channel_allowed(p.project_id,p.account_id,$4)
    AND ($5='' OR EXISTS(SELECT FROM customer_groups WHERE project_id=$1 AND id=$5)) LIMIT 1`,
				s.Project, in.Account, in.Source, s.User, in.ID).Scan(&previous)
			if err != nil {
				return nil, err
			}
			if previous != in.Previous {
				return nil, problem(409, "Group assignment changed")
			}
			if in.ID == "" {
				_, err = tx.Exec("DELETE FROM customer_group_links WHERE project_id=$1 AND account_id=$2 AND source_group=$3", s.Project, in.Account, in.Source)
			} else {
				_, err = tx.Exec(`INSERT INTO customer_group_links(project_id,account_id,source_group,group_id) VALUES($1,$2,$3,$4)
      ON CONFLICT(project_id,account_id,source_group) DO UPDATE SET group_id=excluded.group_id`, s.Project, in.Account, in.Source, in.ID)
			}
		default:
			return nil, problem(400, "Invalid group operation")
		}
		if err != nil {
			return nil, err
		}
		return result{"id": in.ID}, record(tx, s, "customer.group."+in.Action, in.ID)
	})
}
