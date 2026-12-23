package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func (a *App) shiftRoutes(m *http.ServeMux) {
	const prefix = "/api/projects/{project}"
	a.project(m, "GET "+prefix+"/roster", a.readRoster)
	a.project(m, "PUT "+prefix+"/roster/availability", a.setAvailability)
	a.project(m, "PATCH "+prefix+"/roster", a.changeRoster)
	a.project(m, "PUT "+prefix+"/roster/assignments", a.changeRoster)
	a.project(m, "POST "+prefix+"/shifts", a.changeRoster)
	a.project(m, "PATCH "+prefix+"/shifts/{shift}", a.changeRoster)
	a.project(m, "DELETE "+prefix+"/shifts/{shift}", a.changeRoster)
}

type shiftDefinition struct {
	Name  string `json:"name"`
	Color string `json:"color"`
	Start string `json:"start"`
	End   string `json:"end"`
}
type rosterSlot struct {
	Member string  `json:"member_id"`
	Day    string  `json:"day"`
	Shift  *string `json:"shift_id"`
}
type rosterState struct {
	Zone     string `json:"zone"`
	Version  int64  `json:"version"`
	Enforced bool   `json:"enforced"`
}

func lockRoster(tx *sql.Tx, s Scope, write bool) (rosterState, error) {
	var st rosterState
	lock := " FOR SHARE OF p,m"
	if write {
		lock = " FOR UPDATE OF p FOR SHARE OF m"
	}
	var role string
	err := tx.QueryRow(`SELECT p.timezone,m.role FROM projects p JOIN members m ON m.project_id=p.id WHERE p.id=$1 AND m.user_id=$2`+lock, s.Project, s.User).Scan(&st.Zone, &role)
	if err == sql.ErrNoRows || (err == nil && role != s.Role) {
		return st, problem(403, "Project access denied")
	}
	if err != nil {
		return st, err
	}
	err = tx.QueryRow("SELECT version,enforced FROM roster_settings WHERE project_id=$1", s.Project).Scan(&st.Version, &st.Enforced)
	if err == sql.ErrNoRows {
		err = nil
	}
	return st, err
}

func (a *App) readRoster(r *http.Request, s Scope) (any, error) {
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	st, e := lockRoster(tx, s, false)
	if e != nil {
		return nil, e
	}
	loc, e := time.LoadLocation(st.Zone)
	if e != nil {
		return nil, e
	}
	today := time.Now().In(loc).Format(time.DateOnly)
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if from == "" && to == "" {
		from = today[:8] + "01"
		first, _ := time.Parse(time.DateOnly, from)
		to = first.AddDate(0, 1, -1).Format(time.DateOnly)
	}
	start, e1 := time.Parse(time.DateOnly, from)
	end, e2 := time.Parse(time.DateOnly, to)
	if e1 != nil || e2 != nil || start.Year() < 1 || end.Before(start) || end.After(start.AddDate(0, 0, 41)) {
		return nil, problem(400, "Invalid roster range")
	}
	var shifts, members, slots json.RawMessage
	var duty, online bool
	e = tx.QueryRow(`SELECT
 COALESCE((SELECT json_agg(json_build_object('id',d.id,'name',d.name,'start',d.starts,'end',d.ends,'color',d.color,
 'assigned',EXISTS(SELECT 1 FROM roster_slots r WHERE r.project_id=d.project_id AND r.shift_id=d.id)) ORDER BY d.starts,d.name)
 FROM shift_definitions d WHERE d.project_id=$1),'[]'),
 COALESCE((SELECT json_agg(json_build_object('id',u.id,'name',u.name,'email',u.email,
 'online',EXISTS(SELECT 1 FROM roster_presence p WHERE p.project_id=m.project_id AND p.member_id=u.id AND p.expires_at>statement_timestamp())) ORDER BY u.name,u.email)
 FROM members m JOIN users u ON u.id=m.user_id WHERE m.project_id=$1 AND ($2 OR m.user_id=$3)),'[]'),
 COALESCE((SELECT json_agg(json_build_object('member_id',member_id,'day',work_day,'shift_id',shift_id,'zone',zone,
 'starts_at',starts_at,'ends_at',ends_at) ORDER BY work_day,member_id)
 FROM roster_slots WHERE project_id=$1 AND ($2 OR member_id=$3) AND work_day BETWEEN $4 AND $5),'[]'),
 EXISTS(SELECT 1 FROM roster_slots WHERE project_id=$1 AND member_id=$3 AND starts_at<=statement_timestamp() AND ends_at>statement_timestamp()),
 EXISTS(SELECT 1 FROM roster_presence WHERE project_id=$1 AND member_id=$3 AND expires_at>statement_timestamp())`,
		s.Project, s.Role == "owner", s.User, from, to).Scan(&shifts, &members, &slots, &duty, &online)
	if e != nil {
		return nil, e
	}
	return result{"today": today, "from": from, "to": to, "zone": st.Zone, "version": st.Version, "enforced": st.Enforced, "on_duty": duty, "online": online, "can_go_online": !st.Enforced || duty, "shifts": shifts, "members": members, "slots": slots}, tx.Commit()
}

