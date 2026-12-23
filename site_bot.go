package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
)

// The visitor and rule replies are already visible in this transaction.
// The client-facing incoming message has its sequence stripped.
func (c *siteThread) queueSiteBot(in chatMessage) error {
	var state string
	err := c.tx.QueryRow(`INSERT INTO site_bot_jobs(project_id,plugin_id,conversation_id,incoming_id,
 settings_version,bot_revision,mode,staff_id,staff_version,provider,model,rate,status)
 SELECT b.project_id,b.plugin_id,t.id,$4,b.version,t.bot_revision,b.mode,b.staff_id,b.staff_version,a.provider,a.model,b.rate,
 CASE WHEN $5 THEN 'handoff' WHEN b.mode='manual' THEN 'manual' ELSE 'pending' END
 FROM site_bot_settings b JOIN site_plugin_threads t ON t.project_id=b.project_id AND t.plugin_id=b.plugin_id AND t.id=$3
 JOIN ai_settings a ON a.project_id=b.project_id AND a.version=b.ai_version
 WHERE b.project_id=$1 AND b.plugin_id=$2 AND b.mode<>'off' AND NOT t.bot_paused AND t.status<>'closed'
 AND (b.mode<>'auto' OR t.assignee_id IS NULL)
 AND $4=(SELECT id FROM site_plugin_messages WHERE project_id=$1 AND plugin_id=$2 AND conversation_id=$3
 AND kind IN ('incoming','outgoing') ORDER BY seq DESC LIMIT 1)
 ON CONFLICT DO NOTHING RETURNING status`, c.scope.Project, c.plugin, c.id, in.ID, botHumanRequest(in.Body)).Scan(&state)
	if err == sql.ErrNoRows {
		return nil
	}
	if err == nil && state == "handoff" {
		j := botJob{project: c.scope.Project, plugin: c.plugin, conversation: c.id}
		return j.pauseSiteBot(c.tx)
	}
	return err
}

func (j botJob) pauseSiteBot(tx *sql.Tx) error {
	_, err := tx.Exec(`UPDATE site_plugin_threads SET bot_paused=true,bot_revision=bot_revision+1,version=version+1
 WHERE project_id=$1 AND plugin_id=$2 AND id=$3`, j.project, j.plugin, j.conversation)
	return err
}

func (j botJob) sendSiteBot(tx *sql.Tx, in botInput, reply string) (string, error) {
	thread := siteThread{tx: tx, scope: Scope{Project: j.project, User: in.owner}, plugin: j.plugin, id: j.conversation, status: "unassigned", author: "AI · " + in.name}
	m, err := thread.insert(chatPost{Kind: "outgoing", Body: reply, ClientID: "auto:bot:" + j.incoming}, "bot")
	if err != nil {
		return "", err
	}
	return m.ID, thread.save("bot")
}

func (svc *aiService) siteBotInput(tx *sql.Tx, j botJob) (botInput, error) {
	var in botInput
	// Take the changes outbox FK lock before the plugin and grant rows,
	// matching the visitor and configuration transactions.
	if _, err := tx.Exec("SELECT id FROM projects WHERE id=$1 FOR KEY SHARE", j.project); err != nil {
		return in, err
	}
	var cfg aiSettings
	var staff, language, instructions, handoff, quote, question, siteURL string
	err := tx.QueryRow(`SELECT b.owner_id,b.staff_id,b.candidates,b.cap-b.spent-b.frozen,b.quote,
 a.provider,a.mode,a.model,a.version,d.name,d.language,d.instructions,d.handoff,m.body,p.site_url
 FROM site_bot_jobs j JOIN site_bot_settings b ON b.project_id=j.project_id AND b.plugin_id=j.plugin_id
 AND b.version=j.settings_version AND b.mode=j.mode
 JOIN site_plugins p ON p.project_id=b.project_id AND p.id=b.plugin_id AND p.enabled AND p.deleted_at IS NULL
 JOIN members u ON u.project_id=b.project_id AND u.user_id=b.owner_id AND u.role='owner'
 JOIN ai_settings a ON a.project_id=b.project_id AND a.version=b.ai_version AND a.provider=j.provider AND a.model=j.model
 JOIN ai_staff d ON d.project_id=b.project_id AND d.id=b.staff_id AND d.enabled AND d.version=b.staff_version
 JOIN site_plugin_threads t ON t.project_id=j.project_id AND t.plugin_id=j.plugin_id AND t.id=j.conversation_id
 AND t.bot_revision=j.bot_revision AND NOT t.bot_paused AND t.status<>'closed' AND t.expires_at>now()
 AND (j.mode<>'auto' OR (t.status='unassigned' AND t.assignee_id IS NULL))
 JOIN site_plugin_messages m ON m.project_id=t.project_id AND m.plugin_id=t.plugin_id AND m.conversation_id=t.id
 AND m.id=j.incoming_id AND m.kind='incoming' AND m.created_at>=b.authorized_at
 WHERE j.project_id=$1 AND j.seq=$2 AND j.plugin_id=$3 AND j.status IN ('pending','running')
 FOR SHARE OF p,u,a,d,b FOR UPDATE OF t`, j.project, j.seq, j.plugin).Scan(&in.owner, &staff, &in.count, &in.remaining, &quote,
		&cfg.provider, &cfg.mode, &cfg.model, &cfg.version, &in.name, &language, &instructions, &handoff, &question, &siteURL)
	if err != nil {
		return in, err
	}
	price := svc.websitePrice(j.project, cfg, j.plugin, siteURL)
	if price.quote == "" || price.quote != quote {
		return in, sql.ErrNoRows
	}
	var latest string
	err = tx.QueryRow(`SELECT id FROM site_plugin_messages WHERE project_id=$1 AND plugin_id=$2 AND conversation_id=$3
 AND kind IN ('incoming','outgoing') ORDER BY seq DESC LIMIT 1`, j.project, j.plugin, j.conversation).Scan(&latest)
	if err != nil {
		return in, err
	}
	if latest != j.incoming {
		return in, sql.ErrNoRows
	}
	return in.withEvidence(tx, j.project, staff, question, language, instructions, handoff, cfg, price)
}

