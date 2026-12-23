package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

func (a *App) campaignRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/campaigns"
	a.project(m, "GET "+root, a.listDrafts)
	a.project(m, "POST "+root, a.writeDraft)
	a.project(m, "PATCH "+root+"/{id}", a.writeDraft)
	a.project(m, "DELETE "+root+"/{id}", a.changeCampaign)
	a.project(m, "POST "+root+"/{id}/{action}", a.changeCampaign)
	a.project(m, "GET "+root+"/{id}/occurrences", a.campaignHistory)
	a.project(m, "POST "+root+"/batch", a.changeCampaign)
}

type campaignVariant struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Title   string `json:"title"`
	Body    string `json:"body"`
}

type campaignInput struct {
	Recurrence string            `json:"recurrence"`
	Account    string            `json:"account_id"`
	Stage      string            `json:"stage_id"`
	Timezone   string            `json:"timezone,omitempty"`
	Variants   []campaignVariant `json:"variants"`
	Request    string            `json:"request_id,omitempty"`
	Title      string            `json:"title"`
	Body       string            `json:"body"`
	Tag        string            `json:"tag"`
	Planned    string            `json:"planned_local"`
	Version    int               `json:"version"`
}

type campaignDraft struct {
	Authorized bool       `json:"authorized"`
	Status     string     `json:"status"`
	Next       *time.Time `json:"next_run_at"`
	Deleted    *time.Time `json:"deleted_at"`
	Runs       int        `json:"occurrences"`
	campaignInput
	ID         string    `json:"id"`
	Author     string    `json:"author"`
	Updated    time.Time `json:"updated_at"`
	Recipients int       `json:"recipients"`
}

const campaignLayout = "2006-01-02T15:04"

func campaignZone(r *http.Request, tx *sql.Tx, s Scope) (*time.Location, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var zone string
	err := tx.QueryRowContext(r.Context(), `SELECT p.timezone FROM projects p JOIN members m ON m.project_id=p.id
   WHERE p.id=$1 AND m.user_id=$2 AND m.role='owner' FOR SHARE OF p,m`, s.Project, s.User).Scan(&zone)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(403, "Owner access required")
	}
	if err != nil {
		return nil, err
	}
	return time.LoadLocation(zone)
}

