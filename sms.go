package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type smsService struct {
	*App
	provider smsProvider
}
type smsSubmission struct{ Project, Provider, Account, Key, Phone, Body string }
type smsResult struct{ State, RemoteID, Reason string }
type smsNotice struct{ Project, Provider, Account, Event, Key, Phone, State, RemoteID, Reason string }
type smsProvider interface {
	Authorize(ctx context.Context, project, provider string) (string, error)
	Submit(ctx context.Context, submission smsSubmission) (smsResult, error)
	Lookup(ctx context.Context, submission smsSubmission) (smsResult, error)
	Verify(ctx context.Context, headers http.Header, raw []byte) (smsNotice, error)
}

func (a *App) smsRoutes(m *http.ServeMux) { (&smsService{App: a}).registerSMS(m) }
func (svc *smsService) registerSMS(m *http.ServeMux) {
	const root = "/api/projects/{project}/sms"
	svc.project(m, "GET "+root, svc.listSMS)
	svc.project(m, "GET "+root+"/{id}", svc.listSMS)
	svc.project(m, "POST "+root, svc.writeSMS)
	svc.project(m, "PATCH "+root+"/{id}", svc.writeSMS)
	svc.project(m, "DELETE "+root+"/{id}", svc.writeSMS)
	svc.project(m, "POST "+root+"/suppress", svc.suppressSMS)
	svc.project(m, "POST "+root+"/{id}/submit", svc.submitSMS)
}

