package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type archiveHistory struct {
	ID        string    `json:"id"`
	Direction string    `json:"direction"`
	Body      string    `json:"body"`
	At        time.Time `json:"at"`
	Media     string    `json:"media,omitempty"`
}
type archiveContact struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Tags     []string         `json:"tags"`
	Messages []archiveHistory `json:"messages"`
}
type archivePayload struct {
	Source    string   `json:"source"`
	Workspace string   `json:"workspace"`
	ClientID  string   `json:"client_id"`
	Part      int      `json:"part"`
	Chunks    int      `json:"chunks"`
	Lines     []string `json:"lines"`
	Confirm   bool     `json:"confirm"`
}
type archiveReport struct {
	ID         string   `json:"id"`
	Part       int      `json:"part"`
	Saved      int      `json:"saved"`
	Rejected   int      `json:"rejected"`
	Duplicates int      `json:"duplicates"`
	Issues     []result `json:"issues"`
}

func (a *App) archiveRoutes(m *http.ServeMux) {
	const path = "/api/projects/{project}/archive-imports"
	a.project(m, "GET "+path, a.archives)
	a.project(m, "GET "+path+"/{job}", a.archives)
	a.project(m, "POST "+path+"/preview", a.archiveUpload)
	a.project(m, "POST "+path, a.archiveUpload)
	a.project(m, "DELETE "+path+"/{job}", a.archiveRollback)
}
func archiveKey(s string) bool {
	return s != "" && len(s) <= 128 && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\x00\r\n\t")
}
func parseArchiveContact(line string) (archiveContact, int, string) {
	var c archiveContact
	if len(line) > 262144 || !json.Valid([]byte(line)) {
		return c, 0, "json"
	}
	decoder := json.NewDecoder(strings.NewReader(line))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&c) != nil || !archiveKey(c.ID) || !archiveKey(c.Name) || len(c.Tags) > 50 || len(c.Messages) > 500 {
		return c, 0, "contact"
	}
	tags := map[string]bool{}
	for _, tag := range c.Tags {
		if !archiveKey(tag) || tags[tag] {
			return c, 0, "tag"
		}
		tags[tag] = true
	}
	messages := map[string]bool{}
	media := 0
	for _, msg := range c.Messages {
		if !archiveKey(msg.ID) || messages[msg.ID] || msg.At.IsZero() || (msg.Direction != "in" && msg.Direction != "out") || len(msg.Body) > 16384 || strings.ContainsRune(msg.Body, 0) || strings.TrimSpace(msg.Body) == "" && msg.Media == "" {
			return c, 0, "message"
		}
		messages[msg.ID] = true
		if msg.Media != "" {
			u, e := url.Parse(msg.Media)
			if e != nil || len(msg.Media) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return c, 0, "media"
			}
			media++
		}
	}
	return c, media, ""
}

