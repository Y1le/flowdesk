package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"
)

func (a *App) alertRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/reports/alerts"
	a.project(m, "GET "+root, a.alertPanel)
	a.project(m, "POST "+root+"/config", a.alertPanel)
	a.project(m, "POST "+root+"/check", a.alertPanel)
	a.project(m, "POST "+root+"/{id}/ack", a.alertPanel)
}

type alertRule struct {
	Metric    string `json:"metric"`
	Enabled   *bool  `json:"enabled"`
	Threshold int    `json:"threshold"`
	Version   int    `json:"version"`
}

func (a *App) alertPanel(r *http.Request, s Scope) (any, error) {
	ctx := r.Context()
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var v alertRule
	configuring := r.Pattern == "POST /api/projects/{project}/reports/alerts/config"
	if configuring {
		if err := decode(r, &v); err != nil {
			return nil, err
		}
		if (v.Metric != "unassigned" && v.Metric != "first_wait") || v.Threshold < 1 || v.Threshold > 100000 || v.Version < 0 || v.Enabled == nil {
			return nil, problem(400, "Invalid alert rule")
		}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = campaignZone(r, tx, s); err != nil {
		return nil, err
	}
	if r.Method == http.MethodGet {
		page := 1
		if r.URL.Query().Has("page") {
			page, err = strconv.Atoi(r.URL.Query().Get("page"))
		}
		if err != nil || page < 1 || page > 1000000 {
			return nil, problem(400, "Invalid page")
		}
		var data json.RawMessage
		err = tx.QueryRowContext(ctx, alertPanelSQL, s.Project, (page-1)*25).Scan(&data)
		if err != nil {
			return nil, err
		}
		return data, tx.Commit()
	}
	if configuring {
		var version int
		if v.Version == 0 {
			err = tx.QueryRowContext(ctx, `INSERT INTO alert_rules(project_id,metric,enabled,threshold)
    VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING RETURNING version`, s.Project, v.Metric, *v.Enabled, v.Threshold).Scan(&version)
		} else {
			err = tx.QueryRowContext(ctx, `UPDATE alert_rules SET enabled=$3,threshold=$4,version=version+1
   WHERE project_id=$1 AND metric=$2 AND version=$5 RETURNING version`, s.Project, v.Metric, *v.Enabled, v.Threshold, v.Version).Scan(&version)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(409, "Rule changed")
		}
		if err != nil {
			return nil, err
		}
		if err = record(tx, s, "alert.config", v.Metric); err != nil {
			return nil, err
		}
	}
	if id := r.PathValue("id"); id != "" {
		var ok bool
		err = tx.QueryRowContext(ctx, `UPDATE alert_incidents SET ack_by=$3,ack_at=clock_timestamp()
    WHERE project_id=$1 AND id=$2 AND ack_at IS NULL AND ended_at IS NULL RETURNING true`, s.Project, id, s.User).Scan(&ok)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(409, "Alert changed")
		}
		if err != nil {
			return nil, err
		}
		if err = record(tx, s, "alert.ack", id); err != nil {
			return nil, err
		}
	} else {
		if err = evaluateAlerts(ctx, tx, s.Project, v.Metric); err != nil {
			return nil, err
		}
	}
	return result{"ok": true}, tx.Commit()
}

const alertPanelSQL = `
WITH rules AS (
 SELECT d.metric,coalesce(r.enabled,false) AS enabled,coalesce(r.threshold,d.n) AS threshold,
 coalesce(r.version,0) AS version,r.last_value,r.checked_at
 FROM (VALUES('unassigned',5),('first_wait',10)) AS d(metric,n)
 LEFT JOIN alert_rules r ON r.project_id=$1 AND d.metric=r.metric
), active AS (
 SELECT i.*,u.name AS acknowledged_by FROM alert_incidents i LEFT JOIN users u ON u.id=i.ack_by
 WHERE i.project_id=$1 AND i.ended_at IS NULL
), past AS (
 SELECT i.*,u.name AS acknowledged_by FROM alert_incidents i LEFT JOIN users u ON u.id=i.ack_by
 WHERE i.project_id=$1 AND i.ended_at IS NOT NULL ORDER BY i.ended_at DESC,i.id LIMIT 25 OFFSET $2::int
)
SELECT jsonb_build_object('rules',(SELECT jsonb_agg(r ORDER BY metric) FROM rules r),
 'active',coalesce((SELECT jsonb_agg(a ORDER BY opened_at DESC) FROM active a),'[]'),
 'history',coalesce((SELECT jsonb_agg(p ORDER BY ended_at DESC,id) FROM past p),'[]'),
 'count',(SELECT count(*) FROM alert_incidents WHERE project_id=$1 AND ended_at IS NOT NULL))`

