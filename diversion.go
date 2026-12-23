package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

type diversionService struct {
	*App
	accounts func(context.Context, string) ([]diversionTarget, error)
	country  func(*http.Request) string
}
type diversionTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Link string `json:"-"`
}

func (a *App) diversionRoutes(m *http.ServeMux) { (&diversionService{App: a}).routes(m) }
func (d *diversionService) routes(m *http.ServeMux) {
	const path = "/api/projects/{project}/diversions"
	d.project(m, "GET "+path, d.list)
	d.project(m, "POST "+path, d.save)
	d.project(m, "PATCH "+path+"/{link}", d.save)
	m.HandleFunc("GET /r/{link}", d.open)
}

func (d *diversionService) targets(ctx context.Context, project string) ([]diversionTarget, error) {
	var key string
	var ready bool
	if err := d.db.QueryRowContext(ctx, "SELECT widget_key,widget_enabled FROM projects WHERE id=$1", project).Scan(&key, &ready); err != nil {
		return nil, err
	}
	out := []diversionTarget{}
	if ready {
		out = append(out, diversionTarget{"website", "Website", "/widget/" + url.PathEscape(key)})
	}
	if d.accounts == nil {
		return out, nil
	}
	rows, err := d.accounts(ctx, project)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{"website": true}
	for _, row := range rows {
		u, e := url.Parse(row.Link)
		if e != nil || u.Scheme != "https" || u.User != nil || u.Host != "wa.me" && u.Host != "line.me" || row.ID == "" || len(row.ID) > 128 || seen[row.ID] {
			return nil, problem(503, "Invalid destination configuration")
		}
		seen[row.ID] = true
		out = append(out, row)
	}
	return out, nil
}

