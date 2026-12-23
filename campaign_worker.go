package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func (a *App) campaignWorker(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		for range 100 {
			limited, cancel := context.WithTimeout(ctx, 15*time.Second)
			found, err := a.runCampaignOccurrence(limited, time.Now())
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Printf("campaign occurrence failed (%T)", err)
			}
			if err != nil || !found {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (a *App) runCampaignOccurrence(ctx context.Context, now time.Time) (bool, error) {
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var project, id, repeat, zone string
	var due time.Time
	err = tx.QueryRowContext(ctx, `SELECT project_id,id,recurrence,schedule_zone,next_run_at FROM campaign_drafts
  WHERE next_run_at<=$1 AND status='scheduled' AND deleted_at IS NULL ORDER BY next_run_at,project_id,id
  LIMIT 1 FOR UPDATE SKIP LOCKED`, now).Scan(&project, &id, &repeat, &zone, &due)
	// A concurrent worker can commit between our snapshot and the first lock.
	// Only this claim can be skipped safely. Never retry a provider submission here.
	var stale *pgconn.PgError
	if errors.Is(err, sql.ErrNoRows) || (errors.As(err, &stale) && stale.Code == "40001") {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return false, err
	}
	run := newID()
	var reason, account, body string
	var authorized bool
	err = tx.QueryRowContext(ctx, `INSERT INTO campaign_occurrences(project_id,campaign_id,id,due_at,evaluated_at,
    draft_version,title,body,variants,tag,account_id,stage_id,matched,reason)
   SELECT d.project_id,d.id,$4,d.next_run_at,$3,d.version,d.title,d.body,d.variants,d.tag,d.account_id,d.stage_id,c.total,
   CASE WHEN NOT EXISTS(SELECT FROM members WHERE project_id=d.project_id AND user_id=d.scheduled_by AND role='owner' FOR SHARE) THEN 'owner_revoked'
    WHEN d.account_id IS NOT NULL AND NOT EXISTS(SELECT FROM channel_accounts a WHERE a.project_id=d.project_id AND a.id=d.account_id
      AND a.status='active' AND (a.expires_at IS NULL OR a.expires_at>$3) AND (d.authorized_version IS NULL OR a.version=d.authorized_version) FOR SHARE) THEN 'account_unavailable'
    WHEN d.stage_id IS NOT NULL AND NOT EXISTS(SELECT FROM lifecycle_stages l JOIN projects p ON p.id=l.project_id
      WHERE l.project_id=d.project_id AND l.id=d.stage_id AND l.enabled AND p.lifecycle_enabled) THEN 'stage_disabled'
    WHEN c.total=0 THEN 'no_matches' ELSE 'delivery_disabled' END
   FROM campaign_drafts d CROSS JOIN LATERAL (SELECT count(*) AS total FROM campaign_contacts x
      WHERE x.project_id=d.project_id AND x.account_id IS NOT DISTINCT FROM d.account_id
      AND (d.stage_id IS NULL OR d.stage_id=x.stage_id) AND (d.tag='' OR d.tag=ANY(x.tags))) c
   WHERE d.project_id=$1 AND d.id=$2 RETURNING reason,coalesce(account_id,''),body,(SELECT authorized_version IS NOT NULL FROM campaign_drafts WHERE project_id=$1 AND id=$2)`, project, id, now, run).Scan(&reason, &account, &body, &authorized)
	if err != nil {
		return false, err
	}
	if reason == "delivery_disabled" {
		if err = a.processCampaign(ctx, tx, project, id, run, account, body, due, authorized); err != nil {
			return false, err
		}
	}
	next := nextCampaignTime(due, repeat, loc, now)
	status := "completed"
	if reason == "owner_revoked" || (authorized && reason == "account_unavailable") {
		status = "paused"
		next = nil
	} else if next != nil {
		status = "scheduled"
	}
	_, err = tx.ExecContext(ctx, `UPDATE campaign_drafts SET next_run_at=$3,status=$4,version=version+1,
    updated_at=clock_timestamp() WHERE project_id=$1 AND id=$2`, project, id, next, status)
	if err != nil {
		return false, err
	}
	if err = signal(tx, project); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (a *App) campaignHistory(r *http.Request, s Scope) (any, error) {
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = campaignZone(r, tx, s); err != nil {
		return nil, err
	}
	var rows json.RawMessage
	err = tx.QueryRowContext(ctx, `SELECT coalesce(json_agg(h ORDER BY h.due_at DESC),'[]') FROM
   (SELECT id,due_at,evaluated_at,draft_version,title,body,variants,tag,stage_id,account_id,matched,reason,
   coalesce((SELECT json_agg(json_build_object('contact_id',r.contact_id,'state',r.state,'receipt',r.receipt) ORDER BY r.contact_id) FROM campaign_recipients r WHERE (r.project_id,r.campaign_id,r.occurrence_id)=(o.project_id,o.campaign_id,o.id)),'[]') AS recipients
   FROM campaign_occurrences o WHERE project_id=$1 AND campaign_id=$2 ORDER BY due_at DESC LIMIT 100) h`, s.Project, r.PathValue("id")).Scan(&rows)
	if err != nil {
		return nil, err
	}
	return rows, tx.Commit()
}