// Lock both rules in the same order before taking the measurement. An
// acknowledgement stays on an incident until its measured condition clears.
func evaluateAlerts(ctx context.Context, tx *sql.Tx, project, metric string) error {
	rows, err := tx.QueryContext(ctx, `SELECT metric,enabled,threshold FROM alert_rules WHERE project_id=$1 AND ($2='' OR metric=$2) ORDER BY metric FOR UPDATE`, project, metric)
	if err != nil {
		return err
	}
	defer rows.Close()
	type rule struct {
		metric    string
		enabled   bool
		threshold int
	}
	rules := []rule{}
	for rows.Next() {
		var r rule
		if err = rows.Scan(&r.metric, &r.enabled, &r.threshold); err != nil {
			return err
		}
		rules = append(rules, r)
	}
	if err = rows.Err(); err != nil || len(rules) == 0 {
		return err
	}
	var waiting, backlog int
	var checked time.Time
	err = tx.QueryRowContext(ctx, `SELECT statement_timestamp(),count(*) FILTER(WHERE c.status='unassigned'),
 coalesce(floor(max(extract(epoch FROM statement_timestamp()-m.first_at)/60)
 FILTER(WHERE s.first_reply_at IS NULL)),0)
 FROM chat_sessions s JOIN chat_conversations c ON (c.project_id,c.id)=(s.project_id,s.conversation_id)
 JOIN chat_contacts d ON (d.project_id,d.id)=(c.project_id,c.contact_id)
 JOIN LATERAL (SELECT created_at AS first_at FROM chat_messages
 WHERE project_id=s.project_id AND session_id=s.id AND kind='incoming' ORDER BY seq LIMIT 1) m ON true
 WHERE s.project_id=$1 AND s.closed_at IS NULL AND d.visitor_id IS NOT NULL`, project).Scan(&checked, &backlog, &waiting)
	if err != nil {
		return err
	}
	for _, r := range rules {
		n := backlog
		if r.metric == "first_wait" {
			n = max(0, waiting)
		}
		if _, err = tx.ExecContext(ctx, "UPDATE alert_rules SET checked_at=$3,last_value=$4 WHERE project_id=$1 AND metric=$2", project, r.metric, checked, n); err != nil {
			return err
		}
		var id string
		action := "opened"
		if r.enabled && n >= r.threshold {
			err = tx.QueryRowContext(ctx, `INSERT INTO alert_incidents(project_id,id,metric,threshold,initial_value,peak_value)
   VALUES($1,$2,$3,$4,$5,$5) ON CONFLICT DO NOTHING RETURNING id`, project, newID(), r.metric, r.threshold, n).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				if _, err = tx.ExecContext(ctx, `UPDATE alert_incidents SET peak_value=$3 WHERE project_id=$1 AND metric=$2 AND ended_at IS NULL AND peak_value<$3`, project, r.metric, n); err != nil {
					return err
				}
				continue
			}
		} else {
			action = "recovered"
			if !r.enabled {
				action = "disabled"
			}
			err = tx.QueryRowContext(ctx, `UPDATE alert_incidents SET ended_at=clock_timestamp(),end_value=$3,end_reason=$4
    WHERE project_id=$1 AND metric=$2 AND ended_at IS NULL RETURNING id`, project, r.metric, n, action).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO audit(project_id,action,detail) VALUES($1,$2,$3)", project, "alert."+action, id); err != nil {
			return err
		}
		if err = signal(tx, project); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) checkAlerts(ctx context.Context, project string) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = evaluateAlerts(ctx, tx, project, ""); err != nil {
		return err
	}
	return tx.Commit()
}
func (a *App) scanAlerts(ctx context.Context) error {
	rows, err := a.db.QueryContext(ctx, "SELECT DISTINCT project_id FROM alert_rules WHERE enabled ORDER BY project_id")
	if err != nil {
		return err
	}
	defer rows.Close()
	var projects []string
	for rows.Next() {
		var project string
		if err = rows.Scan(&project); err != nil {
			return err
		}
		projects = append(projects, project)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	var last error
	for _, project := range projects {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		limited, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = a.checkAlerts(limited, project)
		cancel()
		if err != nil {
			last = err
		}
	}
	return last
}
func (a *App) alertWorker(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		if err := a.scanAlerts(ctx); err != nil && ctx.Err() == nil {
			log.Print("Alert scan failed, retrying on next tick")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