func (a *App) siteBotThread(r *http.Request, c *siteThread) (any, error) {
	if c.assignee != "" && c.assignee != c.scope.User {
		return nil, problem(409, "Assigned to another agent")
	}
	var mode, status, incoming string
	var price int64
	var paused bool
	var replies json.RawMessage
	err := c.tx.QueryRow(`SELECT b.mode,t.bot_paused,b.price,coalesce(j.status,''),coalesce(j.incoming_id,''),coalesce(j.replies,'[]')
 FROM site_plugin_threads t JOIN site_bot_settings b ON b.project_id=t.project_id AND b.plugin_id=t.plugin_id AND b.mode<>'off'
 JOIN site_plugins p ON p.project_id=b.project_id AND p.id=b.plugin_id AND p.enabled AND p.deleted_at IS NULL
 LEFT JOIN site_bot_jobs j ON j.project_id=t.project_id AND j.plugin_id=t.plugin_id AND j.conversation_id=t.id
 AND j.settings_version=b.version AND j.bot_revision=t.bot_revision AND NOT t.bot_paused
 AND j.incoming_id=(SELECT id FROM site_plugin_messages WHERE project_id=$1 AND plugin_id=$2 AND conversation_id=$3
 AND kind IN ('incoming','outgoing') ORDER BY seq DESC LIMIT 1)
 AND NOT EXISTS(SELECT FROM jsonb_to_recordset(j.sources) src(id text,version integer)
 WHERE NOT EXISTS(SELECT FROM knowledge_entries k WHERE k.project_id=t.project_id AND k.id=src.id AND k.version=src.version AND k.enabled))
 WHERE t.project_id=$1 AND t.plugin_id=$2 AND t.id=$3 AND t.status<>'closed' AND t.expires_at>now()`,
		c.scope.Project, c.plugin, c.id).Scan(&mode, &paused, &price, &status, &incoming, &replies)
	if err == sql.ErrNoRows {
		if r.Method == "POST" {
			return nil, problem(409, "Bot unavailable")
		}
		return result{"mode": "off"}, nil
	}
	if err != nil {
		return nil, err
	}
	if r.Method == "GET" {
		return result{"mode": mode, "paused": paused, "price": price, "status": status, "incoming_id": incoming, "replies": replies}, nil
	}
	var cmd struct {
		Action   string `json:"action"`
		Version  int64  `json:"version"`
		Incoming string `json:"incoming_id"`
	}
	if decode(r, &cmd) != nil {
		return nil, problem(400, "Invalid bot action")
	}
	if cmd.Version != c.version {
		return nil, problem(409, "Conversation changed")
	}
	switch cmd.Action {
	case "generate":
		if status != "manual" || mode != "manual" || incoming != cmd.Incoming {
			return nil, problem(409, "Conversation changed")
		}
		_, err = c.tx.Exec(`UPDATE site_bot_jobs SET status='pending',updated_at=clock_timestamp()
 WHERE project_id=$1 AND plugin_id=$2 AND incoming_id=$3 AND status='manual'`, c.scope.Project, c.plugin, incoming)
	case "pause", "resume":
		pause := cmd.Action == "pause"
		if pause == paused {
			return nil, problem(409, "Conversation changed")
		}
		_, err = c.tx.Exec(`UPDATE site_plugin_threads SET bot_paused=$4,bot_revision=bot_revision+1,version=version+1,updated_at=clock_timestamp()
 WHERE project_id=$1 AND plugin_id=$2 AND id=$3`, c.scope.Project, c.plugin, c.id, pause)
	default:
		return nil, problem(400, "Invalid bot action")
	}
	if err != nil {
		return nil, err
	}
	return result{"ok": true}, a.commitSiteChat(c, "bot."+cmd.Action)
}
