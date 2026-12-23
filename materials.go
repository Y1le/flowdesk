package main

import (
	"database/sql"
	"encoding/json"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func (a *App) materialRoutes(m *http.ServeMux) {
	const path = "/api/projects/{project}/materials"
	a.project(m, "GET "+path, a.materials)
	a.project(m, "POST "+path, a.createMaterial)
	a.project(m, "POST "+path+"/batch", a.materialBatch)
	a.project(m, "PUT "+path+"/{material}/chunk", a.materialChunk)
	a.project(m, "PATCH "+path+"/{material}", a.editMaterial)
	a.project(m, "POST "+path+"/{material}/sync", a.syncMaterial)
	a.project(m, "POST "+path+"/{material}/unlink", a.unlinkMaterial)
	a.project(m, "DELETE "+path+"/{material}", a.removeMaterial)
	m.HandleFunc("GET "+path+"/{material}/download", a.materialDownload)
}

type materialFields struct {
	Name, Category, Description string
}

func (p *materialFields) valid() bool {
	p.Name = strings.TrimSpace(p.Name)
	p.Category = strings.TrimSpace(p.Category)
	p.Description = strings.TrimSpace(p.Description)
	if materialSecret(strings.Join([]string{p.Name, p.Category, p.Description}, "\n")) {
		return false
	}
	return p.Name != "" && utf8.RuneCountInString(p.Name) <= 160 && utf8.RuneCountInString(p.Category) <= 64 && utf8.RuneCountInString(p.Description) <= 1000 && strings.IndexFunc(p.Name+p.Category, unicode.IsControl) < 0 && !strings.ContainsRune(p.Description, 0)
}

func (a *App) materials(r *http.Request, s Scope) (any, error) {
	q := r.URL.Query()
	category, kind, search := q.Get("category"), q.Get("kind"), strings.TrimSpace(q.Get("q"))
	unclassified := q.Get("uncategorized") == "true"
	page := 1
	if q.Has("page") {
		page, _ = strconv.Atoi(q.Get("page"))
	}
	if page < 1 || page > 1000000 || utf8.RuneCountInString(category) > 64 || utf8.RuneCountInString(search) > 160 || strings.ContainsRune(search+category, 0) || kind != "" && kind != "image" && kind != "video" && kind != "file" || category != "" && unclassified {
		return nil, problem(400, "Invalid material filters")
	}
	return a.knowledgeTx(r, s, false, func(tx *sql.Tx) (any, error) {
		var payload json.RawMessage
		err := tx.QueryRowContext(r.Context(), `WITH matched AS (
   SELECT m.id,m.name,m.filename,m.category,m.description,m.kind,m.size,m.format,m.version,m.updated_at,m.knowledge_id,
     k.library, m.knowledge_id IS NOT NULL AND k.version IS DISTINCT FROM m.knowledge_version AS conflict
   FROM materials m LEFT JOIN knowledge_entries k ON m.project_id=k.project_id AND m.knowledge_id=k.id
   WHERE m.project_id=$1 AND m.version>0 AND ($2::text='' OR m.kind=$2)
   AND ($3::text='' OR m.category=$3) AND (NOT $4::boolean OR m.category='')
   AND ($5::text='' OR strpos(lower(m.name||' '||m.filename||' '||m.description),lower($5))>0)
  ), page AS (SELECT * FROM matched ORDER BY updated_at DESC,id LIMIT 20 OFFSET $6)
  SELECT json_build_object('items',COALESCE((SELECT json_agg(page) FROM page),'[]'),
   'total',(SELECT COUNT(*) FROM matched),
   'categories',COALESCE((SELECT json_agg(DISTINCT category ORDER BY category) FROM materials WHERE project_id=$1 AND version>0 AND category<>''),'[]'),
   'libraries',COALESCE((SELECT json_agg(DISTINCT library ORDER BY library) FROM knowledge_entries WHERE project_id=$1 AND enabled AND $7::boolean),'[]'))`,
			s.Project, kind, category, unclassified, search, (page-1)*20, s.Role == "owner").Scan(&payload)
		return payload, err
	})
}

func (a *App) materialDownload(w http.ResponseWriter, r *http.Request) {
	s, err := a.scope(r)
	if err != nil {
		respond(w, nil, err)
		return
	}
	var data []byte
	var filename string
	err = a.db.QueryRowContext(r.Context(), `SELECT f.filename,f.payload FROM materials f JOIN members m ON m.project_id=f.project_id
 WHERE f.project_id=$1 AND f.id=$2 AND m.user_id=$3 AND f.version>0`, s.Project, r.PathValue("material"), s.User).Scan(&filename, &data)
	if err == sql.ErrNoRows {
		err = problem(404, "Material not found")
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (a *App) editMaterial(r *http.Request, s Scope) (any, error) {
	return a.knowledgeTx(r, s, true, func(tx *sql.Tx) (any, error) {
		var p struct {
			materialFields
			Version int
		}
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		if p.Version < 1 || !p.valid() {
			return nil, problem(400, "Invalid material")
		}
		id := r.PathValue("material")
		err := tx.QueryRow(`UPDATE materials SET name=$4,category=$5,description=$6,version=version+1,updated_at=clock_timestamp()
   WHERE project_id=$1 AND id=$2 AND version=$3 RETURNING id`, s.Project, id, p.Version, p.Name, p.Category, p.Description).Scan(&id)
		if err != nil {
			return nil, err
		}
		return nil, record(tx, s, "material.update", id)
	})
}

func (a *App) syncMaterial(r *http.Request, s Scope) (any, error) {
	return a.knowledgeTx(r, s, true, func(tx *sql.Tx) (any, error) {
		var p struct {
			Version       int
			Library, Text string
		}
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		if p.Version < 1 {
			return nil, problem(400, "Invalid material version")
		}
		return publishMaterial(tx, s, r.PathValue("material"), p.Version, p.Library, p.Text)
	})
}

func publishMaterial(tx *sql.Tx, s Scope, id string, version int, library, text string) (any, error) {
	enabled := true
	k := knowledgeInput{Body: text, Kind: "document", Library: library, Enabled: &enabled}
	var entry string
	err := tx.QueryRow(`SELECT name,COALESCE(knowledge_id,''),knowledge_version FROM materials
   WHERE project_id=$1 AND id=$2 AND version=$3 FOR UPDATE`, s.Project, id, version).Scan(&k.Title, &entry, &k.Version)
	if err != nil {
		return nil, err
	}
	if !k.normalize() || k.Body == "" || materialSecret(k.Body) {
		return nil, problem(400, "Invalid material text")
	}
	entry, err = saveKnowledge(tx, s, entry, k)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(`UPDATE materials SET knowledge_id=$3,knowledge_version=knowledge_version+1,version=version+1,updated_at=clock_timestamp()
   WHERE project_id=$1 AND id=$2`, s.Project, id, entry)
	if err != nil {
		return nil, err
	}
	return result{"id": entry}, record(tx, s, "material.sync", id)
}

func deleteMaterial(tx *sql.Tx, s Scope, id string, version int, deleteKnowledge bool) (any, error) {
	var entry string
	var revision int
	err := tx.QueryRow(`DELETE FROM materials WHERE project_id=$1 AND id=$2 AND version=$3 AND (version>0 OR creator=$4)
   RETURNING COALESCE(knowledge_id,''),knowledge_version`, s.Project, id, version, s.User).Scan(&entry, &revision)
	if err != nil {
		return nil, err
	}
	if version == 0 {
		return nil, nil
	}
	if deleteKnowledge && entry != "" {
		err = tx.QueryRow(`DELETE FROM knowledge_entries WHERE project_id=$1 AND id=$2 AND version=$3 RETURNING id`, s.Project, entry, revision).Scan(&entry)
		if err != nil {
			return nil, err
		}
		if err = record(tx, s, "knowledge.delete", entry); err != nil {
			return nil, err
		}
	}
	return nil, record(tx, s, "material.delete", id)
}

// Batch deletes retain published documents. Lock material rows in a stable order
// so overlapping selections cannot take each other's locks in reverse order.
func (a *App) materialBatch(r *http.Request, s Scope) (any, error) {
	return a.knowledgeTx(r, s, true, func(tx *sql.Tx) (any, error) {
		var p struct {
			Action, Library string
			Items           []struct {
				ID, Text string
				Version  int
			}
		}
		if decode(r, &p) != nil || len(p.Items) < 1 || len(p.Items) > 20 || (p.Action != "delete" && p.Action != "sync") {
			return nil, problem(400, "Invalid material batch")
		}
		sort.Slice(p.Items, func(i, j int) bool { return p.Items[i].ID < p.Items[j].ID })
		for i, row := range p.Items {
			if row.Version < 1 || row.ID == "" || !chatText(row.ID, 64) || i > 0 && p.Items[i-1].ID == row.ID {
				return nil, problem(400, "Invalid material selection")
			}
		}
		for _, row := range p.Items {
			var err error
			if p.Action == "delete" {
				_, err = deleteMaterial(tx, s, row.ID, row.Version, false)
			} else {
				_, err = publishMaterial(tx, s, row.ID, row.Version, p.Library, row.Text)
			}
			if err != nil {
				return nil, err
			}
		}
		return result{"count": len(p.Items)}, nil
	})
}

func (a *App) unlinkMaterial(r *http.Request, s Scope) (any, error) {
	return a.knowledgeTx(r, s, true, func(tx *sql.Tx) (any, error) {
		var p struct{ Version int }
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		id := r.PathValue("material")
		err := tx.QueryRow(`UPDATE materials SET knowledge_id=NULL,knowledge_version=0,version=version+1,updated_at=clock_timestamp()
   WHERE project_id=$1 AND id=$2 AND version=$3 AND knowledge_id IS NOT NULL RETURNING id`, s.Project, id, p.Version).Scan(&id)
		if err != nil {
			return nil, err
		}
		return nil, record(tx, s, "material.unlink", id)
	})
}

func (a *App) removeMaterial(r *http.Request, s Scope) (any, error) {
	return a.knowledgeTx(r, s, true, func(tx *sql.Tx) (any, error) {
		var p struct {
			Version         *int
			DeleteKnowledge bool `json:"delete_knowledge"`
		}
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		if p.Version == nil {
			return nil, problem(400, "Missing version")
		}
		return deleteMaterial(tx, s, r.PathValue("material"), *p.Version, p.DeleteKnowledge)
	})
}
