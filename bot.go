package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func (a *App) botRoutes(m *http.ServeMux) {
	svc := newAIService(a)
	const root = "/api/projects/{project}"
	a.project(m, "GET "+root+"/bot", svc.botSettings)
	a.project(m, "PUT "+root+"/bot", svc.botSettings)
	a.project(m, "POST "+root+"/bot/preview", svc.botPreview)
	a.project(m, "GET "+root+"/conversations/{id}/bot", a.botThread)
	a.project(m, "POST "+root+"/conversations/{id}/bot", a.botThread)
	const plugin = root + "/site-plugins/{plugin}"
	a.project(m, "GET "+plugin+"/bot", svc.botSettings)
	a.project(m, "PUT "+plugin+"/bot", svc.botSettings)
	a.project(m, "GET "+plugin+"/conversations/{id}/bot", a.sitePluginChat)
	a.project(m, "POST "+plugin+"/conversations/{id}/bot", a.sitePluginChat)
}

type botConsent struct {
	Version      *int   `json:"version"`
	Mode         string `json:"mode"`
	Staff        string `json:"staff_id"`
	StaffVersion int    `json:"staff_version"`
	Candidates   int    `json:"candidates"`
	Cap          int64  `json:"cap"`
	Quote        string `json:"quote"`
	Consent      bool   `json:"consent"`
	AutoSend     bool   `json:"auto_send"`
}

type botTariff struct {
	model       aiModel
	quote, rate string
	price       int64
}

func (svc *aiService) botPrice(project string, cfg aiSettings) botTariff {
	if cfg.mode != "platform" {
		return botTariff{}
	}
	model, e := svc.resolve(project, cfg)
	if e != nil {
		return botTariff{}
	}
	prefix := map[string]string{"compatible": "FLOWDESK_AI_", "openai": "FLOWDESK_OPENAI_", "deepseek": "FLOWDESK_DEEPSEEK_"}[cfg.provider]
	rate := os.Getenv(prefix + "BOT_RATE")
	price, e := strconv.ParseInt(os.Getenv(prefix+"BOT_CREDITS"), 10, 64)
	if prefix == "" || e != nil || price < 1 || price > maxCreditValue || !aiModelName.MatchString(rate) {
		return botTariff{}
	}
	quote := sum(strings.Join([]string{"website-bot-v1", project, model.service.endpoint, cfg.provider, cfg.model, strconv.Itoa(cfg.version), rate, strconv.FormatInt(price, 10)}, "\x00"))
	return botTariff{model, quote, rate, price}
}

func (svc *aiService) websitePrice(project string, cfg aiSettings, plugin, siteURL string) botTariff {
	tariff := svc.botPrice(project, cfg)
	if plugin != "" && tariff.quote != "" {
		tariff.quote = sum(strings.Join([]string{"site-bot-v1", tariff.quote, plugin, siteURL}, "\x00"))
	}
	return tariff
}

