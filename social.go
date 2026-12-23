package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type socialService struct {
	*App
	provider socialProvider
}
type socialAccount struct {
	Project string `json:"-"`
	ID      string `json:"id"`
	Name    string `json:"name"`
}
type socialFile struct {
	Name, Format string
	Data         []byte
}
type socialPayload struct {
	Body  string
	Files []socialFile
}
type socialReceipt struct{ State, RemoteID string }
type socialProvider interface {
	Accounts(ctx context.Context, project string) ([]socialAccount, error)
	Publish(ctx context.Context, account socialAccount, key string, payload socialPayload) (socialReceipt, error)
	Lookup(ctx context.Context, account socialAccount, key string) (socialReceipt, error)
}

func (a *App) socialRoutes(m *http.ServeMux) { (&socialService{App: a}).routes(m) }
func (svc *socialService) routes(m *http.ServeMux) {
	const root = "/api/projects/{project}/social-posts"
	svc.project(m, "GET "+root, svc.list)
	svc.project(m, "POST "+root, svc.write)
	svc.project(m, "PATCH "+root+"/{id}", svc.write)
	svc.project(m, "DELETE "+root+"/{id}", svc.write)
	svc.project(m, "POST "+root+"/{id}/queue", svc.queue)
	svc.project(m, "POST "+root+"/{id}/retry", svc.queue)
}

func (svc *socialService) accounts(ctx context.Context, project string) ([]socialAccount, error) {
	if svc.provider == nil {
		return nil, problem(503, "Social provider unavailable")
	}
	list, err := svc.provider.Accounts(ctx, project)
	if err != nil {
		return nil, problem(503, "Social provider unavailable")
	}
	out := []socialAccount{}
	for _, v := range list {
		if v.Project == project && v.ID != "" && len(v.ID) <= 180 && !strings.ContainsRune(v.ID, 0) {
			out = append(out, v)
		}
	}
	return out, nil
}

func (svc *socialService) list(r *http.Request, s Scope) (any, error) {
	ctx := r.Context()
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	zone, err := campaignZone(r, tx, s)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	status, search := q.Get("status"), strings.TrimSpace(q.Get("q"))
	page := 1
	if q.Has("page") {
		page, _ = strconv.Atoi(q.Get("page"))
	}
	if page < 1 || page > 1000000 || utf8.RuneCountInString(search) > 120 || strings.ContainsRune(search, 0) || !slices.Contains([]string{"", "draft", "scheduled", "publishing", "attention", "published"}, status) {
		return nil, problem(400, "Invalid social filters")
	}
	var items, files json.RawMessage
	var total int
	err = tx.QueryRowContext(ctx, `WITH matched AS (
 SELECT p.id,p.title,p.body,p.attachments,p.status,p.issue,p.version,p.account,p.updated_at,u.name AS author,
 COALESCE(to_char(p.planned_at AT TIME ZONE $2,'YYYY-MM-DD"T"HH24:MI'),'') AS planned_local
 FROM social_posts p JOIN users u ON u.id=p.creator WHERE p.project_id=$1 AND p.deleted_at IS NULL
 AND ($3::text='' OR p.status=$3) AND ($4::text='' OR strpos(lower(p.title||' '||p.body||' '||u.name),lower($4))>0)
 ), page AS (SELECT * FROM matched ORDER BY updated_at DESC,id LIMIT 20 OFFSET $5),
 files AS (SELECT id,name,kind,size,format FROM materials WHERE project_id=$1 AND version>0 ORDER BY name,id)
 SELECT COALESCE((SELECT json_agg(page) FROM page),'[]'),(SELECT count(*) FROM matched),COALESCE((SELECT json_agg(files) FROM files),'[]')`,
		s.Project, zone.String(), status, search, (page-1)*20).Scan(&items, &total, &files)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	accounts, e := svc.accounts(ctx, s.Project)
	if e != nil {
		accounts = []socialAccount{}
	}
	return result{"items": items, "total": total, "files": files, "timezone": zone.String(), "accounts": accounts, "available": e == nil}, nil
}

type socialDraft struct {
	Title       string   `json:"title"`
	Body        string   `json:"body"`
	Attachments []string `json:"attachments"`
	Planned     string   `json:"planned_local"`
	Request     string   `json:"request_id"`
	Version     int      `json:"version"`
}

