package main

import (
	"database/sql"
	"net/http"
)

type replySyncItem struct {
	replyID, entryID string
	title, body      string
	version          int
	enabled          bool
}

func syncReplies(tx *sql.Tx, r *http.Request, s Scope, library replyLibrary) (any, error) {
	var p struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	// Compare against the last synced revision, allowing independent enable/disable changes.
	rows, err := tx.Query(`SELECT c.id,c.title,c.body,COALESCE(e.id,''),COALESCE(e.version,0),COALESCE(e.enabled,$3),
			(e.library,e.kind,e.title,e.body) IS DISTINCT FROM (v.library,v.kind,v.title,v.body)
		FROM canned_replies c
		LEFT JOIN reply_knowledge_links l ON l.project_id=c.project_id AND l.reply_id=c.id
		LEFT JOIN knowledge_entries e ON e.project_id=l.project_id AND e.id=l.entry_id
		LEFT JOIN knowledge_versions v ON v.project_id=l.project_id AND v.id=l.entry_id AND v.version=l.entry_version
		WHERE c.project_id=$1 AND c.library_id=$2
			AND (e.library,e.kind,e.title,e.body) IS DISTINCT FROM ($4::text,'faq'::text,c.title,c.body)
		ORDER BY c.id FOR SHARE OF c`, s.Project, library.ID, p.Enabled, library.Name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	conflict := problem(409, "Knowledge entry edited since last sync")
	var pending []replySyncItem
	for rows.Next() {
		var item replySyncItem
		var edited bool
		if err := rows.Scan(&item.replyID, &item.title, &item.body, &item.entryID, &item.version, &item.enabled, &edited); err != nil {
			return nil, err
		}
		if edited {
			return nil, conflict
		}
		pending = append(pending, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, item := range pending {
		k := knowledgeInput{Title: item.title, Body: item.body, Library: library.Name, Kind: "faq", Version: item.version, Enabled: &item.enabled}
		id, err := saveKnowledge(tx, s, item.entryID, k)
		if err == sql.ErrNoRows {
			return nil, conflict
		}
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(`INSERT INTO reply_knowledge_links(project_id,reply_id,entry_id,entry_version)
			VALUES ($1,$2,$3,$4)
			ON CONFLICT (project_id,reply_id) DO UPDATE SET entry_version=excluded.entry_version`, s.Project, item.replyID, id, item.version+1)
		if err != nil {
			return nil, err
		}
	}
	return result{"count": len(pending)}, recordRequest(tx, r, s, "reply.sync", library.ID)
}
