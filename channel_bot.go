package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
)

type ChannelBotProvider interface {
	WhatsAppProvider
	Supports(provider, channel string) bool
}

type channelBot struct {
	*aiService
	adapter ChannelBotProvider
}

func (a *App) channelBotRoutes(m *http.ServeMux) {
	(&channelBot{newAIService(a), a.adapters.messaging}).register(m)
}

func (b *channelBot) register(m *http.ServeMux) {
	const path = "/api/projects/{project}/channel-bot"
	b.project(m, "GET "+path, b.accounts)
	b.project(m, "GET "+path+"/{account}", b.account)
	b.project(m, "PUT "+path+"/{account}", b.account)
	b.project(m, "GET "+path+"/{account}/threads/{contact}", b.thread)
	b.project(m, "POST "+path+"/{account}/threads/{contact}", b.thread)
	line := &waService{b.App, b.adapter}
	b.public(m, "POST /api/providers/line/events", func(r *http.Request) (any, error) {
		return line.receiveChannel(r, true)
	})
	b.project(m, "POST "+path+"/{account}/threads/{contact}/line-reply", func(r *http.Request, s Scope) (any, error) {
		return line.replyChannel(r, s, r.PathValue("account"))
	})
}

const activeBotAccount = "a.status='active' AND (a.expires_at IS NULL OR a.expires_at>clock_timestamp())"

// Pause before committing the inbound event so a second message cannot
// overtake an explicit request for an agent while the worker is busy.
func channelBotHumanRequest(tx *sql.Tx, project, incoming string) error {
	_, e := tx.Exec(`WITH turns AS (
 UPDATE channel_bot_jobs SET status='handoff' WHERE project_id=$1 AND incoming_id=$2 AND status='pending'
 RETURNING project_id,contact_id)
 UPDATE wa_people c SET bot_paused=true,bot_revision=bot_revision+1 FROM turns t
 WHERE c.project_id=t.project_id AND c.id=t.contact_id`, project, incoming)
	return e
}

func (b *channelBot) accounts(r *http.Request, s Scope) (any, error) {
	var accounts json.RawMessage
	e := b.db.QueryRowContext(r.Context(), `SELECT coalesce(json_agg(x ORDER BY channel,name,id),'[]') FROM
 (SELECT a.id,a.channel,a.name,(`+activeBotAccount+`) AS active FROM channel_accounts a
 WHERE a.project_id=$1 AND channel_allowed(a.project_id,a.id,$2) AND ($3 OR (`+activeBotAccount+`))) x`, s.Project, s.User, s.Role == "owner").Scan(&accounts)
	return result{"owner": s.Role == "owner", "accounts": accounts}, e
}

func channelBotQuote(price botTariff, account, channel, provider string, version int) string {
	if price.quote == "" {
		return ""
	}
	scope, _ := json.Marshal([]any{"channel-bot-v1", price.quote, account, channel, provider, version})
	return sum(string(scope))
}