type smsDraft struct {
	Request  string   `json:"request_id"`
	Version  int      `json:"version"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Provider string   `json:"provider"`
	Numbers  []string `json:"numbers"`
	Consent  bool     `json:"consent_confirmed"`
	imported int
}

var smsPhonePattern = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

func smsPhone(value string) string {
	v := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(strings.TrimSpace(value))
	if strings.HasPrefix(v, "00") {
		v = "+" + v[2:]
	}
	if !smsPhonePattern.MatchString(v) {
		return ""
	}
	return v
}
func (v *smsDraft) validateSMS() error {
	v.Title = strings.TrimSpace(v.Title)
	v.Body = strings.TrimSpace(v.Body)
	if v.Title == "" || utf8.RuneCountInString(v.Title) > 120 || v.Body == "" || utf8.RuneCountInString(v.Body) > 1600 || strings.ContainsRune(v.Title+v.Body, 0) ||
		!slices.Contains([]string{"twilio", "messagebird", "vonage", "telnyx", "custom"}, v.Provider) || len(v.Numbers) == 0 || len(v.Numbers) > 500 || !v.Consent {
		return problem(400, "Invalid SMS draft or missing batch consent")
	}
	v.imported = len(v.Numbers)
	seen := map[string]bool{}
	unique := []string{}
	for _, raw := range v.Numbers {
		phone := smsPhone(raw)
		if phone == "" {
			return problem(400, "Invalid international number")
		}
		if !seen[phone] {
			unique = append(unique, phone)
			seen[phone] = true
		}
	}
	v.Numbers = unique
	return nil
}

func (svc *smsService) smsTx(r *http.Request, s Scope, fn func(*sql.Tx) (any, error)) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	tx, err := svc.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	write := r.Method != "GET" && r.Method != "HEAD"
	lock := " FOR SHARE OF m"
	if write {
		lock = " FOR UPDATE OF p FOR SHARE OF m"
	}
	var ok bool
	err = tx.QueryRow("SELECT true FROM projects p JOIN members m ON m.project_id=p.id WHERE p.id=$1 AND m.user_id=$2 AND m.role='owner'"+lock, s.Project, s.User).Scan(&ok)
	if err == sql.ErrNoRows {
		return nil, problem(403, "Owner access required")
	}
	if err != nil {
		return nil, err
	}
	out, err := fn(tx)
	if err == sql.ErrNoRows {
		return nil, problem(409, "SMS draft changed or locked")
	}
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if write {
		svc.changed(s.Project)
	}
	return out, nil
}

func (svc *smsService) listSMS(r *http.Request, s Scope) (any, error) {
	return svc.smsTx(r, s, func(tx *sql.Tx) (any, error) {
		var data json.RawMessage
		if id := r.PathValue("id"); id != "" {
			err := tx.QueryRow(`SELECT json_build_object('id',c.id,'version',c.version,'title',c.title,'body',c.body,'provider',c.provider,'submitted',c.account IS NOT NULL,
    'batch',(SELECT json_build_object('id',b.id,'confirmed_by',u.name,'confirmed_at',b.confirmed_at,'imported_count',b.imported_count,'unique_count',b.unique_count)
      FROM sms_consent_batches b JOIN users u ON u.id=b.confirmed_by WHERE b.project_id=c.project_id AND b.campaign=c.id ORDER BY b.confirmed_at DESC LIMIT 1),
    'recipients',(SELECT json_agg(json_build_object('id',id,'phone',phone,'state',effective,'reason',reason) ORDER BY phone)
     FROM sms_status r WHERE r.project_id=c.project_id AND r.campaign=c.id))
    FROM sms_campaigns c WHERE c.project_id=$1 AND c.id=$2 AND c.deleted_at IS NULL`, s.Project, id).Scan(&data)
			if err == sql.ErrNoRows {
				return nil, problem(404, "SMS campaign unavailable")
			}
			return data, err
		}
		page := 1
		if q := r.URL.Query(); q.Has("page") {
			page, _ = strconv.Atoi(q.Get("page"))
		}
		if page < 1 || page > 1000000 {
			return nil, problem(400, "Invalid page")
		}
		err := tx.QueryRow(`WITH campaigns AS (
   SELECT id,title,provider,version,updated_at,account IS NOT NULL AS submitted FROM sms_campaigns WHERE project_id=$1 AND deleted_at IS NULL
   ORDER BY updated_at DESC,id LIMIT 20 OFFSET $2
  ), details AS (
   SELECT c.*,stats.* FROM campaigns c CROSS JOIN LATERAL (
    SELECT count(*) AS total,count(*) FILTER(WHERE effective='draft') AS eligible,
      count(*) FILTER(WHERE effective='suppressed') AS suppressed,
      count(*) FILTER(WHERE effective='queued') AS queued,count(*) FILTER(WHERE effective IN ('sending','unknown')) AS uncertain,
      count(*) FILTER(WHERE effective='accepted') AS accepted,count(*) FILTER(WHERE effective='delivered') AS delivered,
      count(*) FILTER(WHERE effective='failed') AS failed FROM sms_status WHERE project_id=$1 AND campaign=c.id
   ) stats
  ), templates AS (
    SELECT id,title,body FROM broadcast_templates WHERE project_id=$1 AND NOT disabled AND deleted_at IS NULL ORDER BY title
  )
  SELECT json_build_object('items',COALESCE((SELECT json_agg(details ORDER BY updated_at DESC,id) FROM details),'[]'),
   'total',(SELECT count(*) FROM sms_campaigns WHERE project_id=$1 AND deleted_at IS NULL),
   'templates',COALESCE((SELECT json_agg(templates) FROM templates),'[]'),
   'suppressed',(SELECT count(*) FROM sms_optouts WHERE project_id=$1),'available',$3::boolean)`, s.Project, (page-1)*20, svc.provider != nil).Scan(&data)
		return data, err
	})
}

func (svc *smsService) writeSMS(r *http.Request, s Scope) (any, error) {
	var p smsDraft
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	return svc.smsTx(r, s, func(tx *sql.Tx) (any, error) {
		id := r.PathValue("id")
		action := "sms.deleted"
		if r.Method == "DELETE" {
			err := tx.QueryRow(`UPDATE sms_campaigns SET deleted_at=clock_timestamp(),body='',title='',version=version+1 WHERE
    project_id=$1 AND id=$2 AND version=$3 AND account IS NULL AND deleted_at IS NULL RETURNING id`, s.Project, id, p.Version).Scan(&id)
			if err != nil {
				return nil, err
			}
		} else {
			if err := p.validateSMS(); err != nil {
				return nil, err
			}
			if r.Method == "POST" {
				if !messageRequest.MatchString(p.Request) || p.Version != 0 {
					return nil, problem(400, "Invalid request ID")
				}
				action = "sms.created"
				encoded, _ := json.Marshal(p)
				hash := sum(string(encoded))
				err := tx.QueryRow(`INSERT INTO sms_campaigns(project_id,id,creator,request_id,fingerprint,title,body,provider)
     VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(project_id,creator,request_id) DO NOTHING RETURNING id`,
					s.Project, newID(), s.User, p.Request, hash, p.Title, p.Body, p.Provider).Scan(&id)
				if err == sql.ErrNoRows {
					err = tx.QueryRow("SELECT id FROM sms_campaigns WHERE project_id=$1 AND creator=$2 AND request_id=$3 AND fingerprint=$4 AND deleted_at IS NULL", s.Project, s.User, p.Request, hash).Scan(&id)
					return result{"id": id}, err
				}
				if err != nil {
					return nil, err
				}
			} else {
				action = "sms.updated"
				err := tx.QueryRow(`UPDATE sms_campaigns SET title=$4,body=$5,provider=$6,version=version+1,updated_at=clock_timestamp()
     WHERE project_id=$1 AND id=$2 AND version=$3 AND account IS NULL AND deleted_at IS NULL RETURNING id`,
					s.Project, id, p.Version, p.Title, p.Body, p.Provider).Scan(&id)
				if err != nil {
					return nil, err
				}
			}
		}
		if r.Method != "POST" {
			if _, err := tx.Exec("DELETE FROM sms_recipients WHERE project_id=$1 AND campaign=$2", s.Project, id); err != nil {
				return nil, err
			}
		}
		if r.Method != "DELETE" {
			batch := newID()
			if _, err := tx.Exec(`INSERT INTO sms_consent_batches(project_id,campaign,id,confirmed_by,imported_count,unique_count,number_digest)
     VALUES($1,$2,$3,$4,$5,$6,$7)`, s.Project, id, batch, s.User, p.imported, len(p.Numbers), sum(strings.Join(p.Numbers, "\n"))); err != nil {
				return nil, err
			}
			ids := make([]string, len(p.Numbers))
			for i := range ids {
				ids[i] = newID()
			}
			if _, err := tx.Exec(`INSERT INTO sms_recipients(project_id,id,campaign,phone,batch_id)
     SELECT $1,x.id,$2,x.phone,$3 FROM unnest($4::text[],$5::text[]) AS x(id,phone)`, s.Project, id, batch, ids, p.Numbers); err != nil {
				return nil, err
			}
		}
		return result{"id": id}, record(tx, s, action, id)
	})
}

func smsOptOut(tx *sql.Tx, project, phone, source string) error {
	if phone == "" {
		return problem(400, "Invalid recipient")
	}
	if _, err := tx.Exec("INSERT INTO sms_optouts(project_id,phone,source) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", project, phone, source); err != nil {
		return err
	}
	_, err := tx.Exec("UPDATE sms_recipients SET state='suppressed',updated_at=clock_timestamp() WHERE project_id=$1 AND phone=$2 AND state='queued'", project, phone)
	return err
}

func (svc *smsService) suppressSMS(r *http.Request, s Scope) (any, error) {
	return svc.smsTx(r, s, func(tx *sql.Tx) (any, error) {
		var p struct{ Phone string }
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		if err := smsOptOut(tx, s.Project, smsPhone(p.Phone), "owner"); err != nil {
			return nil, err
		}
		return nil, record(tx, s, "sms.suppressed", "")
	})
}

func (svc *smsService) smsAccount(ctx context.Context, project, provider string) (string, error) {
	if svc.provider == nil {
		return "", problem(503, "SMS provider unavailable")
	}
	account, err := svc.provider.Authorize(ctx, project, provider)
	if err != nil || !creditKey(account) {
		return "", problem(403, "SMS account unavailable")
	}
	return account, nil
}

func (svc *smsService) submitSMS(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var p struct {
		Version   int
		Confirmed bool
	}
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if !p.Confirmed {
		return nil, problem(400, "Confirmation required")
	}
	id := r.PathValue("id")
	var provider string
	err := svc.db.QueryRowContext(r.Context(), "SELECT provider FROM sms_campaigns WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL", s.Project, id).Scan(&provider)
	if err == sql.ErrNoRows {
		return nil, problem(404, "SMS campaign unavailable")
	}
	if err != nil {
		return nil, err
	}
	account, err := svc.smsAccount(r.Context(), s.Project, provider)
	if err != nil {
		return nil, err
	}
	return svc.smsTx(r, s, func(tx *sql.Tx) (any, error) {
		var body string
		err := tx.QueryRow(`UPDATE sms_campaigns SET submitted_by=$4,account=$5,version=version+1,updated_at=clock_timestamp()
   WHERE project_id=$1 AND id=$2 AND version=$3 AND account IS NULL AND deleted_at IS NULL AND provider=$6 RETURNING body`,
			s.Project, id, p.Version, s.User, account, provider).Scan(&body)
		if err != nil {
			return nil, err
		}
		if strings.Contains(body, "{{") || strings.Contains(body, "}}") {
			return nil, problem(400, "Resolve template placeholders first")
		}
		_, err = tx.Exec(`UPDATE sms_recipients r SET state=CASE
    WHEN EXISTS(SELECT FROM sms_optouts o WHERE o.project_id=r.project_id AND o.phone=r.phone) THEN 'suppressed'
    ELSE 'queued' END
    WHERE project_id=$1 AND campaign=$2 AND state='draft'`, s.Project, id)
		if err != nil {
			return nil, err
		}
		var count int
		if err = tx.QueryRow("SELECT count(*) FROM sms_recipients WHERE project_id=$1 AND campaign=$2 AND state='queued'", s.Project, id).Scan(&count); err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, problem(409, "No eligible recipients")
		}
		return result{"queued": count}, record(tx, s, "sms.queued", id)
	})
}

func (svc *smsService) smsTarget(ctx context.Context, project, id string) (smsSubmission, string, error) {
	var job smsSubmission
	job.Project, job.Key = project, id
	var state string
	err := svc.db.QueryRowContext(ctx, `SELECT c.provider,c.account,r.phone,c.body,r.state FROM sms_recipients r JOIN sms_campaigns c
 ON c.project_id=r.project_id AND c.id=r.campaign WHERE r.project_id=$1 AND r.id=$2 AND c.account IS NOT NULL`, project, id).
		Scan(&job.Provider, &job.Account, &job.Phone, &job.Body, &state)
	return job, state, err
}

func (svc *smsService) runSMS(ctx context.Context, project, id string) error {
	job, state, err := svc.smsTarget(ctx, project, id)
	if err != nil || state != "queued" {
		return err
	}
	account, err := svc.smsAccount(ctx, project, job.Provider)
	if err != nil || account != job.Account {
		return problem(403, "SMS account unavailable")
	}
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var actor string
	err = tx.QueryRow(`SELECT c.submitted_by FROM sms_recipients r JOIN sms_campaigns c ON c.project_id=r.project_id AND c.id=r.campaign
 JOIN projects p ON p.id=c.project_id WHERE r.project_id=$1 AND r.id=$2 AND r.state='queued' AND c.account=$3 FOR UPDATE OF p`, project, id, account).Scan(&actor)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	var active bool
	err = tx.QueryRow("SELECT true FROM members WHERE project_id=$1 AND user_id=$2 AND role='owner' FOR SHARE", project, actor).Scan(&active)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	err = tx.QueryRow(`UPDATE sms_recipients r SET state=CASE
   WHEN EXISTS(SELECT FROM sms_optouts o WHERE o.project_id=r.project_id AND o.phone=r.phone) THEN 'suppressed'
   WHEN NOT $3::boolean THEN 'failed' ELSE 'sending' END,
   reason=CASE WHEN $3 THEN '' ELSE 'authorization' END, updated_at=clock_timestamp()
   WHERE project_id=$1 AND id=$2 AND state='queued' RETURNING state`, project, id, active).Scan(&state)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil || state != "sending" {
		return err
	}
	reply, e := svc.provider.Submit(ctx, job)
	if e != nil {
		reply = smsResult{State: "unknown"}
	}
	return svc.saveSMS(ctx, job, reply)
}

func (svc *smsService) checkSMS(ctx context.Context, project, id string) error {
	job, state, err := svc.smsTarget(ctx, project, id)
	if err != nil || !slices.Contains([]string{"sending", "unknown", "accepted"}, state) {
		return err
	}
	account, err := svc.smsAccount(ctx, project, job.Provider)
	if err != nil || account != job.Account {
		return problem(403, "SMS account unavailable")
	}
	result, err := svc.provider.Lookup(ctx, job)
	if err != nil {
		return problem(503, "SMS receipt unavailable")
	}
	return svc.saveSMS(ctx, job, result)
}

func (svc *smsService) saveSMS(ctx context.Context, job smsSubmission, reply smsResult) error {
	final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	tx, err := svc.db.BeginTx(final, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = smsAdvance(tx, job, reply); err != nil {
		return err
	}
	return tx.Commit()
}

func smsAdvance(tx *sql.Tx, job smsSubmission, next smsResult) error {
	var state, remote string
	err := tx.QueryRow(`SELECT r.state,COALESCE(r.remote_id,'') FROM sms_recipients r JOIN sms_campaigns c
  ON r.project_id=c.project_id AND r.campaign=c.id WHERE r.project_id=$1 AND r.id=$2 AND c.provider=$3 AND c.account=$4 FOR UPDATE OF r`,
		job.Project, job.Key, job.Provider, job.Account).Scan(&state, &remote)
	if err != nil {
		return err
	}
	if remote != "" && next.RemoteID != "" && remote != next.RemoteID {
		return problem(409, "Receipt mismatch")
	}
	if state == "failed" || state == "delivered" {
		return nil
	}
	if state != "sending" && state != "accepted" && state != "unknown" {
		return problem(409, "SMS not submitted")
	}
	if !slices.Contains([]string{"accepted", "delivered", "failed"}, next.State) || next.State != "failed" && !creditKey(next.RemoteID) {
		next = smsResult{State: "unknown"}
	}
	if state == "accepted" && (next.State == "unknown" || next.State == "accepted") {
		return nil
	}
	reason := ""
	if next.State == "failed" {
		if !creditKey(next.RemoteID) {
			next.RemoteID = ""
		}
		reason = next.Reason
		if !slices.Contains([]string{"rejected", "invalid_number", "unreachable", "blocked", "authorization"}, reason) {
			reason = "provider"
		}
	}
	_, err = tx.Exec(`UPDATE sms_recipients SET state=$3,reason=$4,remote_id=COALESCE(remote_id,NULLIF($5,'')),updated_at=clock_timestamp()
  WHERE project_id=$1 AND id=$2`, job.Project, job.Key, next.State, reason, next.RemoteID)
	return err
}

func (svc *smsService) smsWebhook(ctx context.Context, h http.Header, raw []byte) error {
	if svc.provider == nil {
		return problem(503, "SMS provider unavailable")
	}
	notice, err := svc.provider.Verify(ctx, h, raw)
	if err != nil || !creditKey(notice.Event) {
		return problem(403, "Invalid SMS receipt")
	}
	account, err := svc.smsAccount(ctx, notice.Project, notice.Provider)
	if err != nil || account != notice.Account {
		return problem(403, "Invalid SMS account")
	}
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if notice.State == "unsubscribed" {
		var found bool
		if err = tx.QueryRow("SELECT true FROM projects WHERE id=$1 FOR UPDATE", notice.Project).Scan(&found); err != nil {
			return err
		}
	}
	res, err := tx.Exec("INSERT INTO sms_events(project_id,provider,account,event_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING", notice.Project, notice.Provider, account, notice.Event)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	if notice.State == "unsubscribed" {
		err = smsOptOut(tx, notice.Project, smsPhone(notice.Phone), "provider")
	} else {
		job := smsSubmission{Project: notice.Project, Key: notice.Key, Provider: notice.Provider, Account: notice.Account}
		err = smsAdvance(tx, job, smsResult{State: notice.State, RemoteID: notice.RemoteID, Reason: notice.Reason})
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
