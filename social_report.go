package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// Accounts must be a complete list of active TikTok analytics grants.
// ID is the provider's canonical, namespaced account key, never a credential.
type tikTokReportProvider interface {
	TikTokAccounts(context.Context, string) ([]socialAccount, error)
	ReadTikTok(context.Context, socialAccount) (tikTokSnapshot, error)
}

type tikTokSnapshot struct {
	Account                             socialAccount
	ObservedAt                          time.Time
	Followers, Following, Likes, Videos *int64
}

type socialReportService struct {
	*App
	provider tikTokReportProvider
	clock    func() time.Time
}

func (a *App) socialReportRoutes(m *http.ServeMux) {
	(&socialReportService{App: a}).routes(m)
}

func (svc *socialReportService) routes(m *http.ServeMux) {
	svc.project(m, "GET /api/projects/{project}/reports/social-accounts", svc.report)
}

func (svc *socialReportService) now() time.Time {
	if svc.clock != nil {
		return svc.clock().UTC()
	}
	return time.Now().UTC()
}

func (svc *socialReportService) grants(ctx context.Context, project string) (map[string]socialAccount, error) {
	accounts, err := svc.provider.TikTokAccounts(ctx, project)
	if err != nil {
		return nil, problem(503, "TikTok authorization unavailable")
	}
	out := map[string]socialAccount{}
	for _, acc := range accounts {
		_, duplicate := out[acc.ID]
		if duplicate || acc.Project != project || strings.TrimSpace(acc.ID) == "" || strings.TrimSpace(acc.ID) != acc.ID || !chatText(acc.ID, 180) || strings.TrimSpace(acc.Name) == "" || !chatText(acc.Name, 180) {
			return nil, problem(403, "Invalid TikTok account ownership")
		}
		out[acc.ID] = acc
	}
	return out, nil
}

func (s tikTokSnapshot) valid(acc socialAccount, now time.Time) bool {
	if s.Account.Project != acc.Project || s.Account.ID != acc.ID || s.ObservedAt.After(now) || s.ObservedAt.UTC().Format(time.DateOnly) != now.UTC().Format(time.DateOnly) {
		return false
	}
	anyValue := false
	for _, n := range []*int64{s.Followers, s.Following, s.Likes, s.Videos} {
		if n == nil {
			continue
		}
		if *n < 0 || *n > 1<<53-1 {
			return false
		}
		anyValue = true
	}
	return anyValue
}