func (b *channelBot) account(r *http.Request, s Scope) (any, error) {
	owner, write := s.Role == "owner", r.Method == "PUT"
	id := r.PathValue("account")
	var in botConsent
	if write {
		if !owner {
			return nil, problem(403, "Owner access required")
		}
		if decode(r, &in) != nil || in.Version == nil {
			return nil, problem(400, "Invalid channel settings")
		}
		if in.Mode != "off" && ((in.Mode != "suggest" && in.Mode != "auto") || !in.Consent || in.AutoSend != (in.Mode == "auto") ||
			in.Staff == "" || in.StaffVersion < 1 || in.Candidates < 1 || in.Candidates > 3 ||
			in.Mode == "auto" && in.Candidates != 1 || in.Cap < 1 || in.Cap > maxCreditValue) {
			return nil, problem(400, "Confirm permissions and limits")
		}
	}
	offset, e := strconv.Atoi("0" + r.URL.Query().Get("offset"))
	if e != nil || offset < 0 || offset > 100000000 {
		return nil, problem(400, "Invalid offset")
	}
	tx, e := b.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = lockRoleScope(tx, s, write); e != nil {
		return nil, e
	}
	var channel, provider string
	var version int
	var active, secret bool
	e = tx.QueryRow(`SELECT a.channel,a.provider,a.version,(`+activeBotAccount+`),a.secret_ref<>'' FROM channel_accounts a
 WHERE a.project_id=$1 AND a.id=$2 AND channel_allowed(a.project_id,a.id,$3) FOR SHARE`, s.Project, id, s.User).Scan(&channel, &provider, &version, &active, &secret)
	if e == sql.ErrNoRows || e == nil && !active && !owner {
		return nil, problem(404, "Account unavailable")
	}
	if e != nil {
		return nil, e
	}
	canSend := active && secret && b.adapter != nil && b.adapter.Supports(provider, channel)
	var cfg aiSettings
	e = tx.QueryRow("SELECT provider,mode,model,version FROM ai_settings WHERE project_id=$1 FOR SHARE", s.Project).Scan(&cfg.provider, &cfg.mode, &cfg.model, &cfg.version)
	if e != nil && e != sql.ErrNoRows {
		return nil, e
	}
	price := b.botPrice(s.Project, cfg)
	quote := channelBotQuote(price, id, channel, provider, version)
	mode, count := "off", 1
	var staff, saved string
	var revision int
	var cap, spent, frozen int64
	e = tx.QueryRow(`SELECT version,mode,staff_id,candidates,quote,cap,spent,frozen FROM channel_bot_settings
 WHERE project_id=$1 AND account_id=$2`, s.Project, id).Scan(&revision, &mode, &staff, &count, &saved, &cap, &spent, &frozen)
	if e != nil && e != sql.ErrNoRows {
		return nil, e
	}
	if write {
		if revision != *in.Version {
			return nil, problem(409, "Grant changed")
		}
		if in.Mode == "off" {
			if mode == "off" {
				return nil, problem(409, "Grant already inactive")
			}
			_, e = tx.Exec("UPDATE channel_bot_settings SET mode='off',version=version+1 WHERE project_id=$1 AND account_id=$2", s.Project, id)
		} else {
			if !active || quote == "" || quote != in.Quote || in.Mode == "auto" && !canSend {
				return nil, problem(409, "Channel or model unavailable")
			}
			e = tx.QueryRow(`SELECT id FROM ai_staff WHERE project_id=$1 AND id=$2 AND enabled AND version=$3 AND cardinality(libraries)>0 FOR SHARE`, s.Project, in.Staff, in.StaffVersion).Scan(&staff)
			if e == sql.ErrNoRows {
				return nil, problem(409, "Employee unavailable")
			}
			if e != nil {
				return nil, e
			}
			res, err := tx.Exec(`INSERT INTO channel_bot_settings(project_id,account_id,owner_id,account_version,mode,candidates,
 staff_id,staff_version,ai_version,quote,rate,cap) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
 ON CONFLICT(project_id,account_id) DO UPDATE SET owner_id=excluded.owner_id,version=channel_bot_settings.version+1,
 account_version=excluded.account_version,mode=excluded.mode,candidates=excluded.candidates,staff_id=excluded.staff_id,
 staff_version=excluded.staff_version,ai_version=excluded.ai_version,quote=excluded.quote,rate=excluded.rate,cap=excluded.cap,
 authorized_at=clock_timestamp() WHERE channel_bot_settings.version=$13 AND channel_bot_settings.spent+channel_bot_settings.frozen<=excluded.cap`,
				s.Project, id, s.User, version, in.Mode, in.Candidates, in.Staff, in.StaffVersion, cfg.version, quote, price.rate, in.Cap, revision)
			if err != nil {
				return nil, err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return nil, problem(409, "Grant or committed credits changed")
			}
		}
		if e != nil {
			return nil, e
		}
		detail, _ := json.Marshal(result{"account": id, "channel": channel, "grant": in})
		if e = record(tx, s, "channel.bot.settings", string(detail)); e != nil {
			return nil, e
		}
		if e = tx.Commit(); e != nil {
			return nil, e
		}
		b.changed(s.Project)
		return result{"version": revision + 1}, nil
	}
	effective := active && mode != "off" && quote != "" && saved == quote && (mode != "auto" || canSend)
	out := result{"mode": mode, "active": active, "effective": effective, "can_send": canSend}
	if owner {
		var employees json.RawMessage
		var balance int64
		e = tx.QueryRow(`SELECT coalesce((SELECT json_agg(x ORDER BY name,id) FROM
 (SELECT id,version,name,language,handoff,libraries FROM ai_staff WHERE project_id=$1 AND enabled) x),'[]'),
 coalesce((SELECT balance FROM credit_accounts WHERE project_id=$1),0)`, s.Project).Scan(&employees, &balance)
		if e != nil {
			return nil, e
		}
		out["settings"] = result{"employees": employees, "version": revision, "staff_id": staff, "candidates": count, "cap": cap, "spent": spent, "frozen": frozen, "balance": balance,
			"provider": cfg.provider, "model": cfg.model, "rate": price.rate, "price": price.price, "quote": quote}
	}
	var jobs, threads json.RawMessage
	e = tx.QueryRow(`SELECT coalesce((SELECT json_agg(x ORDER BY seq DESC) FROM (
 SELECT j.seq,j.contact_id,j.mode,j.status,j.credits,j.rate,j.updated_at,c.name,c.bot_paused AS paused,c.bot_revision AS revision,m.body,
 CASE WHEN $3 AND b.version=$4 AND b.version=j.settings_version AND j.revision=c.bot_revision AND NOT c.bot_paused AND j.status='candidate'
 AND NOT EXISTS (SELECT FROM jsonb_array_elements(j.sources) ref WHERE NOT EXISTS
 (SELECT FROM knowledge_entries k JOIN ai_staff d ON d.project_id=k.project_id AND d.enabled AND d.id=b.staff_id
 AND d.version=b.staff_version AND k.library=ANY(d.libraries)
 WHERE k.project_id=j.project_id AND k.id=ref->>'id' AND k.enabled AND k.version=(ref->>'version')::int))
 THEN j.replies ELSE '[]'::jsonb END AS replies
 FROM channel_bot_jobs j JOIN wa_people c ON c.project_id=j.project_id AND c.id=j.contact_id
 JOIN channel_bot_settings b ON b.project_id=j.project_id AND b.account_id=j.account_id
 JOIN wa_messages m ON m.project_id=j.project_id AND m.id=j.incoming_id
 WHERE j.project_id=$1 AND j.account_id=$2 ORDER BY j.seq DESC LIMIT 30 OFFSET $5)x),'[]'),
 coalesce((SELECT json_agg(y) FROM (SELECT id,name,bot_revision AS revision,bot_paused AS paused,last_at
 FROM wa_people WHERE project_id=$1 AND account_id=$2 ORDER BY last_at DESC NULLS LAST,id LIMIT 30 OFFSET $5)y),'[]')`,
		s.Project, id, effective, revision, offset).Scan(&jobs, &threads)
	if e != nil {
		return nil, e
	}
	out["jobs"], out["threads"] = jobs, threads
	return out, tx.Commit()
}

