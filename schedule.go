package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func (a *App) scheduleRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/schedule"
	a.project(m, "GET "+root, a.listSchedule)
	a.project(m, "GET "+root+"/due", a.listSchedule)
	a.project(m, "POST "+root, a.writeSchedule)
	a.project(m, "PATCH "+root+"/{id}", a.writeSchedule)
	a.project(m, "POST "+root+"/{id}/action", a.writeSchedule)
	a.project(m, "DELETE "+root+"/{id}", a.writeSchedule)
}

type scheduleInput struct {
	RequestID      string `json:"request_id,omitempty"`
	Version        int    `json:"version"`
	Category       string `json:"category"`
	Recurrence     string `json:"recurrence"`
	Title          string `json:"title"`
	Note           string `json:"note"`
	ConversationID string `json:"conversation_id"`
	AssigneeID     string `json:"assignee_id"`
	StartLocal     string `json:"start_local"`
	EndLocal       string `json:"end_local"`
	Remind         int    `json:"remind_minutes"`
	Timezone       string `json:"timezone"`
}
type followup struct {
	scheduleInput
	ID        string    `json:"id"`
	Customer  string    `json:"customer"`
	Assignee  string    `json:"assignee"`
	Creator   string    `json:"creator"`
	CreatedBy string    `json:"created_by"`
	Status    string    `json:"status"`
	StartsAt  time.Time `json:"starts_at"`
	EndsAt    time.Time `json:"ends_at"`
	CreatedAt time.Time `json:"created_at"`
	Due       bool      `json:"due"`
}

const scheduleLayout = "2006-01-02T15:04"

func scheduleInstant(wall string, loc *time.Location) (time.Time, error) {
	instant, err := time.ParseInLocation(scheduleLayout, wall, loc)
	if err != nil || instant.Year() < 1 || instant.Format(scheduleLayout) != wall {
		return time.Time{}, problem(400, "Invalid local time")
	}
	// A clock reading during a fall-back can identify two different instants.
	start, end := instant.ZoneBounds()
	_, offset := instant.Zone()
	for _, adjacent := range []time.Time{start.Add(-time.Second), end} {
		_, other := adjacent.Zone()
		if offset != other && instant.Add(time.Duration(offset-other)*time.Second).Format(scheduleLayout) == wall {
			return time.Time{}, problem(400, "Ambiguous local time")
		}
	}
	return instant, nil
}

const scheduleDue = `f.status='pending' AND f.remind_minutes >= 0 AND f.dismissed_at IS NULL
 AND f.starts_at <= now() + f.remind_minutes * interval '1 minute' AND f.assignee_id=$2`

