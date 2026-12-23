package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (a *App) sessionAnalysisRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/session-analysis"
	a.project(m, "GET "+root, a.sessionAnalysis)
	a.project(m, "GET "+root+"/{id}", a.sessionAnalysis)
	a.project(m, "POST "+root+"/categories", a.sessionAnalysis)
	a.project(m, "POST "+root+"/{id}", a.sessionAnalysis)
}

type analysisCategory struct {
	ID      string `json:"id"`
	Main    string `json:"main"`
	Sub     string `json:"sub"`
	Enabled *bool  `json:"enabled"`
	Version int    `json:"version"`
}
type annotationInput struct {
	Evidence        string `json:"evidence_id"`
	Category        string `json:"category_id"`
	CategoryVersion int    `json:"category_version"`
	Kind            string `json:"kind"`
	Subject         string `json:"subject"`
	Sentiment       string `json:"sentiment"`
	Reason          string `json:"reason"`
	Version         int    `json:"version"`
}

func (a *App) sessionAnalysis(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	id := r.PathValue("id")
	var category analysisCategory
	var annotation annotationInput
	if r.Method == http.MethodPost {
		var dst any = &annotation
		if id == "" {
			dst = &category
		}
		if err := decode(r, dst); err != nil {
			return nil, err
		}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	zone, err := campaignZone(r, tx, s)
	if err != nil {
		return nil, err
	}
	if r.Method == http.MethodGet {
		var data json.RawMessage
		if id != "" {
			err = tx.QueryRowContext(ctx, analysisDetailSQL, s.Project, id).Scan(&data)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, problem(404, "Closed session not found")
			}
		} else {
			q := r.URL.Query()
			from, to := q.Get("from"), q.Get("to")
			if !q.Has("from") && !q.Has("to") {
				today := time.Now().In(zone)
				from, to = today.AddDate(0, 0, -6).Format(time.DateOnly), today.Format(time.DateOnly)
			}
			start, e1 := time.Parse(time.DateOnly, from)
			end, e2 := time.Parse(time.DateOnly, to)
			page := 1
			var e3 error
			if q.Has("page") {
				page, e3 = strconv.Atoi(q.Get("page"))
			}
			if e1 != nil || e2 != nil || e3 != nil || start.Year() < 1 || end.Before(start) || end.After(start.AddDate(0, 0, 365)) || page < 1 || page > 1000000 {
				return nil, problem(400, "Invalid date range or page")
			}
			switch q.Get("sentiment") {
			case "", "positive", "neutral", "negative", "pending", "analyzed":
			default:
				return nil, problem(400, "Invalid sentiment")
			}
			if !chatText(q.Get("subject"), 120) || !chatText(q.Get("main"), 64) || !chatText(q.Get("sub"), 64) || !chatText(q.Get("kind"), 16) {
				return nil, problem(400, "Invalid filter")
			}
			if source := q.Get("source"); source != "" && source != "manual" && source != "ai" {
				return nil, problem(400, "Invalid annotation source")
			}
			err = tx.QueryRowContext(ctx, analysisSQL, s.Project, from, to, zone.String(), q.Get("sentiment"), q.Get("kind"), q.Get("subject"), q.Get("main"), q.Get("sub"), (page-1)*25, q.Get("export") == "1", q.Get("source")).Scan(&data)
		}
		if err != nil {
			return nil, err
		}
		return data, tx.Commit()
	}
	action := "analysis.annotated"
	var version int
	if id == "" {
		action = "analysis.category"
		category.Main = strings.TrimSpace(category.Main)
		category.Sub = strings.TrimSpace(category.Sub)
		if category.Enabled == nil || category.Main == "" || category.Sub == "" || !chatText(category.Main, 64) || !chatText(category.Sub, 64) || category.Version < 0 {
			return nil, problem(400, "Invalid category")
		}
		id = category.ID
		if id == "" && category.Version == 0 {
			id = newID()
			err = tx.QueryRowContext(ctx, `INSERT INTO analysis_categories(project_id,id,main,sub,enabled) VALUES($1,$2,$3,$4,$5) RETURNING version`, s.Project, id, category.Main, category.Sub, *category.Enabled).Scan(&version)
		} else {
			err = tx.QueryRowContext(ctx, `UPDATE analysis_categories SET main=$3,sub=$4,enabled=$5,version=version+1
   WHERE project_id=$1 AND id=$2 AND version=$6 RETURNING version`, s.Project, id, category.Main, category.Sub, *category.Enabled, category.Version).Scan(&version)
		}
	} else {
		version, err = saveAnnotation(r, tx, s, annotation)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(409, "Category or annotation changed")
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
	return result{"id": id, "version": version}, nil
}

func saveAnnotation(r *http.Request, tx *sql.Tx, s Scope, v annotationInput) (int, error) {
	v.Subject = strings.TrimSpace(v.Subject)
	v.Reason = strings.TrimSpace(v.Reason)
	if v.Reason == "" || !chatText(v.Reason, 2000) || v.Subject == "" || !chatText(v.Subject, 120) || v.Version < 0 || v.CategoryVersion < 1 ||
		v.Evidence == "" || v.Category == "" || !chatText(v.Evidence, 64) || !chatText(v.Category, 64) ||
		(v.Kind != "app" && v.Kind != "game" && v.Kind != "platform") || (v.Sentiment != "positive" && v.Sentiment != "neutral" && v.Sentiment != "negative") {
		return 0, problem(400, "Invalid annotation")
	}
	ctx := r.Context()
	id := r.PathValue("id")
	var found bool
	err := tx.QueryRowContext(ctx, `SELECT true FROM chat_sessions s JOIN chat_messages m
 ON (m.project_id,m.session_id)=(s.project_id,s.id)
 WHERE s.project_id=$1 AND s.id=$2 AND s.closed_at IS NOT NULL AND m.id=$3 AND m.kind='incoming'
 FOR UPDATE OF s`, s.Project, id, v.Evidence).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, problem(404, "Closed session or incoming evidence not found")
	}
	if err != nil {
		return 0, err
	}
	// Serialize the next version per session while protecting the selected category from edits.
	var version int
	err = tx.QueryRowContext(ctx, `WITH chosen AS (
 SELECT id,main,sub FROM analysis_categories WHERE project_id=$1 AND id=$6 AND version=$7 AND enabled FOR SHARE
 ), prior AS (
 SELECT coalesce(max(version),0) AS latest, count(*) FILTER(WHERE source='manual') AS humans
 FROM session_annotations WHERE project_id=$1 AND session_id=$2
 )
 INSERT INTO session_annotations(project_id,session_id,version,actor_id,evidence_id,category_id,main,sub,kind,subject,sentiment,reason)
 SELECT $1,$2,latest+1,$4,$5,id,main,sub,$8,$9,$10,$11 FROM chosen,prior
 WHERE $3::int=latest OR ($3=0 AND humans=0)
 RETURNING version`, s.Project, id, v.Version, s.User, v.Evidence, v.Category, v.CategoryVersion, v.Kind, v.Subject, v.Sentiment, v.Reason).Scan(&version)
	return version, err
}

