package main

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const materialChunkSize = 512 << 10
const maxMaterialSize = 20 << 20
const materialQuota = 256 << 20

var materialKinds = map[string]string{
	"jpg": "image", "jpeg": "image", "png": "image", "gif": "image",
	"mp4": "video", "pdf": "file", "txt": "file", "md": "file",
}

var materialCredential = regexp.MustCompile(`(?i)-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----|\b(?:authorization\s*:\s*bearer|api[_-]?key\s*[:=]|access[_-]?token\s*[:=]|password\s*[:=]|sk-[a-z0-9_-]{20,})`)

func materialSecret(text string) bool { return materialCredential.MatchString(text) }

func materialFilename(name string) bool {
	if name == "" || len(name) > 200 || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\:*?\"<>|") || strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return false
	}
	base := strings.ToLower(strings.Split(name, ".")[0])
	switch base {
	case "con", "prn", "aux", "nul", "com1", "lpt1":
		return false
	}
	return true
}

func validMaterial(data []byte, format string) bool {
	mime := http.DetectContentType(data)
	switch format {
	case "png", "jpeg", "jpg", "gif":
		if format == "jpg" {
			format = "jpeg"
		}
		if mime != "image/"+format {
			return false
		}
		cfg, detected, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || detected != format || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 16000 || cfg.Height > 16000 || cfg.Width*cfg.Height > 16000000 {
			return false
		}
		_, _, err = image.Decode(bytes.NewReader(data))
		return err == nil
	case "txt", "md":
		return strings.HasPrefix(mime, "text/plain") && utf8.Valid(data) && bytes.IndexByte(data, 0) < 0 && !materialCredential.Match(data)
	case "pdf":
		return mime == "application/pdf" && bytes.HasPrefix(data, []byte("%PDF-")) && bytes.HasSuffix(bytes.TrimSpace(data), []byte("%%EOF")) && bytes.Contains(data, []byte("startxref"))
	case "mp4":
		if mime != "video/mp4" {
			return false
		}
		video, media := false, false
		for len(data) > 0 {
			if len(data) < 8 {
				return false
			}
			length := int(binary.BigEndian.Uint32(data))
			if length == 0 {
				length = len(data)
			}
			if length < 8 || length > len(data) {
				return false
			}
			switch string(data[4:8]) {
			case "moov":
				video = bytes.Contains(data[8:length], []byte("vide"))
			case "mdat":
				media = length > 8
			}
			data = data[length:]
		}
		return video && media
	}
	return false
}

func (a *App) createMaterial(r *http.Request, s Scope) (any, error) {
	return a.knowledgeTx(r, s, true, func(tx *sql.Tx) (any, error) {
		var p struct {
			materialFields
			Filename string
			Size     int
		}
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		p.Filename = strings.TrimSpace(p.Filename)
		format := strings.ToLower(strings.TrimPrefix(path.Ext(p.Filename), "."))
		kind := materialKinds[format]
		if !p.valid() || !materialFilename(p.Filename) || kind == "" || p.Size < 1 || p.Size > maxMaterialSize || materialSecret(p.Filename) {
			return nil, problem(400, "Invalid file or metadata")
		}
		var project string
		if err := tx.QueryRow("SELECT id FROM projects WHERE id=$1 FOR UPDATE", s.Project).Scan(&project); err != nil {
			return nil, err
		}
		if _, err := tx.Exec("DELETE FROM materials WHERE project_id=$1 AND version=0 AND updated_at < now()-interval '24 hours'", s.Project); err != nil {
			return nil, err
		}
		var used, count int
		if err := tx.QueryRow("SELECT COALESCE(sum(size),0),count(*) FROM materials WHERE project_id=$1", s.Project).Scan(&used, &count); err != nil {
			return nil, err
		}
		if used+p.Size > materialQuota || count >= 2048 {
			return nil, problem(409, "Material storage full")
		}
		id := newID()
		_, err := tx.Exec(`INSERT INTO materials(project_id,id,creator,name,filename,kind,format,size,category,description)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, s.Project, id, s.User, p.Name, p.Filename, kind, format, p.Size, p.Category, p.Description)
		return result{"id": id, "chunk_size": materialChunkSize}, err
	})
}

func (a *App) materialChunk(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var p struct {
		Offset int
		Data   []byte
	}
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	n := len(p.Data)
	if n < 1 || n > materialChunkSize || p.Offset < 0 || p.Offset > maxMaterialSize || p.Offset%materialChunkSize != 0 {
		return nil, problem(409, "Invalid upload offset")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var size, offset int
	var format string
	id := r.PathValue("material")
	err = tx.QueryRowContext(ctx, `SELECT f.size,octet_length(f.payload),f.format FROM materials f JOIN members m ON f.project_id=m.project_id
  WHERE f.project_id=$1 AND f.id=$2 AND f.creator=$3 AND m.user_id=$3 AND m.role='owner' FOR UPDATE OF f FOR SHARE OF m`,
		s.Project, id, s.User).Scan(&size, &offset, &format)
	if err == sql.ErrNoRows {
		return nil, problem(404, "Material not found")
	}
	if err != nil {
		return nil, err
	}
	if p.Offset > offset || p.Offset+n > size || n != materialChunkSize && p.Offset+n != size {
		return nil, problem(409, "Invalid upload offset")
	}
	if p.Offset < offset {
		var same bool
		err = tx.QueryRowContext(ctx, "SELECT substring(payload FROM $3 FOR $4)=$5 FROM materials WHERE project_id=$1 AND id=$2", s.Project, id, p.Offset+1, n, p.Data).Scan(&same)
		if err != nil {
			return nil, err
		}
		if !same {
			return nil, problem(409, "Chunk differs")
		}
		return result{"offset": offset, "ready": offset == size}, nil
	}
	ready := offset+n == size
	_, err = tx.ExecContext(ctx, `UPDATE materials SET payload=payload || $3::bytea,updated_at=clock_timestamp(),
  version=CASE WHEN $4 THEN 1 ELSE 0 END WHERE project_id=$1 AND id=$2`, s.Project, id, p.Data, ready)
	if err != nil {
		return nil, err
	}
	if ready {
		var content []byte
		if err = tx.QueryRowContext(ctx, "SELECT payload FROM materials WHERE project_id=$1 AND id=$2", s.Project, id).Scan(&content); err != nil {
			return nil, err
		}
		if !validMaterial(content, format) {
			return nil, problem(415, "File content not allowed")
		}
		if err = record(tx, s, "material.upload", id); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if ready {
		a.changed(s.Project)
	}
	return result{"offset": offset + n, "ready": ready}, nil
}