func (d *diversionService) list(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	targets, err := d.targets(r.Context(), s.Project)
	if err != nil {
		return nil, err
	}
	rows, err := d.db.QueryContext(r.Context(), `SELECT l.id,l.name,l.enabled,l.version,l.updated_at,to_json(l.targets),
 coalesce((SELECT sum(h.clicks) FROM diversion_hits h WHERE h.link_id=l.id),0)::bigint,
 coalesce((SELECT json_agg(g) FROM (SELECT country,target,sum(clicks) clicks FROM diversion_hits WHERE link_id=l.id GROUP BY country,target ORDER BY sum(clicks) DESC,country,target) g),'[]'),
 coalesce((SELECT json_agg(h) FROM (SELECT b.version,b.created_at,b.enabled,b.name,b.targets,u.name actor FROM diversion_revisions b JOIN users u ON u.id=b.actor_id WHERE b.link_id=l.id ORDER BY b.version DESC LIMIT 20) h),'[]')
 FROM diversion_links l WHERE l.project_id=$1 ORDER BY l.updated_at DESC,l.id`, s.Project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	links := []result{}
	for rows.Next() {
		var id, name string
		var enabled bool
		var version int
		var updated time.Time
		var clicks int64
		var ids, stats, history json.RawMessage
		if err = rows.Scan(&id, &name, &enabled, &version, &updated, &ids, &clicks, &stats, &history); err != nil {
			return nil, err
		}
		links = append(links, result{"id": id, "name": name, "enabled": enabled, "version": version, "updated_at": updated, "targets": ids, "clicks": clicks, "stats": stats, "history": history})
	}
	return result{"links": links, "targets": targets}, rows.Err()
}

func (d *diversionService) save(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var in struct {
		Name    string
		Version int
		Enabled bool
		Targets []string
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	id := r.PathValue("link")
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || len(in.Targets) == 0 || len(in.Targets) > 50 || id == "" && in.Version != 0 {
		return nil, problem(400, "Invalid link")
	}
	current, targetErr := d.targets(r.Context(), s.Project)
	tx, err := d.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	allowed := map[string]bool{}
	if id != "" {
		var version int
		var previous []byte
		if err = tx.QueryRow("SELECT version,to_json(targets) FROM diversion_links WHERE project_id=$1 AND id=$2 FOR UPDATE", s.Project, id).Scan(&version, &previous); errors.Is(err, sql.ErrNoRows) {
			return nil, problem(404, "Link not found")
		} else if err != nil {
			return nil, err
		}
		if version != in.Version {
			return nil, problem(409, "Link changed")
		}
		if !in.Enabled {
			var ids []string
			if err = json.Unmarshal(previous, &ids); err != nil {
				return nil, err
			}
			for _, v := range ids {
				allowed[v] = true
			}
		}
	}
	needTargets := false
	for _, v := range in.Targets {
		if !allowed[v] {
			needTargets = true
		}
	}
	if needTargets {
		if targetErr != nil {
			return nil, targetErr
		}
		for _, v := range current {
			allowed[v.ID] = true
		}
	}
	for _, v := range in.Targets {
		if !allowed[v] {
			return nil, problem(400, "Invalid destination")
		}
		delete(allowed, v)
	}
	if id == "" {
		id = newID()
		_, err = tx.Exec("INSERT INTO diversion_links(id,project_id,name,enabled,targets) VALUES ($1,$2,$3,$4,$5)", id, s.Project, in.Name, in.Enabled, in.Targets)
	} else {
		_, err = tx.Exec("UPDATE diversion_links SET name=$1,enabled=$2,targets=$3,updated_at=now(),version=version+1 WHERE id=$4 AND project_id=$5", in.Name, in.Enabled, in.Targets, id, s.Project)
	}
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec("INSERT INTO diversion_revisions(link_id,version,actor_id,name,enabled,targets) VALUES($1,$2,$3,$4,$5,$6)", id, in.Version+1, s.User, in.Name, in.Enabled, in.Targets); err != nil {
		return nil, err
	}
	if err = record(tx, s, "diversion.saved", id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	d.changed(s.Project)
	return result{"id": id, "version": in.Version + 1}, nil
}

func (d *diversionService) open(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method == "HEAD" {
		w.WriteHeader(204)
		return
	}
	id := r.PathValue("link")
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var project string
	err := d.db.QueryRowContext(ctx, "SELECT project_id FROM diversion_links WHERE id=$1 AND enabled", id).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(410)
		return
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	available, err := d.targets(ctx, project)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	country := "ZZ"
	if d.country != nil {
		c := strings.ToUpper(d.country(r))
		if len(c) == 2 && c[0] >= 'A' && c[0] <= 'Z' && c[1] >= 'A' && c[1] <= 'Z' {
			country = c
		}
	}
	prev := ""
	if c, e := r.Cookie("flow_route"); e == nil {
		prev = c.Value
	}
	dst, err := d.pick(ctx, project, id, available, prev, country)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(410)
		return
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "flow_route", Path: "/r/" + id, Value: sum(id + ":" + dst.ID), HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: 30 * 24 * 3600})
	http.Redirect(w, r, dst.Link, http.StatusFound)
}

func (d *diversionService) pick(ctx context.Context, project, id string, available []diversionTarget, prev, country string) (diversionTarget, error) {
	var dst diversionTarget
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return dst, err
	}
	defer tx.Rollback()
	var raw []byte
	var last, zone string
	if err = tx.QueryRow(`SELECT to_json(l.targets),l.last_target,p.timezone FROM diversion_links l JOIN projects p ON p.id=l.project_id WHERE l.id=$1 AND l.project_id=$2 AND l.enabled FOR UPDATE OF l`, id, project).Scan(&raw, &last, &zone); err != nil {
		return dst, err
	}
	var ids []string
	if err = json.Unmarshal(raw, &ids); err != nil {
		return dst, err
	}
	index := make(map[string]diversionTarget, len(available))
	for _, target := range available {
		index[target.ID] = target
	}
	start := 0
	for i, key := range ids {
		if key == last {
			start = i + 1
		}
		if prev != "" && sum(id+":"+key) == prev {
			dst = index[key]
		}
	}
	if dst.ID == "" {
		for offset := range ids {
			if target, ok := index[ids[(start+offset)%len(ids)]]; ok {
				dst = target
				break
			}
		}
		if dst.ID == "" {
			return dst, sql.ErrNoRows
		}
		if _, err = tx.Exec("UPDATE diversion_links SET last_target=$2 WHERE id=$1", id, dst.ID); err != nil {
			return dst, err
		}
	}
	if _, err = tx.Exec(`INSERT INTO diversion_hits(link_id,target,country,day) VALUES ($1,$2,$3,(now() AT TIME ZONE $4)::date) ON CONFLICT(link_id,day,target,country) DO UPDATE SET clicks=diversion_hits.clicks+1`, id, dst.ID, country, zone); err != nil {
		return dst, err
	}
	return dst, tx.Commit()
}