const analysisSQL = `
WITH samples AS (
 SELECT s.id,s.started_at,s.closed_at,d.name AS customer,u.name AS agent,
 a.version,a.kind,a.subject,a.main,a.sub,a.sentiment,a.evidence_id,a.reason,
 a.source,a.provider,a.model,coalesce(actor.name,a.provider||' / '||a.model) AS reviewer,a.created_at AS annotated_at
 FROM chat_sessions s JOIN chat_conversations c ON (c.project_id,c.id)=(s.project_id,s.conversation_id)
 JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
 LEFT JOIN users u ON u.id=s.assignee_id
 LEFT JOIN LATERAL (SELECT * FROM session_annotations x
  WHERE x.project_id=s.project_id AND x.session_id=s.id ORDER BY version DESC LIMIT 1) a ON true
 LEFT JOIN users actor ON actor.id=a.actor_id
 WHERE s.project_id=$1 AND s.closed_at IS NOT NULL
 AND s.started_at>=($2::date::timestamp AT TIME ZONE $4) AND s.started_at<(($3::date+1)::timestamp AT TIME ZONE $4)
), stats AS (
 SELECT kind,subject,main,sub,grouping(kind,subject,main,sub) AS dimension,
 count(*) AS sessions,count(sentiment) AS analyzed,
 count(*) FILTER(WHERE source='manual') AS manual,count(*) FILTER(WHERE source='ai') AS ai,
 count(*) FILTER(WHERE sentiment='positive') AS positive,
 count(*) FILTER(WHERE sentiment='neutral') AS neutral,
 count(*) FILTER(WHERE sentiment='negative') AS negative
 FROM samples GROUP BY GROUPING SETS((),(kind,subject),(main),(main,sub))
 HAVING grouping(kind,subject,main,sub)=15 OR count(sentiment)>0
), ranked AS (
 SELECT *,row_number() OVER(PARTITION BY dimension ORDER BY sessions DESC,main,sub,kind,subject) AS position FROM stats
), matched AS (
 SELECT * FROM samples WHERE ($5='' OR ($5='pending' AND sentiment IS NULL)
 OR ($5='analyzed' AND sentiment IS NOT NULL) OR sentiment=$5)
 AND ($6='' OR kind=$6) AND ($7='' OR subject=$7) AND ($8='' OR main=$8) AND ($9='' OR sub=$9)
 AND ($12='' OR source=$12)
), shown AS (
 SELECT * FROM matched ORDER BY started_at DESC,id LIMIT (CASE WHEN $11::boolean THEN NULL ELSE 25 END)
 OFFSET (CASE WHEN $11 THEN 0 ELSE $10::int END)
), categories AS (SELECT id,main,sub,enabled,version FROM analysis_categories WHERE project_id=$1)
SELECT jsonb_build_object('from',$2::date,'to',$3::date,'timezone',$4::text,'as_of',statement_timestamp(),
 'summary',(SELECT to_jsonb(stats) FROM stats WHERE dimension=15),
 'subjects',coalesce((SELECT jsonb_agg(r ORDER BY position) FROM ranked r WHERE dimension=3 AND position<=30),'[]'),
 'mains',coalesce((SELECT jsonb_agg(r ORDER BY position) FROM ranked r WHERE dimension=13),'[]'),
 'subs',coalesce((SELECT jsonb_agg(r ORDER BY position) FROM ranked r WHERE dimension=12 AND position<=100),'[]'),
 'categories',coalesce((SELECT jsonb_agg(c ORDER BY main,sub) FROM categories c),'[]'),
 'total',(SELECT count(*) FROM matched),
 'items',coalesce((SELECT jsonb_agg(s ORDER BY started_at DESC,id) FROM shown s),'[]'))`

const analysisDetailSQL = `SELECT jsonb_build_object('id',s.id,'customer',d.name,'started_at',s.started_at,'closed_at',s.closed_at,
 'messages',coalesce((SELECT jsonb_agg(jsonb_build_object('id',m.id,'body',m.body,'author',m.author,'kind',m.kind,'created_at',m.created_at) ORDER BY m.seq)
 FROM chat_messages m WHERE m.project_id=s.project_id AND m.session_id=s.id AND m.kind IN ('incoming','outgoing')),'[]'),
 'history',coalesce((SELECT jsonb_agg(to_jsonb(a)||jsonb_build_object('actor',coalesce(u.name,a.provider||' / '||a.model)) ORDER BY a.version)
 FROM session_annotations a LEFT JOIN users u ON u.id=a.actor_id WHERE a.project_id=s.project_id AND a.session_id=s.id),'[]'))
 FROM chat_sessions s JOIN chat_conversations c ON (c.project_id,c.id)=(s.project_id,s.conversation_id)
 JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
 WHERE s.project_id=$1 AND s.id=$2 AND s.closed_at IS NOT NULL`
