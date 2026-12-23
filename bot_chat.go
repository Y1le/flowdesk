package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"unicode"
)

func botHumanRequest(text string) bool {
	if strings.Contains(text, "人工") || strings.Contains(text, "真人") {
		return true
	}
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if word == "human" || word == "agent" || word == "representative" {
			return true
		}
	}
	return false
}

// Called after routing and rule replies, under the same lock as the inbound
// message. A manual request can only advance a turn created after consent.
func (c *chatThread) queueBot(in chatMessage) error {
	var state string
	e := c.tx.QueryRow(`INSERT INTO bot_jobs(project_id,conversation_id,session_id,incoming_id,
 settings_version,bot_revision,mode,staff_id,staff_version,provider,model,rate,status)
 SELECT c.project_id,c.id,$3,$4,b.version,c.bot_revision,b.mode,b.staff_id,b.staff_version,a.provider,a.model,b.rate,
 CASE WHEN $6 THEN 'handoff' WHEN b.mode='manual' THEN 'manual' ELSE 'pending' END
 FROM bot_settings b JOIN chat_conversations c ON c.project_id=b.project_id AND c.id=$2
 JOIN ai_settings a ON a.project_id=b.project_id AND a.version=b.ai_version
 WHERE b.project_id=$1 AND b.mode<>'off' AND NOT c.bot_paused AND NOT c.archived
 AND (b.mode<>'auto' OR (c.assignee_id IS NULL AND c.status IN ('unassigned','bot')))
 AND NOT EXISTS(SELECT FROM chat_messages m WHERE m.project_id=$1 AND m.conversation_id=$2 AND m.seq>$5 AND m.kind='outgoing')
 ON CONFLICT(project_id,incoming_id) DO NOTHING RETURNING status`, c.scope.Project, c.id, c.session, in.ID, in.Seq, botHumanRequest(in.Body)).Scan(&state)
	if e != nil && e != sql.ErrNoRows {
		return e
	}
	if (e == sql.ErrNoRows || state == "handoff") && c.status == "bot" {
		return c.releaseBot()
	}
	return nil
}

func (c *chatThread) releaseBot() error {
	c.status = "unassigned"
	if _, e := c.routeWebsite(); e != nil {
		return e
	}
	return c.save("bot")
}

func (a *App) botThread(r *http.Request, s Scope) (any, error) {
	var cmd struct {
		Action   string `json:"action"`
		Version  int64  `json:"version"`
		Incoming string `json:"incoming_id"`
	}
	write := r.Method == "POST"
	if write && (decode(r, &cmd) != nil || (cmd.Action != "pause" && cmd.Action != "resume" && cmd.Action != "generate")) {
		return nil, problem(400, "Invalid bot action")
	}
	return a.staffCommand(r, s, "", func(c *chatThread) (any, string, error) {
		if c.assignee != "" && c.assignee != s.User {
			return nil, "", problem(409, "Assigned to another agent")
		}
		var mode string
		var paused bool
		var price int64
		var status, incoming string
		var replies json.RawMessage
		e := c.tx.QueryRow(`SELECT b.mode,c.bot_paused,b.price,coalesce(j.status,''),coalesce(j.incoming_id,''),coalesce(j.replies,'[]')
 FROM chat_conversations c JOIN bot_settings b ON b.project_id=c.project_id AND b.mode<>'off'
 LEFT JOIN LATERAL (
 SELECT x.id FROM chat_messages x WHERE x.project_id=c.project_id AND x.conversation_id=c.id
 AND x.session_id=$3 AND x.kind IN ('incoming','outgoing') ORDER BY x.seq DESC LIMIT 1) m ON true
 LEFT JOIN bot_jobs j ON j.project_id=c.project_id AND j.incoming_id=m.id AND j.settings_version=b.version
 AND j.bot_revision=c.bot_revision AND NOT c.bot_paused AND NOT c.archived
 AND NOT EXISTS(SELECT FROM jsonb_to_recordset(j.sources) src(id text,version integer)
 WHERE NOT EXISTS(SELECT FROM knowledge_entries k WHERE k.project_id=c.project_id AND k.id=src.id AND k.version=src.version AND k.enabled))
 WHERE c.project_id=$1 AND c.id=$2 AND c.status<>'closed'`, s.Project, c.id, c.session).Scan(&mode, &paused, &price, &status, &incoming, &replies)
		if e == sql.ErrNoRows {
			if write {
				return nil, "", problem(409, "Bot unavailable")
			}
			return result{"mode": "off"}, "", nil
		}
		if e != nil {
			return nil, "", e
		}
		if !write {
			return result{"mode": mode, "paused": paused, "price": price, "status": status, "incoming_id": incoming, "replies": replies}, "", nil
		}
		if c.version != cmd.Version {
			return nil, "", problem(409, "Conversation changed")
		}
		if cmd.Action == "generate" {
			if mode != "manual" || status != "manual" || incoming != cmd.Incoming {
				return nil, "", problem(409, "Conversation changed")
			}
			_, e = c.tx.Exec("UPDATE bot_jobs SET status='pending',updated_at=clock_timestamp() WHERE project_id=$1 AND incoming_id=$2 AND status='manual'", s.Project, incoming)
		} else {
			pause := cmd.Action == "pause"
			if pause == paused {
				return nil, "", problem(409, "Conversation changed")
			}
			_, e = c.tx.Exec(`UPDATE chat_conversations SET bot_paused=$3,bot_revision=bot_revision+1,
 status=CASE WHEN status='bot' THEN 'unassigned' ELSE status END,version=version+1,updated_at=clock_timestamp()
 WHERE project_id=$1 AND id=$2`, s.Project, c.id, pause)
		}
		return result{"ok": true}, "bot." + cmd.Action, e
	})
}