func (svc *aiService) botSettings(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	plugin := r.PathValue("plugin")
	if plugin == "default" {
		return nil, problem(404, "Use the website bot")
	}
	write := r.Method == "PUT"
	var in botConsent
	if write {
		if decode(r, &in) != nil || in.Version == nil {
			return nil, problem(400, "Invalid bot settings")
		}
		if in.Mode != "off" && (in.Mode != "manual" && in.Mode != "suggest" && in.Mode != "auto" ||
			in.AutoSend != (in.Mode == "auto") || !in.Consent || in.Staff == "" || in.StaffVersion < 1 ||
			in.Candidates < 1 || in.Candidates > 3 || (in.Mode == "auto" && in.Candidates != 1) ||
			in.Cap < 1 || in.Cap > maxCreditValue) {
			return nil, problem(400, "Confirm bot permissions and limits")
		}
	}
	tx, e := svc.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	lock := " FOR SHARE OF p,m"
	if write {
		lock = " FOR UPDATE OF p FOR SHARE OF m"
	}
	var widget bool
	e = tx.QueryRow(`SELECT p.widget_enabled FROM projects p JOIN members m ON m.project_id=p.id
 WHERE p.id=$1 AND m.user_id=$2 AND m.role='owner'`+lock, s.Project, s.User).Scan(&widget)
	if e == sql.ErrNoRows {
		return nil, problem(403, "Owner access required")
	}
	if e != nil {
		return nil, e
	}

	var siteURL string
	if plugin != "" {
		e = tx.QueryRow("SELECT enabled,site_url FROM site_plugins WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL FOR SHARE", s.Project, plugin).Scan(&widget, &siteURL)
		if e == sql.ErrNoRows {
			return nil, problem(404, "Plugin not found")
		}
		if e != nil {
			return nil, e
		}
	}

	var cfg aiSettings
	e = tx.QueryRow("SELECT provider,mode,model,version FROM ai_settings WHERE project_id=$1 FOR SHARE", s.Project).Scan(&cfg.provider, &cfg.mode, &cfg.model, &cfg.version)
	if e != nil && e != sql.ErrNoRows {
		return nil, e
	}
	tariff := svc.websitePrice(s.Project, cfg, plugin, siteURL)
	if write && in.Mode != "off" {
		var version int
		e = tx.QueryRow("SELECT version FROM ai_staff WHERE project_id=$1 AND id=$2 AND enabled AND cardinality(libraries)>0 FOR SHARE", s.Project, in.Staff).Scan(&version)
		if e != nil && e != sql.ErrNoRows {
			return nil, e
		}
		if !widget || tariff.quote == "" || tariff.quote != in.Quote || in.StaffVersion != version {
			return nil, problem(409, "Bot configuration changed")
		}
	}
	mode := "off"
	var staff, saved string
	var version int
	candidates := 1
	var cap, spent, frozen int64
	settings, jobsTable, scope := "bot_settings", "bot_jobs", "project_id=$1"
	args := []any{s.Project}
	if plugin != "" {
		settings, jobsTable, scope = "site_bot_settings", "site_bot_jobs", "project_id=$1 AND plugin_id=$2"
		args = append(args, plugin)
	}
	e = tx.QueryRow(`SELECT mode,version,staff_id,candidates,cap,spent,frozen,quote
 FROM `+settings+" WHERE "+scope+" FOR UPDATE", args...).Scan(&mode, &version, &staff, &candidates, &cap, &spent, &frozen, &saved)
	if e != nil && e != sql.ErrNoRows {
		return nil, e
	}
	if write {
		if version != *in.Version {
			return nil, problem(409, "Bot configuration changed")
		}
		detail := "off"
		if in.Mode == "off" {
			if mode == "off" {
				return nil, problem(409, "Bot already disabled")
			}
			_, e = tx.Exec("UPDATE "+settings+" SET version=version+1,mode='off' WHERE "+scope, args...)
		} else {
			if in.Cap < spent+frozen {
				return nil, problem(400, "Cap below committed credits")
			}
			key, values := "project_id", "$1"
			params := []any{s.Project, s.User, in.Mode, in.Candidates, in.Staff, in.StaffVersion, cfg.version, tariff.quote, tariff.price, tariff.rate, in.Cap}
			if plugin != "" {
				key, values = "project_id,plugin_id", "$1,$12"
				params = append(params, plugin)
			}
			_, e = tx.Exec(`INSERT INTO `+settings+` AS b (`+key+`,owner_id,version,mode,candidates,staff_id,staff_version,
 ai_version,quote,price,rate,cap) VALUES(`+values+`,$2,1,$3,$4,$5,$6,$7,$8,$9,$10,$11)
 ON CONFLICT(`+key+`) DO UPDATE SET owner_id=excluded.owner_id,version=b.version+1,
 mode=excluded.mode,candidates=excluded.candidates,staff_id=excluded.staff_id,staff_version=excluded.staff_version,
 ai_version=excluded.ai_version,quote=excluded.quote,price=excluded.price,rate=excluded.rate,cap=excluded.cap,
 authorized_at=clock_timestamp()`, params...)
			audit, _ := json.Marshal(in)
			detail = string(audit)
		}
		if e != nil {
			return nil, e
		}
		action := "bot.settings"
		if plugin != "" {
			action, detail = "site_plugin.bot.settings", plugin+" "+detail
		}
		if e = record(tx, s, action, detail); e != nil {
			return nil, e
		}
		if e = tx.Commit(); e != nil {
			return nil, e
		}
		svc.changed(s.Project)
		return result{"version": version + 1}, nil
	}
	var employees, jobs json.RawMessage
	var balance int64
	e = tx.QueryRow(`SELECT
 COALESCE((SELECT json_agg(e ORDER BY name,id) FROM (
 SELECT id,name,language,libraries,handoff,version FROM ai_staff WHERE project_id=$1 AND enabled) e),'[]'),
 COALESCE((SELECT json_agg(j ORDER BY seq DESC) FROM (
 SELECT seq,conversation_id,status,mode,provider,model,staff_id,staff_version,credits,rate,sources,updated_at
 FROM `+jobsTable+` WHERE `+scope+` ORDER BY seq DESC LIMIT 30) j),'[]'),
 COALESCE((SELECT balance FROM credit_accounts WHERE project_id=$1),0)`, args...).Scan(&employees, &jobs, &balance)
	if e != nil {
		return nil, e
	}
	host := ""
	if provider := svc.providers[cfg.provider]; provider != nil {
		host = provider.host
	}
	return result{"channel": "website", "widget": widget, "mode": mode, "version": version, "effective": mode != "off" && widget && saved == tariff.quote && saved != "",
		"staff_id": staff, "candidates": candidates, "cap": cap, "spent": spent, "frozen": frozen, "balance": balance, "employees": employees, "jobs": jobs,
		"provider": cfg.provider, "model": cfg.model, "host": host, "billing": cfg.mode, "price": tariff.price, "quote": tariff.quote, "rate": tariff.rate}, tx.Commit()
}

func (svc *aiService) botPreview(r *http.Request, s Scope) (any, error) {
	return svc.staffTx(r, s, func(tx *sql.Tx) (any, error) {
		var in struct {
			Staff    string `json:"staff_id"`
			Question string `json:"question"`
		}
		if decode(r, &in) != nil {
			return nil, problem(400, "Invalid bot preview")
		}
		in.Question = strings.TrimSpace(in.Question)
		if in.Question == "" || !chatText(in.Question, 5000) {
			return nil, problem(400, "Invalid bot preview")
		}
		var name string
		if e := tx.QueryRow("SELECT name FROM ai_staff WHERE project_id=$1 AND id=$2 AND enabled FOR SHARE", s.Project, in.Staff).Scan(&name); e != nil {
			return nil, e
		}
		sources, e := staffSources(tx, s.Project, in.Staff, in.Question, nil)
		if e != nil {
			return nil, e
		}
		return result{"name": name, "sources": sources, "handoff": botHumanRequest(in.Question) || len(sources) == 0}, nil
	})
}
