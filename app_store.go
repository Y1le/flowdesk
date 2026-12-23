package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

type storeSpec struct {
	ID     string   `json:"id"`
	Group  string   `json:"group"`
	NameZH string   `json:"name_zh"`
	NameEN string   `json:"name_en"`
	Scopes []string `json:"scopes"`
}

var storeCatalog = []storeSpec{
	{"platform", "model", "平台模型", "Platform model", []string{"bot.reply", "tool.text"}},
	{"byok", "model", "自带密钥模型", "Bring your own key", []string{"bot.reply", "tool.text"}},
	{"coze-cn", "bot", "扣子 Coze 国内版", "Coze China", []string{"bot.reply"}},
	{"coze-global", "bot", "Coze 国际版", "Coze Global", []string{"bot.reply"}},
	{"dify", "bot", "Dify", "Dify", []string{"bot.reply", "tool.text"}},
	{"gptbots", "bot", "GPTBots", "GPTBots", []string{"bot.reply"}},
	{"openai-responses", "model", "OpenAI Responses", "OpenAI Responses", []string{"bot.reply", "tool.text"}},
	{"google-text", "language", "谷歌文字翻译", "Google Translate", []string{"tool.text"}},
	{"google-voice", "language", "谷歌语音转写", "Google Speech-to-Text", []string{"tool.voice"}},
}

func storeSpecFor(id string) (storeSpec, error) {
	for _, spec := range storeCatalog {
		if spec.ID == id {
			return spec, nil
		}
	}
	return storeSpec{}, problem(404, "Unknown store app")
}

func (spec storeSpec) projectModel() bool { return spec.ID == "platform" || spec.ID == "byok" }

// A reference is resolved only in the (project, app) namespace. It is never a key or URL.
type storeBinding struct {
	Project, AppID, Target, CredentialRef string
	Version, ModelVersion                 int
	Grants                                []string
}

type storeProvider interface {
	// Check inspects a local binding without sending data or incurring charges.
	Check(context.Context, storeBinding) error
}

type appStore struct {
	*App
	providers map[string]storeProvider
}

func (a *App) appStoreRoutes(m *http.ServeMux) {
	(&appStore{App: a, providers: a.adapters.apps}).routes(m)
}

func (st *appStore) routes(m *http.ServeMux) {
	const root = "/api/projects/{project}/appstore"
	st.project(m, "GET "+root, st.handle)
	st.project(m, "POST "+root+"/{app}/{action}", st.handle)
}

func (st *appStore) handle(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	write := r.Method == http.MethodPost
	lock := " FOR SHARE OF m"
	if write {
		lock = " FOR UPDATE OF p FOR SHARE OF m"
	}
	var ok bool
	err = tx.QueryRowContext(ctx, `SELECT true FROM projects p JOIN members m ON m.project_id=p.id
        WHERE p.id=$1 AND m.user_id=$2 AND m.role='owner'`+lock, s.Project, s.User).Scan(&ok)
	if err == sql.ErrNoRows {
		return nil, problem(403, "Owner access required")
	}
	if err != nil {
		return nil, err
	}
	if write {
		spec, err := storeSpecFor(r.PathValue("app"))
		if err != nil {
			return nil, err
		}
		action := r.PathValue("action")
		if err = st.change(tx, r, s, spec, action); err != nil {
			return nil, err
		}
		if err = record(tx, s, "appstore."+action, spec.ID); err != nil {
			return nil, err
		}
	}
	var data json.RawMessage
	err = tx.QueryRowContext(ctx, `WITH usage AS (
        SELECT app_id, count(*) AS calls, sum(units) AS units, max(created_at) AS last_used
        FROM app_store_usage WHERE project_id=$1 GROUP BY app_id
    )
    SELECT json_build_object(
      'model', (SELECT json_build_object('mode', mode, 'model', model, 'version', version, 'provider',provider)
                FROM ai_settings WHERE project_id=$1),
      'installed', COALESCE((SELECT json_object_agg(i.app_id, json_build_object(
        'version', i.version, 'state', i.state, 'installed_at', i.installed_at,
        'target', i.target, 'has_ref', i.credential_ref <> '', 'model_version', i.model_version,
        'grants', i.grants, 'checks', i.checks, 'last_check', i.last_check, 'checked_at', i.checked_at,
        'calls', COALESCE(u.calls,0), 'units', COALESCE(u.units,0), 'last_used', u.last_used))
        FROM app_store_installs i LEFT JOIN usage u USING(app_id) WHERE i.project_id=$1), '{}'))`, s.Project).Scan(&data)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if write {
		st.changed(s.Project)
	}
	return result{"catalog": storeCatalog, "project": data}, nil
}

