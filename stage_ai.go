package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func (a *App) stageAIRoutes(m *http.ServeMux) {
	svc := newAIService(a)
	for _, method := range []string{"GET", "PUT"} {
		a.project(m, method+" /api/projects/{project}/stage-ai", svc.stageSettings)
	}
}

type stageTariff struct {
	model       aiModel
	rate, quote string
	credits     int64
}

func (svc *aiService) stagePrice(project string, cfg aiSettings, lifecycleVersion int) stageTariff {
	if cfg.mode != "platform" {
		return stageTariff{}
	}
	model, e := svc.resolve(project, cfg)
	if e != nil {
		return stageTariff{}
	}
	prefix := map[string]string{"compatible": "FLOWDESK_AI_", "openai": "FLOWDESK_OPENAI_", "deepseek": "FLOWDESK_DEEPSEEK_"}[cfg.provider]
	price, e := strconv.ParseInt(os.Getenv(prefix+"STAGE_CREDITS"), 10, 64)
	rate := os.Getenv(prefix + "STAGE_RATE")
	if prefix == "" || e != nil || price < 1 || price > maxCreditValue || !aiModelName.MatchString(rate) {
		return stageTariff{}
	}
	quote := sum(strings.Join([]string{"stage-ai-v1", project, strconv.Itoa(lifecycleVersion), cfg.provider, model.service.endpoint, cfg.model, strconv.Itoa(cfg.version), rate, strconv.FormatInt(price, 10)}, "\x00"))
	return stageTariff{model: model, rate: rate, credits: price, quote: quote}
}

type stageConsent struct {
	Enabled *bool  `json:"enabled"`
	Version *int   `json:"version"`
	History *int   `json:"history"`
	Cap     *int64 `json:"cap"`
	Quote   string `json:"quote"`
	Consent bool   `json:"consent"`
}

func (svc *aiService) stageSettings(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var in stageConsent
	write := r.Method == "PUT"
	if write {
		if e := decode(r, &in); e != nil || in.Enabled == nil || in.Version == nil {
			return nil, problem(400, "Invalid stage AI settings")
		}
	}
	tx, e := svc.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var lifecycle bool
	var lifeVersion int
	lock := " FOR SHARE OF p,m"
	if write {
		lock = " FOR UPDATE OF p FOR SHARE OF m"
	}
	e = tx.QueryRow(`SELECT p.lifecycle_enabled,p.lifecycle_version FROM projects p JOIN members m ON m.project_id=p.id
 WHERE p.id=$1 AND m.user_id=$2 AND m.role='owner'`+lock, s.Project, s.User).Scan(&lifecycle, &lifeVersion)
	if e == sql.ErrNoRows {
		return nil, problem(403, "Owner access required")
	}
	if e != nil {
		return nil, e
	}
	var cfg aiSettings
	e = tx.QueryRow("SELECT provider,mode,model,version FROM ai_settings WHERE project_id=$1", s.Project).Scan(&cfg.provider, &cfg.mode, &cfg.model, &cfg.version)
	if e != nil && e != sql.ErrNoRows {
		return nil, e
	}
	var enabled bool
	var version, history int
	var cap, committed int64
	var saved string
	e = tx.QueryRow("SELECT enabled,version,history,cap,committed,quote FROM stage_ai_settings WHERE project_id=$1", s.Project).Scan(&enabled, &version, &history, &cap, &committed, &saved)
	if e != nil && e != sql.ErrNoRows {
		return nil, e
	}
	tariff := svc.stagePrice(s.Project, cfg, lifeVersion)
	ready := lifecycle && tariff.quote != ""
	if write {
		if *in.Version != version {
			return nil, problem(409, "Stage AI settings changed")
		}
		detail := "disabled"
		if *in.Enabled {
			if !in.Consent || in.History == nil || *in.History < 0 || *in.History > 50 || in.Cap == nil || *in.Cap <= 0 || *in.Cap > maxCreditValue || *in.Cap < committed {
				return nil, problem(400, "Explicit history, consent and cap required")
			}
			if !ready || in.Quote != tariff.quote {
				return nil, problem(409, "Stage AI model or quote changed")
			}
			_, e = tx.Exec(`INSERT INTO stage_ai_settings(project_id,owner_id,version,enabled,history,cap,ai_version,lifecycle_version,quote)
 VALUES($1,$2,1,true,$3,$4,$5,$6,$7) ON CONFLICT(project_id) DO UPDATE SET
 owner_id=excluded.owner_id,version=stage_ai_settings.version+1,enabled=true,history=excluded.history,cap=excluded.cap,
 ai_version=excluded.ai_version,lifecycle_version=excluded.lifecycle_version,quote=excluded.quote,authorized_at=clock_timestamp()`,
				s.Project, s.User, *in.History, *in.Cap, cfg.version, lifeVersion, tariff.quote)
			detail = strings.Join([]string{"enabled", cfg.provider, cfg.model, tariff.rate, strconv.FormatInt(tariff.credits, 10), strconv.Itoa(*in.History), strconv.FormatInt(*in.Cap, 10)}, " ")
		} else if version > 0 {
			_, e = tx.Exec("UPDATE stage_ai_settings SET version=version+1,enabled=false WHERE project_id=$1", s.Project)
		} else {
			return nil, problem(409, "Stage AI settings changed")
		}
		if e != nil {
			return nil, e
		}
		if e = record(tx, s, "stage.ai.consent", detail); e != nil {
			return nil, e
		}
		return result{"version": version + 1}, tx.Commit()
	}
	var jobs json.RawMessage
	e = tx.QueryRow(`SELECT coalesce(json_agg(j ORDER BY seq DESC),'[]') FROM (
 SELECT seq,status,provider,model,credits,created_at,updated_at FROM stage_ai_jobs WHERE project_id=$1 ORDER BY seq DESC LIMIT 10) j`, s.Project).Scan(&jobs)
	if e != nil {
		return nil, e
	}
	host := ""
	if p := svc.providers[cfg.provider]; p != nil {
		host = p.host
	}
	out := result{"enabled": enabled, "effective": enabled && ready && tariff.quote == saved, "version": version, "ready": ready, "lifecycle": lifecycle,
		"provider": cfg.provider, "host": host, "model": cfg.model, "mode": cfg.mode, "rate": tariff.rate, "quote": tariff.quote, "price": tariff.credits, "committed": committed, "jobs": jobs}
	if version > 0 {
		out["history"] = history
		out["cap"] = cap
	}
	return out, tx.Commit()
}
