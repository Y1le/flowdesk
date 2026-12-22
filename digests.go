package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

func (a *App) digestRoutes(m *http.ServeMux) {
	const path = "/api/projects/{project}/reports/digests"
	a.project(m, "GET "+path+"/schedule", a.digestSettings)
	a.project(m, "PUT "+path+"/schedule", a.digestSettings)
	a.project(m, "GET "+path, a.digests)
	a.project(m, "POST "+path, a.digests)
	a.project(m, "GET "+path+"/{id}", a.digests)
	a.project(m, "PATCH "+path+"/{id}", a.digests)
}

type digestRange struct {
	Kind    string `json:"kind"`
	From    string `json:"from"`
	To      string `json:"to"`
	Request string `json:"request_id"`
}

func (p *digestRange) period(now time.Time) error {
	switch p.Kind {
	case "day":
		p.From = now.AddDate(0, 0, -1).Format(time.DateOnly)
		p.To = p.From
	case "week", "scheduled":
		monday := now.AddDate(0, 0, -(int(now.Weekday())+6)%7)
		p.From = monday.AddDate(0, 0, -7).Format(time.DateOnly)
		p.To = monday.AddDate(0, 0, -1).Format(time.DateOnly)
	case "custom":
		from, e := time.Parse(time.DateOnly, p.From)
		to, f := time.Parse(time.DateOnly, p.To)
		if e != nil || f != nil || from.Year() < 1 || to.Before(from) || to.After(from.AddDate(0, 0, 365)) {
			return problem(400, "Invalid date range")
		}
	default:
		return problem(400, "Invalid report type")
	}
	return nil
}

var digestKey = regexp.MustCompile("^[a-zA-Z0-9_-]{1,72}$")

func freezeDigest(ctx context.Context, tx *sql.Tx, project, zone string, p digestRange) (string, bool, error) {
	id := newID()
	var saved string
	err := tx.QueryRowContext(ctx, `WITH report AS (`+dashboardSQL+`)
 INSERT INTO project_digests(project_id,id,kind,first_day,last_day,zone,snapshot,request_id)
 SELECT $1,$5,$6,$2::date,$3::date,$4::text,jsonb_build_object('total',v->'total','topics',v->'topics'),$7
 FROM report AS r(v)
 ON CONFLICT(project_id,request_id) DO NOTHING RETURNING id`, project, p.From, p.To, zone, id, p.Kind, p.Request).Scan(&saved)
	if !errors.Is(err, sql.ErrNoRows) {
		return saved, err == nil, err
	}
	err = tx.QueryRowContext(ctx, `SELECT id FROM project_digests WHERE project_id=$1 AND request_id=$2 AND kind=$3
 AND (kind<>'custom' OR (first_day=$4::date AND last_day=$5::date))`, project, p.Request, p.Kind, p.From, p.To).Scan(&saved)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, problem(409, "Report request changed")
	}
	return saved, false, err
}

func (a *App) digests(r *http.Request, s Scope) (any, error) {
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	zone, err := campaignZone(r, tx, s)
	if err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	var out json.RawMessage
	switch r.Method {
	case http.MethodPost:
		var p digestRange
		if err = decode(r, &p); err != nil {
			return nil, err
		}
		if !digestKey.MatchString(p.Request) || p.Kind == "scheduled" {
			return nil, problem(400, "Invalid report request")
		}
		if err = p.period(time.Now().In(zone)); err != nil {
			return nil, err
		}
		var created bool
		id, created, err = freezeDigest(ctx, tx, s.Project, zone.String(), p)
		if err != nil {
			return nil, err
		}
		if created {
			if err = record(tx, s, "digest.created", id); err != nil {
				return nil, err
			}
		}
	case http.MethodPatch:
		var p struct {
			Notes   *string `json:"notes"`
			Version int     `json:"version"`
		}
		if err = decode(r, &p); err != nil {
			return nil, err
		}
		if p.Notes == nil || !chatText(*p.Notes, 10000) || p.Version < 1 {
			return nil, problem(400, "Invalid report notes")
		}
		err = tx.QueryRowContext(ctx, `UPDATE project_digests SET notes=$1,version=version+1 WHERE project_id=$2 AND id=$3 AND version=$4 RETURNING id`, *p.Notes, s.Project, id, p.Version).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(409, "Report changed, reload before editing")
		}
		if err != nil {
			return nil, err
		}
		if err = record(tx, s, "digest.updated", id); err != nil {
			return nil, err
		}
	}
	if id != "" {
		err = tx.QueryRowContext(ctx, `SELECT to_jsonb(d)-'project_id'-'request_id' FROM project_digests d WHERE project_id=$1 AND id=$2`, s.Project, id).Scan(&out)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(404, "Report not found")
		}
	} else {
		page := 1
		if r.URL.Query().Has("page") {
			page, err = strconv.Atoi(r.URL.Query().Get("page"))
			if err != nil || page < 1 || page > 1000000 {
				return nil, problem(400, "Invalid page")
			}
		}
		err = tx.QueryRowContext(ctx, `SELECT json_build_object('count',(SELECT count(*) FROM project_digests WHERE project_id=$1),
   'items',coalesce(json_agg(t ORDER BY created_at DESC,id DESC),'[]')) FROM
   (SELECT id,kind,first_day,last_day,zone,created_at FROM project_digests WHERE project_id=$1 ORDER BY created_at DESC,id DESC LIMIT 20 OFFSET $2)t`, s.Project, (page-1)*20).Scan(&out)
	}
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}
