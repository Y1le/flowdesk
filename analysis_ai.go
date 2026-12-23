package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func (a *App) analysisAIRoutes(m *http.ServeMux) {
	svc := newAIService(a)
	const root = "/api/projects/{project}/analysis-ai"
	a.project(m, "GET "+root, svc.analysisAISettings)
	a.project(m, "PUT "+root, svc.analysisAISettings)
}

type analysisTariff struct {
	model       aiModel
	rate, quote string
	price       int64
}

func (svc *aiService) analysisPrice(project string, cfg aiSettings, catalog []byte) analysisTariff {
	if cfg.mode != "platform" {
		return analysisTariff{}
	}
	model, err := svc.resolve(project, cfg)
	if err != nil {
		return analysisTariff{}
	}
	prefix := map[string]string{"compatible": "FLOWDESK_AI_", "openai": "FLOWDESK_OPENAI_", "deepseek": "FLOWDESK_DEEPSEEK_"}[cfg.provider]
	rate := os.Getenv(prefix + "ANALYSIS_RATE")
	price, err := strconv.ParseInt(os.Getenv(prefix+"ANALYSIS_CREDITS"), 10, 64)
	if prefix == "" || err != nil || price <= 0 || price > maxCreditValue || !aiModelName.MatchString(rate) {
		return analysisTariff{}
	}
	quote := sum(strings.Join([]string{"analysis-incoming-v1", project, model.service.endpoint, cfg.provider, cfg.model, strconv.Itoa(cfg.version), rate, strconv.FormatInt(price, 10), string(catalog)}, "\x00"))
	return analysisTariff{model, rate, quote, price}
}

type analysisConsent struct {
	Enabled *bool  `json:"enabled"`
	Version *int   `json:"version"`
	History int    `json:"history"`
	Cap     int64  `json:"cap"`
	Quote   string `json:"quote"`
	Consent bool   `json:"consent"`
}

func (svc *aiService) analysisAISettings(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	write := r.Method == "PUT"
	var in analysisConsent
	if write {
		if err := decode(r, &in); err != nil || in.Enabled == nil || in.Version == nil {
			return nil, problem(400, "Invalid analysis settings")
		}
	}
	ctx := r.Context()
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	lock := " FOR SHARE OF p,m"
	if write {
		lock = " FOR UPDATE OF p FOR SHARE OF m"
	}
	var project string
	err = tx.QueryRowContext(ctx, `SELECT p.id FROM projects p JOIN members m ON m.project_id=p.id
 WHERE p.id=$1 AND m.user_id=$2 AND m.role='owner'`+lock, s.Project, s.User).Scan(&project)
	if err == sql.ErrNoRows {
		return nil, problem(403, "Owner access required")
	}
	if err != nil {
		return nil, err
	}
	var cfg aiSettings
	err = tx.QueryRowContext(ctx, `SELECT provider,mode,model,version FROM ai_settings WHERE project_id=$1 FOR SHARE`, project).Scan(&cfg.provider, &cfg.mode, &cfg.model, &cfg.version)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	var enabled bool
	var version, history int
	var cap, spent, frozen int64
	var saved string
	err = tx.QueryRowContext(ctx, `SELECT enabled,version,history,cap,spent,frozen,quote
 FROM analysis_ai_settings WHERE project_id=$1 FOR UPDATE`, project).Scan(&enabled, &version, &history, &cap, &spent, &frozen, &saved)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	var catalog json.RawMessage
	var count int
	err = tx.QueryRowContext(ctx, `SELECT items,jsonb_array_length(items) FROM (SELECT analysis_ai_catalog($1) AS items) c`, project).Scan(&catalog, &count)
	if err != nil {
		return nil, err
	}
	price := svc.analysisPrice(project, cfg, catalog)
	ready := price.quote != "" && count > 0 && count <= 100
	if write {
		if *in.Version != version {
			return nil, problem(409, "Consent changed")
		}
		detail := "disabled"
		if *in.Enabled {
			if !in.Consent || in.History < 1 || in.History > 50 || in.Cap < 1 || in.Cap > maxCreditValue || in.Cap < spent+frozen {
				return nil, problem(400, "Consent, message scope and total cap required")
			}
			if !ready || price.quote != in.Quote {
				return nil, problem(409, "Model, categories or price changed")
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO analysis_ai_settings(project_id,owner_id,version,enabled,history,cap,ai_version,quote,catalog)
   VALUES($1,$2,1,true,$3,$4,$5,$6,$7::jsonb) ON CONFLICT(project_id) DO UPDATE SET
   owner_id=excluded.owner_id,version=analysis_ai_settings.version+1,enabled=true,history=excluded.history,
   cap=excluded.cap,ai_version=excluded.ai_version,quote=excluded.quote,catalog=excluded.catalog,authorized_at=clock_timestamp()`,
				project, s.User, in.History, in.Cap, cfg.version, price.quote, string(catalog))
			detail = strings.Join([]string{"enabled", cfg.provider, cfg.model, price.rate, strconv.FormatInt(price.price, 10), strconv.Itoa(in.History), strconv.FormatInt(in.Cap, 10), price.quote}, " ")
		} else {
			if !enabled {
				return nil, problem(409, "Already disabled")
			}
			_, err = tx.ExecContext(ctx, "UPDATE analysis_ai_settings SET enabled=false,version=version+1 WHERE project_id=$1", project)
		}
		if err != nil {
			return nil, err
		}
		if err = record(tx, s, "analysis.ai.consent", detail); err != nil {
			return nil, err
		}
		return result{"version": version + 1}, tx.Commit()
	}
	var jobs json.RawMessage
	err = tx.QueryRowContext(ctx, `SELECT coalesce(jsonb_agg(j ORDER BY seq DESC),'[]') FROM (
 SELECT seq,session_id,status,provider,model,credits,updated_at FROM analysis_ai_jobs WHERE project_id=$1 ORDER BY seq DESC LIMIT 20) j`, project).Scan(&jobs)
	if err != nil {
		return nil, err
	}
	host := ""
	if p := svc.providers[cfg.provider]; p != nil {
		host = p.host
	}
	return result{"enabled": enabled, "effective": enabled && ready && saved == price.quote, "version": version, "ready": ready,
		"model": cfg.model, "provider": cfg.provider, "mode": cfg.mode, "host": host, "rate": price.rate, "price": price.price, "quote": price.quote,
		"cap": cap, "history": history, "spent": spent, "frozen": frozen, "jobs": jobs, "categories": catalog}, tx.Commit()
}
