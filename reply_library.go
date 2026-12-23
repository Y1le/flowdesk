package main

import (
	"database/sql"
	"encoding/csv"
	"io"
	"net/http"
	"slices"
	"strings"
)

type replyLibrary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (a *App) listReplyLibraries(r *http.Request, s Scope) (any, error) {
	rows, err := a.db.QueryContext(r.Context(), `SELECT l.id,l.name FROM reply_libraries l
		JOIN members m ON l.project_id=m.project_id
		WHERE l.project_id=$1 AND m.user_id=$2 ORDER BY l.id='default' DESC,lower(l.name)`, s.Project, s.User)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []replyLibrary{}
	for rows.Next() {
		var library replyLibrary
		if err := rows.Scan(&library.ID, &library.Name); err != nil {
			return nil, err
		}
		out = append(out, library)
	}
	return out, rows.Err()
}

func createReplyLibrary(tx *sql.Tx, r *http.Request, s Scope) (any, error) {
	var p struct {
		Name string `json:"name"`
	}
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(p.Name)
	if !validTitle(name) || strings.ContainsAny(name, "\n\r\x00") {
		return nil, problem(400, "Invalid library name")
	}
	library := replyLibrary{ID: newID(), Name: name}
	if _, err := tx.Exec("INSERT INTO reply_libraries(project_id,id,name) VALUES($1,$2,$3)", s.Project, library.ID, name); err != nil {
		return nil, err
	}
	return library, recordRequest(tx, r, s, "reply.library.create", library.ID)
}

func (a *App) replyLibraryOwner(fn func(*sql.Tx, *http.Request, Scope, replyLibrary) (any, error)) func(*http.Request, Scope) (any, error) {
	return a.replyOwner(func(tx *sql.Tx, r *http.Request, s Scope) (any, error) {
		library := replyLibrary{ID: r.PathValue("library")}
		// A second sync must read the links committed by the first one.
		err := tx.QueryRow(`SELECT name FROM reply_libraries WHERE project_id=$1 AND id=$2 FOR NO KEY UPDATE`, s.Project, library.ID).Scan(&library.Name)
		if err == sql.ErrNoRows {
			return nil, problem(404, "Reply library not found")
		}
		if err != nil {
			return nil, err
		}
		return fn(tx, r, s, library)
	})
}

// Escape leading apostrophes too, so a UTF-8 CSV round trip preserves literal prefixes.
func replyCSVCell(value string) string {
	if strings.HasPrefix(value, "'") {
		return "'" + value
	}
	return auditCell(value)
}

func importReplies(tx *sql.Tx, r *http.Request, s Scope, library replyLibrary) (any, error) {
	var file struct {
		CSV string `json:"csv"`
	}
	if err := decode(r, &file); err != nil {
		return nil, err
	}
	bad := problem(400, "Invalid reply CSV")
	if len(file.CSV) > 256*1024 || strings.ContainsAny(file.CSV, "\x00\uFFFD") {
		return nil, bad
	}
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(file.CSV, "\ufeff")))
	reader.FieldsPerRecord = 3
	header, err := reader.Read()
	if err != nil || !slices.Equal(header, []string{"话术标题", "话术内容", "分类"}) && !slices.Equal(header, []string{"title", "body", "category"}) {
		return nil, bad
	}
	count := 0
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil || count >= 500 {
			return nil, bad
		}
		for i, cell := range row {
			if value, quoted := strings.CutPrefix(cell, "'"); quoted && replyCSVCell(value) == cell {
				row[i] = value
			}
		}
		p := replyContent{LibraryID: library.ID, Title: row[0], Body: row[1], Category: row[2]}
		if !p.valid() {
			return nil, bad
		}
		if _, err := insertReply(tx, s, p); err != nil {
			return nil, err
		}
		count++
	}
	if count == 0 {
		return nil, bad
	}
	return result{"count": count}, recordRequest(tx, r, s, "reply.import", library.ID)
}

func exportReplies(tx *sql.Tx, r *http.Request, s Scope, library replyLibrary) (any, error) {
	rows, err := tx.Query(`SELECT title,body,category FROM canned_replies
		WHERE project_id=$1 AND library_id=$2 ORDER BY lower(title)`, s.Project, library.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var file strings.Builder
	file.WriteString("\ufeff")
	writer := csv.NewWriter(&file)
	if err := writer.Write([]string{"话术标题", "话术内容", "分类"}); err != nil {
		return nil, err
	}
	for rows.Next() {
		var title, body, category string
		if err := rows.Scan(&title, &body, &category); err != nil {
			return nil, err
		}
		if err := writer.Write([]string{replyCSVCell(title), replyCSVCell(body), replyCSVCell(category)}); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return result{"csv": file.String()}, recordRequest(tx, r, s, "reply.export", library.ID)
}
