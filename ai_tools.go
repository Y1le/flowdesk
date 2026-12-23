package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strconv"
	"time"
)

type aiToolMedia interface {
	// Recognize returns the same status and text contract as staffPreview.generate.
	Recognize(context.Context, aiModel, string, []byte) (string, string)
}
type aiTools struct {
	*aiService
	media aiToolMedia
}

func (a *App) aiToolsRoutes(m *http.ServeMux) {
	svc := &aiTools{aiService: newAIService(a), media: a.adapters.media}
	const settings = "/api/projects/{project}/ai/tools"
	const chat = "/api/projects/{project}/conversations/{id}/ai-tools"
	a.project(m, "GET "+settings, svc.settingsTools)
	a.project(m, "PUT "+settings, svc.settingsTools)
	a.project(m, "GET "+chat, svc.chatTools)
	a.project(m, "POST "+chat, svc.runTool)
}

type toolPolicy struct {
	Tools      []string `json:"tools"`
	History    int      `json:"history"`
	Candidates int      `json:"candidates"`
	Auto       bool     `json:"auto"`
	Staff      string   `json:"staff"`
	Labels     []string `json:"labels"`
	Cap        int64    `json:"cap"`
	CallLimit  int64    `json:"call_limit"`
}
type toolTag struct {
	Name string `json:"name"`
	Rule string `json:"rule"`
}
type toolStaff struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
}
type toolSettings struct {
	Enabled      bool            `json:"enabled"`
	Effective    bool            `json:"effective"`
	Version      int             `json:"version"`
	Policy       toolPolicy      `json:"policy"`
	Quote        string          `json:"quote"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	Mode         string          `json:"mode"`
	Host         string          `json:"host"`
	Rate         string          `json:"rate"`
	Price        int64           `json:"price"`
	Spent        int64           `json:"spent"`
	Frozen       int64           `json:"frozen"`
	Calls        int64           `json:"calls"`
	Media        bool            `json:"media"`
	Labels       []string        `json:"labels"`
	Tags         []toolTag       `json:"tags"`
	Staff        []toolStaff     `json:"staff"`
	Runs         json.RawMessage `json:"runs,omitempty"`
	model        aiModel
	authorizedAt time.Time
}

func toolHash(values ...any) string {
	b, _ := json.Marshal(values)
	return sum(string(b))
}

func (svc *aiTools) loadTools(tx *sql.Tx, s Scope, write bool) (toolSettings, error) {
	d := toolSettings{Media: svc.media != nil, Policy: toolPolicy{History: 8, Candidates: 2, Tools: []string{}, Labels: []string{}}}
	if err := lockRoleScope(tx, s, write); err != nil {
		return d, err
	}
	var cfg aiSettings
	err := tx.QueryRow("SELECT mode,model,version,key_cipher,provider FROM ai_settings WHERE project_id=$1 FOR SHARE", s.Project).
		Scan(&cfg.mode, &cfg.model, &cfg.version, &cfg.encrypted, &cfg.provider)
	if err != nil && err != sql.ErrNoRows {
		return d, err
	}
	d.Provider, d.Model, d.Mode = cfg.provider, cfg.model, cfg.mode
	var raw []byte
	var saved string
	var owner bool
	err = tx.QueryRow(`SELECT enabled,version,policy,quote,spent,frozen,calls,authorized_at,
 EXISTS(SELECT FROM members m WHERE m.project_id=g.project_id AND m.user_id=g.owner_id AND m.role='owner')
 FROM ai_tool_settings g WHERE project_id=$1 FOR SHARE`, s.Project).
		Scan(&d.Enabled, &d.Version, &raw, &saved, &d.Spent, &d.Frozen, &d.Calls, &d.authorizedAt, &owner)
	if err != nil && err != sql.ErrNoRows {
		return d, err
	}
	if err == nil {
		if err = json.Unmarshal(raw, &d.Policy); err != nil {
			return d, err
		}
	}
	err = tx.QueryRow(`SELECT json_build_object(
 'staff',COALESCE((SELECT json_agg(x ORDER BY id) FROM (SELECT id,name,version FROM ai_staff WHERE project_id=$1 AND enabled) x),'[]'),
 'labels',COALESCE((SELECT json_agg(name ORDER BY name) FROM quality_labels WHERE project_id=$1 AND enabled),'[]'),
 'tags',COALESCE((SELECT json_agg(x ORDER BY name) FROM (SELECT name,ai_rule AS rule FROM customer_tags WHERE project_id=$1 AND kind='ai' AND btrim(ai_rule)<>'') x),'[]'))`, s.Project).Scan(&raw)
	if err != nil {
		return d, err
	}
	if err = json.Unmarshal(raw, &d); err != nil {
		return d, err
	}
	model, err := svc.resolve(s.Project, cfg)
	if err != nil {
		return d, nil
	}
	d.model = model
	d.Host = model.service.host
	if model.mode == "platform" {
		prefix := map[string]string{"compatible": "FLOWDESK_AI_", "openai": "FLOWDESK_OPENAI_", "deepseek": "FLOWDESK_DEEPSEEK_"}[cfg.provider]
		d.Rate = os.Getenv(prefix + "TOOLS_RATE")
		n, err := strconv.ParseInt(os.Getenv(prefix+"TOOLS_CREDITS"), 10, 64)
		if err != nil || n <= 0 || n > maxCreditValue || !aiModelName.MatchString(d.Rate) {
			return d, nil
		}
		d.Price = n
	}
	d.Quote = toolHash("assistant-v1", s.Project, model.service.endpoint, cfg.provider, cfg.mode, cfg.model, cfg.version, d.Rate, d.Price, d.Media, d.Staff, d.Labels, d.Tags)
	d.Effective = d.Enabled && owner && d.Quote == saved
	return d, nil
}

func (d toolSettings) validate(p toolPolicy) error {
	if len(p.Tools) == 0 || p.History < 1 || p.History > 30 || p.Candidates < 1 || p.Candidates > 5 || p.CallLimit < 1 || p.CallLimit < d.Calls || p.CallLimit > maxCreditValue || p.Cap < d.Spent+d.Frozen || p.Cap > maxCreditValue || p.Cap < d.Price {
		return problem(400, "Invalid scope or budget")
	}
	for i, k := range p.Tools {
		if toolInstructions[k] == "" || slices.Contains(p.Tools[:i], k) || ((k == "image" || k == "voice") && !d.Media) {
			return problem(400, "Invalid tool")
		}
	}
	if (p.Auto || p.Staff != "") && !slices.Contains(p.Tools, "candidates") {
		return problem(400, "Enable candidates first")
	}
	if p.Staff != "" && !slices.ContainsFunc(d.Staff, func(x toolStaff) bool { return x.ID == p.Staff }) {
		return problem(400, "Invalid staff")
	}
	if slices.Contains(p.Tools, "tag") && (len(d.Tags) == 0 || len(d.Tags) > 30) {
		return problem(400, "Configure 1 to 30 AI tag rules")
	}
	if slices.Contains(p.Tools, "qc") && (len(p.Labels) == 0 || len(p.Labels) > 20) {
		return problem(400, "Select 1 to 20 QC labels")
	}
	for i, x := range p.Labels {
		if !slices.Contains(d.Labels, x) || slices.Contains(p.Labels[:i], x) {
			return problem(400, "Invalid QC label")
		}
	}
	return nil
}
func (svc *aiTools) settingsTools(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	write := r.Method == "PUT"
	var in struct {
		Enabled *bool
		Version *int
		Policy  toolPolicy
		Consent bool
		Quote   string
	}
	if write && (decode(r, &in) != nil || in.Enabled == nil || in.Version == nil) {
		return nil, problem(400, "Invalid tool settings")
	}
	tx, err := svc.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	d, err := svc.loadTools(tx, s, write)
	if err != nil {
		return nil, err
	}
	if !write {
		err = tx.QueryRow(`SELECT coalesce(json_agg(j ORDER BY created_at DESC),'[]') FROM (
 SELECT request_id,session_id,user_id,tool,automatic,model,provider,mode,rate,credits,created_at,
 CASE WHEN status='running' AND created_at<clock_timestamp()-interval '5 minutes' THEN 'unknown' ELSE status END AS status
 FROM ai_tool_runs WHERE project_id=$1 ORDER BY created_at DESC LIMIT 30) j`, s.Project).Scan(&d.Runs)
		if err != nil {
			return nil, err
		}
		return d, tx.Commit()
	}
	if *in.Version != d.Version {
		return nil, problem(409, "Tool settings changed")
	}
	detail := "disabled"
	if *in.Enabled {
		if !in.Consent {
			return nil, problem(400, "Consent required")
		}
		if d.Quote == "" || in.Quote != d.Quote {
			return nil, problem(409, "Model, price or catalog changed")
		}
		if err = d.validate(in.Policy); err != nil {
			return nil, err
		}
		policy, _ := json.Marshal(in.Policy)
		_, err = tx.Exec(`INSERT INTO ai_tool_settings(project_id,owner_id,enabled,policy,quote) VALUES($1,$2,true,$3,$4)
 ON CONFLICT(project_id) DO UPDATE SET owner_id=excluded.owner_id, enabled=true, version=ai_tool_settings.version+1,
 policy=excluded.policy,quote=excluded.quote,authorized_at=clock_timestamp()`, s.Project, s.User, policy, d.Quote)
		detail = "enabled " + d.Provider + " " + d.Model + " " + d.Quote + " " + string(policy)
	} else {
		if !d.Enabled {
			return nil, problem(409, "Already disabled")
		}
		_, err = tx.Exec("UPDATE ai_tool_settings SET enabled=false,version=version+1 WHERE project_id=$1", s.Project)
	}
	if err != nil {
		return nil, err
	}
	if err = record(tx, s, "ai.tools.consent", detail); err != nil {
		return nil, err
	}
	return result{"version": d.Version + 1}, tx.Commit()
}
