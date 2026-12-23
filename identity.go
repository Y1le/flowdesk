package main

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"log"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

func validTitle(v string) bool { return strings.TrimSpace(v) != "" && utf8.RuneCountInString(v) <= 64 }
func validZone(z string) bool {
	if z == "" || z == "Local" || len(z) > 75 {
		return false
	}
	_, err := time.LoadLocation(z)
	return err == nil
}
func uniqueErr(e error) error {
	var pg *pgconn.PgError
	if errors.As(e, &pg) && pg.Code == "23505" {
		return problem(409, "Already exists")
	}
	return e
}
func (a *App) identityRoutes(m *http.ServeMux) {
	for _, route := range []string{"register", "login", "sandbox", "logout"} {
		m.HandleFunc("POST /api/auth/"+route, func(w http.ResponseWriter, r *http.Request) { v, e := a.auth(w, r, route); respond(w, v, e) })
	}
	a.public(m, "GET /api/me", a.me)
	a.public(m, "POST /api/projects", a.addProject)
	a.public(m, "POST /api/invites/accept", a.acceptInvite)
	a.project(m, "PATCH /api/projects/{project}", a.editProject)
	a.project(m, "GET /api/projects/{project}/members", a.members)
	a.project(m, "POST /api/projects/{project}/invites", a.invite)
	a.project(m, "DELETE /api/projects/{project}/members/{member}", a.removeMember)
}
func (a *App) auth(w http.ResponseWriter, r *http.Request, mode string) (any, error) {
	ctx := r.Context()
	cookie := &http.Cookie{Name: "desk_session", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil, MaxAge: 86400 * 7}
	if mode == "logout" {
		if c, e := r.Cookie(cookie.Name); e == nil {
			if _, e = a.db.ExecContext(ctx, "DELETE FROM auth_sessions WHERE digest=$1", sum(c.Value)); e != nil {
				return nil, e
			}
		}
		cookie.MaxAge = -1
		http.SetCookie(w, cookie)
		return nil, nil
	}
	if mode == "sandbox" && !a.sandbox {
		return nil, problem(403, "Local preview disabled")
	}
	if a.cache != nil {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		key := "desk:auth:" + sum(host) + ":" + time.Now().UTC().Format("200601021504")
		n, e := a.cache.Incr(ctx, key).Result()
		if e != nil {
			return nil, problem(503, "Sign in temporarily unavailable")
		}
		if n == 1 {
			a.cache.Expire(ctx, key, time.Minute*2)
		}
		if n > 30 {
			return nil, problem(429, "Please try again later")
		}
	}
	var p struct {
		Name, Email, Password, Project, Timezone, Referral string
		ConfirmReferral                                    bool `json:"confirm_referral"`
	}
	if e := decode(r, &p); e != nil {
		return nil, e
	}
	if p.Referral != "" || p.ConfirmReferral {
		if mode != "register" || !p.ConfirmReferral || len(p.Referral) != 32 {
			return nil, problem(400, "Invalid invitation")
		}
	}
	p.Email = strings.ToLower(strings.TrimSpace(p.Email))
	p.Name = strings.TrimSpace(p.Name)
	p.Project = strings.TrimSpace(p.Project)
	if p.Timezone == "" {
		p.Timezone = "Asia/Shanghai"
	}
	sandbox := mode == "sandbox"
	uid := newID()
	if sandbox {
		p.Email = uid + "@sandbox.invalid"
		p.Name = "FlowDesk"
		p.Project = "默认项目"
	}
	if !sandbox {
		addr, e := mail.ParseAddress(p.Email)
		if e != nil || addr.Address != p.Email || len(p.Email) > 254 || len(p.Password) < 10 || len(p.Password) > 256 {
			return nil, problem(400, "Check email and password length (10-256)")
		}
	}
	var salt string
	var hash []byte
	if mode == "login" {
		err := a.db.QueryRowContext(ctx, `SELECT id,salt,digest FROM users WHERE email=$1 AND NOT sandbox AND digest IS NOT NULL`, p.Email).Scan(&uid, &salt, &hash)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		got, e := pbkdf2.Key(sha256.New, p.Password, []byte(salt), 600000, 32)
		if e != nil {
			return nil, e
		}
		if err != nil || subtle.ConstantTimeCompare(got, hash) != 1 {
			// For an unknown email uid is still a fresh random ID, so the same query inserts no rows.
			if err := recordLogin(r, a.db, uid, mode, false); err != nil {
				log.Print("Failed to record login attempt")
			}
			return nil, problem(401, "Invalid email or password")
		}
	} else {
		if !validTitle(p.Name) || !validTitle(p.Project) || !validZone(p.Timezone) {
			return nil, problem(400, "Invalid name or timezone")
		}
		if !sandbox {
			salt = newID()
			var e error
			hash, e = pbkdf2.Key(sha256.New, p.Password, []byte(salt), 600000, 32)
			if e != nil {
				return nil, e
			}
		}
	}
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if mode != "login" {
		tenant := newID()
		if _, e = tx.ExecContext(ctx, "INSERT INTO tenants(id,name) VALUES($1,$2)", tenant, p.Name); e != nil {
			return nil, e
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO users(id,name,email,digest,salt,sandbox) VALUES($1,$2,$3,$4,$5,$6)", uid, p.Name, p.Email, hash, salt, sandbox); e != nil {
			return nil, uniqueErr(e)
		}
		var firstProject string
		if firstProject, e = insertProject(tx, r, tenant, uid, p.Project, p.Timezone); e != nil {
			return nil, e
		}
		if p.ConfirmReferral {
			if e = attributeReferral(tx, Scope{firstProject, uid, "owner"}, p.Referral); e != nil {
				return nil, e
			}
		}
		if sandbox {
			if _, e = insertProject(tx, r, tenant, uid, "North America", "America/New_York"); e != nil {
				return nil, e
			}
		}
	}
	cookie.Value = newID() + newID()
	if c, err := r.Cookie(cookie.Name); err == nil {
		if _, e = tx.Exec("DELETE FROM auth_sessions WHERE digest=$1", sum(c.Value)); e != nil {
			return nil, e
		}
	}
	if _, e = tx.Exec("INSERT INTO auth_sessions VALUES ($1,$2,now()+interval '7 days')", sum(cookie.Value), uid); e != nil {
		return nil, e
	}
	if e = recordLogin(r, tx, uid, mode, true); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	http.SetCookie(w, cookie)
	return nil, nil
}
func insertProject(tx *sql.Tx, r *http.Request, tenant, uid, name, zone string) (string, error) {
	id := newID()
	if _, e := tx.Exec("INSERT INTO projects(id,tenant_id,name,timezone,widget_key,created_at) VALUES($1,$2,$3,$4,$5,clock_timestamp())", id, tenant, name, zone, newID()); e != nil {
		return "", uniqueErr(e)
	}
	if _, e := tx.Exec("INSERT INTO members VALUES($1,$2,'owner')", id, uid); e != nil {
		return "", e
	}
	return id, recordRequest(tx, r, Scope{id, uid, "owner"}, "project.created", name)
}
func (a *App) me(r *http.Request) (any, error) {
	uid, e := a.user(r)
	if e != nil {
		if p, ok := e.(*requestError); ok && p.Status == 401 {
			return result{"user": nil, "sandbox": a.sandbox}, nil
		}
		return nil, e
	}
	var email, name string
	var demo bool
	if e = a.db.QueryRowContext(r.Context(), "SELECT email,name,sandbox FROM users WHERE id=$1", uid).Scan(&email, &name, &demo); e != nil {
		return nil, e
	}
	rows, e := a.db.QueryContext(r.Context(), `SELECT p.id,p.name,p.timezone,p.widget_key,p.widget_enabled,m.role,p.tenant_id,website_access(p.id,m.user_id) FROM projects p JOIN members m ON m.project_id=p.id WHERE m.user_id=$1 ORDER BY p.created_at,p.id`, uid)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	projects := []result{}
	for rows.Next() {
		var id, title, tz, key, role, tenant string
		var enabled, website bool
		if e = rows.Scan(&id, &title, &tz, &key, &enabled, &role, &tenant, &website); e != nil {
			return nil, e
		}
		if !website {
			key = ""
		}
		projects = append(projects, result{"website_access": website, "id": id, "name": title, "timezone": tz, "role": role, "widget_key": key, "widget_enabled": enabled, "tenant_id": tenant})
	}
	return result{"user": result{"id": uid, "email": email, "name": name, "sandbox": demo}, "projects": projects}, rows.Err()
}
func (a *App) addProject(r *http.Request) (any, error) {
	uid, e := a.user(r)
	if e != nil {
		return nil, e
	}
	var p struct {
		Tenant         string `json:"tenant_id"`
		Name, Timezone string
	}
	if e = decode(r, &p); e != nil {
		return nil, e
	}
	if !validTitle(p.Name) || !validZone(p.Timezone) {
		return nil, problem(400, "Invalid name or timezone")
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var allowed bool
	if e = tx.QueryRow(`SELECT exists(SELECT 1 FROM members m JOIN projects p ON p.id=m.project_id WHERE p.tenant_id=$1 AND m.user_id=$2 AND role='owner')`, p.Tenant, uid).Scan(&allowed); e != nil {
		return nil, e
	}
	if !allowed {
		return nil, problem(403, "Owner access required")
	}
	id, e := insertProject(tx, r, p.Tenant, uid, strings.TrimSpace(p.Name), p.Timezone)
	if e != nil {
		return nil, e
	}
	return result{"id": id}, tx.Commit()
}
func (a *App) editProject(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var p struct {
		Name, Timezone string
		Enabled        *bool `json:"widget_enabled"`
	}
	if e := decode(r, &p); e != nil {
		return nil, e
	}
	if !validTitle(p.Name) || !validZone(p.Timezone) {
		return nil, problem(400, "Invalid name or timezone")
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("UPDATE projects SET name=$1,timezone=$2,widget_enabled=coalesce($3,widget_enabled) WHERE id=$4", strings.TrimSpace(p.Name), p.Timezone, p.Enabled, s.Project); e != nil {
		return nil, uniqueErr(e)
	}
	if e = recordRequest(tx, r, s, "project.updated", p.Timezone); e != nil {
		return nil, e
	}
	return nil, tx.Commit()
}
func (a *App) members(r *http.Request, s Scope) (any, error) {
	rows, e := a.db.QueryContext(r.Context(), `SELECT u.id,u.name,u.email,m.role FROM members m JOIN users u ON u.id=m.user_id WHERE m.project_id=$1 ORDER BY m.role DESC,u.name`, s.Project)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []result{}
	for rows.Next() {
		var id, name, email, role string
		if e = rows.Scan(&id, &name, &email, &role); e != nil {
			return nil, e
		}
		if s.Role != "owner" && id != s.User {
			email = ""
		}
		out = append(out, result{"id": id, "name": name, "email": email, "role": role})
	}
	return out, rows.Err()
}
func (a *App) invite(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	token := newID() + newID()
	_, e := a.db.ExecContext(r.Context(), "INSERT INTO invites VALUES ($1,$2,$3,now()+interval '1 day')", sum(token), s.Project, s.User)
	return result{"token": token}, e
}
func (a *App) acceptInvite(r *http.Request) (any, error) {
	uid, e := a.user(r)
	if e != nil {
		return nil, e
	}
	var p struct{ Token string }
	if e = decode(r, &p); e != nil {
		return nil, e
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var id string
	e = tx.QueryRow("DELETE FROM invites WHERE digest=$1 AND expires_at>now() RETURNING project_id", sum(strings.TrimSpace(p.Token))).Scan(&id)
	if e == sql.ErrNoRows {
		return nil, problem(404, "Invalid invitation")
	}
	if e != nil {
		return nil, e
	}
	if _, e = tx.Exec("INSERT INTO members VALUES ($1,$2,'agent')", id, uid); e != nil {
		return nil, uniqueErr(e)
	}
	if e = recordRequest(tx, r, Scope{id, uid, "agent"}, "member.joined", uid); e != nil {
		return nil, e
	}
	return result{"id": id}, tx.Commit()
}
func (a *App) removeMember(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	uid := r.PathValue("member")
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	res, e := tx.Exec("DELETE FROM members WHERE project_id=$1 AND user_id=$2 AND role='agent'", s.Project, uid)
	if e != nil {
		return nil, e
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, problem(404, "Member not found")
	}
	if _, e = tx.Exec(`UPDATE chat_conversations SET status='unassigned',assignee_id=NULL,version=version+1 WHERE project_id=$1 AND assignee_id=$2 AND status='open'`, s.Project, uid); e != nil {
		return nil, e
	}
	if _, e = tx.Exec("UPDATE chat_sessions SET assignee_id=NULL WHERE project_id=$1 AND assignee_id=$2 AND closed_at IS NULL", s.Project, uid); e != nil {
		return nil, e
	}
	if e = recordRequest(tx, r, s, "member.removed", uid); e != nil {
		return nil, e
	}
	return nil, tx.Commit()
}
