package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/base64"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type aiService struct {
	*App
	provider                    string
	providers                   map[string]*aiService
	endpoint, host, platformKey string
	models                      []string
	cipher                      cipher.AEAD
	testCredits                 int64
	rate                        string
	client                      *http.Client
}

type aiSettings struct {
	provider, mode, model string
	version               int
	encrypted             []byte
}

type aiModel struct {
	service                *aiService
	name, mode, credential string
	version                int
}

var aiModelName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,127}$")

func aiKeyValid(key string) bool {
	if len(key) == 0 || len(key) > 4096 {
		return false
	}
	for _, r := range key {
		if r < 33 || r > 126 {
			return false
		}
	}
	return true
}

func newAIService(a *App) *aiService {
	root := loadAIProvider(a, "compatible", "FLOWDESK_AI_", os.Getenv("FLOWDESK_AI_ENDPOINT"))
	root.providers = map[string]*aiService{
		"compatible": root,
		"openai":     loadAIProvider(a, "openai", "FLOWDESK_OPENAI_", "https://api.openai.com/v1/chat/completions"),
		"deepseek":   loadAIProvider(a, "deepseek", "FLOWDESK_DEEPSEEK_", "https://api.deepseek.com/chat/completions"),
	}
	return root
}

func loadAIProvider(a *App, provider, prefix, address string) *aiService {
	svc := &aiService{App: a, provider: provider, models: []string{}, client: &http.Client{
		Timeout:       12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	endpoint, err := url.Parse(address)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
		return svc
	}
	for _, entry := range strings.Split(os.Getenv(prefix+"MODELS"), ",") {
		model := strings.TrimSpace(entry)
		if aiModelName.MatchString(model) && !slices.Contains(svc.models, model) {
			svc.models = append(svc.models, model)
		}
	}
	if len(svc.models) == 0 {
		return svc
	}
	svc.endpoint, svc.host = endpoint.String(), endpoint.Host
	if key := os.Getenv(prefix + "PLATFORM_KEY"); aiKeyValid(key) {
		svc.platformKey = key
	}
	if raw, err := base64.StdEncoding.DecodeString(os.Getenv("FLOWDESK_AI_MASTER_KEY")); err == nil && len(raw) == 32 {
		if block, err := aes.NewCipher(raw); err == nil {
			svc.cipher, _ = cipher.NewGCMWithRandomNonce(block)
		}
	}
	rate := os.Getenv(prefix + "TEST_RATE")
	cost, err := strconv.ParseInt(os.Getenv(prefix+"TEST_CREDITS"), 10, 64)
	if err == nil && cost > 0 && cost <= maxCreditValue && aiModelName.MatchString(rate) {
		svc.testCredits, svc.rate = cost, rate
	}
	return svc
}

func (a *App) aiRoutes(m *http.ServeMux) { newAIService(a).routes(m) }
func (svc *aiService) routes(m *http.ServeMux) {
	const root = "/api/projects/{project}/ai"
	svc.project(m, "GET "+root+"/settings", svc.settings)
	svc.project(m, "PUT "+root+"/settings", svc.save)
	svc.project(m, "POST "+root+"/test", svc.test)
}

func (svc *aiService) keyScope(project string) []byte {
	if svc.provider != "compatible" {
		return []byte("project-ai-v2\x00" + project + "\x00" + svc.provider + "\x00" + svc.endpoint)
	}
	return []byte("project-ai-v1\x00" + project + "\x00" + svc.endpoint)
}

func (svc *aiService) resolve(project string, cfg aiSettings) (aiModel, error) {
	svc = svc.providers[cfg.provider]
	if svc == nil || !slices.Contains(svc.models, cfg.model) {
		return aiModel{}, problem(503, "AI model unavailable")
	}
	model := aiModel{service: svc, name: cfg.model, mode: cfg.mode, version: cfg.version}
	switch cfg.mode {
	case "platform":
		model.credential = svc.platformKey
	case "byok":
		if svc.cipher != nil {
			key, err := svc.cipher.Open(nil, nil, cfg.encrypted, svc.keyScope(project))
			if err == nil {
				model.credential = string(key)
			}
		}
	}
	if model.credential == "" {
		return aiModel{}, problem(503, "AI credentials unavailable")
	}
	return model, nil
}

func (svc *aiService) lookup(ctx context.Context, s Scope) (aiSettings, error) {
	var cfg aiSettings
	err := svc.db.QueryRowContext(ctx, `SELECT COALESCE(a.mode,'disabled'),COALESCE(a.model,''),COALESCE(a.version,0),a.key_cipher,COALESCE(a.provider,'compatible')
 FROM members m LEFT JOIN ai_settings a ON a.project_id=m.project_id
 WHERE m.project_id=$1 AND m.user_id=$2 AND m.role=$3`, s.Project, s.User, s.Role).Scan(&cfg.mode, &cfg.model, &cfg.version, &cfg.encrypted, &cfg.provider)
	if err == sql.ErrNoRows {
		return cfg, problem(403, "Project access denied")
	}
	return cfg, err
}

func (svc *aiService) selectModel(ctx context.Context, s Scope) (aiModel, error) {
	cfg, err := svc.lookup(ctx, s)
	if err != nil {
		return aiModel{}, err
	}
	return svc.resolve(s.Project, cfg)
}

func (svc *aiService) quote(project string, model aiModel) string {
	svc = model.service
	if model.mode == "platform" && svc.testCredits == 0 {
		return ""
	}
	return sum(strings.Join([]string{project, strconv.Itoa(model.version), svc.endpoint, model.mode, model.name, svc.rate, strconv.FormatInt(svc.testCredits, 10)}, "\x00"))
}

func (svc *aiService) settings(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	cfg, err := svc.lookup(r.Context(), s)
	if err != nil {
		return nil, err
	}
	options := []result{}
	for _, key := range []string{"compatible", "openai", "deepseek"} {
		p := svc.providers[key]
		options = append(options, result{"id": key, "host": p.host, "models": p.models, "platform": p.platformKey != "", "byok": p.cipher != nil, "test_credits": p.testCredits})
	}
	selected := svc.providers[cfg.provider]
	v := result{"provider": cfg.provider, "providers": options, "version": cfg.version, "mode": cfg.mode, "model": cfg.model, "has_key": len(cfg.encrypted) > 0,
		"host": selected.host, "models": selected.models, "platform": selected.platformKey != "", "byok": selected.cipher != nil,
		"test_credits": selected.testCredits, "quote": "", "ready": false}
	if model, err := svc.resolve(s.Project, cfg); err == nil {
		v["quote"] = svc.quote(s.Project, model)
		v["ready"] = true
	}
	var id, mode, model, status, provider string
	var created time.Time
	err = svc.db.QueryRowContext(r.Context(), `SELECT request_id,mode,model,status,created_at,provider FROM ai_probes
 WHERE project_id=$1 ORDER BY created_at DESC LIMIT 1`, s.Project).Scan(&id, &mode, &model, &status, &created, &provider)
	if err == nil {
		v["last_test"] = result{"provider": provider, "request_id": id, "mode": mode, "model": model, "status": status, "created_at": created}
	} else if err != sql.ErrNoRows {
		return nil, err
	}
	return v, nil
}

func (svc *aiService) save(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var in struct {
		Provider, Mode, Model, Key string
		Version                    *int
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Provider == "" {
		in.Provider = "compatible"
	}
	selected, ok := svc.providers[in.Provider]
	if !ok {
		return nil, problem(400, "Unknown AI provider")
	}
	if in.Version == nil || *in.Version < 0 || in.Mode != "byok" && in.Key != "" || in.Mode != "disabled" && !slices.Contains(selected.models, in.Model) {
		return nil, problem(400, "Invalid AI settings")
	}
	ctx := r.Context()
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var project string
	err = tx.QueryRowContext(ctx, `SELECT p.id FROM projects p JOIN members m ON m.project_id=p.id
 WHERE p.id=$1 AND m.user_id=$2 AND m.role='owner' FOR UPDATE OF p FOR SHARE OF m`, s.Project, s.User).Scan(&project)
	if err == sql.ErrNoRows {
		return nil, problem(403, "Project access denied")
	}
	if err != nil {
		return nil, err
	}
	var version int
	var current []byte
	err = tx.QueryRowContext(ctx, "SELECT version,key_cipher FROM ai_settings WHERE project_id=$1", project).Scan(&version, &current)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if version != *in.Version {
		return nil, problem(409, "AI settings changed")
	}
	var encrypted []byte
	switch in.Mode {
	case "disabled":
		if in.Model != "" {
			return nil, problem(400, "Invalid AI settings")
		}
	case "platform":
		if selected.platformKey == "" {
			return nil, problem(503, "Platform AI unavailable")
		}
	case "byok":
		if selected.cipher == nil {
			return nil, problem(503, "BYOK unavailable")
		}
		if in.Key != "" {
			if !aiKeyValid(in.Key) {
				return nil, problem(400, "Invalid AI key")
			}
			encrypted = selected.cipher.Seal(nil, nil, []byte(in.Key), selected.keyScope(project))
		} else {
			if _, err = selected.cipher.Open(nil, nil, current, selected.keyScope(project)); err != nil {
				return nil, problem(400, "New AI key required")
			}
			encrypted = current
		}
	default:
		return nil, problem(400, "Invalid AI settings")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ai_settings(project_id,mode,model,key_cipher,version,provider)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(project_id) DO UPDATE SET
 provider=EXCLUDED.provider,mode=EXCLUDED.mode,model=EXCLUDED.model,key_cipher=EXCLUDED.key_cipher,version=EXCLUDED.version`, project, in.Mode, in.Model, encrypted, version+1, in.Provider)
	if err != nil {
		return nil, err
	}
	if err = record(tx, s, "ai.settings", in.Mode); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	svc.changed(project)
	return svc.settings(r, s)
}