// Only an internal, authorized adapter can collect data. A worker may retry
// within the same UTC day. There is no date or metric input from the browser.
func (svc *socialReportService) collect(ctx context.Context, project string) (int, error) {
	if svc.provider == nil {
		return 0, problem(503, "TikTok analytics unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var acquired bool
	err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('tiktok-report:'||id,0)) FROM projects WHERE id=$1`, project).Scan(&acquired)
	if err == sql.ErrNoRows {
		return 0, problem(404, "Project not found")
	}
	if err != nil || !acquired {
		return 0, err
	}
	accounts, err := svc.grants(ctx, project)
	if err != nil {
		return 0, err
	}
	day := svc.now().Format(time.DateOnly)
	shots := map[string]tikTokSnapshot{}
	var incomplete bool
	for external, acc := range accounts {
		var owned string
		var done bool
		err = tx.QueryRowContext(ctx, `SELECT a.project_id,EXISTS(
 SELECT 1 FROM tiktok_daily_snapshots d WHERE d.project_id=a.project_id AND d.account_id=a.id AND d.day=$2::date)
 FROM tiktok_report_accounts a WHERE external_id=$1`, external, day).Scan(&owned, &done)
		if err != nil && err != sql.ErrNoRows {
			return 0, err
		}
		if owned != "" && owned != project {
			return 0, problem(403, "Invalid TikTok account ownership")
		}
		if done {
			continue
		}
		sample, e := svc.provider.ReadTikTok(ctx, acc)
		if e != nil || !sample.valid(acc, svc.now()) {
			incomplete = true
			continue
		}
		shots[external] = sample
	}
	// Recheck even failed reads. A revoked grant must disappear from active
	// accounts before any in-flight observation can be accepted.
	if len(accounts) > 0 {
		accounts, err = svc.grants(ctx, project)
		if err != nil {
			return 0, err
		}
	}
	now := svc.now()
	if now.Format(time.DateOnly) != day {
		return 0, problem(409, "UTC day changed")
	}
	_, err = tx.ExecContext(ctx, `UPDATE tiktok_report_accounts SET active=false,checked_at=$2 WHERE project_id=$1 AND active`, project, now)
	if err != nil {
		return 0, err
	}
	inserted := 0
	for external, acc := range accounts {
		var id string
		err = tx.QueryRowContext(ctx, `INSERT INTO tiktok_report_accounts(project_id,id,external_id,display_name,active,checked_at)
 VALUES($1,$2,$3,$4,true,$5)
 ON CONFLICT(external_id) DO UPDATE SET display_name=excluded.display_name,active=true,checked_at=excluded.checked_at
 WHERE tiktok_report_accounts.project_id=excluded.project_id RETURNING id`, project, newID(), external, acc.Name, now).Scan(&id)
		if err == sql.ErrNoRows {
			return 0, problem(403, "Invalid TikTok account ownership")
		}
		if err != nil {
			return 0, err
		}
		shot, ok := shots[external]
		if !ok {
			continue
		}
		res, e := tx.ExecContext(ctx, `INSERT INTO tiktok_daily_snapshots(project_id,account_id,day,observed_at,followers,following,likes,videos)
 VALUES($1,$2,$3::date,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, project, id, day, shot.ObservedAt, shot.Followers, shot.Following, shot.Likes, shot.Videos)
		if e != nil {
			return 0, e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return 0, e
		}
		inserted += int(n)
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	if incomplete {
		return inserted, problem(503, "TikTok observations incomplete")
	}
	return inserted, nil
}

func (svc *socialReportService) report(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	q := r.URL.Query()
	today := svc.now().Truncate(24 * time.Hour)
	from, to := q.Get("from"), q.Get("to")
	if from == "" && to == "" {
		from = today.AddDate(0, 0, -6).Format(time.DateOnly)
		to = today.Format(time.DateOnly)
	}
	start, e1 := time.Parse(time.DateOnly, from)
	end, e2 := time.Parse(time.DateOnly, to)
	filter, status := q.Get("account"), q.Get("status")
	if e1 != nil || e2 != nil || start.Year() < 1 || start.After(end) || end.After(today) || end.After(start.AddDate(0, 0, 365)) || !chatText(filter, 64) || (status != "" && status != "active" && status != "disabled") {
		return nil, problem(400, "Invalid TikTok report filters")
	}
	var accounts, days json.RawMessage
	err := svc.db.QueryRowContext(r.Context(), `WITH accounts AS (
  SELECT id,display_name AS name,active,checked_at FROM tiktok_report_accounts WHERE project_id=$1
 ), samples AS (
  SELECT s.account_id,s.day,s.observed_at,s.followers,s.following,s.likes,s.videos
  FROM tiktok_daily_snapshots s JOIN accounts a ON a.id=s.account_id
  WHERE s.project_id=$1 AND s.day BETWEEN $3::date AND $4::date
   AND ($5='' OR a.id=$5) AND ($6='' OR a.active=($6='active'))
 )
 SELECT coalesce((SELECT json_agg(a ORDER BY a.name,a.id) FROM accounts a),'[]'),
 coalesce((SELECT json_agg(d ORDER BY d.day,d.account_id) FROM samples d),'[]')
 FROM members WHERE project_id=$1 AND user_id=$2 AND role='owner'`, s.Project, s.User, from, to, filter, status).Scan(&accounts, &days)
	if err == sql.ErrNoRows {
		return nil, problem(403, "Owner access required")
	}
	if err != nil {
		return nil, err
	}
	return result{"available": svc.provider != nil, "accounts": accounts, "snapshots": days, "from": from, "to": to, "today": today.Format(time.DateOnly), "timezone": "UTC"}, nil
}
