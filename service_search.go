package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type serviceFilters struct {
	Number   string `json:"number"`
	Customer string `json:"customer"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Platform string `json:"platform"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Query    string `json:"q"`
}

type servicePage struct {
	Items   json.RawMessage `json:"items"`
	Summary json.RawMessage `json:"summary"`
	Total   int             `json:"total"`
	Size    int             `json:"size"`
}

func (a *App) readService(r *http.Request, s Scope, kind string, paged bool) (any, error) {
	q := r.URL.Query()
	f := serviceFilters{Number: q.Get("number"), Customer: q.Get("customer"), Title: q.Get("title"), Status: q.Get("status"), Platform: q.Get("platform"), Start: q.Get("start"), End: q.Get("end"), Query: q.Get("q")}
	page, size := 1, 0
	if paged {
		size = 20
		if q.Has("page") {
			page, _ = strconv.Atoi(q.Get("page"))
		}
		if page < 1 || page > 1000000 {
			return nil, problem(400, "Invalid page")
		}
	}
	rows, err := searchService(r.Context(), a.db, s, kind, f, size, (page-1)*size)
	if !paged {
		return rows.Items, err
	}
	return rows, err
}

func searchService(ctx context.Context, db chatQuery, s Scope, kind string, f serviceFilters, size, offset int) (servicePage, error) {
	out := servicePage{Size: size}
	for _, v := range []*string{&f.Number, &f.Customer, &f.Title, &f.Platform, &f.Query} {
		*v = strings.TrimSpace(*v)
		if !chatText(*v, 200) {
			return out, problem(400, "Invalid filter")
		}
	}
	if _, ok := crmTransitions[kind][f.Status]; !ok && f.Status != "" {
		return out, problem(400, "Invalid status")
	}
	for _, day := range []string{f.Start, f.End} {
		if day != "" {
			if _, err := time.Parse(time.DateOnly, day); err != nil || strings.HasPrefix(day, "0000") {
				return out, problem(400, "Invalid date")
			}
		}
	}
	if f.Start != "" && f.End != "" && f.Start > f.End {
		return out, problem(400, "Invalid date range")
	}
	err := db.QueryRowContext(ctx, `
 WITH project AS (
   SELECT id,timezone FROM projects WHERE id=$1 AND website_access(id,$3)
 ), matched AS (
   SELECT i.id,i.conversation_id,i.title,i.note,i.platform,i.external_ref,i.currency,i.amount_minor,i.paid_minor,
     i.status,i.version,c.name AS customer,u.name AS creator,i.created_at,i.updated_at,h.detail AS progress,
     coalesce(m.id,'') AS image_id,coalesce(m.name,'') AS image_name
   FROM project p JOIN crm_items i ON i.project_id=p.id AND i.kind=$2
   JOIN chat_conversations q ON q.project_id=i.project_id AND q.id=i.conversation_id
   JOIN chat_contacts c ON c.project_id=q.project_id AND c.id=q.contact_id
   JOIN users u ON u.id=i.created_by
   JOIN crm_updates h ON h.project_id=i.project_id AND h.item_id=i.id AND h.kind=i.kind AND h.version=i.version
   LEFT JOIN materials m ON m.project_id=i.project_id AND m.id=i.image_id AND m.kind='image' AND m.version>0
   WHERE ($4='' OR strpos(lower(coalesce(nullif(i.external_ref,''),i.id)),lower($4))>0)
     AND ($5='' OR strpos(lower(c.name),lower($5))>0)
     AND ($6='' OR strpos(lower(i.title),lower($6))>0)
     AND ($7='' OR i.status=$7)
     AND ($8='' OR strpos(lower(i.platform),lower($8))>0)
     AND ($9='' OR i.created_at>=nullif($9,'')::date::timestamp AT TIME ZONE p.timezone)
     AND ($10='' OR i.created_at<(nullif($10,'')::date+1)::timestamp AT TIME ZONE p.timezone)
     AND ($11='' OR strpos(lower(concat_ws(' ',i.id,i.title,i.note,h.detail)),lower($11))>0)
 ), page AS (
   SELECT * FROM matched ORDER BY updated_at DESC,id LIMIT nullif($12::int,0) OFFSET $13
 )
 SELECT coalesce((SELECT json_agg(page ORDER BY updated_at DESC,id) FROM page),'[]'),
   (SELECT count(*) FROM matched),
   (SELECT json_build_object(
     'pending',count(*) FILTER (WHERE i.status='pending'),
     'processing',count(*) FILTER (WHERE i.status='processing'),
     'completed',count(*) FILTER (WHERE i.status='completed'),
     'closed',count(*) FILTER (WHERE i.status='closed'),
     'today',count(*) FILTER (WHERE (i.created_at AT TIME ZONE p.timezone)::date=(now() AT TIME ZONE p.timezone)::date))
    FROM project p JOIN crm_items i ON i.project_id=p.id WHERE i.kind='tickets' AND $2='tickets')`,
		s.Project, kind, s.User, f.Number, f.Customer, f.Title, f.Status, f.Platform, f.Start, f.End, f.Query, size, offset).Scan(&out.Items, &out.Total, &out.Summary)
	return out, err
}