func (a *App) listDrafts(r *http.Request, s Scope) (any, error) {
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	loc, err := campaignZone(r, tx, s)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{"": 0}
	var options json.RawMessage
	err = tx.QueryRowContext(ctx, `SELECT json_build_object(
	 'accounts',coalesce((SELECT json_agg(json_build_object('id',id,'name',name,'channel',channel,
	   'active',status='active' AND (expires_at IS NULL OR expires_at>now())) ORDER BY name,id)
	   FROM channel_accounts WHERE project_id=$1),'[]'),
	 'stages',coalesce((SELECT json_agg(json_build_object('id',l.id,'name',l.name,'name_en',l.name_en) ORDER BY l.sort,l.id)
	   FROM lifecycle_stages l JOIN projects p ON p.id=l.project_id WHERE l.project_id=$1 AND l.enabled AND p.lifecycle_enabled),'[]'),
	 'audiences',coalesce((SELECT json_agg(a) FROM (
	   SELECT coalesce(account_id,'') AS account_id,coalesce(stage_id,'') AS stage_id,tag,count(DISTINCT id) AS total,
	    count(DISTINCT id) FILTER(WHERE blocked) AS blocked FROM campaign_contacts c
	    CROSS JOIN LATERAL unnest(array_append(c.tags,'')) AS t(tag) WHERE c.project_id=$1 GROUP BY account_id,stage_id,tag
	  ) a),'[]'))`, s.Project).Scan(&options)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT tag,COUNT(DISTINCT c.id) FROM chat_contacts c
      CROSS JOIN LATERAL unnest(array_append(c.tags,'')) AS t(tag) WHERE c.project_id=$1 AND c.customer_deleted_at IS NULL GROUP BY tag`, s.Project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var tag string
		var n int
		if err = rows.Scan(&tag, &n); err != nil {
			return nil, err
		}
		counts[tag] = n
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	view := r.URL.Query().Get("view")
	switch view {
	case "", "broadcasts", "recurring", "trash":
	default:
		return nil, problem(400, "Invalid campaign view")
	}
	rows, err = tx.QueryContext(ctx, `SELECT d.id,d.title,d.body,d.tag,d.planned_at,d.version,d.updated_at,u.name,d.variants,
	   d.authorized_version IS NOT NULL,d.recurrence,d.status,d.next_run_at,d.deleted_at,coalesce(d.account_id,''),coalesce(d.stage_id,''),
	   (SELECT count(*) FROM campaign_occurrences o WHERE (o.project_id,o.campaign_id)=(d.project_id,d.id)),
	   (SELECT count(*) FROM campaign_contacts c WHERE c.project_id=d.project_id AND c.account_id IS NOT DISTINCT FROM d.account_id
	    AND (d.stage_id IS NULL OR d.stage_id=c.stage_id) AND (d.tag='' OR d.tag=ANY(c.tags)))
      FROM campaign_drafts d JOIN users u ON u.id=d.created_by WHERE d.project_id=$1
       AND (d.deleted_at IS NOT NULL)=($2='trash')
       AND ($2<>'recurring' OR d.recurrence<>'once') AND ($2<>'broadcasts' OR d.recurrence='once')
       ORDER BY d.updated_at DESC,d.id`, s.Project, view)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	drafts := []campaignDraft{}
	for rows.Next() {
		var v campaignDraft
		var planned sql.NullTime
		var raw []byte
		if err = rows.Scan(&v.ID, &v.Title, &v.Body, &v.Tag, &planned, &v.Version, &v.Updated, &v.Author, &raw, &v.Authorized, &v.Recurrence, &v.Status, &v.Next, &v.Deleted, &v.Account, &v.Stage, &v.Runs, &v.Recipients); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &v.Variants); err != nil {
			return nil, err
		}
		if planned.Valid {
			v.Planned = planned.Time.In(loc).Format(campaignLayout)
		}

		drafts = append(drafts, v)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return result{"drafts": drafts, "options": options, "counts": counts, "timezone": loc.String(), "delivery_enabled": a.campaignProvider != nil}, tx.Commit()
}

func (a *App) writeDraft(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	id := r.PathValue("id")
	ctx := r.Context()
	var v campaignInput
	if vErr := decode(r, &v); vErr != nil {
		return nil, vErr
	}
	if v.Recurrence == "" {
		v.Recurrence = "once"
	}
	switch v.Recurrence {
	case "once":
	case "daily", "weekly", "monthly":
		if v.Planned == "" {
			return nil, problem(400, "Start time required")
		}
	default:
		return nil, problem(400, "Invalid recurrence")
	}
	v.Title = strings.TrimSpace(v.Title)
	v.Body = strings.TrimSpace(v.Body)
	v.Tag = strings.TrimSpace(v.Tag)
	if v.Title == "" || (v.Body == "" && len(v.Variants) == 0) || utf8.RuneCountInString(v.Title) > 120 || utf8.RuneCountInString(v.Body) > 5000 ||
		len(v.Tag) > 500 || (id == "" && (strings.TrimSpace(v.Request) == "" || len(v.Request) > 128)) || (id != "" && v.Version <= 0) {
		return nil, problem(400, "Invalid draft")
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	loc, err := campaignZone(r, tx, s)
	if err != nil {
		return nil, err
	}
	if v.Timezone != "" && v.Timezone != loc.String() {
		return nil, problem(409, "Project time zone changed")
	}
	var planned *time.Time
	if v.Planned != "" {
		instant, e := scheduleInstant(v.Planned, loc)
		if e != nil {
			return nil, e
		}
		planned = &instant
	}
	var valid bool
	err = tx.QueryRowContext(ctx, `SELECT
	 ($2='' OR EXISTS(SELECT FROM channel_accounts WHERE project_id=$1 AND id=$2))
	 AND ($3='' OR EXISTS(SELECT FROM lifecycle_stages l JOIN projects p ON p.id=l.project_id
	    WHERE l.project_id=$1 AND l.id=$3 AND l.enabled AND p.lifecycle_enabled))
	 AND ($4='' OR EXISTS(SELECT FROM campaign_contacts WHERE project_id=$1 AND account_id IS NOT DISTINCT FROM nullif($2,'') AND $4=ANY(tags)))`,
		s.Project, v.Account, v.Stage, v.Tag).Scan(&valid)
	if err != nil {
		return nil, err
	}
	if !valid {
		return nil, problem(409, "Audience changed")
	}
	if v.Variants == nil {
		v.Variants = []campaignVariant{}
	}
	seen := map[string]bool{}
	for i := range v.Variants {
		choice := &v.Variants[i]
		if seen[choice.ID] || choice.ID == "" {
			return nil, problem(400, "Duplicate or empty template")
		}
		seen[choice.ID] = true
		err = tx.QueryRowContext(ctx, `SELECT title,body FROM broadcast_templates WHERE project_id=$1 AND id=$2 AND version=$3 AND deleted_at IS NULL AND NOT disabled FOR SHARE`, s.Project, choice.ID, choice.Version).Scan(&choice.Title, &choice.Body)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(409, "Template changed")
		}
		if err != nil {
			return nil, err
		}
	}
	if len(v.Variants) > 0 {
		v.Body = v.Variants[0].Body
	}
	raw, err := json.Marshal(v.Variants)
	if err != nil {
		return nil, err
	}
	var action string
	if id == "" {
		action = "draft.created"
		id = newID()
		err = tx.QueryRowContext(ctx, `INSERT INTO campaign_drafts(project_id,id,request_id,created_by,title,body,tag,planned_at,variants,recurrence,account_id,stage_id)
      VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,nullif($11,''),nullif($12,'')) ON CONFLICT(project_id,created_by,request_id) DO NOTHING RETURNING id`,
			s.Project, id, v.Request, s.User, v.Title, v.Body, v.Tag, planned, string(raw), v.Recurrence, v.Account, v.Stage).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			var match bool
			err = tx.QueryRowContext(ctx, `SELECT id,title=$4 AND body=$5 AND tag=$6 AND planned_at IS NOT DISTINCT FROM $7 AND variants=$8::jsonb AND recurrence=$9 AND account_id IS NOT DISTINCT FROM nullif($10,'') AND stage_id IS NOT DISTINCT FROM nullif($11,'') AND deleted_at IS NULL
        FROM campaign_drafts WHERE project_id=$1 AND created_by=$2 AND request_id=$3`,
				s.Project, s.User, v.Request, v.Title, v.Body, v.Tag, planned, string(raw), v.Recurrence, v.Account, v.Stage).Scan(&id, &match)
			if err != nil {
				return nil, err
			}
			if !match {
				return nil, problem(409, "Draft changed")
			}
			return result{"id": id}, nil
		}
		if err != nil {
			return nil, err
		}
	} else {
		action = "draft.updated"
		res, err := tx.ExecContext(ctx, `UPDATE campaign_drafts SET title=$4,body=$5,tag=$6,planned_at=$7,variants=$8,
           recurrence=$9,account_id=nullif($10,''),stage_id=nullif($11,''),status='draft',scheduled_by=NULL,schedule_zone=NULL,
           version=version+1,updated_at=clock_timestamp() WHERE project_id=$1 AND id=$2 AND version=$3 AND deleted_at IS NULL AND status<>'scheduled'`,
			s.Project, id, v.Version, v.Title, v.Body, v.Tag, planned, string(raw), v.Recurrence, v.Account, v.Stage)
		if err != nil {
			return nil, err
		}
		n, e := res.RowsAffected()
		if e != nil {
			return nil, e
		}
		if n != 1 {
			return nil, problem(409, "Draft changed")
		}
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