func socialFiles(tx *sql.Tx, project string, ids []string, includeData bool) ([]socialFile, error) {
	var out []socialFile
	var used int
	for i, id := range ids {
		if len(id) != 32 || slices.Contains(ids[:i], id) || strings.ContainsRune(id, 0) {
			return nil, problem(400, "Invalid attachment")
		}
		var f socialFile
		var size int
		err := tx.QueryRow(`SELECT filename,format,size,CASE WHEN $3 THEN payload ELSE ''::bytea END
   FROM materials WHERE project_id=$1 AND id=$2 AND version>0 FOR SHARE`, project, id, includeData).Scan(&f.Name, &f.Format, &size, &f.Data)
		if err == sql.ErrNoRows {
			return nil, problem(409, "Attachment unavailable")
		}
		if err != nil {
			return nil, err
		}
		used += size
		if used > 20<<20 {
			return nil, problem(400, "Attachments too large")
		}
		out = append(out, f)
	}
	return out, nil
}

func (svc *socialService) write(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var p socialDraft
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	ctx := r.Context()
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	loc, err := campaignZone(r, tx, s)
	if err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	action := "social.deleted"
	if r.Method == "DELETE" {
		err = tx.QueryRow(`UPDATE social_posts SET deleted_at=clock_timestamp(),title='',body='',attachments='{}',planned_at=NULL,version=version+1
   WHERE project_id=$1 AND id=$2 AND version=$3 AND status='draft' AND deleted_at IS NULL RETURNING id`, s.Project, id, p.Version).Scan(&id)
	} else {
		p.Title, p.Body = strings.TrimSpace(p.Title), strings.TrimSpace(p.Body)
		if p.Title == "" || utf8.RuneCountInString(p.Title) > 120 || p.Body == "" || utf8.RuneCountInString(p.Body) > 5000 || strings.ContainsRune(p.Title+p.Body, 0) || len(p.Attachments) > 4 {
			return nil, problem(400, "Invalid social draft")
		}
		if p.Attachments == nil {
			p.Attachments = []string{}
		}
		var planned *time.Time
		if p.Planned != "" {
			instant, e := time.ParseInLocation(campaignLayout, p.Planned, loc)
			if e != nil || instant.Year() < 1 || instant.Format(campaignLayout) != p.Planned {
				return nil, problem(400, "Invalid local time")
			}
			planned = &instant
		}
		if _, err = socialFiles(tx, s.Project, p.Attachments, false); err != nil {
			return nil, err
		}
		if r.Method == "POST" {
			if p.Version != 0 || !messageRequest.MatchString(p.Request) {
				return nil, problem(400, "Invalid request ID")
			}
			action = "social.created"
			err = tx.QueryRow(`INSERT INTO social_posts(project_id,id,creator,request_id,title,body,attachments,planned_at)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(project_id,creator,request_id) DO NOTHING RETURNING id`,
				s.Project, newID(), s.User, p.Request, p.Title, p.Body, p.Attachments, planned).Scan(&id)
			if err == sql.ErrNoRows {
				err = tx.QueryRow(`SELECT id FROM social_posts WHERE project_id=$1 AND creator=$2 AND request_id=$3 AND title=$4 AND body=$5
     AND attachments=$6 AND planned_at IS NOT DISTINCT FROM $7 AND deleted_at IS NULL`, s.Project, s.User, p.Request, p.Title, p.Body, p.Attachments, planned).Scan(&id)
				if err == nil {
					return result{"id": id}, nil
				}
			}
		} else {
			action = "social.updated"
			err = tx.QueryRow(`UPDATE social_posts SET title=$4,body=$5,attachments=$6,planned_at=$7,updated_at=clock_timestamp(),version=version+1
    WHERE project_id=$1 AND id=$2 AND version=$3 AND status='draft' AND deleted_at IS NULL RETURNING id`,
				s.Project, id, p.Version, p.Title, p.Body, p.Attachments, planned).Scan(&id)
		}
	}
	if err == sql.ErrNoRows {
		return nil, problem(409, "Social draft changed or locked")
	}
	if err != nil {
		return nil, err
	}
	if err = record(tx, s, action, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	svc.changed(s.Project)
	return result{"id": id}, nil
}

func (svc *socialService) queue(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var p struct {
		Version int
		Account string
	}
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	ctx := r.Context()
	accounts, err := svc.accounts(ctx, s.Project)
	if err != nil {
		return nil, err
	}
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = campaignZone(r, tx, s); err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	var status, issue, accountID string
	var refs []byte
	err = tx.QueryRow(`SELECT status,issue,COALESCE(account,''),to_json(attachments) FROM social_posts
  WHERE project_id=$1 AND id=$2 AND version=$3 AND deleted_at IS NULL FOR UPDATE`, s.Project, id, p.Version).Scan(&status, &issue, &accountID, &refs)
	if err == sql.ErrNoRows {
		return nil, problem(409, "Post changed")
	}
	if err != nil {
		return nil, err
	}
	retry := strings.HasSuffix(r.URL.Path, "/retry")
	if !retry && status != "draft" || retry && status != "attention" && status != "publishing" {
		return nil, problem(409, "Post not eligible")
	}
	if !retry {
		accountID = p.Account
	}
	i := slices.IndexFunc(accounts, func(a socialAccount) bool { return a.ID == accountID })
	if i < 0 {
		return nil, problem(403, "Account unavailable")
	}
	if retry && (issue == "unknown" || status == "publishing") {
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		receipt, e := svc.provider.Lookup(ctx, accounts[i], id)
		return svc.resolve(ctx, s.Project, id, p.Version, receipt, e)
	}
	var ids []string
	if err = json.Unmarshal(refs, &ids); err != nil {
		return nil, err
	}
	if _, err = socialFiles(tx, s.Project, ids, false); err != nil {
		return nil, err
	}
	_, err = tx.Exec(`UPDATE social_posts SET account=$3,queued_by=$4,status='scheduled',issue='',version=version+1,
  updated_at=clock_timestamp() WHERE project_id=$1 AND id=$2`, s.Project, id, accountID, s.User)
	if err != nil {
		return nil, err
	}
	if err = record(tx, s, "social.queued", id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	svc.changed(s.Project)
	return result{"status": "scheduled"}, nil
}

func (svc *socialService) deliver(ctx context.Context, project, id string) error {
	accounts, err := svc.accounts(ctx, project)
	if err != nil {
		return err
	}
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var payload socialPayload
	var refs []byte
	var account, actor string
	err = tx.QueryRowContext(ctx, `SELECT account,queued_by,body,to_json(attachments) FROM social_posts WHERE project_id=$1 AND id=$2
 AND status='scheduled' AND (planned_at IS NULL OR planned_at<=now()) FOR UPDATE SKIP LOCKED`, project, id).Scan(&account, &actor, &payload.Body, &refs)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	i := slices.IndexFunc(accounts, func(a socialAccount) bool { return a.ID == account })
	status, issue := "publishing", ""
	var owner bool
	err = tx.QueryRow("SELECT true FROM members WHERE project_id=$1 AND user_id=$2 AND role='owner' FOR SHARE", project, actor).Scan(&owner)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if !owner || i < 0 {
		status, issue = "attention", "authorization"
	} else {
		var ids []string
		if err = json.Unmarshal(refs, &ids); err != nil {
			return err
		}
		payload.Files, err = socialFiles(tx, project, ids, true)
		if _, ok := err.(*requestError); ok {
			status, issue = "attention", "attachment"
		} else if err != nil {
			return err
		}
	}
	var version int
	err = tx.QueryRow(`UPDATE social_posts SET status=$3,issue=$4,version=version+1,updated_at=clock_timestamp()
 WHERE project_id=$1 AND id=$2 RETURNING version`, project, id, status, issue).Scan(&version)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if status == "attention" {
		return nil
	}
	receipt, e := svc.provider.Publish(ctx, accounts[i], id, payload)
	_, err = svc.resolve(ctx, project, id, version, receipt, e)
	return err
}

func (svc *socialService) resolve(ctx context.Context, project, id string, version int, receipt socialReceipt, providerErr error) (any, error) {
	status, issue, remote := "attention", "unknown", ""
	if providerErr == nil {
		if receipt.State == "published" && creditKey(receipt.RemoteID) {
			status, issue, remote = "published", "", receipt.RemoteID
		}
		if receipt.State == "rejected" && receipt.RemoteID == "" {
			issue = "rejected"
		}
	}
	final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	res, err := svc.db.ExecContext(final, `UPDATE social_posts SET status=$4,issue=$5,receipt=NULLIF($6,''),version=version+1,
  updated_at=clock_timestamp() WHERE project_id=$1 AND id=$2 AND version=$3
  AND (status='publishing' OR (status='attention' AND issue='unknown'))`, project, id, version, status, issue, remote)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, problem(409, "Post changed")
	}
	svc.changed(project)
	return result{"status": status, "issue": issue}, nil
}