type storeChange struct {
	Version      *int     `json:"version"`
	Target       string   `json:"target"`
	Reference    string   `json:"credential_ref"`
	ModelVersion int      `json:"model_version"`
	Grants       []string `json:"grants"`
}

var (
	storeTarget    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	storeReference = regexp.MustCompile(`^ref:[a-z][a-z0-9_-]{0,30}$`)
)

func (st *appStore) change(tx *sql.Tx, r *http.Request, s Scope, spec storeSpec, action string) error {
	var in storeChange
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Version == nil || *in.Version < 0 || action != "save" && (in.Target != "" || in.Reference != "" || in.ModelVersion != 0 || in.Grants != nil) {
		return problem(400, "Invalid app change")
	}
	ctx := r.Context()
	binding := storeBinding{Project: s.Project, AppID: spec.ID}
	state := "absent"
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT version,state,target,credential_ref,model_version,grants
        FROM app_store_installs WHERE project_id=$1 AND app_id=$2 FOR UPDATE`, s.Project, spec.ID).
		Scan(&binding.Version, &state, &binding.Target, &binding.CredentialRef, &binding.ModelVersion, &raw)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == nil {
		if err = json.Unmarshal(raw, &binding.Grants); err != nil {
			return err
		}
	}
	if *in.Version != binding.Version || (state == "absent") != (action == "install") {
		return problem(409, "App configuration changed")
	}
	switch action {
	case "install":
		_, err = tx.ExecContext(ctx, `INSERT INTO app_store_installs(project_id,app_id,version,state,installed_by,installed_at)
            VALUES ($1,$2,1,'disabled',$3,clock_timestamp()) ON CONFLICT(project_id,app_id) DO UPDATE SET
            version=app_store_installs.version+1,state='disabled',installed_by=$3,installed_at=clock_timestamp()`, s.Project, spec.ID, s.User)
	case "save":
		if in.Grants == nil || len(in.Grants) > len(spec.Scopes) {
			return problem(400, "Invalid app permissions")
		}
		for i, g := range in.Grants {
			if !slices.Contains(spec.Scopes, g) || slices.Contains(in.Grants[:i], g) {
				return problem(400, "Invalid app permissions")
			}
		}
		if spec.projectModel() {
			if in.Reference != "" || in.Target != "" || in.ModelVersion <= 0 {
				return problem(400, "Invalid project model")
			}
			in.Target, err = storeModel(ctx, tx, s.Project, spec.ID, in.ModelVersion)
			if err != nil {
				return err
			}
		} else {
			if in.Reference == "" {
				in.Reference = binding.CredentialRef
			}
			if !storeReference.MatchString(in.Reference) || !storeTarget.MatchString(in.Target) || strings.HasPrefix(strings.ToLower(in.Target), "sk-") || in.ModelVersion != 0 {
				return problem(400, "Invalid app target or reference")
			}
		}
		grants, err := json.Marshal(in.Grants)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE app_store_installs SET state='disabled',version=version+1,
            grants=$3,target=$4,credential_ref=$5,model_version=$6,last_check='',checked_at=NULL
            WHERE project_id=$1 AND app_id=$2`, s.Project, spec.ID, grants, in.Target, in.Reference, in.ModelVersion)
		return err
	case "enable", "disable":
		if action == "enable" {
			if state != "disabled" || len(binding.Grants) == 0 {
				return problem(409, "Save app permissions first")
			}
			if spec.projectModel() {
				if _, err = storeModel(ctx, tx, s.Project, spec.ID, binding.ModelVersion); err != nil {
					return err
				}
			}
			state = "enabled"
		} else {
			if state != "enabled" {
				return problem(409, "App configuration changed")
			}
			state = "disabled"
		}
		_, err = tx.ExecContext(ctx, `UPDATE app_store_installs SET state=$3,version=version+1
            WHERE project_id=$1 AND app_id=$2`, s.Project, spec.ID, state)
	case "revoke", "uninstall":
		_, err = tx.ExecContext(ctx, `UPDATE app_store_installs SET version=version+1,
            state=CASE WHEN $3 THEN 'absent' ELSE 'disabled' END,
            installed_by=CASE WHEN $3 THEN NULL ELSE installed_by END,
            installed_at=CASE WHEN $3 THEN NULL ELSE installed_at END,
            grants='[]',target='',credential_ref='',model_version=0,last_check='',checked_at=NULL
            WHERE project_id=$1 AND app_id=$2`, s.Project, spec.ID, action == "uninstall")
	case "check":
		status, err := st.preflight(ctx, tx, spec, binding)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE app_store_installs SET checks=checks+1,last_check=$3,checked_at=clock_timestamp()
            WHERE project_id=$1 AND app_id=$2`, s.Project, spec.ID, status)
		return err
	default:
		return problem(404, "Unknown app action")
	}
	return err
}

func storeModel(ctx context.Context, tx *sql.Tx, project, mode string, version int) (string, error) {
	var model string
	err := tx.QueryRowContext(ctx, `SELECT model FROM ai_settings WHERE project_id=$1 AND mode=$2 AND version=$3 FOR SHARE`, project, mode, version).Scan(&model)
	if err == sql.ErrNoRows {
		return "", problem(409, "Project model changed")
	}
	return model, err
}

func (st *appStore) preflight(ctx context.Context, tx *sql.Tx, spec storeSpec, b storeBinding) (string, error) {
	if b.Target == "" {
		return "settings_missing", nil
	}
	if len(b.Grants) == 0 {
		return "grants_missing", nil
	}
	if spec.projectModel() {
		if _, err := storeModel(ctx, tx, b.Project, b.AppID, b.ModelVersion); err != nil {
			if _, ok := err.(*requestError); ok {
				return "model_changed", nil
			}
			return "", err
		}
	}
	driver := st.providers[spec.ID]
	if driver == nil {
		return "provider_missing", nil
	}
	if err := driver.Check(ctx, b); err != nil {
		return "reference_unavailable", nil
	}
	return "local_ready", nil
}

// authorizeStoreApp checks one project grant at point of use. Keep the transaction
// open until dispatch is accepted. Recheck on every retry, using the queued version.
func authorizeStoreApp(ctx context.Context, tx *sql.Tx, project, appID, scope string, version int) error {
	spec, err := storeSpecFor(appID)
	if err != nil || version <= 0 || !slices.Contains(spec.Scopes, scope) {
		return problem(403, "App grant unavailable")
	}
	var modelVersion int
	err = tx.QueryRowContext(ctx, `SELECT model_version FROM app_store_installs
        WHERE project_id=$1 AND app_id=$2 AND state='enabled' AND version=$3 AND grants ? $4 FOR SHARE`,
		project, appID, version, scope).Scan(&modelVersion)
	if err == sql.ErrNoRows {
		return problem(403, "App grant unavailable")
	}
	if err == nil && spec.projectModel() {
		_, err = storeModel(ctx, tx, project, appID, modelVersion)
	}
	return err
}

// recordStoreAppUse records one accepted operation, independently of local checks.
// The caller owns its dispatch, pricing and billing transaction.
func recordStoreAppUse(ctx context.Context, tx *sql.Tx, project, appID, scope string, version int, requestID string, units int64) error {
	if !storeTarget.MatchString(requestID) || units < 0 {
		return problem(400, "Invalid app usage")
	}
	if err := authorizeStoreApp(ctx, tx, project, appID, scope, version); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO app_store_usage(project_id,app_id,request_id,version,scope,units)
        VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, project, appID, requestID, version, scope, units)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return problem(409, "App usage already recorded")
	}
	return signal(tx, project)
}