func (a *App) archiveUpload(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var p archivePayload
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	preview := strings.HasSuffix(r.URL.Path, "/preview")
	if !preview && !p.Confirm || !archiveKey(p.Workspace) || !archiveKey(p.ClientID) || p.Chunks < 1 || p.Chunks > 1000 || p.Part < 1 || p.Part > p.Chunks || len(p.Lines) < 1 || len(p.Lines) > 100 || p.Source != "salesmartly" && p.Source != "yingdiantong" && p.Source != "chatwoot" {
		return nil, problem(400, "Invalid import")
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("SELECT 1 FROM projects WHERE id=$1 FOR UPDATE", s.Project); err != nil {
		return nil, err
	}
	rep := archiveReport{Part: p.Part, Issues: []result{}}
	raw, _ := json.Marshal(p)
	digest := sum(string(raw))
	if !preview {
		if p.Part == 1 {
			_, err = tx.Exec(`INSERT INTO archive_imports(id,project_id,source,workspace,client_id,creator,chunks)
    VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(project_id,client_id) DO NOTHING`, newID(), s.Project, p.Source, p.Workspace, p.ClientID, s.User, p.Chunks)
			if err != nil {
				return nil, err
			}
		}
		var n int
		err = tx.QueryRow(`SELECT id,accepted FROM archive_imports WHERE project_id=$1 AND client_id=$2 AND creator=$3 AND source=$4 AND workspace=$5 AND chunks=$6 AND NOT reverted FOR UPDATE`, s.Project, p.ClientID, s.User, p.Source, p.Workspace, p.Chunks).Scan(&rep.ID, &n)
		if errors.Is(err, sql.ErrNoRows) || err == nil && p.Part > n+1 {
			return nil, problem(409, "Import sequence changed")
		}
		if err != nil {
			return nil, err
		}
		if p.Part <= n {
			var data json.RawMessage
			err = tx.QueryRow("SELECT report FROM archive_chunks WHERE job_id=$1 AND part=$2 AND digest=$3", rep.ID, p.Part, digest).Scan(&data)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, problem(409, "Chunk changed")
			}
			return data, err
		}
	}
	seen := map[string]string{}
	for i, line := range p.Lines {
		c, media, problemCode := parseArchiveContact(line)
		if problemCode == "" {
			data, _ := json.Marshal(c)
			canonical := string(data)
			if _, found := seen[c.ID]; !found {
				var existing []byte
				e := tx.QueryRow("SELECT payload FROM archive_customers WHERE project_id=$1 AND source=$2 AND workspace=$3 AND external_id=$4", s.Project, p.Source, p.Workspace, c.ID).Scan(&existing)
				if e == nil {
					var old archiveContact
					if err = json.Unmarshal(existing, &old); err != nil {
						return nil, err
					}
					original, _ := json.Marshal(old)
					seen[c.ID] = string(original)
				} else if !errors.Is(e, sql.ErrNoRows) {
					return nil, e
				}
			}
			if old, found := seen[c.ID]; found {
				if old == canonical {
					problemCode = "duplicate"
				} else {
					problemCode = "conflict"
				}
			} else {
				seen[c.ID] = canonical
				if !preview {
					_, err = tx.Exec(`INSERT INTO archive_customers(project_id,source,workspace,job_id,external_id,payload,history_count,media_count)
      VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, s.Project, p.Source, p.Workspace, rep.ID, c.ID, data, len(c.Messages), media)
					if err != nil {
						return nil, err
					}
				}
				rep.Saved++
			}
		}
		if problemCode != "" {
			rep.Issues = append(rep.Issues, result{"line": i + 1, "reason": problemCode})
			if problemCode == "duplicate" {
				rep.Duplicates++
			} else {
				rep.Rejected++
			}
		}
	}
	if preview {
		return rep, nil
	}
	data, _ := json.Marshal(rep)
	if _, err = tx.Exec("INSERT INTO archive_chunks(job_id,part,digest,report) VALUES($1,$2,$3,$4)", rep.ID, p.Part, digest, data); err != nil {
		return nil, err
	}
	if _, err = tx.Exec("UPDATE archive_imports SET accepted=$2 WHERE id=$1", rep.ID, p.Part); err != nil {
		return nil, err
	}
	if err = record(tx, s, "archive.chunk", rep.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return rep, nil
}

func (a *App) archives(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	id := r.PathValue("job")
	var data json.RawMessage
	if id == "" {
		err := a.db.QueryRowContext(r.Context(), `SELECT coalesce(json_agg(j),'[]') FROM (
   SELECT a.id,a.source,a.workspace,a.chunks,a.accepted,a.reverted,a.created_at,
    count(c.external_id) saved,coalesce(sum(c.history_count),0) messages,coalesce(sum(c.media_count),0) media
   FROM archive_imports a LEFT JOIN archive_customers c ON c.job_id=a.id
   WHERE a.project_id=$1 GROUP BY a.id ORDER BY a.created_at DESC LIMIT 100) j`, s.Project).Scan(&data)
		return data, err
	}
	page := 1
	if v := r.URL.Query().Get("page"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil || n < 1 || n > 10000 {
			return nil, problem(400, "Invalid page")
		}
		page = n
	}
	err := a.db.QueryRowContext(r.Context(), `SELECT json_build_object(
    'id',a.id,'reverted',a.reverted,
    'reports',coalesce((SELECT json_agg(report ORDER BY part) FROM archive_chunks WHERE job_id=a.id),'[]'),
    'customers',coalesce((SELECT json_agg(t.payload) FROM (
     SELECT payload FROM archive_customers WHERE job_id=a.id ORDER BY external_id LIMIT 10 OFFSET $3) t),'[]')
   ) FROM archive_imports a WHERE project_id=$1 AND id=$2`, s.Project, id, (page-1)*10).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(404, "Import not found")
	}
	return data, err
}

func (a *App) archiveRollback(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	id := r.PathValue("job")
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("SELECT 1 FROM projects WHERE id=$1 FOR UPDATE", s.Project); err != nil {
		return nil, err
	}
	var reverted bool
	err = tx.QueryRow("SELECT reverted FROM archive_imports WHERE project_id=$1 AND id=$2 FOR UPDATE", s.Project, id).Scan(&reverted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem(404, "Import not found")
	}
	if err != nil || reverted {
		return nil, err
	}
	if _, err = tx.Exec("DELETE FROM archive_customers WHERE project_id=$1 AND job_id=$2", s.Project, id); err != nil {
		return nil, err
	}
	if _, err = tx.Exec("UPDATE archive_imports SET reverted=true WHERE id=$1", id); err != nil {
		return nil, err
	}
	if err = record(tx, s, "archive.reverted", id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a.changed(s.Project)
	return result{"reverted": true}, nil
}