func (b *channelBot) thread(r *http.Request, s Scope) (any, error) {
	account, contact := r.PathValue("account"), r.PathValue("contact")
	tx, e := b.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = lockRoleScope(tx, s, false); e != nil {
		return nil, e
	}
	var revision int64
	var paused bool
	e = tx.QueryRow(`SELECT c.bot_revision,c.bot_paused FROM wa_people c JOIN channel_accounts a ON a.project_id=c.project_id AND a.id=c.account_id
 WHERE c.project_id=$1 AND a.id=$2 AND c.id=$3 AND channel_allowed(a.project_id,a.id,$4) AND `+activeBotAccount+`
 FOR SHARE OF a FOR UPDATE OF c`, s.Project, account, contact, s.User).Scan(&revision, &paused)
	if e == sql.ErrNoRows {
		return nil, problem(404, "Thread unavailable")
	}
	if e != nil {
		return nil, e
	}
	if r.Method == "GET" {
		var messages json.RawMessage
		e = tx.QueryRow(`SELECT coalesce(json_agg(x),'[]') FROM (SELECT id,direction,state,body,created_at,
 (direction='out' AND actor IS NULL) AS bot FROM wa_messages WHERE project_id=$1 AND account_id=$2 AND contact_id=$3
 ORDER BY created_at DESC,id DESC LIMIT 100)x`, s.Project, account, contact).Scan(&messages)
		if e != nil {
			return nil, e
		}
		return result{"messages": messages, "paused": paused, "revision": revision}, tx.Commit()
	}
	var in struct {
		Revision *int64 `json:"revision"`
		Paused   *bool  `json:"paused"`
	}
	if decode(r, &in) != nil || in.Revision == nil || in.Paused == nil {
		return nil, problem(400, "Invalid takeover")
	}
	if (!*in.Paused && revision != *in.Revision) || paused == *in.Paused {
		return nil, problem(409, "Thread changed")
	}
	_, e = tx.Exec("UPDATE wa_people SET bot_paused=$3,bot_revision=bot_revision+1 WHERE project_id=$1 AND id=$2", s.Project, contact, *in.Paused)
	if e != nil {
		return nil, e
	}
	action := "channel.bot.resume"
	if *in.Paused {
		action = "channel.bot.pause"
	}
	if e = record(tx, s, action, contact); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	b.changed(s.Project)
	return result{"revision": revision + 1, "paused": *in.Paused}, nil
}
