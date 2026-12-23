package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func (a *App) submitKnowledge(r *http.Request, s Scope) (any, error) {
	var k struct {
		knowledgeInput
		StaffID string `json:"staff_id"`
	}
	if err := decode(r, &k); err != nil {
		return nil, err
	}
	if !k.normalize() || k.Kind != "" || k.Enabled != nil || k.Version != 0 || len(k.StaffID) > 64 || strings.ContainsRune(k.StaffID, 0) {
		return nil, problem(400, "Invalid question")
	}
	return a.knowledgeTx(r, s, false, func(tx *sql.Tx) (any, error) {
		var name string
		if k.StaffID != "" {
			if s.Role != "owner" {
				return nil, problem(403, "Owner access required")
			}
			err := tx.QueryRow(`SELECT name FROM ai_staff WHERE project_id=$1 AND id=$2 AND enabled AND $3=ANY(libraries) FOR SHARE`, s.Project, k.StaffID, k.Library).Scan(&name)
			if err == sql.ErrNoRows {
				return nil, problem(400, "Unavailable staff or library")
			}
			if err != nil {
				return nil, err
			}
		}
		id := newID()
		_, err := tx.Exec(`INSERT INTO knowledge_questions(project_id,id,library,title,body,author,staff_id,staff_name)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, s.Project, id, k.Library, k.Title, k.Body, s.User, k.StaffID, name)
		if err != nil {
			return nil, err
		}
		return result{"id": id}, record(tx, s, "question.submit", id)
	})
}

const questionGroups = `WITH visible AS (
 SELECT k.*,u.name AS author_name,
 first_value(k.id) OVER (PARTITION BY k.library,k.staff_id,lower(k.title),k.review_id ORDER BY k.discovered_at,k.id) AS gid
 FROM knowledge_questions k JOIN users u ON u.id=k.author
 WHERE k.project_id=$1 AND (k.author=$2 OR $3::boolean)
 AND ($4='all' OR k.status=$4) AND ($5='' OR k.staff_id=$5) AND ($6='' OR k.library=$6)
), latest AS (
 SELECT DISTINCT ON (gid,author) gid,author,body FROM visible WHERE body<>''
 ORDER BY gid,author,discovered_at DESC NULLS LAST,id DESC
), votes AS (
 SELECT v.gid,v.body,count(DISTINCT l.author) AS votes
 FROM visible v LEFT JOIN latest l ON l.gid=v.gid AND l.author=v.author AND l.body=v.body
 WHERE v.body<>'' GROUP BY v.gid,v.body
), candidates AS (
 SELECT gid,jsonb_agg(jsonb_build_object('body',body,'votes',votes) ORDER BY votes DESC,body) AS answers,
 (array_agg(body ORDER BY votes DESC,body))[1] AS body,
 max(votes)>=2 AND max(votes)*2>sum(votes) AS consensus,
 count(*)>1 AS conflict
 FROM votes GROUP BY gid
), handoffs AS (
 SELECT j.staff_id,lower(btrim(m.body)) AS title
 FROM bot_jobs j JOIN chat_messages m ON m.project_id=j.project_id AND m.id=j.incoming_id
 WHERE $3 AND j.project_id=$1 AND j.status='handoff'
 UNION ALL
 SELECT b.staff_id,lower(btrim(m.body)) FROM channel_bot_jobs j
 JOIN channel_bot_settings b ON b.project_id=j.project_id AND b.account_id=j.account_id AND b.version=j.settings_version
 JOIN wa_messages m ON m.project_id=j.project_id AND m.id=j.incoming_id AND m.account_id=j.account_id
 WHERE $3 AND j.project_id=$1 AND j.status='handoff'
), grouped AS (
 SELECT k.id,k.version,k.library,k.title,k.staff_id,k.staff_name,k.status,k.response,k.entry_id,
 k.discovered_at,k.author_name AS author,n.occurrences,n.updated_at,
 coalesce(c.answers,'[]') AS candidates,coalesce(c.body,'') AS body,
 coalesce(c.consensus,false) AS consensus, coalesce(c.conflict,true) OR coalesce(h.transfers,0)>0 AS attention,
 CASE WHEN k.staff_id<>'' THEN coalesce(h.transfers,0) END AS transfers
 FROM visible k JOIN (SELECT gid,count(*) AS occurrences,max(updated_at) AS updated_at FROM visible GROUP BY gid) n ON n.gid=k.id
 LEFT JOIN candidates c ON c.gid=k.id
 LEFT JOIN (SELECT staff_id,title,count(*) AS transfers FROM handoffs GROUP BY staff_id,title) h
 ON h.staff_id=k.staff_id AND h.title=lower(k.title)
 WHERE k.gid=k.id
)`

func (a *App) listKnowledgeQuestions(r *http.Request, s Scope) (any, error) {
	q := r.URL.Query()
	status, staff, library := q.Get("status"), q.Get("staff_id"), strings.TrimSpace(q.Get("library"))
	query, flag := strings.TrimSpace(q.Get("q")), q.Get("flag")
	page, size := 1, 20
	if status == "" {
		status = "pending"
	}
	if q.Has("page") {
		page, _ = strconv.Atoi(q.Get("page"))
	}
	if q.Has("size") {
		size, _ = strconv.Atoi(q.Get("size"))
	}
	if !slices.Contains([]string{"pending", "approved", "rejected", "all"}, status) ||
		!slices.Contains([]string{"", "attention", "consensus", "handoff"}, flag) ||
		page < 1 || page > 1000000 || !slices.Contains([]int{20, 50, 100}, size) || len(staff) > 64 ||
		utf8.RuneCountInString(query) > 240 || utf8.RuneCountInString(library) > 64 || strings.ContainsRune(query+library+staff, 0) {
		return nil, problem(400, "Invalid question filters")
	}
	return a.knowledgeTx(r, s, false, func(tx *sql.Tx) (any, error) {
		var data json.RawMessage
		err := tx.QueryRowContext(r.Context(), questionGroups+`,matched AS (
    SELECT * FROM grouped g WHERE NOT EXISTS (
      SELECT FROM unnest($7::text[]) t WHERE strpos(lower(title),lower(t))=0 AND strpos(lower(response),lower(t))=0
       AND NOT EXISTS (SELECT FROM jsonb_array_elements(candidates) a WHERE strpos(lower(a->>'body'),lower(t))>0))
    AND CASE $8 WHEN 'attention' THEN attention WHEN 'consensus' THEN consensus WHEN 'handoff' THEN transfers>0 ELSE true END
  ), page AS (
    SELECT * FROM matched ORDER BY discovered_at DESC NULLS LAST,id LIMIT $9 OFFSET $10
  ), staff AS (
    SELECT id,name,enabled,libraries FROM ai_staff WHERE project_id=$1 AND $3
    UNION ALL
    SELECT DISTINCT ON (staff_id) staff_id,staff_name,false,'{}'::text[] FROM knowledge_questions k
    WHERE project_id=$1 AND $3 AND staff_id<>'' AND NOT EXISTS (SELECT 1 FROM ai_staff e WHERE e.project_id=$1 AND e.id=k.staff_id)
  )
  SELECT json_build_object('items',coalesce((SELECT json_agg(page) FROM page),'[]'),'total',(SELECT count(*) FROM matched),
   'staff',coalesce((SELECT json_agg(staff ORDER BY name,id) FROM staff),'[]'))`,
			s.Project, s.User, s.Role == "owner", status, staff, library, strings.Fields(query), flag, size, (page-1)*size).Scan(&data)
		return data, err
	})
}

func (a *App) questionExport(r *http.Request, s Scope, w http.ResponseWriter) (any, error) {
	return a.knowledgeTx(r, s, true, func(tx *sql.Tx) (any, error) {
		rows, err := tx.QueryContext(r.Context(), questionGroups+`
    SELECT title, library, staff_name,coalesce((SELECT string_agg(a->>'body',E'\n' ORDER BY pos)
     FROM jsonb_array_elements(candidates) WITH ORDINALITY AS entries(a,pos)),''),occurrences,
     attention,consensus,coalesce(transfers::text,''),discovered_at
    FROM grouped ORDER BY discovered_at DESC NULLS LAST,id`, s.Project, s.User, true, "pending", "", "")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		lang := 0
		if r.URL.Query().Get("lang") == "en" {
			lang = 1
		}
		writer, err := logCSV(w, "pending-questions.csv", [][]string{
			{"客户问题", "知识库", "AI 员工", "候选答案", "提交次数", "需要留意", "共识学习", "转人工次数", "发现时间 (UTC)"},
			{"Customer question", "Library", "AI staff", "Candidate answers", "Submissions", "Needs attention", "Consensus", "Handoffs", "Discovered (UTC)"},
		}[lang])
		if err != nil {
			return nil, err
		}
		yesNo := func(b bool) string {
			if b {
				return []string{"是", "Yes"}[lang]
			}
			return []string{"否", "No"}[lang]
		}
		for rows.Next() {
			var title, library, staff, answers, transfers string
			var occurrences int
			var attention, consensus bool
			var at time.Time
			if err := rows.Scan(&title, &library, &staff, &answers, &occurrences, &attention, &consensus, &transfers, &at); err != nil {
				return nil, err
			}
			if err := writer.Write([]string{auditCell(title), auditCell(library), auditCell(staff), auditCell(answers), strconv.Itoa(occurrences), yesNo(attention), yesNo(consensus), transfers, at.UTC().Format(time.RFC3339Nano)}); err != nil {
				return nil, err
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		writer.Flush()
		return nil, writer.Error()
	})
}

type questionReview struct {
	ID                   string
	Version, Occurrences int
	Decision, Body       string
}

func (a *App) reviewKnowledge(r *http.Request, s Scope) (any, error) {
	var p questionReview
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	p.ID = r.PathValue("question")
	if p.Occurrences == 0 {
		p.Occurrences = 1
	}
	return a.knowledgeTx(r, s, true, func(tx *sql.Tx) (any, error) {
		entry, err := reviewQuestionGroup(tx, s, p)
		return result{"entry_id": entry}, err
	})
}

func (a *App) reviewKnowledgeBatch(r *http.Request, s Scope) (any, error) {
	var p struct{ Items []questionReview }
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if len(p.Items) < 1 || len(p.Items) > 100 {
		return nil, problem(400, "Invalid review batch")
	}
	slices.SortFunc(p.Items, func(x, y questionReview) int { return strings.Compare(x.ID, y.ID) })
	return a.knowledgeTx(r, s, true, func(tx *sql.Tx) (any, error) {
		for i, item := range p.Items {
			if i > 0 && p.Items[i-1].ID == item.ID {
				return nil, problem(400, "Duplicate question")
			}
			if _, err := reviewQuestionGroup(tx, s, item); err != nil {
				return nil, err
			}
		}
		return result{"reviewed": len(p.Items)}, nil
	})
}

func reviewQuestionGroup(tx *sql.Tx, s Scope, p questionReview) (string, error) {
	p.Body = strings.TrimSpace(p.Body)
	if p.ID == "" || len(p.ID) > 64 || p.Version < 1 || p.Occurrences < 1 || p.Decision != "approve" && p.Decision != "reject" ||
		p.Body == "" || utf8.RuneCountInString(p.Body) > 16000 || strings.ContainsRune(p.Body+p.ID, 0) {
		return "", problem(400, "Invalid review")
	}
	enabled := true
	k := knowledgeInput{Kind: "faq", Enabled: &enabled, Body: p.Body}
	var staff string
	err := tx.QueryRow(`SELECT title,library,staff_id FROM knowledge_questions WHERE project_id=$1 AND id=$2 AND version=$3 AND status='pending'`, s.Project, p.ID, p.Version).Scan(&k.Title, &k.Library, &staff)
	if err != nil {
		return "", err
	}
	var count int
	var first string
	err = tx.QueryRow(`SELECT count(*),coalesce((array_agg(id ORDER BY discovered_at,id))[1],'') FROM (
 SELECT id,discovered_at FROM knowledge_questions WHERE project_id=$1 AND library=$2 AND staff_id=$3 AND lower(title)=lower($4)
 AND status='pending' ORDER BY id FOR UPDATE) locked`, s.Project, k.Library, staff, k.Title).Scan(&count, &first)
	if err != nil {
		return "", err
	}
	if count != p.Occurrences || p.ID != first {
		return "", sql.ErrNoRows
	}
	status, entry := "rejected", ""
	if p.Decision == "approve" {
		status = "approved"
		entry, err = saveKnowledge(tx, s, "", k)
		if err != nil {
			return "", err
		}
	}
	updated, err := tx.Exec(`UPDATE knowledge_questions SET status=$5,response=$6,reviewer=$7,entry_id=NULLIF($8,''),review_id=$9,version=version+1,updated_at=clock_timestamp()
 WHERE project_id=$1 AND library=$2 AND staff_id=$3 AND lower(title)=lower($4) AND status='pending'`,
		s.Project, k.Library, staff, k.Title, status, p.Body, s.User, entry, p.ID)
	if err != nil {
		return "", err
	}
	n, err := updated.RowsAffected()
	if err != nil {
		return "", err
	}
	if n != int64(count) {
		return "", sql.ErrNoRows
	}
	return entry, record(tx, s, "question."+p.Decision, p.ID)
}
