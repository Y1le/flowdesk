package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"time"
)

type digestSchedule struct {
	Enabled bool   `json:"enabled"`
	Weekday int    `json:"weekday"`
	Clock   string `json:"clock"`
	Version int    `json:"version"`
}

func (a *App) digestSettings(r *http.Request, s Scope) (any, error) {
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = campaignZone(r, tx, s); err != nil {
		return nil, err
	}
	v := digestSchedule{Weekday: 1, Clock: "09:00"}
	if r.Method == http.MethodPut {
		if err = decode(r, &v); err != nil {
			return nil, err
		}
		if v.Weekday != 1 || v.Clock != "09:00" || v.Version < 0 {
			return nil, problem(400, "Weekly reports run on Monday at 09:00")
		}
		if v.Version == 0 {
			err = tx.QueryRowContext(ctx, `INSERT INTO digest_schedule(project_id,enabled,weekday,local_time) VALUES ($1,$2,$3,$4::time)
    ON CONFLICT DO NOTHING RETURNING version`, s.Project, v.Enabled, v.Weekday, v.Clock).Scan(&v.Version)
		} else {
			err = tx.QueryRowContext(ctx, `UPDATE digest_schedule SET enabled=$2,weekday=$3,local_time=$4::time,changed_at=clock_timestamp(),version=version+1
    WHERE project_id=$1 AND version=$5 RETURNING version`, s.Project, v.Enabled, v.Weekday, v.Clock, v.Version).Scan(&v.Version)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(409, "Schedule changed")
		}
		if err != nil {
			return nil, err
		}
		if err = record(tx, s, "digest.schedule", ""); err != nil {
			return nil, err
		}
	} else {
		err = tx.QueryRowContext(ctx, `SELECT enabled,weekday,to_char(local_time,'HH24:MI'),version FROM digest_schedule WHERE project_id=$1`, s.Project).Scan(&v.Enabled, &v.Weekday, &v.Clock, &v.Version)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return v, tx.Commit()
}

func (a *App) runWeeklyDigest(ctx context.Context, now time.Time) (bool, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var project, zone, monday string
	err = tx.QueryRowContext(ctx, `SELECT d.project_id,p.timezone,w.monday::text FROM digest_schedule d
 JOIN projects p ON p.id=d.project_id
 CROSS JOIN LATERAL (SELECT $1::timestamptz AT TIME ZONE p.timezone AS local_now) n
 CROSS JOIN LATERAL (SELECT date_trunc('week',n.local_now)::date AS monday) w
 WHERE d.enabled AND (d.last_week IS NULL OR d.last_week<w.monday)
 AND w.monday+time '09:00' BETWEEN (d.changed_at AT TIME ZONE p.timezone) AND n.local_now
 ORDER BY d.changed_at,d.project_id LIMIT 1 FOR UPDATE OF d SKIP LOCKED FOR SHARE OF p SKIP LOCKED`, now).Scan(&project, &zone, &monday)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	date, err := time.Parse(time.DateOnly, monday)
	if err != nil {
		return false, err
	}
	p := digestRange{Kind: "scheduled", Request: "scheduled:" + monday}
	if err = p.period(date); err != nil {
		return false, err
	}
	_, created, err := freezeDigest(ctx, tx, project, zone, p)
	if err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE digest_schedule SET last_week=$2::date WHERE project_id=$1", project, monday); err != nil {
		return false, err
	}
	if created {
		if err = signal(tx, project); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

func (a *App) digestWorker(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		for i := 0; i < 100; i++ {
			limited, cancel := context.WithTimeout(ctx, 30*time.Second)
			found, err := a.runWeeklyDigest(limited, time.Now())
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Printf("weekly report generation failed (%T)", err)
			}
			if !found || err != nil {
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