func (a *App) exportOrders(r *http.Request, s Scope) (any, error) {
	var f serviceFilters
	if err := decode(r, &f); err != nil {
		return nil, err
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rights, err := exportRights(tx, s)
	if err != nil {
		return nil, err
	}
	if !rights.Contacts {
		return nil, problem(403, "Contact export denied")
	}
	const limit = 5000
	rows, err := searchService(r.Context(), tx, s, "orders", f, limit, 0)
	if err != nil {
		return nil, err
	}
	if rows.Total > limit {
		return nil, problem(400, "Too many orders")
	}
	if err = record(tx, s, "crm.orders.export", strconv.Itoa(rows.Total)); err != nil {
		return nil, err
	}
	return rows.Items, tx.Commit()
}

type conversionGrant struct {
	Client        string `json:"client_id"`
	Label         string `json:"label"`
	Destination   string `json:"destination"`
	ClientVersion int    `json:"client_version"`
	Version       int    `json:"version"`
	Authorized    *bool  `json:"authorized"`
}

// Opt-in is independent of general Open Platform subscriptions. No delivery is queued.
func (a *App) conversionSettings(r *http.Request, s Scope) (any, error) {
	return a.roleTx(r, s, func(tx *sql.Tx) (any, error) {
		if r.Method == http.MethodPut {
			var g conversionGrant
			if err := decode(r, &g); err != nil {
				return nil, err
			}
			if g.Authorized == nil || !publicEndpoint(g.Destination) || !chatText(g.Client, 32) || !validTitle(g.Label) || strings.ContainsRune(g.Label, 0) || g.ClientVersion < 1 || g.Version < 0 {
				return nil, problem(400, "Invalid authorization")
			}
			var version int
			var authorized bool
			err := tx.QueryRow(`SELECT coalesce(g.version,0),
        coalesce(g.authorized AND g.client_version=c.version AND g.destination=h.destination,false)
    FROM open_clients c JOIN open_hooks h ON c.id=h.client_id
    LEFT JOIN crm_conversion_grants g ON g.client_id=c.id AND g.label=h.label
    WHERE c.project_id=$1 AND c.id=$2 AND h.label=$3 AND h.destination=$4 AND c.version=$5
      AND c.enabled AND h.enabled AND 'events'=ANY(c.scopes) FOR SHARE OF c,h`,
				s.Project, g.Client, g.Label, g.Destination, g.ClientVersion).Scan(&version, &authorized)
			if err == sql.ErrNoRows {
				return nil, problem(409, "Callback changed")
			}
			if err != nil {
				return nil, err
			}
			if version != g.Version || authorized == *g.Authorized {
				return nil, problem(409, "Authorization changed")
			}
			_, err = tx.Exec(`INSERT INTO crm_conversion_grants(client_id,label,destination,client_version,authorized)
    VALUES ($1,$2,$3,$4,$5)
    ON CONFLICT(client_id,label) DO UPDATE SET authorized=$5,destination=$3,client_version=$4,
      changed_at=clock_timestamp(),version=crm_conversion_grants.version+1`, g.Client, g.Label, g.Destination, g.ClientVersion, *g.Authorized)
			if err != nil {
				return nil, err
			}
			action := "crm.orders.conversion.revoked"
			if *g.Authorized {
				action = "crm.orders.conversion.granted"
			}
			if err = record(tx, s, action, g.Client); err != nil {
				return nil, err
			}
		}
		var rows json.RawMessage
		err := tx.QueryRow(`WITH targets AS (
   SELECT c.id AS client_id,c.name,h.label,h.destination,c.version AS client_version,
    coalesce(g.version,0) AS version,coalesce(g.authorized AND g.client_version=c.version AND g.destination=h.destination,false) AS authorized,
    g.changed_at
   FROM open_clients c JOIN open_hooks h ON h.client_id=c.id
   LEFT JOIN crm_conversion_grants g ON g.client_id=c.id AND g.label=h.label
   WHERE c.project_id=$1 AND c.enabled AND h.enabled AND 'events'=ANY(c.scopes)
  ), stats AS (
   SELECT t.*,CASE WHEN t.authorized THEN (
    SELECT count(*) FROM (
     SELECT item_id FROM crm_updates WHERE project_id=$1 AND kind='orders' AND status='paid'
     GROUP BY item_id HAVING min(created_at)>=t.changed_at
    ) paid
   ) ELSE 0 END AS matched FROM targets t
  ) SELECT coalesce(json_agg(stats ORDER BY name,label),'[]') FROM stats`, s.Project).Scan(&rows)
		return rows, err
	})
}