func (a *App) listSchedule(r *http.Request, s Scope) (any, error) {
	dueOnly := strings.HasSuffix(r.URL.Path, "/due")
	rows, err := a.db.QueryContext(r.Context(), `SELECT f.id, f.title,f.note,f.assignee_id,u.name,f.created_by,author.name,
   COALESCE(f.conversation_id,''),COALESCE(c.name,''),f.status,f.version,f.starts_at,f.ends_at,f.created_at,
   f.category,f.recurrence,f.remind_minutes,p.timezone,(`+scheduleDue+`)
 FROM followups f
 JOIN projects p ON p.id=f.project_id
 JOIN members m ON m.project_id=f.project_id AND m.user_id=$2
 JOIN users u ON u.id=f.assignee_id
 JOIN users author ON author.id=f.created_by
 LEFT JOIN chat_conversations v ON v.project_id=f.project_id AND v.id=f.conversation_id
 LEFT JOIN chat_contacts c ON c.project_id=f.project_id AND c.id=v.contact_id
 WHERE f.project_id=$1 AND f.deleted_at IS NULL
 AND (f.conversation_id IS NOT NULL OR f.assignee_id=$2 OR f.created_by=$2)
 AND (NOT $3 OR (`+scheduleDue+`))
 ORDER BY f.starts_at, f.id`, s.Project, s.User, dueOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []followup{}
	var loc *time.Location
	for rows.Next() {
		var v followup
		if err = rows.Scan(&v.ID, &v.Title, &v.Note, &v.AssigneeID, &v.Assignee, &v.CreatedBy, &v.Creator, &v.ConversationID, &v.Customer, &v.Status, &v.Version, &v.StartsAt, &v.EndsAt, &v.CreatedAt, &v.Category, &v.Recurrence, &v.Remind, &v.Timezone, &v.Due); err != nil {
			return nil, err
		}
		if loc == nil {
			loc, err = time.LoadLocation(v.Timezone)
			if err != nil {
				return nil, err
			}
		}
		v.StartLocal = v.StartsAt.In(loc).Format(scheduleLayout)
		v.EndLocal = v.EndsAt.In(loc).Format(scheduleLayout)
		items = append(items, v)
	}
	return items, rows.Err()
}

type scheduleChange struct {
	Version int    `json:"version"`
	Action  string `json:"action"`
}

func (a *App) writeSchedule(r *http.Request, s Scope) (any, error) {
	ctx := r.Context()
	id := r.PathValue("id")
	var data scheduleInput
	var change scheduleChange
	switch {
	case r.Method == http.MethodDelete:
		change.Version, _ = strconv.Atoi(r.URL.Query().Get("version"))
		change.Action = "delete"
	case id != "" && r.Method == http.MethodPost:
		if err := decode(r, &change); err != nil {
			return nil, err
		}
		switch change.Action {
		case "complete", "cancel", "reopen", "dismiss":
		default:
			return nil, problem(400, "Invalid schedule action")
		}
	default:
		if err := decode(r, &data); err != nil {
			return nil, err
		}
		switch data.Category {
		case "contract", "birthday", "visit", "meeting", "renewal", "other":
		default:
			return nil, problem(400, "Invalid schedule category")
		}
		switch data.Recurrence {
		case "none", "weekly", "monthly", "yearly":
		default:
			return nil, problem(400, "Invalid schedule recurrence")
		}
		switch data.Remind {
		case 0, 15, 60, 240, 1440, 4320, 10080:
		default:
			return nil, problem(400, "Invalid reminder")
		}
		data.Title = strings.TrimSpace(data.Title)
		data.Note = strings.TrimSpace(data.Note)
		data.RequestID = strings.TrimSpace(data.RequestID)
		if data.Title == "" || utf8.RuneCountInString(data.Title) > 150 || utf8.RuneCountInString(data.Note) > 500 ||
			strings.HasPrefix(data.RequestID, "repeat:") || strings.ContainsRune(data.Note+data.Title+data.RequestID, 0) ||
			(id == "" && (data.RequestID == "" || len(data.RequestID) > 128 || data.Version != 0)) {
			return nil, problem(400, "Invalid schedule")
		}
		change = scheduleChange{data.Version, "update"}
		if id == "" {
			change.Action = "create"
		}
	}
	if id != "" && change.Version < 1 {
		return nil, problem(400, "Version required")
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var zone, role string
	err = tx.QueryRowContext(ctx, `SELECT p.timezone,m.role FROM projects p JOIN members m ON p.id=m.project_id
   WHERE p.id=$1 AND m.user_id=$2 FOR SHARE OF p,m`, s.Project, s.User).Scan(&zone, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(403, "Project access denied")
	}
	if err != nil {
		return nil, err
	}
	if id != "" {
		var version int
		var creator, assignee, status string
		err = tx.QueryRowContext(ctx, `SELECT version,created_by,assignee_id,status FROM followups
    WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, s.Project, id).Scan(&version, &creator, &assignee, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(404, "Schedule not found")
		}
		if err != nil {
			return nil, err
		}
		if s.User != creator && s.User != assignee {
			return nil, problem(404, "Schedule not found")
		}
		if change.Action == "dismiss" && assignee != s.User {
			return nil, problem(403, "Recipient only")
		}
		if (change.Action == "update" || change.Action == "delete") && creator != s.User {
			return nil, problem(403, "Creator only")
		}
		if version != change.Version {
			return nil, problem(409, "Schedule changed")
		}
		if change.Action != "delete" && ((status != "pending" && change.Action != "reopen") || (status == "pending" && change.Action == "reopen")) {
			return nil, problem(409, "Invalid schedule state")
		}
	}
	switch change.Action {
	case "create", "update":
		if data.Timezone != zone {
			return nil, problem(409, "Project timezone changed")
		}
		loc, e := time.LoadLocation(zone)
		if e != nil {
			return nil, e
		}
		start, e := scheduleInstant(data.StartLocal, loc)
		if e != nil {
			return nil, e
		}
		end := start.Add(time.Minute)
		if data.EndLocal != "" {
			end, e = scheduleInstant(data.EndLocal, loc)
			if e != nil {
				return nil, e
			}
		}
		if !start.Before(end) {
			return nil, problem(400, "Invalid time range")
		}
		if data.AssigneeID == "" {
			data.AssigneeID = s.User
		}
		if data.AssigneeID != s.User && (data.ConversationID == "" || role != "owner") {
			return nil, problem(403, "Cannot assign this reminder")
		}
		var active int
		err = tx.QueryRowContext(ctx, "SELECT 1 FROM members WHERE project_id=$1 AND user_id=$2 FOR SHARE", s.Project, data.AssigneeID).Scan(&active)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem(400, "Invalid assignee")
		}
		if err != nil {
			return nil, err
		}
		if data.ConversationID != "" {
			err = tx.QueryRowContext(ctx, "SELECT 1 FROM chat_conversations WHERE project_id=$1 AND id=$2 FOR KEY SHARE", s.Project, data.ConversationID).Scan(&active)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, problem(404, "Conversation not found")
			}
			if err != nil {
				return nil, err
			}
		}
		if change.Action == "create" {
			payload, e := json.Marshal(data)
			if e != nil {
				return nil, e
			}
			digest := sum(string(payload))
			id = newID()
			err = tx.QueryRowContext(ctx, `INSERT INTO followups
     (project_id,id,request_id,request_hash,created_by,assignee_id,conversation_id,title,note,starts_at,ends_at,remind_minutes,category,recurrence)
     VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8,$9,$10,$11,$12,$13,$14)
     ON CONFLICT(project_id,created_by,request_id) DO NOTHING RETURNING id`,
				s.Project, id, data.RequestID, digest, s.User, data.AssigneeID, data.ConversationID, data.Title, data.Note, start, end, data.Remind, data.Category, data.Recurrence).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				err = tx.QueryRowContext(ctx, `SELECT id FROM followups WHERE project_id=$1 AND created_by=$2
      AND request_id=$3 AND request_hash=$4 AND deleted_at IS NULL`, s.Project, s.User, data.RequestID, digest).Scan(&id)
				if errors.Is(err, sql.ErrNoRows) {
					return nil, problem(409, "Create request already used")
				}
				if err != nil {
					return nil, err
				}
				return result{"id": id}, nil
			}
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE followups SET assignee_id=$3,conversation_id=NULLIF($4,''),title=$5,note=$6,
     starts_at=$7,ends_at=$8,remind_minutes=$9,category=$10,recurrence=$11,version=version+1,updated_at=now(),
     dismissed_at=CASE WHEN assignee_id=$3 AND starts_at=$7 AND remind_minutes=$9 THEN dismissed_at END
     WHERE project_id=$1 AND id=$2`, s.Project, id, data.AssigneeID, data.ConversationID, data.Title, data.Note, start, end, data.Remind, data.Category, data.Recurrence)
		}
	case "delete":
		_, err = tx.ExecContext(ctx, `UPDATE followups SET deleted_at=now(),version=version+1,updated_at=now() WHERE project_id=$1 AND id=$2`, s.Project, id)
	case "dismiss":
		var res sql.Result
		res, err = tx.ExecContext(ctx, `UPDATE followups f SET dismissed_at=now(),version=version+1,updated_at=now()
    WHERE f.project_id=$1 AND f.id=$3 AND `+scheduleDue, s.Project, s.User, id)
		if err == nil {
			n, e := res.RowsAffected()
			if e != nil {
				return nil, e
			}
			if n != 1 {
				return nil, problem(409, "Reminder not due")
			}
		}
	default:
		next := map[string]string{"complete": "completed", "cancel": "cancelled", "reopen": "pending"}[change.Action]
		_, err = tx.ExecContext(ctx, `UPDATE followups SET status=$3,dismissed_at=NULL,version=version+1,updated_at=now()
    WHERE project_id=$1 AND id=$2`, s.Project, id, next)
	}
	if err != nil {
		return nil, err
	}
	if change.Action == "complete" {
		if err = repeatSchedule(tx, s, id, zone); err != nil {
			return nil, err
		}
	}
	if err = record(tx, s, "schedule."+change.Action, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return result{"id": id}, nil
}

func repeatSchedule(tx *sql.Tx, s Scope, id, zone string) error {
	var start, end time.Time
	var repeat string
	err := tx.QueryRow(`SELECT starts_at,ends_at,recurrence FROM followups WHERE project_id=$1 AND id=$2`, s.Project, id).Scan(&start, &end, &repeat)
	if err != nil || repeat == "none" {
		return err
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return err
	}
	base := start.In(loc)
	civil, err := time.Parse(scheduleLayout, base.Format(scheduleLayout))
	if err != nil {
		return err
	}
	for n := 1; n <= 12; n++ {
		var d time.Time
		switch repeat {
		case "weekly":
			d = civil.AddDate(0, 0, n*7)
		case "monthly":
			d = civil.AddDate(0, n, 0)
		case "yearly":
			d = civil.AddDate(n, 0, 0)
		}

		if (repeat == "monthly" || repeat == "yearly") && d.Day() != civil.Day() {
			continue
		}
		next, e := scheduleInstant(d.Format(scheduleLayout), loc)
		if e != nil {
			continue
		}
		_, err = tx.Exec(`INSERT INTO followups(project_id,id,request_id,request_hash,created_by,assignee_id,conversation_id,title,note,
    starts_at,ends_at,remind_minutes,category,recurrence)
    SELECT project_id,$3,'repeat:'||id,request_hash,created_by,assignee_id,conversation_id,title,note,$4,$5,remind_minutes,category,recurrence
    FROM followups WHERE project_id=$1 AND id=$2 AND EXISTS(SELECT 1 FROM members WHERE project_id=$1 AND user_id=assignee_id)
    ON CONFLICT(project_id,created_by,request_id) DO NOTHING`, s.Project, id, newID(), next, next.Add(end.Sub(start)))
		return err
	}
	return problem(400, "Invalid recurrence")
}
