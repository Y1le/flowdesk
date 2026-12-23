package main

import (
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"time"
)

type campaignRef struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

type campaignAction struct {
	Authorize bool          `json:"authorize"`
	Action    string        `json:"action"`
	Timezone  string        `json:"timezone"`
	Items     []campaignRef `json:"items"`
}

func (a *App) changeCampaign(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	id := r.PathValue("id")
	var cmd campaignAction
	switch {
	case r.Method == http.MethodDelete:
		version, _ := strconv.Atoi(r.URL.Query().Get("version"))
		cmd = campaignAction{Action: "delete", Items: []campaignRef{{id, version}}}
	case id != "":
		var data struct {
			Authorize bool   `json:"authorize"`
			Version   int    `json:"version"`
			Timezone  string `json:"timezone"`
		}
		if err := decode(r, &data); err != nil {
			return nil, err
		}
		cmd = campaignAction{data.Authorize, r.PathValue("action"), data.Timezone, []campaignRef{{id, data.Version}}}
	default:
		if err := decode(r, &cmd); err != nil {
			return nil, err
		}
	}
	audit := map[string]string{"delete": "draft.deleted", "restore": "draft.restored", "pause": "draft.paused", "schedule": "draft.scheduled"}[cmd.Action]
	if audit == "" || len(cmd.Items) < 1 || len(cmd.Items) > 100 {
		return nil, problem(400, "Invalid campaign operation")
	}
	if cmd.Authorize {
		if cmd.Action != "schedule" || len(cmd.Items) != 1 {
			return nil, problem(400, "Authorize one schedule at a time")
		}
		if a.campaignProvider == nil {
			return nil, problem(503, "Campaign delivery disabled")
		}
		audit = "draft.authorized"
	}
	sort.Slice(cmd.Items, func(i, j int) bool { return cmd.Items[i].ID < cmd.Items[j].ID })
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	loc, err := campaignZone(r, tx, s)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	for i, item := range cmd.Items {
		if item.ID == "" || item.Version <= 0 || (i > 0 && cmd.Items[i-1].ID == item.ID) {
			return nil, problem(400, "Invalid campaign reference")
		}
		var status, repeat string
		var deleted bool
		var start *time.Time
		err = tx.QueryRowContext(ctx, `SELECT status,recurrence,deleted_at IS NOT NULL,planned_at FROM campaign_drafts
    WHERE project_id=$1 AND id=$2 AND version=$3 FOR UPDATE`, s.Project, item.ID, item.Version).Scan(&status, &repeat, &deleted, &start)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(409, "Campaign changed")
		}
		if err != nil {
			return nil, err
		}
		if deleted != (cmd.Action == "restore") {
			return nil, problem(409, "Campaign changed")
		}
		var next *time.Time
		var authorized *int
		switch cmd.Action {
		case "restore", "delete":
			status = "draft"
		case "pause":
			if status != "scheduled" {
				return nil, problem(409, "Campaign is not scheduled")
			}
			status = "paused"
		case "schedule":
			if cmd.Timezone != loc.String() || (status != "draft" && status != "paused") {
				return nil, problem(409, "Campaign changed")
			}
			if cmd.Authorize {
				err = tx.QueryRowContext(ctx, `SELECT a.version FROM channel_accounts a JOIN campaign_drafts d
 ON (a.project_id,a.id)=(d.project_id,d.account_id)
 WHERE d.project_id=$1 AND d.id=$2 AND a.status='active' AND (a.expires_at IS NULL OR a.expires_at>clock_timestamp()) FOR SHARE OF a`, s.Project, item.ID).Scan(&authorized)
				if errors.Is(err, sql.ErrNoRows) {
					return nil, problem(409, "Account not active")
				}
				if err != nil {
					return nil, err
				}
			}
			status = "scheduled"
			if start == nil {
				next = &now
			} else if start.After(now) {
				next = start
			} else if repeat != "once" {
				next = nextCampaignTime(*start, repeat, loc, now)
			}
			if next == nil {
				return nil, problem(400, "Choose a future time")
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE campaign_drafts SET status=$3,next_run_at=$4,authorized_version=$8,
    scheduled_by=CASE WHEN $3='scheduled' THEN $5::text END,schedule_zone=CASE WHEN $3='scheduled' THEN $6::text END,
    deleted_at=CASE WHEN $7 THEN clock_timestamp() END,version=version+1,updated_at=clock_timestamp()
    WHERE project_id=$1 AND id=$2`, s.Project, item.ID, status, next, s.User, loc.String(), cmd.Action == "delete", authorized)
		if err != nil {
			return nil, err
		}
		if err = record(tx, s, audit, item.ID); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return result{"id": id, "changed": len(cmd.Items)}, nil
}

// Work in civil time. DST gaps, ambiguous hours and months missing the
// original day are skipped. A late worker never replays a backlog.
func nextCampaignTime(start time.Time, repeat string, loc *time.Location, after time.Time) *time.Time {
	if repeat == "once" {
		return nil
	}
	base := start.In(loc)
	local := after.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), base.Hour(), base.Minute(), 0, 0, time.UTC)
	for n := 0; n < 4; n++ {
		candidate := day
		switch repeat {
		case "daily":
			candidate = day.AddDate(0, 0, n)
		case "weekly":
			candidate = day.AddDate(0, 0, (int(base.Weekday()-day.Weekday())+7)%7+n*7)
		case "monthly":
			candidate = time.Date(day.Year(), day.Month()+time.Month(n), base.Day(), day.Hour(), day.Minute(), 0, 0, time.UTC)
			if candidate.Day() != base.Day() {
				continue
			}
		default:
			return nil
		}
		next, err := scheduleInstant(candidate.Format(campaignLayout), loc)
		if err == nil && next.After(after) && !next.Before(start) {
			return &next
		}
	}
	return nil
}