func (a *App) setAvailability(r *http.Request, s Scope) (any, error) {
	var in struct {
		Online *bool `json:"online"`
	}
	if e := decode(r, &in); e != nil || in.Online == nil {
		return nil, problem(400, "Invalid availability")
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	st, e := lockRoster(tx, s, true)
	if e != nil {
		return nil, e
	}
	if *in.Online {
		res, e := tx.Exec(`INSERT INTO roster_presence(project_id,member_id,expires_at)
     SELECT $1,$2,CASE WHEN $3 THEN max(ends_at) ELSE 'infinity'::timestamptz END FROM roster_slots
     WHERE project_id=$1 AND member_id=$2 AND starts_at<=statement_timestamp() AND ends_at>statement_timestamp()
     HAVING NOT $3 OR count(*)>0
     ON CONFLICT(project_id,member_id) DO UPDATE SET expires_at=excluded.expires_at`, s.Project, s.User, st.Enforced)
		if e != nil {
			return nil, e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, problem(403, "Outside shift")
		}
	} else if _, e = tx.Exec("DELETE FROM roster_presence WHERE project_id=$1 AND member_id=$2", s.Project, s.User); e != nil {
		return nil, e
	}
	if e = recordRequest(tx, r, s, "roster.availability", strconv.FormatBool(*in.Online)); e != nil {
		return nil, e
	}
	return result{"online": *in.Online}, tx.Commit()
}

var shiftColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (a *App) changeRoster(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var input struct {
		Version  *int64       `json:"version"`
		Zone     string       `json:"zone"`
		Enforced *bool        `json:"enforced"`
		Slots    []rosterSlot `json:"slots"`
		shiftDefinition
	}
	if r.Method == "DELETE" {
		v, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
		if err != nil {
			return nil, problem(400, "Missing version")
		}
		input.Version = &v
	} else if e := decode(r, &input); e != nil {
		return nil, e
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	st, e := lockRoster(tx, s, true)
	if e != nil {
		return nil, e
	}
	if input.Version == nil || *input.Version != st.Version {
		return nil, problem(409, "Roster changed")
	}
	id := r.PathValue("shift")
	var action, detail string
	switch {
	case r.Method == "PUT":
		if input.Zone != st.Zone {
			return nil, problem(409, "Roster changed")
		}
		if e = assignSlots(tx, s.Project, st.Zone, input.Slots); e != nil {
			return nil, e
		}
		action, detail = "roster.assign", fmt.Sprintf("%d slots (%s)", len(input.Slots), st.Zone)
	case r.Method == "PATCH" && id == "":
		if input.Enforced == nil {
			return nil, problem(400, "Missing enforcement setting")
		}
		st.Enforced = *input.Enforced
		action, detail = "roster.enforce", strconv.FormatBool(st.Enforced)
	default:
		if r.Method == "POST" {
			id = newID()
			action = "shift.create"
		} else if r.Method == "DELETE" {
			action = "shift.delete"
		} else {
			action = "shift.update"
		}
		detail = id
		if e = editShift(tx, s.Project, id, action, input.shiftDefinition); e != nil {
			return nil, e
		}
	}
	_, e = tx.Exec(`INSERT INTO roster_settings(project_id,version,enforced) VALUES ($1,$2,$3)
 ON CONFLICT(project_id) DO UPDATE SET version=excluded.version,enforced=excluded.enforced`, s.Project, st.Version+1, st.Enforced)
	if e != nil {
		return nil, e
	}
	if st.Enforced && (action == "roster.assign" || action == "roster.enforce") {
		_, e = tx.Exec(`UPDATE roster_presence p SET expires_at=LEAST(p.expires_at,COALESCE(
       (SELECT ends_at FROM roster_slots r WHERE r.project_id=p.project_id AND r.member_id=p.member_id
       AND r.starts_at<=statement_timestamp() AND r.ends_at>statement_timestamp()),statement_timestamp()))
       WHERE p.project_id=$1 AND p.expires_at>statement_timestamp()`, s.Project)
		if e != nil {
			return nil, e
		}
	}
	if e = recordRequest(tx, r, s, action, detail); e != nil {
		return nil, e
	}
	return result{"version": st.Version + 1, "id": id}, tx.Commit()
}

func editShift(tx *sql.Tx, project, id, action string, d shiftDefinition) error {
	d.Name = strings.TrimSpace(d.Name)
	if action != "shift.delete" {
		_, e1 := time.Parse("15:04", d.Start)
		_, e2 := time.Parse("15:04", d.End)
		if e1 != nil || e2 != nil || len(d.Start) != 5 || len(d.End) != 5 || d.Start == d.End || !validTitle(d.Name) || !shiftColor.MatchString(d.Color) {
			return problem(400, "Invalid shift")
		}
	}
	if action == "shift.create" {
		_, e := tx.Exec("INSERT INTO shift_definitions(project_id,id,name,color,starts,ends) VALUES($1,$2,$3,$4,$5,$6)", project, id, d.Name, d.Color, d.Start, d.End)
		return uniqueErr(e)
	}
	var start, end string
	var used bool
	e := tx.QueryRow(`SELECT starts,ends,EXISTS(SELECT 1 FROM roster_slots WHERE project_id=$1 AND shift_id=$2) FROM shift_definitions WHERE project_id=$1 AND id=$2`, project, id).Scan(&start, &end, &used)
	if e == sql.ErrNoRows {
		return problem(404, "Unknown shift")
	}
	if e != nil {
		return e
	}
	if used && (action == "shift.delete" || start != d.Start || end != d.End) {
		return problem(409, "Shift in use")
	}
	if action == "shift.delete" {
		_, e = tx.Exec("DELETE FROM shift_definitions WHERE project_id=$1 AND id=$2", project, id)
	} else {
		_, e = tx.Exec("UPDATE shift_definitions SET name=$3,color=$4,starts=$5,ends=$6 WHERE project_id=$1 AND id=$2", project, id, d.Name, d.Color, d.Start, d.End)
	}
	return uniqueErr(e)
}

func shiftBoundary(day time.Time, clock string, loc *time.Location) (time.Time, error) {
	const layout = "2006-01-02 15:04"
	value := day.Format(time.DateOnly) + " " + clock
	ts, e := time.ParseInLocation(layout, value, loc)
	if e != nil || ts.Format(layout) != value {
		return time.Time{}, problem(400, "Invalid shift boundary")
	}
	// Reject both missing and repeated wall times rather than silently choosing a UTC offset.
	_, offset := ts.Zone()
	for _, side := range []time.Duration{-24 * time.Hour, 24 * time.Hour} {
		_, alt := ts.Add(side).Zone()
		if alt != offset && ts.Add(time.Duration(offset-alt)*time.Second).Format(layout) == value {
			return time.Time{}, problem(400, "Invalid shift boundary")
		}
	}
	return ts.UTC(), nil
}

func assignSlots(tx *sql.Tx, project, zone string, slots []rosterSlot) error {
	if len(slots) < 1 || len(slots) > 5000 {
		return problem(400, "Invalid roster size")
	}
	loc, e := time.LoadLocation(zone)
	if e != nil {
		return e
	}
	seen := map[[2]string]bool{}
	type row struct {
		Member string    `json:"member_id"`
		Day    string    `json:"work_day"`
		Shift  string    `json:"shift_id"`
		Start  time.Time `json:"starts_at"`
		End    time.Time `json:"ends_at"`
	}
	rows := make([]row, 0, len(slots))
	members := map[string]bool{}
	defs := map[string]shiftDefinition{}
	for _, x := range slots {
		k := [2]string{x.Member, x.Day}
		day, e := time.Parse(time.DateOnly, x.Day)
		if e != nil || day.Year() < 1 || x.Shift == nil || seen[k] {
			return problem(400, "Invalid roster slot")
		}
		seen[k] = true
		if !members[x.Member] {
			var member string
			e = tx.QueryRow("SELECT user_id FROM members WHERE project_id=$1 AND user_id=$2 FOR KEY SHARE", project, x.Member).Scan(&member)
			if e == sql.ErrNoRows {
				return problem(400, "Unknown member")
			}
			if e != nil {
				return e
			}
			members[x.Member] = true
		}
		v := row{Member: x.Member, Day: x.Day, Shift: *x.Shift}
		if v.Shift != "" {
			d, ok := defs[v.Shift]
			if !ok {
				e = tx.QueryRow("SELECT starts,ends FROM shift_definitions WHERE project_id=$1 AND id=$2", project, v.Shift).Scan(&d.Start, &d.End)
				if e == sql.ErrNoRows {
					return problem(400, "Unknown shift")
				}
				if e != nil {
					return e
				}
				defs[v.Shift] = d
			}
			v.Start, e = shiftBoundary(day, d.Start, loc)
			if e != nil {
				return e
			}
			if d.End < d.Start {
				day = day.AddDate(0, 0, 1)
			}
			v.End, e = shiftBoundary(day, d.End, loc)
			if e != nil || !v.End.After(v.Start) {
				return problem(400, "Invalid shift boundary")
			}
		}
		rows = append(rows, v)
	}
	payload, e := json.Marshal(rows)
	if e != nil {
		return e
	}
	_, e = tx.Exec(`DELETE FROM roster_slots old USING jsonb_to_recordset($2::jsonb) AS n(member_id text,work_day date)
 WHERE old.project_id=$1 AND old.member_id=n.member_id AND old.work_day=n.work_day`, project, payload)
	if e != nil {
		return e
	}
	_, e = tx.Exec(`INSERT INTO roster_slots(project_id,member_id,work_day,shift_id,zone,starts_at,ends_at)
 SELECT $1,member_id,work_day,shift_id,$3,starts_at,ends_at FROM jsonb_to_recordset($2::jsonb) AS n(member_id text,work_day date,shift_id text,starts_at timestamptz,ends_at timestamptz)
 WHERE shift_id<>''`, project, payload, zone)
	if e != nil {
		return e
	}
	var overlap bool
	e = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM jsonb_to_recordset($2::jsonb) AS n(member_id text,work_day date,shift_id text,starts_at timestamptz,ends_at timestamptz)
 JOIN roster_slots other ON other.project_id=$1 AND other.member_id=n.member_id AND other.work_day<>n.work_day
 AND other.starts_at<n.ends_at AND other.ends_at>n.starts_at WHERE n.shift_id<>'')`, project, payload).Scan(&overlap)
	if e != nil {
		return e
	}
	if overlap {
		return problem(409, "Shifts overlap")
	}
	return nil
}
