package main

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func (a *App) loginLogRoutes(m *http.ServeMux) {
	a.project(m, "GET /api/projects/{project}/login-log", a.loginLog)
}

func loginClient(ua string) (string, string) {
	s := strings.ToLower(ua)
	platform, browser := "other", "other"
	switch {
	case strings.Contains(s, "mobile"), strings.Contains(s, "android"), strings.Contains(s, "iphone"), strings.Contains(s, "ipad"):
		platform = "mobile"
	case strings.Contains(s, "windows"), strings.Contains(s, "macintosh"), strings.Contains(s, "linux"), strings.Contains(s, "cros"):
		platform = "desktop"
	}
	switch {
	case strings.Contains(s, "edg/"), strings.Contains(s, "edga/"), strings.Contains(s, "edgios/"):
		browser = "Edge"
	case strings.Contains(s, "firefox/"), strings.Contains(s, "fxios/"):
		browser = "Firefox"
	case strings.Contains(s, "chrome/"), strings.Contains(s, "crios/"):
		browser = "Chrome"
	case strings.Contains(s, "safari"):
		browser = "Safari"
	}
	return platform, browser
}

func loginNetwork(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	ip = ip.Unmap()
	bits := 48
	if ip.Is4() {
		bits = 24
	}
	return netip.PrefixFrom(ip, bits).Masked().String()
}

// Take a membership snapshot in one statement. A later invitation or removal must not rewrite history.
func recordLogin(r *http.Request, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, uid, mode string, success bool) error {
	platform, browser := loginClient(r.UserAgent())
	_, err := db.ExecContext(r.Context(), `INSERT INTO login_events(project_id,user_id,name,mode,success,platform,browser,network)
 SELECT m.project_id,m.user_id,u.name,$2,$3,$4,$5,$6 FROM members m JOIN users u ON u.id=m.user_id
 WHERE m.user_id=$1`, uid, mode, success, platform, browser, loginNetwork(r.RemoteAddr))
	return err
}

func loginBoundary(value string, zone *time.Location, end bool) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	layout := time.DateOnly
	if len(value) > len(time.DateOnly) {
		layout = "2006-01-02T15:04"
	}
	t, err := time.ParseInLocation(layout, value, zone)
	if err != nil || t.Format(layout) != value || t.Year() < 1 {
		return nil, problem(400, "Invalid local time")
	}
	if end {
		if layout == time.DateOnly {
			t = t.AddDate(0, 0, 1)
		} else {
			t = t.Add(time.Minute)
		}
	}
	return &t, nil
}

func (a *App) loginLog(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	timezone, err := logOwnerZone(r, tx, s)
	if err != nil {
		return nil, err
	}
	zone, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, err
	}

	q := r.URL.Query()
	from, err := loginBoundary(q.Get("from"), zone, false)
	if err != nil {
		return nil, err
	}
	to, err := loginBoundary(q.Get("to"), zone, true)
	if err != nil {
		return nil, err
	}
	if from != nil && to != nil && !from.Before(*to) {
		return nil, problem(400, "Invalid time range")
	}
	page, size := 1, 20
	if q.Has("page") {
		page, _ = strconv.Atoi(q.Get("page"))
	}
	if q.Has("size") {
		size, _ = strconv.Atoi(q.Get("size"))
	}
	member, name, outcome, platform, mode := q.Get("member"), strings.TrimSpace(q.Get("q")), q.Get("result"), q.Get("platform"), q.Get("mode")
	if page < 1 || page > 1_000_000 || size < 1 || size > 100 || len(member) > 128 || utf8.RuneCountInString(name) > 64 ||
		strings.ContainsRune(member+name, 0) || (mode != "" && mode != "login" && mode != "register" && mode != "sandbox") ||
		(outcome != "" && outcome != "success" && outcome != "failure") ||
		(platform != "" && platform != "mobile" && platform != "desktop" && platform != "other") {
		return nil, problem(400, "Invalid login log filters")
	}
	const scope = ` FROM login_events WHERE project_id=$1
 AND ($2::timestamptz IS NULL OR created_at >= $2)
 AND ($3::timestamptz IS NULL OR created_at < $3)
 AND ($4::text='' OR user_id=$4)
 AND ($5::text='' OR strpos(lower(name),lower($5))>0)
 AND ($6::text='' OR success=($6='success'))
 AND ($7::text='' OR platform=$7)
 AND ($8::text='' OR mode=$8)`
	params := []any{s.Project, from, to, member, name, outcome, platform, mode}
	var total int
	if err = tx.QueryRowContext(ctx, "SELECT count(*)"+scope, params...).Scan(&total); err != nil {
		return nil, err
	}
	people, err := tx.QueryContext(ctx, `SELECT user_id,name FROM (
 SELECT DISTINCT ON (user_id) user_id,name FROM login_events WHERE project_id=$1
 ORDER BY user_id,created_at DESC,id DESC
 ) AS latest ORDER BY name,user_id`, s.Project)
	if err != nil {
		return nil, err
	}
	defer people.Close()
	members := []result{}
	for people.Next() {
		var id, displayName string
		if err = people.Scan(&id, &displayName); err != nil {
			return nil, err
		}
		members = append(members, result{"id": id, "name": displayName})
	}
	if err = people.Err(); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT user_id,name,mode,success,platform,browser,network,created_at`+scope+
		" ORDER BY created_at DESC,id DESC LIMIT $9 OFFSET $10", append(params, size, (page-1)*size)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]result, 0, size)
	for rows.Next() {
		var memberID, name, mode, platform, browser, network string
		var success bool
		var created time.Time
		if err = rows.Scan(&memberID, &name, &mode, &success, &platform, &browser, &network, &created); err != nil {
			return nil, err
		}
		status := "failure"
		if success {
			status = "success"
		}
		items = append(items, result{"member_id": memberID, "name": name, "mode": mode, "result": status, "platform": platform, "browser": browser, "network": network, "created_at": created})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return result{"total": total, "page": page, "size": size, "items": items, "members": members}, tx.Commit()
}
